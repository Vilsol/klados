import {Events} from "@wailsio/runtime";
import {beforeEach, describe, expect, it, vi} from "vitest";

const {ListPlugins, GetPluginDescriptors, warn} = vi.hoisted(() => ({ListPlugins: vi.fn(), GetPluginDescriptors: vi.fn().mockResolvedValue([]), warn: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", async (original) => ({
  ...Object.fromEntries(Object.keys(await original<Record<string, unknown>>()).map((k) => [k, vi.fn().mockResolvedValue([])])),
  ListPlugins,
  GetPluginDescriptors,
}));
vi.mock("$lib/stores/notification.svelte.js", () => ({notificationStore: {push: warn, error: vi.fn()}}));

import {descriptorRegistry} from "$lib/registry/index";
import {followPlugins, slotRegistry} from "../slots.svelte.js";
import {placed, templateEntries} from "../template-entry";

const plugin = (name: string, slots: {slot: string; id: string; gvr?: string; order?: number}[], status = "active") => ({name, status, ui: {slots: slots.map((s) => ({order: 100, ...s}))}});

// The window is there before its server.
ListPlugins.mockRejectedValueOnce(new Error("no answer"));
followPlugins();
const on = vi.mocked(Events.On).mock.calls.map(([topic, fn]) => [topic, fn] as unknown as [string, (e: unknown) => void]);
const emit = (topic: string, data?: unknown) => {
  for (const [t, fn] of on) if (t === topic) fn({name: topic, data});
};
const keys = () => slotRegistry.getTemplates("detailTab", "core.v1.pods").map((t) => t.id);

describe("templateEntries", () => {
  it("lists the templates of the plugins that run, by order, then by name", () => {
    const got = templateEntries([
      plugin("b", [{slot: "detailTab", id: "x"}, {slot: "detailTab", id: "first", order: 5}]),
      plugin("a", [{slot: "detailTab", id: "x"}]),
      plugin("off", [{slot: "detailTab", id: "x"}], "disabled"),
      plugin("broken", [{slot: "detailTab", id: "x"}], "errored"),
      {name: "none", status: "active"},
    ]);
    expect(got.map((t) => t.key)).toEqual(["template:b/detailTab/first", "template:a/detailTab/x", "template:b/detailTab/x"]);
  });
});

describe("placed", () => {
  it("puts templates between the app's own, which come first at the same order", () => {
    const at = (order: number, entry: string) => ({order, entry});
    expect(placed(["one", "two", "three"], [at(50, "before"), at(100, "default"), at(250, "between"), at(900, "last")])).toEqual([
      "before", "one", "default", "two", "between", "three", "last",
    ]);
  });
});

describe("followPlugins", () => {
  it("reads what there is when the server is there, as what it said before is lost", async () => {
    ListPlugins.mockResolvedValue([plugin("late", [{slot: "detailTab", id: "late", gvr: "core.v1.pods"}]), plugin("new", [], "asks")]);
    GetPluginDescriptors.mockResolvedValue([{group: "x.io", version: "v1", resource: "things", kind: "Thing", plugin: "late"}]);
    emit("events:open");
    await vi.waitFor(() => expect(keys()).toEqual(["late"]));
    await vi.waitFor(() => expect(descriptorRegistry.get("x.io.v1.things").kind).toBe("Thing"));
    await vi.waitFor(() => expect(warn).toHaveBeenCalledWith("A plugin is off until you agree to what it may do: see Plugins", "warning"));

    ListPlugins.mockResolvedValue([]);
    GetPluginDescriptors.mockResolvedValue([]);
    emit("events:open");
    await vi.waitFor(() => expect(keys()).toEqual([]));
    await vi.waitFor(() => expect(descriptorRegistry.get("x.io.v1.things").kind).toBe(""));
  });
});

describe("slotRegistry.templates", () => {
  beforeEach(async () => {
    ListPlugins.mockResolvedValue([plugin("p", [{slot: "detailTab", id: "pods", gvr: "core.v1.pods"}, {slot: "detailTab", id: "all", gvr: "*"}, {slot: "detailTab", id: "nodes", gvr: "core.v1.nodes"}])]);
    emit("plugins:loaded");
    await vi.waitFor(() => expect(keys()).toEqual(["all", "pods"]));
  });

  it("stay while the plugin is loaded anew, and are those of the new load after it", async () => {
    emit("plugin:reloading", {name: "p"});
    expect(keys()).toEqual(["all", "pods"]);
    ListPlugins.mockResolvedValue([plugin("p", [{slot: "detailTab", id: "new", gvr: "core.v1.pods"}])]);
    emit("plugin:loaded", {name: "p"});
    await vi.waitFor(() => expect(keys()).toEqual(["new"]));
  });

  it("go when the plugin breaks", async () => {
    ListPlugins.mockResolvedValue([plugin("p", [{slot: "detailTab", id: "pods", gvr: "core.v1.pods"}], "errored")]);
    emit("plugin:error", {name: "p", error: "trapped"});
    await vi.waitFor(() => expect(keys()).toEqual([]));
  });
});
