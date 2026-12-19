import {describe, it, expect, beforeEach, afterEach, vi} from "vitest";
import {render, screen, fireEvent, cleanup, waitFor} from "@testing-library/svelte";
import {tick} from "svelte";

// The cluster a plugin command was pinned to when the palette opened is the
// one InvokeCommand receives, through the real slot registry, even when
// another cluster is viewed by the time the command is picked.

const plugins = vi.hoisted(() => ({
  GetPluginDetailTabs: vi.fn(),
  GetPluginCommands: vi.fn(),
  GetPluginOverviewFields: vi.fn(),
  GetPluginListColumns: vi.fn(),
  GetPluginContextMenuItems: vi.fn(),
  GetPluginHeaderWidgets: vi.fn(),
  GetPluginStatusBarWidgets: vi.fn(),
  InvokeCommand: vi.fn(),
  ListPlugins: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => plugins);

vi.mock("$lib/registry/index", () => ({
  descriptorRegistry: {list: vi.fn().mockReturnValue([]), listDiscoveryGVRs: vi.fn().mockReturnValue([])},
}));

vi.mock("svelte-spa-router", () => ({push: vi.fn()}));

vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {push: vi.fn(), error: vi.fn()},
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice.js", () => ({
  ListContexts: vi.fn().mockResolvedValue([]),
  ListKubeconfigIssues: vi.fn().mockResolvedValue({errors: []}),
  Connect: vi.fn().mockResolvedValue(undefined),
  Disconnect: vi.fn().mockResolvedValue(undefined),
  ListNamespaces: vi.fn().mockResolvedValue([]),
}));

import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";
import {slotRegistry} from "$lib/plugins/slots.svelte.js";
import CommandPalette from "$lib/components/CommandPalette.svelte";

describe("CommandPalette plugin command target", () => {
  beforeEach(async () => {
    for (const fn of Object.values(plugins)) {
      fn.mockReset().mockResolvedValue([]);
    }
    plugins.GetPluginCommands.mockResolvedValue([{pluginName: "certs", id: "renew", label: "Renew Certificates", perms: {}}]);
    plugins.InvokeCommand.mockResolvedValue(undefined);
    await slotRegistry.initFromBackend();
    clusterStore.contexts = [
      {id: "ka", name: "prod", displayName: "prod · a.yaml", status: 0},
      {id: "kb", name: "prod", displayName: "prod · b.yaml", status: 0},
    ] as unknown as KubeContext[];
    clusterStore.connectionStatus = {};
  });

  afterEach(() => {
    cleanup();
    slotRegistry.unregisterPlugin("certs");
  });

  it("invokes the command on the pinned cluster, not the one viewed at submit", async () => {
    clusterStore.activeContext = "kb";
    window.location.hash = "#/c/kb";
    render(CommandPalette, {props: {open: true}});
    await fireEvent.input(screen.getByLabelText("Command palette search"), {target: {value: "Renew"}});
    await screen.findByText("Renew Certificates");
    clusterStore.activeContext = "ka";
    await tick();
    await fireEvent.click((await screen.findByText("Renew Certificates")).closest("button") as HTMLButtonElement);
    await waitFor(() => expect(plugins.InvokeCommand).toHaveBeenCalledTimes(1));
    expect(plugins.InvokeCommand).toHaveBeenCalledWith("kb", "certs", "renew");
  });
});
