import {describe, it, expect, beforeEach, afterEach, vi} from "vitest";
import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import Header from "$lib/components/Header.svelte";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";
import {Events} from "@wailsio/runtime";
import {Code, ConnectError} from "@connectrpc/connect";
import {ListActive} from "$api/github.com/Vilsol/klados/internal/services/drainservice.js";
import {capabilitiesStore} from "$lib/stores/capabilities.svelte";
import {preferencesStore} from "$lib/stores/preferences.svelte";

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

  // Writes stay off while the viewed cluster's settings are unknown; the
  // header says why instead of leaving the actions silently disabled.
  it("says why changes are off while the cluster's settings did not load", () => {
    clusterStore.activeContext = "kc";
    preferencesStore.forContext = null;
    preferencesStore.loadError = "connection reset";
    render(Header);
    const note = screen.getByText("Settings not loaded: changes are off");
    expect(note.closest("[data-prefs-unloaded]")?.getAttribute("title")).toContain("connection reset");
    preferencesStore.loadError = null;
  });

  it("says that another klados saves the settings, and why, for as long as that is so", async () => {
    render(Header);
    expect(screen.queryByRole("button", {name: "Settings are not saved: why"})).toBeNull();
    capabilitiesStore.second = true;
    const sign = await screen.findByRole("button", {name: "Settings are not saved: why"});
    await fireEvent.click(sign);
    expect(await screen.findByText(/If the other one ends first, this one takes over/)).toBeTruthy();
    capabilitiesStore.second = false;
    await waitFor(() => expect(screen.queryByRole("button", {name: "Settings are not saved: why"})).toBeNull());
  });

  it("shows namespace combobox when connected with namespaces", () => {
    clusterStore.activeContext = "my-cluster";
    clusterStore.namespaces = {"my-cluster": ["default", "kube-system"]};
    clusterStore.selectedNamespaces = {"my-cluster": ["default"]};

    render(Header);
    expect(screen.getByText("default")).toBeTruthy();
  });

  describe("with favorite namespaces", () => {
    beforeEach(() => {
      clusterStore.activeContext = "k1";
      preferencesStore.forContext = "k1";
      preferencesStore.prefs.favoriteNamespaces = ["shop", "gone", "apps"];
    });
    afterEach(() => {
      preferencesStore.forContext = null;
      preferencesStore.prefs.favoriteNamespaces = null;
    });

    const offered = async () => {
      await fireEvent.click(screen.getByRole("combobox", {name: "All Namespaces"}));
      return (await screen.findAllByRole("option")).map((o) => [o.textContent?.trim(), o.querySelector("[aria-label=Favorite]") !== null]);
    };

    it("offers them first, after the selected ones", async () => {
      clusterStore.namespaces = {k1: ["apps", "default", "kube-system", "shop"]};
      clusterStore.selectedNamespaces = {k1: ["kube-system"]};
      render(Header);
      expect(await offered()).toEqual([
        ["kube-system", false],
        ["shop", true],
        ["apps", true],
        ["default", false],
      ]);
    });

    it("offers them where the namespaces are not known", async () => {
      render(Header);
      expect(await offered()).toEqual([
        ["shop", true],
        ["gone", true],
        ["apps", true],
      ]);
    });

    it("offers none of another cluster", () => {
      preferencesStore.forContext = "k2";
      render(Header);
      expect(screen.queryByRole("combobox")).toBeNull();
    });
  });

  it("clears the drains badge when the context is no longer loaded", async () => {
    const handlers = new Map<string, () => void>();
    vi.mocked(Events.On).mockImplementation(((name: string, cb: () => void) => {
      handlers.set(name, cb);
      return vi.fn();
    }) as unknown as typeof Events.On);
    vi.mocked(ListActive).mockResolvedValueOnce(["node-a"]);
    clusterStore.activeContext = "kgone";

    render(Header);
    expect(await screen.findByText(/Draining 1 node/)).toBeTruthy();

    vi.mocked(ListActive).mockRejectedValueOnce(new ConnectError('context "kgone" is not loaded', Code.NotFound));
    handlers.get("drain:kgone:updated")?.();

    await waitFor(() => expect(screen.queryByText(/Draining/)).toBeNull());
    expect(ListActive).toHaveBeenLastCalledWith("kgone");
    vi.mocked(Events.On).mockReturnValue(vi.fn());
  });

  it("shows no drain that ended when an older answer comes last", async () => {
    const handlers = new Map<string, () => void>();
    vi.mocked(Events.On).mockImplementation(((name: string, cb: () => void) => {
      handlers.set(name, cb);
      return vi.fn();
    }) as unknown as typeof Events.On);
    let answer: (nodes: string[]) => void = () => {};
    vi.mocked(ListActive).mockImplementationOnce(() => new Promise((r) => (answer = r)) as never);
    clusterStore.activeContext = "ka";
    render(Header);
    await waitFor(() => expect(handlers.has("drain:ka:updated")).toBe(true));
    handlers.get("drain:ka:updated")?.();
    await new Promise((r) => setTimeout(r));
    answer(["node-a"]);
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.queryByText(/Draining/)).toBeNull();
    vi.mocked(Events.On).mockReturnValue(vi.fn());
  });

  it("does not show the drains of the cluster viewed before", async () => {
    let answerA: (nodes: string[]) => void = () => {};
    vi.mocked(ListActive).mockImplementationOnce(() => new Promise((r) => (answerA = r)) as never);
    vi.mocked(ListActive).mockResolvedValueOnce([]);
    clusterStore.activeContext = "ka";
    render(Header);
    await waitFor(() => expect(ListActive).toHaveBeenCalledWith("ka"));
    clusterStore.activeContext = "kb";
    await waitFor(() => expect(ListActive).toHaveBeenCalledWith("kb"));
    answerA(["node-of-a"]);
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.queryByText(/Draining/)).toBeNull();
  });
});
