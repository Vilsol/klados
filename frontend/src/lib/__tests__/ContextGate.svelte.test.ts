import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {fireEvent, render, screen} from "@testing-library/svelte";
import {createRawSnippet, flushSync} from "svelte";

const router = vi.hoisted(() => ({replace: vi.fn(), push: vi.fn(), set: (_path: string) => {}}));
vi.mock("svelte-spa-router", async () => {
  const {routerState} = await import("./context-gate-router.svelte");
  router.set = (path: string) => {
    routerState.location = path;
  };
  return {router: routerState, replace: router.replace, push: router.push};
});

import ContextGate from "$lib/components/ContextGate.svelte";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";

const page = createRawSnippet(() => ({render: () => "<div>the page</div>"}));

function listed() {
  clusterStore.contexts = [
    {id: "ka", name: "prod", displayName: "prod · a.yaml", sourcePath: "/kube/a.yaml"},
    {id: "kb", name: "prod", displayName: "prod · b.yaml", sourcePath: "/kube/b.yaml"},
    {id: "kd", name: "dev", displayName: "dev", sourcePath: "/kube/a.yaml"},
  ] as unknown as KubeContext[];
  clusterStore.contextsLoaded = true;
  clusterStore.connectionStatus = {ka: "connected", kb: "connected", kd: "connected"};
}

function at(path: string) {
  router.set(path);
  return render(ContextGate, {children: page});
}

describe("ContextGate", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    clusterStore.contexts = [];
    clusterStore.contextsLoaded = false;
    clusterStore.connectionStatus = {};
    clusterStore.connectionProblem = {};
    clusterStore.activeContext = null;
    vi.spyOn(clusterStore, "setActiveContext").mockImplementation(async (id) => {
      clusterStore.activeContext = id;
    });
  });

  afterEach(() => {
    router.set("/");
  });

  it("renders routes without a context at once", () => {
    at("/settings/general");
    expect(screen.getByText("the page")).toBeTruthy();
  });

  it("waits for the list before it renders a context route", () => {
    at("/c/ka/core.v1.pods");
    expect(screen.queryByText("the page")).toBeNull();
    listed();
    flushSync();
    expect(screen.getByText("the page")).toBeTruthy();
    expect(router.replace).not.toHaveBeenCalled();
  });

  it("redirects an old name URL when one listed context has the name", () => {
    listed();
    at("/c/dev/core.v1.pods/_/x");
    expect(router.replace).toHaveBeenCalledWith("/c/kd/core.v1.pods/_/x");
    expect(screen.queryByText("the page")).toBeNull();
  });

  it("redirects an old settings URL by name too", () => {
    listed();
    at("/settings/clusters/dev");
    expect(router.replace).toHaveBeenCalledWith("/settings/clusters/kd");
  });

  it("offers the contexts of an ambiguous name and never picks one itself", async () => {
    listed();
    at("/c/prod/core.v1.pods");
    expect(router.replace).not.toHaveBeenCalled();
    expect(screen.queryByText("the page")).toBeNull();
    expect(screen.getByText("Several clusters are called “prod”")).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", {name: /prod · b\.yaml/}));
    expect(router.replace).toHaveBeenCalledWith("/c/kb/core.v1.pods");
  });

  it("says a context that is not listed is gone, without its id", async () => {
    listed();
    const {container} = at("/c/kgone/core.v1.pods");
    expect(screen.getByText("This cluster is not listed")).toBeTruthy();
    expect(container.textContent).not.toContain("kgone");
    await fireEvent.click(screen.getByRole("button", {name: "Go to the cluster list"}));
    expect(router.push).toHaveBeenCalledWith("/clusters");
  });

  it("leaves an open page when its context leaves the list", () => {
    listed();
    at("/c/kb/core.v1.pods");
    expect(screen.getByText("the page")).toBeTruthy();
    clusterStore.contexts = clusterStore.contexts.filter((c) => c.id !== "kb");
    flushSync();
    expect(screen.queryByText("the page")).toBeNull();
    expect(screen.getByText("This cluster is not listed")).toBeTruthy();
  });

  it("offers a retry when the first cluster list failed, instead of loading forever", async () => {
    clusterStore.contextsError = "Request failed: Unavailable";
    at("/c/ka/core.v1.pods");
    expect(screen.getByText("Request failed: Unavailable")).toBeTruthy();
    const load = vi.spyOn(clusterStore, "loadContexts").mockResolvedValue(undefined);
    await fireEvent.click(screen.getByRole("button", {name: "Retry"}));
    expect(load).toHaveBeenCalled();
    load.mockRestore();
    clusterStore.contextsError = null;
  });

  describe("of a cluster that is not connected", () => {
    let visit: ReturnType<typeof vi.spyOn>;

    beforeEach(() => {
      visit = vi.spyOn(clusterStore, "visit").mockResolvedValue(undefined);
      listed();
      clusterStore.connectionStatus = {ka: "connected"};
    });

    const becomes = (status: "connecting" | "connected" | "error" | "disconnected", problem: typeof clusterStore.connectionProblem[string] = null) => {
      clusterStore.connectionStatus.kd = status;
      clusterStore.connectionProblem.kd = problem;
      flushSync();
    };

    it("connects it once, says so, and opens the page when it is there, which then stays", () => {
      at("/c/kd/core.v1.pods/default/web-1");
      expect(visit.mock.calls).toEqual([["kd"]]);
      expect(clusterStore.activeContext).toBe("kd");
      expect(screen.queryByText("the page")).toBeNull();
      becomes("connecting");
      expect(screen.getByText("Connecting to dev…")).toBeTruthy();
      expect(screen.getByText(/You will see web-1/)).toBeTruthy();
      becomes("connecting", {kind: "credentials", message: "waiting for aws"});
      expect(screen.getByText("waiting for aws")).toBeTruthy();
      expect(clusterStore.waiting).toBe(true);
      becomes("connected");
      const shown = screen.getByText("the page");
      expect(clusterStore.waiting).toBe(false);
      for (const status of ["error", "disconnected", "connecting"] as const) {
        becomes(status);
        expect(screen.getByText("the page")).toBe(shown);
      }
      router.set("/c/kd/core.v1.nodes");
      flushSync();
      expect(screen.getByText("the page")).toBeTruthy();
      expect(visit).toHaveBeenCalledTimes(1);
    });

    it("says why it could not, and tries again when asked", async () => {
      const connect = vi.spyOn(clusterStore, "connect").mockResolvedValue(undefined);
      at("/c/kd/core.v1.pods");
      becomes("error", {kind: "unreachable", message: "10.0.0.1:6443: connection refused"});
      expect(screen.getByText("dev: unreachable")).toBeTruthy();
      expect(screen.getByText("10.0.0.1:6443: connection refused. Klados keeps trying.")).toBeTruthy();
      await fireEvent.click(screen.getByRole("button", {name: "Retry now"}));
      becomes("error", {kind: "kubeconfig", message: "no such file: ca.crt"});
      expect(screen.getByText("Klados cannot connect to dev")).toBeTruthy();
      await fireEvent.click(screen.getByRole("button", {name: "Try again"}));
      expect(connect.mock.calls).toEqual([["kd"], ["kd"]]);
      expect(screen.queryByText("the page")).toBeNull();
    });

    it("can be cancelled, and then says that the user disconnected it", async () => {
      const disconnect = vi.spyOn(clusterStore, "disconnect").mockResolvedValue(undefined);
      const connect = vi.spyOn(clusterStore, "connect").mockResolvedValue(undefined);
      at("/c/kd/core.v1.pods");
      becomes("connecting");
      await fireEvent.click(screen.getByRole("button", {name: "Cancel"}));
      expect(disconnect).toHaveBeenCalledWith("kd");
      clusterStore.contexts[2].byHand = true;
      becomes("disconnected");
      expect(screen.getByText("dev is not connected")).toBeTruthy();
      expect(screen.getByText(/^You disconnected it\./)).toBeTruthy();
      await fireEvent.click(screen.getByRole("button", {name: "Connect"}));
      expect(connect).toHaveBeenCalledWith("kd");
    });

    it("shows the page of none of two clusters under the other's name", () => {
      at("/c/ka/core.v1.pods");
      expect(screen.getByText("the page")).toBeTruthy();
      router.set("/c/kd/core.v1.pods");
      flushSync();
      expect(screen.queryByText("the page")).toBeNull();
      expect(visit.mock.calls).toEqual([["ka"], ["kd"]]);
      router.set("/c/ka/core.v1.pods");
      flushSync();
      expect(screen.getByText("the page")).toBeTruthy();
    });

    it("shows its port-forwards and its settings, and connects it for the former alone", () => {
      at("/settings/clusters/kd");
      expect(screen.getByText("the page")).toBeTruthy();
      expect(visit).not.toHaveBeenCalled();
      expect(clusterStore.place).toBeNull();
      router.set("/c/kd/port-forwards");
      flushSync();
      expect(screen.getByText("the page")).toBeTruthy();
      expect(visit.mock.calls).toEqual([["kd"]]);
      router.set("/c/kd/core.v1.pods");
      flushSync();
      expect(screen.queryByText("the page")).toBeNull();
    });
  });
});
