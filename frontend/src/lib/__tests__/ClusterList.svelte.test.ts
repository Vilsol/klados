import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {cleanup, fireEvent, render, screen, waitFor} from "@testing-library/svelte";

vi.mock("svelte-spa-router", () => ({push: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", async (original) => ({
  ...(await original<Record<string, unknown>>()),
  GetColumnPrefs: vi.fn().mockRejectedValue(new Error("no answer")),
  SetColumnPrefs: vi.fn(),
}));
// jsdom has no layout: every row is on screen.
vi.mock("@tanstack/svelte-virtual", async () => {
  const {writable} = await import("svelte/store");
  return {
    createVirtualizer: () => {
      let count = 0;
      const store = writable();
      const value = {
        getTotalSize: () => count * 36,
        getVirtualItems: () => Array.from({length: count}, (_, index) => ({index, start: index * 36, size: 36})),
        setOptions: (o: {count: number}) => {
          count = o.count;
          store.set(value);
        },
      };
      store.set(value);
      return store;
    },
  };
});

import {push} from "svelte-spa-router";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";
import ClusterList from "../../routes/ClusterList.svelte";

describe("ClusterList", () => {
  beforeEach(() => {
    vi.spyOn(clusterStore, "loadContexts").mockResolvedValue(undefined);
    clusterStore.contexts = [];
    clusterStore.contextsLoaded = false;
    clusterStore.contextsError = null;
  });
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it("does not say that there are no clusters before it knows", async () => {
    render(ClusterList);
    expect(screen.queryByText(/No clusters found/)).toBeNull();
    clusterStore.contextsError = "permission denied";
    await screen.findByText(/could not be read: permission denied/);
    clusterStore.contextsError = null;
    clusterStore.contextsLoaded = true;
    await screen.findByText(/No clusters found/);
  });

  it("Enter on a button of a row does what the button says, and not what the row does", async () => {
    clusterStore.contexts = [{id: "k1", name: "prod", displayName: "prod"}] as unknown as KubeContext[];
    clusterStore.connectionStatus = {k1: "connected"};
    vi.spyOn(clusterStore, "disconnect").mockResolvedValue(undefined);
    render(ClusterList);
    const button = await screen.findByRole("button", {name: "Disconnect prod"});
    await fireEvent.keyDown(button, {key: "Enter"});
    expect(push).not.toHaveBeenCalled();
    await fireEvent.keyDown(screen.getByText("prod").closest("[tabindex]") as HTMLElement, {key: "Enter"});
    await waitFor(() => expect(push).toHaveBeenCalledWith("/c/k1"));
  });

  it("shows the kubeconfig name of a cluster beside what the settings call it", async () => {
    clusterStore.contexts = [
      {id: "k1", name: "arn:aws:eks:1", displayName: "Production"},
      {id: "k2", name: "dev", displayName: "dev"},
    ] as unknown as KubeContext[];
    clusterStore.contextsLoaded = true;
    render(ClusterList);
    await screen.findByText("Production");
    expect(screen.getByText("arn:aws:eks:1")).toBeTruthy();
    expect(screen.getAllByText("dev")).toHaveLength(1);
  });

  it("hides a column from its header", async () => {
    render(ClusterList);
    const header = (await screen.findByText("Provider")).closest("[role=button]") as HTMLElement;
    await fireEvent.contextMenu(header);
    await fireEvent.click(await screen.findByText(/^Hide/));
    await waitFor(() => expect(screen.queryByText("Provider")).toBeNull());
  });
});
