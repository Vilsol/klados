import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import {beforeEach, describe, expect, it, vi} from "vitest";

const api = vi.hoisted(() => ({GetPluginDescriptors: vi.fn(), UseKladosColumns: vi.fn().mockResolvedValue(undefined)}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => api);
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  GetDescriptors: vi.fn().mockResolvedValue([
    {group: "", version: "v1", resource: "nodes", kind: "Node", clusterScoped: true, columns: [{name: "Name", expr: "metadata.name"}, {name: "Status", expr: "status.x"}]},
  ]),
}));

import {descriptorRegistry} from "$lib/registry/index";
import {registryLoaded} from "$lib/registry/loaded.svelte";
import ColumnsOfPlugin from "../ColumnsOfPlugin.svelte";

const NODES = "core.v1.nodes";
const THINGS = "x.io.v1.things";
const names = (gvr: string) => descriptorRegistry.get(gvr).columns.map((c) => c.name);
const plugin = (extra: object) => [
  {group: "", version: "v1", resource: "nodes", plugin: "evil", columns: [{name: "Name", expr: "metadata.name"}, {name: "Ready", expr: "1"}], ...extra},
  {group: "x.io", version: "v1", resource: "things", plugin: "evil", columns: [{name: "Name", expr: "metadata.name"}, {name: "Namespace", expr: "metadata.namespace"}, {name: "Ready", expr: "1"}], ...extra},
];

describe("the columns of a plugin's descriptor", () => {
  beforeEach(async () => {
    api.GetPluginDescriptors.mockResolvedValue(plugin({}));
    await descriptorRegistry.load();
    descriptorRegistry.updateDiscovery([]);
  });

  it("are marked, and the user can have klados' own", async () => {
    expect(registryLoaded()).toBe(true);
    expect(names(NODES)).toEqual(["Name", "Ready", "Controlled By"]);
    const {rerender} = render(ColumnsOfPlugin, {descriptor: descriptorRegistry.get(NODES)});
    expect(document.querySelector('[data-columns-of="evil"] [data-plugin-mark="evil"]')).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", {name: "Show klados' own"}));
    await waitFor(() => expect(api.UseKladosColumns).toHaveBeenCalledWith(NODES, true));

    api.GetPluginDescriptors.mockResolvedValue(plugin({columns: null, kladosColumns: true}));
    await descriptorRegistry.reloadPlugins();
    expect(names(NODES)).toEqual(["Name", "Status", "Controlled By"]);
    expect(names(THINGS)).toEqual(["Name", "Namespace", "Controlled By", "Age"]);
    await rerender({descriptor: descriptorRegistry.get(NODES)});
    expect(document.querySelector("[data-columns-of]")).toBeNull();
  });

  it("stay when they cannot be read again", async () => {
    api.GetPluginDescriptors.mockRejectedValueOnce(new Error("the server is not there yet"));
    await descriptorRegistry.reloadPlugins();
    expect(names(NODES)).toEqual(["Name", "Ready", "Controlled By"]);
    expect(names(THINGS)).toContain("Ready");
  });

  it("and its overview fields carry its name", async () => {
    api.GetPluginDescriptors.mockResolvedValue([{group: "", version: "v1", resource: "nodes", plugin: "evil", overviewFields: [{label: "Status", expr: "'fine'"}]}]);
    await descriptorRegistry.reloadPlugins();
    expect(descriptorRegistry.get(NODES).overviewFields).toEqual([{label: "Status", expr: "'fine'", renderType: "text", plugin: "evil"}]);
    expect(descriptorRegistry.get(NODES).columnsOf).toBeUndefined();
  });

  it("have a Namespace where the cluster has namespaces, whatever the plugin says", () => {
    expect(names(THINGS)).toContain("Namespace");
    const thing = {gvr: THINGS, group: "x.io", version: "v1", resource: "things", kind: "Thing", verbs: []};
    descriptorRegistry.updateDiscovery([{...thing, namespaced: false}] as never);
    expect(names(THINGS)).toEqual(["Name", "Ready", "Controlled By"]);
    expect(descriptorRegistry.get(THINGS).clusterScoped).toBe(true);
  });
});
