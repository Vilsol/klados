import {readFileSync} from "node:fs";
import {dirname, resolve} from "node:path";
import {fileURLToPath} from "node:url";
import {expect, it, vi} from "vitest";

const {plugins} = vi.hoisted(() => ({plugins: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({GetDescriptors: vi.fn().mockResolvedValue([])}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({GetPluginDescriptors: plugins}));

import {descriptorRegistry} from "../index";

// The fixture is that of resource.WithPlugins.
const file = resolve(dirname(fileURLToPath(import.meta.url)), "../../../../../internal/resource/testdata/plugin_descriptors.json");
const cases = JSON.parse(readFileSync(file, "utf8"));

it.each(cases)("$name", async ({resource, plugins: descriptors, want}) => {
  plugins.mockResolvedValue(descriptors);
  await descriptorRegistry.reloadPlugins();
  descriptorRegistry.updateDiscovery(resource ? [resource] : []);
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
