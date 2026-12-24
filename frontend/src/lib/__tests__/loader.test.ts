import {describe, it, expect, vi, beforeEach} from "vitest";

// Mock notification store before importing loader
vi.mock("$lib/stores/notification.svelte.js", () => ({
  notificationStore: {error: vi.fn()},
}));

const {listeners} = vi.hoisted(() => ({listeners: new Map<string, (e: unknown) => void>()}));
vi.mock("@wailsio/runtime", () => ({
  Events: {
    On: (topic: string, fn: (e: unknown) => void) => {
      listeners.set(topic, fn);
      return () => {};
    },
  },
}));

import {loadPluginComponent} from "$lib/plugins/loader.js";
import {notificationStore} from "$lib/stores/notification.svelte.js";

describe("loadPluginComponent", () => {
  beforeEach(() => {
    vi.mocked(notificationStore.error).mockClear();
  });

  it("returns null and calls notificationStore.error on import failure", async () => {
    const result = await loadPluginComponent("bad-plugin", "ui.js", "http://127.0.0.1:9999");
    expect(result).toBeNull();
    expect(notificationStore.error).toHaveBeenCalledWith('Plugin "bad-plugin" component failed to load', expect.any(String));
  });

  it("imports a plugin anew when it is loaded anew", async () => {
    const load = () => loadPluginComponent("a-plugin", "component.js", `file://${(import.meta as unknown as {dirname: string}).dirname}/fixtures`);
    const first = await load();
    expect(notificationStore.error).not.toHaveBeenCalled();
    expect(await load()).toBe(first);
    listeners.get("plugin:reloading")?.({data: {name: "a-plugin"}});
    const second = await load();
    expect(second).toBeTruthy();
    expect(second).not.toBe(first);
  });

  it("says so once however many cells want it, and tries again when the plugin is loaded anew", async () => {
    const load = () => loadPluginComponent("bad-plugin", "missing.js", "http://127.0.0.1:9998");
    expect(await Promise.all([load(), load()])).toEqual([null, null]);
    expect(await load()).toBeNull();
    expect(notificationStore.error).toHaveBeenCalledTimes(1);

    listeners.get("plugin:reloading")?.({data: {name: "bad-plugin"}});
    expect(await load()).toBeNull();
    expect(notificationStore.error).toHaveBeenCalledTimes(2);
  });
});
