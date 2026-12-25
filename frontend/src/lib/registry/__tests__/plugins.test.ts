import {expect, it, vi} from "vitest";
// The cases of resource.WithPlugins, too.
import cases from "../../../../../internal/resource/testdata/plugin_descriptors.json" with {type: "json"};

const {plugins} = vi.hoisted(() => ({plugins: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({GetDescriptors: vi.fn().mockResolvedValue([])}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({GetPluginDescriptors: plugins}));

import type {APIResource} from "$api/github.com/Vilsol/klados/internal/cluster/models.js";
import {descriptorRegistry} from "../index";

it.each(cases)("$name", async ({resource, plugins: descriptors, want}) => {
  plugins.mockResolvedValue(descriptors);
  await descriptorRegistry.reloadPlugins();
  descriptorRegistry.updateDiscovery((resource ? [resource] : []) as unknown as APIResource[]);
  const d = descriptorRegistry.get("x.io.v1.things");
  expect({
    kind: d.kind,
    clusterScoped: d.clusterScoped,
    columns: d.columns.map((c) => c.name).filter((n) => n !== "Controlled By"),
    overviewFields: d.overviewFields.map((f) => f.label),
    detailPanels: d.detailPanels,
    actions: d.actions.map((a) => a.name),
  }).toEqual(want);
  expect(descriptorRegistry.list().map((l) => l.gvr)).toEqual(["x.io.v1.things"]);
});
