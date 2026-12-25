import type {APIResource} from "$api/github.com/Vilsol/klados/internal/cluster/index.js";
import {describe, it, expect, beforeEach, vi} from "vitest";
import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import Sidebar from "$lib/components/Sidebar.svelte";
import {Events} from "@wailsio/runtime";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {sessionStore} from "$lib/stores/session.svelte";
import type {SidebarEntry} from "$api/github.com/Vilsol/klados/internal/plugin/models";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  ListAPIResources: vi.fn().mockResolvedValue([]),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/portforwardservice.js", () => ({
  ListForwards: vi.fn().mockResolvedValue([]),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({
  GetPluginSidebarEntries: vi.fn().mockResolvedValue([]),
}));

const widget = (gvr: string): APIResource => ({gvr, kind: "Widget", namespaced: true, subresources: {scale: false, status: false}});

describe("Sidebar", () => {
  beforeEach(() => {
    sessionStore.sidebarCollapsed = false;
  });

  it("marks a closed group for the open kind in it", async () => {
    clusterStore.activeContext = "ka";
    window.location.hash = "#/c/ka/core.v1.secrets/default/token";
    const {unmount} = render(Sidebar);
    const title = () => screen.getByRole("button", {name: "Config"});
    await waitFor(() => expect(title().getAttribute("aria-current")).toBe("true"));
    expect(title().getAttribute("aria-expanded")).toBe("false");
    expect(screen.getByRole("button", {name: "Storage"}).getAttribute("aria-current")).toBeNull();
    await fireEvent.click(title());
    expect(title().getAttribute("aria-current")).toBeNull();
    expect(screen.getByRole("button", {name: "Secrets"}).className).toContain("text-accent");
    unmount();
    window.location.hash = "";
    clusterStore.activeContext = null;
  });

  it("follows port forwards in every connected context, not only the active one", async () => {
    const {clusterStore} = await import("$lib/stores/cluster.svelte");
    const {ListForwards} = await import("$api/github.com/Vilsol/klados/internal/services/portforwardservice.js");
    clusterStore.connectionStatus = {a: "connected", b: "connected", c: "disconnected"};
    const {unmount} = render(Sidebar);

    await waitFor(() => {
      expect(ListForwards).toHaveBeenCalledWith("a");
      expect(ListForwards).toHaveBeenCalledWith("b");
    });
    expect(ListForwards).not.toHaveBeenCalledWith("c");
    unmount();
    clusterStore.connectionStatus = {};
  });

  // Discovery asked for the cluster viewed before must not land on the one
  // viewed now (mutant N17).
  it("drops a late discovery answer for the cluster viewed before", async () => {
    const {clusterStore} = await import("$lib/stores/cluster.svelte");
    const {ListAPIResources} = await import("$api/github.com/Vilsol/klados/internal/services/resourceservice.js");
    let answerA: (r: APIResource[]) => void = () => {};
    vi.mocked(ListAPIResources).mockImplementation((ctx: string) =>
      ctx === "ka" ? new Promise((resolve) => (answerA = resolve)) : Promise.resolve([]),
    );
    const applied = vi.spyOn(clusterStore, "setDiscoveryResources");
    clusterStore.activeContext = "ka";
    const {unmount} = render(Sidebar);
    await waitFor(() => expect(ListAPIResources).toHaveBeenCalledWith("ka"));
    clusterStore.activeContext = "kb";
    await waitFor(() => expect(ListAPIResources).toHaveBeenCalledWith("kb"));
    answerA([widget("a.example.com.v1.widgets")]);
    await new Promise((r) => setTimeout(r, 0));
    expect(applied).not.toHaveBeenCalledWith(expect.arrayContaining([expect.anything()]));
    unmount();
    applied.mockRestore();
    vi.mocked(ListAPIResources).mockResolvedValue([]);
    clusterStore.activeContext = null;
  });

  it("shows no resources of the cluster viewed before under one that is down", async () => {
    const {clusterStore} = await import("$lib/stores/cluster.svelte");
    const {ListAPIResources} = await import("$api/github.com/Vilsol/klados/internal/services/resourceservice.js");
    vi.mocked(ListAPIResources).mockImplementation((ctx: string) =>
      ctx === "ka" ? Promise.resolve([widget("example.com.v1.widgets")]) : Promise.reject(new Error("unreachable")),
    );
    clusterStore.activeContext = "ka";
    const {unmount} = render(Sidebar);
    await waitFor(() => expect([...clusterStore.kindGVRMap.values()]).toContain("example.com.v1.widgets"));
    expect(screen.getByText("Custom Resources")).toBeTruthy();
    clusterStore.activeContext = "kb";
    await waitFor(() => expect(ListAPIResources).toHaveBeenCalledWith("kb"));
    await new Promise((r) => setTimeout(r, 0));
    expect(screen.queryByText("Custom Resources")).toBeNull();
    expect(clusterStore.kindGVRMap.size).toBe(0);
    unmount();
    vi.mocked(ListAPIResources).mockResolvedValue([]);
    clusterStore.activeContext = null;
  });

  // What an extension API server only lets one create, as its reviews.
  const review = {gvr: "example.com.v1.reviews", kind: "Review", unlisted: true};
  it.each([
    ["ka", [{gvr: "example.com.v1.widgets", kind: "Widget"}, review], true],
    ["kb", [review], false],
  ])("offers no kind that has no list (%s)", async (ctx, kinds, shown) => {
    const {clusterStore} = await import("$lib/stores/cluster.svelte");
    const {ListAPIResources} = await import("$api/github.com/Vilsol/klados/internal/services/resourceservice.js");
    vi.mocked(ListAPIResources).mockResolvedValue(kinds as never);
    clusterStore.activeContext = ctx;
    const {unmount} = render(Sidebar);
    await waitFor(() => expect([...clusterStore.kindGVRMap.values()]).toContain(review.gvr));
    expect(screen.queryByText("Custom Resources") !== null).toBe(shown);
    unmount();
    vi.mocked(ListAPIResources).mockResolvedValue([]);
    clusterStore.activeContext = null;
  });

  it("renders resource groups", () => {
    render(Sidebar);

    expect(screen.getByText("Workloads")).toBeTruthy();
    expect(screen.getByText("Networking")).toBeTruthy();
    expect(screen.getByText("Config")).toBeTruthy();
    expect(screen.getByText("Storage")).toBeTruthy();
  });

  it("shows Workloads items expanded by default", () => {
    render(Sidebar);

    expect(screen.getByText("Pods")).toBeTruthy();
    expect(screen.getByText("Deployments")).toBeTruthy();
    expect(screen.getByText("StatefulSets")).toBeTruthy();
  });

  it("collapse toggles sidebar state", () => {
    sessionStore.sidebarCollapsed = false;

    sessionStore.toggleSidebar();
    expect(sessionStore.sidebarCollapsed).toBe(true);

    sessionStore.toggleSidebar();
    expect(sessionStore.sidebarCollapsed).toBe(false);
  });
});

describe("Sidebar plugin entries", () => {
  beforeEach(() => {
    sessionStore.sidebarCollapsed = false;
  });

  it("renders plugin sidebar category and label when entries are returned", async () => {
    const {GetPluginSidebarEntries} = await import("$api/github.com/Vilsol/klados/internal/services/pluginservice.js");
    vi.mocked(GetPluginSidebarEntries).mockResolvedValue([
      {category: "Security", label: "Certificates", gvr: "cert-manager.io.v1.certificates", icon: "", plugin: "cert-manager"},
    ] as unknown as SidebarEntry[]);

    render(Sidebar);

    await waitFor(() => {
      expect(screen.getByText("Security")).toBeTruthy();
    });
  });

  it("renders multiple entries under the same category", async () => {
    const {GetPluginSidebarEntries} = await import("$api/github.com/Vilsol/klados/internal/services/pluginservice.js");
    vi.mocked(GetPluginSidebarEntries).mockResolvedValue([
      {category: "Security", label: "Certificates", gvr: "cert-manager.io.v1.certificates", icon: "", plugin: "cert-manager"},
      {category: "Security", label: "Issuers", gvr: "cert-manager.io.v1.issuers", icon: "", plugin: "cert-manager"},
    ] as unknown as SidebarEntry[]);

    render(Sidebar);

    await waitFor(() => {
      expect(screen.getByText("Security")).toBeTruthy();
    });
  });

  it("reads the entries again when the connection to the server was gone", async () => {
    const {GetPluginSidebarEntries} = await import("$api/github.com/Vilsol/klados/internal/services/pluginservice.js");
    vi.mocked(GetPluginSidebarEntries).mockRejectedValueOnce(new Error("no answer"));
    vi.mocked(Events.On).mockClear();
    render(Sidebar);
    vi.mocked(GetPluginSidebarEntries).mockResolvedValue([{category: "Late", label: "Certificates", gvr: "cert-manager.io.v1.certificates", icon: "", plugin: "cert-manager"}] as unknown as SidebarEntry[]);
    for (const [topic, open] of vi.mocked(Events.On).mock.calls) {
      if (topic === "events:open") (open as () => void)();
    }
    await screen.findByText("Late");
  });

  it("shows no plugin sections when entries list is empty", async () => {
    const {GetPluginSidebarEntries} = await import("$api/github.com/Vilsol/klados/internal/services/pluginservice.js");
    vi.mocked(GetPluginSidebarEntries).mockResolvedValue([]);

    render(Sidebar);

    await waitFor(() => {
      expect(screen.queryByText("Security")).toBeNull();
    });
  });

  it("leads to the Helm releases, which discovery does not know", async () => {
    clusterStore.activeContext = "k1";
    const {unmount} = render(Sidebar);
    await fireEvent.click(screen.getByRole("button", {name: "Helm Releases"}));
    await waitFor(() => expect(window.location.hash).toBe("#/c/k1/helm.v1.releases"));
    unmount();
    clusterStore.activeContext = null;
  });

  it("offers no kinds, and says why, while no cluster is chosen", () => {
    clusterStore.activeContext = null;
    const {unmount} = render(Sidebar);
    const pods = screen.getByRole("button", {name: "Pods"}) as HTMLButtonElement;
    expect(pods.disabled).toBe(true);
    expect(pods.title).toBe("Choose a cluster first");
    expect(screen.queryByRole("button", {name: "Helm Releases"})).toBeNull();
    unmount();
  });
});
