import {describe, it, expect, beforeEach, afterEach, vi} from "vitest";
import {render, screen, fireEvent, cleanup, waitFor} from "@testing-library/svelte";
import {tick} from "svelte";
import type {APIResource} from "$api/github.com/Vilsol/klados/internal/cluster/index.js";

const mockList = vi.hoisted(() => vi.fn());
const mockListDiscoveryGVRs = vi.hoisted(() => vi.fn());
const mockPush = vi.hoisted(() => vi.fn());

vi.mock("$lib/registry/index", () => ({
  descriptorRegistry: {
    list: mockList,
    listDiscoveryGVRs: mockListDiscoveryGVRs,
  },
}));

vi.mock("svelte-spa-router", () => ({
  push: mockPush,
}));

const pluginAction = vi.hoisted(() => vi.fn());

vi.mock("$lib/plugins/slots.svelte.js", () => ({
  slotRegistry: {getCommands: vi.fn().mockReturnValue([{pluginName: "certs", id: "renew", label: "Renew Certificates", perms: {}, action: pluginAction}]), getTemplates: () => []},
}));

vi.mock("$lib/stores/createResource.svelte", () => ({
  createResourceStore: {openDialog: vi.fn()},
}));

vi.mock("$lib/stores/applyManifest.svelte", () => ({
  applyManifestStore: {openDialog: vi.fn()},
}));

vi.mock("$lib/stores/volumeBrowser.svelte", () => ({
  volumeBrowserStore: {spawn: vi.fn()},
}));

vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {push: vi.fn(), error: vi.fn()},
}));

vi.mock("$lib/utils/focusedPVC", () => ({
  focusedPVC: vi.fn().mockReturnValue(null),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice.js", () => ({
  ListContexts: vi.fn().mockResolvedValue([]),
  ListKubeconfigIssues: vi.fn().mockResolvedValue({errors: []}),
  Connect: vi.fn().mockResolvedValue(undefined),
  Disconnect: vi.fn().mockResolvedValue(undefined),
  ListNamespaces: vi.fn().mockResolvedValue([]),
}));

import {clusterStore, ConnectionStatus, type KubeContext} from "$lib/stores/cluster.svelte";
import CommandPalette from "$lib/components/CommandPalette.svelte";
import {Connect} from "$api/github.com/Vilsol/klados/internal/services/clusterservice.js";
import {applyManifestStore} from "$lib/stores/applyManifest.svelte";
import {createResourceStore} from "$lib/stores/createResource.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";
import {offerCommands} from "$lib/stores/page-commands.svelte";

const fakePod = {
  group: "",
  version: "v1",
  resource: "pods",
  kind: "Pod",
  gvr: "core.v1.pods",
  columns: [],
  overviewFields: [],
  detailPanels: [],
  actions: [],
  clusterScoped: false,
};

const fakeVirtualService = {
  kind: "VirtualService",
  gvr: "networking.istio.io.v1.virtualservices",
  namespaced: true,
  subresources: {scale: false, status: false},
} satisfies APIResource;

describe("CommandPalette", () => {
  beforeEach(() => {
    mockList.mockReturnValue([fakePod]);
    mockListDiscoveryGVRs.mockReturnValue([fakeVirtualService]);
    clusterStore.activeContext = "test-cluster";
    clusterStore.contexts = [];
    clusterStore.connectionStatus = {};
  });

  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it("renders Navigate and Custom Resources categories in that order", async () => {
    render(CommandPalette, {props: {open: true}});
    await tick();

    await waitFor(() => {
      expect(screen.getByText("Navigate")).toBeTruthy();
      expect(screen.getByText("Custom Resources")).toBeTruthy();
    });

    const headers = screen.getAllByText(/^(Navigate|Custom Resources)$/);
    const labels = headers.map((h) => h.textContent?.trim());
    const navIdx = labels.indexOf("Navigate");
    const crdIdx = labels.indexOf("Custom Resources");
    expect(navIdx).toBeGreaterThanOrEqual(0);
    expect(crdIdx).toBeGreaterThan(navIdx);
  });

  it("renders VirtualService entry under Custom Resources", async () => {
    render(CommandPalette, {props: {open: true}});
    await tick();

    await waitFor(() => {
      expect(screen.getByText("VirtualService")).toBeTruthy();
    });
  });

  it("clicking a CRD entry calls push with the correct route", async () => {
    render(CommandPalette, {props: {open: true}});
    await tick();

    await waitFor(() => {
      expect(screen.getByText("VirtualService")).toBeTruthy();
    });

    const btn = screen.getByText("VirtualService").closest("button") as HTMLButtonElement;
    await fireEvent.click(btn);

    expect(mockPush).toHaveBeenCalledWith("/c/test-cluster/networking.istio.io.v1.virtualservices");
  });

  it("connects the context picked by its display name, by id", async () => {
    clusterStore.contexts = [
      {id: "ka", name: "prod", displayName: "prod · a.yaml", status: 0},
      {id: "kb", name: "prod", displayName: "prod · b.yaml", status: 0},
    ] as unknown as KubeContext[];
    render(CommandPalette, {props: {open: true}});
    await fireEvent.input(screen.getByLabelText("Command palette search"), {target: {value: "Connect to"}});
    const btn = (await screen.findByText("Connect to prod · b.yaml")).closest("button") as HTMLButtonElement;
    await fireEvent.click(btn);
    await waitFor(() => expect(Connect).toHaveBeenCalledWith("kb"));
    expect(Connect).not.toHaveBeenCalledWith("prod");
  });

  it("finds a cluster that the settings call something else by its kubeconfig name too", async () => {
    clusterStore.contexts = [{id: "ka", name: "arn:aws:eks:1", displayName: "Production", status: 0}] as unknown as KubeContext[];
    render(CommandPalette, {props: {open: true}});
    await fireEvent.input(screen.getByLabelText("Command palette search"), {target: {value: "aws:eks"}});
    expect((await screen.findByText("Connect to Production")).closest("button")?.textContent).toContain("arn:aws:eks:1");
  });

  describe("the arrow keys", () => {
    const selected = () => screen.getAllByRole("option").findIndex((o) => o.getAttribute("aria-selected") === "true");
    const key = (k: string) => fireEvent.keyDown(screen.getByLabelText("Command palette search"), {key: k});
    const connect = {id: "ka", name: "prod", displayName: "prod", status: 0};

    it("go down the list as it is on the screen, and tell a screen reader", async () => {
      mockListDiscoveryGVRs.mockReturnValue([]);
      clusterStore.contexts = [connect] as unknown as KubeContext[];
      render(CommandPalette, {props: {open: true}});
      const n = (await screen.findAllByRole("option")).length;
      expect(n).toBeGreaterThan(3);
      const went = [selected()];
      for (let i = 1; i < n; i++) {
        await key("ArrowDown");
        went.push(selected());
        const option = document.getElementById(screen.getByRole("combobox").getAttribute("aria-activedescendant") ?? "");
        expect(option?.getAttribute("aria-selected")).toBe("true");
      }
      expect(went).toEqual([...Array(n).keys()]);
    });

    it("keep what they led to while the list changes", async () => {
      clusterStore.contexts = [connect, {...connect, id: "kb", displayName: "dev"}, {...connect, id: "kc", displayName: "test"}] as unknown as KubeContext[];
      render(CommandPalette, {props: {open: true}});
      await fireEvent.input(screen.getByLabelText("Command palette search"), {target: {value: "Connect to"}});
      await key("ArrowDown");
      await key("ArrowDown");
      clusterStore.connectionStatus = {ka: "connected"};
      await tick();
      await key("Enter");
      await waitFor(() => expect(Connect).toHaveBeenCalledWith("kc"));
    });
  });

  it("opens Apply Manifest and Create Resource pinned to the cluster viewed when the palette opened", async () => {
    // A twin of the same name: the pin is the id, never the name.
    clusterStore.contexts = [
      {id: "test-cluster", name: "prod", displayName: "prod · a.yaml", status: 0},
      {id: "kb", name: "prod", displayName: "prod · b.yaml", status: 0},
    ] as unknown as KubeContext[];
    render(CommandPalette, {props: {open: true}});
    await fireEvent.input(screen.getByLabelText("Command palette search"), {target: {value: "Apply Manifest"}});
    await fireEvent.click((await screen.findByText("Apply Manifest")).closest("button") as HTMLButtonElement);
    expect(applyManifestStore.openDialog).toHaveBeenCalledWith({context: "test-cluster"});
    cleanup();
    render(CommandPalette, {props: {open: true}});
    await fireEvent.input(screen.getByLabelText("Command palette search"), {target: {value: "Create Resource"}});
    await fireEvent.click((await screen.findByText("Create Resource")).closest("button") as HTMLButtonElement);
    expect(createResourceStore.openDialog).toHaveBeenCalledWith({context: "test-cluster"});
  });

  // A plugin command acts on the cluster viewed when the palette opened,
  // named on its row, even if another becomes active meanwhile; it is
  // refused once that cluster is no longer listed.
  describe("plugin commands", () => {
    const twins = [
      {id: "ka", name: "prod", displayName: "prod · a.yaml", status: 0},
      {id: "kb", name: "prod", displayName: "prod · b.yaml", status: 0},
    ] as unknown as KubeContext[];

    const openCommand = async () => {
      await fireEvent.input(screen.getByLabelText("Command palette search"), {target: {value: "Renew"}});
      return (await screen.findByText("Renew Certificates")).closest("button") as HTMLButtonElement;
    };

    it("runs on the cluster viewed when the palette opened, naming it", async () => {
      clusterStore.contexts = twins;
      clusterStore.activeContext = "kb";
      window.location.hash = "#/c/kb/core.v1.pods";
      render(CommandPalette, {props: {open: true}});
      const btn = await openCommand();
      expect(btn.textContent).toContain("prod · b.yaml");
      clusterStore.activeContext = "ka";
      await tick();
      await fireEvent.click((await screen.findByText("Renew Certificates")).closest("button") as HTMLButtonElement);
      expect(pluginAction).toHaveBeenCalledWith("kb");
    });

    it("is refused once its cluster is no longer listed", async () => {
      clusterStore.contexts = twins;
      clusterStore.activeContext = "kb";
      window.location.hash = "#/c/kb/core.v1.pods";
      render(CommandPalette, {props: {open: true}});
      const btn = await openCommand();
      clusterStore.contexts = [twins[0]];
      await tick();
      await fireEvent.click(btn);
      expect(pluginAction).not.toHaveBeenCalled();
      expect(notificationStore.error).toHaveBeenCalledWith('Plugin "certs" did not run', "This cluster is no longer in your kubeconfig files");
    });

    it("is not offered on a page that shows no cluster, though one was viewed before", async () => {
      clusterStore.contexts = twins;
      clusterStore.activeContext = "kb";
      for (const page of ["#/", "#/settings", "#/settings/clusters/kb", "#/plugins"]) {
        window.location.hash = page;
        const {unmount} = render(CommandPalette, {props: {open: true}});
        await fireEvent.input(screen.getByLabelText("Command palette search"), {target: {value: "Renew"}});
        await tick();
        expect(screen.queryByText("Renew Certificates"), page).toBeNull();
        unmount();
      }
    });

    it("is not offered without a cluster on screen", async () => {
      clusterStore.activeContext = null;
      render(CommandPalette, {props: {open: true}});
      await fireEvent.input(screen.getByLabelText("Command palette search"), {target: {value: "Renew"}});
      await tick();
      expect(screen.queryByText("Renew Certificates")).toBeNull();
    });

    it("is not offered without a cluster on screen, even with clusters connected", async () => {
      // Connected in every form a status takes: the API's enum, the store's
      // string, and the string a context's status was once compared with.
      clusterStore.contexts = [
        {id: "ka", name: "prod", displayName: "prod · a.yaml", status: ConnectionStatus.StatusConnected},
        {id: "kb", name: "prod", displayName: "prod · b.yaml", status: "connected"},
      ] as unknown as KubeContext[];
      clusterStore.connectionStatus = {ka: "connected", kb: "connected"};
      clusterStore.activeContext = null;
      render(CommandPalette, {props: {open: true}});
      await fireEvent.input(screen.getByLabelText("Command palette search"), {target: {value: "Renew"}});
      await tick();
      expect(screen.queryByText("Renew Certificates")).toBeNull();
      expect(pluginAction).not.toHaveBeenCalled();
    });
  });

  it("has the commands of the page on screen, which run once it is gone", async () => {
    const seen: boolean[] = [];
    const end = offerCommands(() => [{id: "warnings", label: "Show only warnings", run: () => seen.push(!!screen.queryByRole("dialog"))}]);
    const page = render(CommandPalette, {props: {open: true}});
    await fireEvent.click(await screen.findByText("Show only warnings"));
    await waitFor(() => expect(seen).toHaveLength(1));
    end();
    await page.rerender({open: true});
    expect(await screen.findByRole("dialog")).toBeTruthy();
    expect(screen.queryByText("Show only warnings")).toBeNull();
  });
});
