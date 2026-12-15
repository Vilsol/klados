import {describe, expect, it, vi} from "vitest";

vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({
  GetPluginDetailTabs: vi.fn().mockResolvedValue([]),
  GetPluginCommands: vi.fn().mockResolvedValue([]),
  GetPluginOverviewFields: vi.fn().mockResolvedValue([]),
  GetPluginListColumns: vi
    .fn()
    .mockResolvedValue([
      {
        pluginName: "certs",
        gvr: "core.v1.secrets",
        id: "exp",
        columnId: "certs/exp",
        label: "Expires",
        component: "ui/Exp.js",
        expr: "plugins.certs.exp",
        inputs: {days: "plugins.certs.days"},
        needsObject: true,
        width: 90,
      },
    ]),
  GetPluginContextMenuItems: vi.fn().mockResolvedValue([]),
  GetPluginHeaderWidgets: vi.fn().mockResolvedValue([]),
  GetPluginStatusBarWidgets: vi.fn().mockResolvedValue([]),
  ListPlugins: vi
    .fn()
    .mockResolvedValue([{name: "certs", permissions: {resources: [{group: "", version: "v1", resource: "secrets", verbs: ["list"]}]}}]),
}));

import {slotRegistry} from "$lib/plugins/slots.svelte.js";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";

describe("SlotRegistry list columns and plugin contexts", () => {
  it("keeps the new list column fields and builds one context per plugin and cluster from its permissions", async () => {
    await slotRegistry.initFromBackend();
    await new Promise((r) => setTimeout(r, 0));
    expect(slotRegistry.getListColumns("core.v1.secrets")).toEqual([
      {
        pluginName: "certs",
        gvr: "core.v1.secrets",
        id: "exp",
        columnId: "certs/exp",
        label: "Expires",
        component: "ui/Exp.js",
        expr: "plugins.certs.exp",
        sortExpr: undefined,
        inputs: {days: "plugins.certs.days"},
        needsObject: true,
        width: 90,
      },
    ]);
    clusterStore.contexts = [{id: "kkind", name: "kind"}] as unknown as KubeContext[];
    const ctx = slotRegistry.pluginContext("certs", "kkind");
    expect(ctx.cluster).toMatchObject({id: "kkind", name: "kind"});
    expect(ctx.k8s).toBeDefined();
    expect(slotRegistry.pluginContext("certs", "kkind")).toBe(ctx);
    expect(slotRegistry.pluginContext("certs", "other")).not.toBe(ctx);
    expect(slotRegistry.pluginContext("unknown", "kkind").k8s).toBeUndefined();
    clusterStore.contexts = [];
  });
});
