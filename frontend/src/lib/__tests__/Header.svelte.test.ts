import {describe, it, expect, beforeEach, vi} from "vitest";
import {render, screen} from "@testing-library/svelte";
import Header from "$lib/components/Header.svelte";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";

// Mock the bindings used transitively
vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice", () => ({
  ListContexts: vi.fn().mockResolvedValue([]),
  Connect: vi.fn().mockResolvedValue(undefined),
  Disconnect: vi.fn().mockResolvedValue(undefined),
  ListNamespaces: vi.fn().mockResolvedValue([]),
  SwitchNamespace: vi.fn().mockResolvedValue(undefined),
  GetStatus: vi.fn().mockResolvedValue(0),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/drainservice.js", () => ({
  ListActive: vi.fn().mockResolvedValue([]),
}));

describe("Header", () => {
  beforeEach(() => {
    clusterStore.activeContext = null;
    clusterStore.namespaces = {};
    clusterStore.selectedNamespaces = {};
    clusterStore.connectionStatus = {};
  });

  it('shows "No cluster selected" when no active context', () => {
    render(Header);
    expect(screen.getByText("No cluster selected")).toBeTruthy();
  });

  it("shows the active cluster's display name, not its id", () => {
    clusterStore.contexts = [
      {id: "kmy", name: "my-cluster", displayName: "my-cluster · work.yaml"},
      {id: "kother", name: "my-cluster", displayName: "my-cluster · home.yaml"},
    ] as unknown as KubeContext[];
    clusterStore.activeContext = "kmy";
    clusterStore.connectionStatus.kmy = "connected";

    render(Header);
    expect(screen.getByText("my-cluster · work.yaml")).toBeTruthy();
    expect(screen.queryByText("kmy")).toBeNull();
    clusterStore.contexts = [];
  });

  it("shows namespace combobox when connected with namespaces", () => {
    clusterStore.activeContext = "my-cluster";
    clusterStore.namespaces = {"my-cluster": ["default", "kube-system"]};
    clusterStore.selectedNamespaces = {"my-cluster": ["default"]};

    render(Header);
    expect(screen.getByText("default")).toBeTruthy();
  });
});
