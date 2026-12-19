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
});
