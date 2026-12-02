import {Events} from "@wailsio/runtime";
import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {ListResourcesWithVersion, StartWatch, StopWatch} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import {createPluginContext} from "$lib/plugins/context.js";
import {
  fallbackObjectStream,
  type ObjectStreamEvent,
  PLUGIN_WATCH_OPTIONS,
  setObjectStreamTransport,
  watchObjects,
} from "$lib/plugins/object-stream";
import type {PluginManifest} from "$lib/plugins/types/manifest.js";
import {experiments} from "$lib/stores/experiments.svelte";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  ListResourcesWithVersion: vi.fn(),
  StartWatch: vi.fn().mockResolvedValue(undefined),
  StopWatch: vi.fn().mockResolvedValue(undefined),
}));

const handlers = new Map<string, (e: unknown) => void>();
const unsub = vi.fn();
const params = {context: "kind", gvr: "core.v1.pods", namespace: "prod", plugin: "p"};
const pod = (uid: string, rv = "1") => ({metadata: {uid, name: uid, resourceVersion: rv}});
const emit = (type: string, object: unknown) => handlers.get("watch:kind:core.v1.pods:prod")?.({name: "watch", data: {type, object}});
const flush = () => new Promise((r) => setTimeout(r, 0));

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((r) => {
    resolve = r;
  });
  return {promise, resolve};
}

beforeEach(() => {
  setObjectStreamTransport(fallbackObjectStream);
  handlers.clear();
  unsub.mockClear();
  vi.mocked(StartWatch).mockClear();
  vi.mocked(StopWatch).mockClear();
  vi.mocked(ListResourcesWithVersion).mockClear();
  vi.mocked(Events.On).mockImplementation(((name: string, cb: (e: unknown) => void) => {
    handlers.set(name, cb);
    return unsub;
  }) as typeof Events.On);
});

afterEach(() => {
  vi.mocked(Events.On).mockReset().mockReturnValue(vi.fn());
  setObjectStreamTransport(null);
  PLUGIN_WATCH_OPTIONS.maxObjects = 2000;
  experiments.newListEngine = false;
});

const watchManifest = {
  schemaVersion: 1,
  name: "p",
  version: "",
  displayName: "",
  minHostVersion: "",
  permissions: {resources: [{group: "", version: "v1", resource: "pods", verbs: ["watch"]}]},
} as unknown as PluginManifest;

function pluginCtx() {
  return createPluginContext(watchManifest, {
    clusterName: "kind",
    clusterVersion: "",
    namespace: "",
    listResources: vi.fn(),
    getResource: vi.fn(),
  });
}

describe("plugin object stream fallback", () => {
  it("delivers a snapshot, then the changes, including those made while listing", async () => {
    const list = deferred<{items: unknown[]; resourceVersion: string}>();
    vi.mocked(ListResourcesWithVersion).mockReturnValue(list.promise);
    const events: ObjectStreamEvent[] = [];
    let thrown = 0;
    const stop = watchObjects(
      params,
      (e) => {
        events.push(e);
        if (e.type === "ADDED" && thrown++ === 0) {
          throw new Error("plugin bug");
        }
      },
      () => {
        throw new Error("no errors expected");
      },
    );
    expect(handlers.has("watch:kind:core.v1.pods:prod")).toBe(true);

    emit("MODIFIED", pod("a", "6"));
    list.resolve({items: [pod("a", "5"), pod("b", "5")], resourceVersion: "5"});
    await flush();
    expect(StartWatch).toHaveBeenCalledWith("kind", "core.v1.pods", "prod", "5");
    emit("DELETED", pod("b"));
    emit("BOOKMARK", pod("x"));

    expect(events.map((e) => `${e.type}${e.object ? `:${(e.object as {metadata: {uid: string}}).metadata.uid}` : ""}`)).toEqual([
      "SNAPSHOT_BEGIN",
      "ADDED:a",
      "ADDED:b",
      "SNAPSHOT_END",
      "MODIFIED:a",
      "DELETED:b",
    ]);

    stop();
    expect(unsub).toHaveBeenCalledTimes(1);
    expect(StopWatch).toHaveBeenCalledWith("kind", "core.v1.pods", "prod");
    emit("ADDED", pod("c"));
    expect(events).toHaveLength(6);
  });

  it("fails a watch whose snapshot is over the cap, without starting it", async () => {
    vi.mocked(ListResourcesWithVersion).mockResolvedValue({
      items: Array.from({length: 2001}, (_, i) => pod(`u${i}`)),
      resourceVersion: "9",
    });
    const onEvent = vi.fn();
    const onError = vi.fn();
    watchObjects(params, onEvent, onError);
    await flush();
    expect(onError).toHaveBeenCalledWith(expect.objectContaining({message: expect.stringMatching(/2001 objects, more than the 2000/)}));
    expect(onEvent).not.toHaveBeenCalled();
    expect(StartWatch).not.toHaveBeenCalled();
    expect(unsub).toHaveBeenCalled();
  });

  it("fails a watch that grows over the cap", async () => {
    PLUGIN_WATCH_OPTIONS.maxObjects = 2;
    vi.mocked(ListResourcesWithVersion).mockResolvedValue({items: [pod("a"), pod("b")], resourceVersion: "1"});
    const onEvent = vi.fn();
    const onError = vi.fn();
    watchObjects(params, onEvent, onError);
    await flush();
    emit("MODIFIED", pod("a", "2"));
    emit("ADDED", pod("c"));
    expect(onError).toHaveBeenCalledTimes(1);
    expect(onEvent).toHaveBeenCalledTimes(5);
    expect(StopWatch).toHaveBeenCalled();
  });
});

describe("ctx.k8s.watch", () => {
  it("goes through the registered transport with the plugin's identity on the new list engine", () => {
    experiments.newListEngine = true;
    const watch = vi.fn(() => vi.fn());
    setObjectStreamTransport({watch});
    const ctx = pluginCtx();
    ctx.k8s?.watch("core.v1.pods", "prod", vi.fn());
    expect(watch).toHaveBeenCalledWith(params, expect.any(Function), expect.any(Function));
    expect(() => ctx.k8s?.watch("apps.v1.deployments", "", vi.fn())).toThrow();
  });

  // Pins main's behaviour (git show main:frontend/src/lib/plugins/context.ts):
  // the watch topic's payload is handed over as is, starting from "now", with
  // no list, no snapshot markers and no cap.
  it("with the new list engine off, delivers the watch topic's payloads as main did", () => {
    const transport = vi.fn(() => vi.fn());
    setObjectStreamTransport({watch: transport});
    const received: unknown[] = [];
    const stop = pluginCtx().k8s!.watch("core.v1.pods", "prod", (e) => received.push(e));

    expect(handlers.has("watch:kind:core.v1.pods:prod")).toBe(true);
    expect(StartWatch).toHaveBeenCalledWith("kind", "core.v1.pods", "prod", "");
    expect(ListResourcesWithVersion).not.toHaveBeenCalled();
    expect(transport).not.toHaveBeenCalled();

    const payloads: unknown[] = Array.from({length: 2500}, (_, i) => ({type: "ADDED", object: pod(`u${i}`)}));
    payloads.push({type: "MODIFIED", object: pod("u1", "2")}, {type: "DELETED", object: pod("u2")}, {type: "BOOKMARK", object: pod("x")});
    for (const data of payloads) {
      handlers.get("watch:kind:core.v1.pods:prod")?.({name: "watch:kind:core.v1.pods:prod", data});
    }
    expect(received).toHaveLength(payloads.length);
    received.forEach((e, i) => expect(e).toBe(payloads[i]));

    stop();
    expect(unsub).toHaveBeenCalledTimes(1);
    expect(StopWatch).toHaveBeenCalledWith("kind", "core.v1.pods", "prod");
  });

  it("with the new list engine off, watches all namespaces when none is given", () => {
    pluginCtx().k8s!.watch("core.v1.pods", undefined as unknown as string, vi.fn());
    expect(handlers.has("watch:kind:core.v1.pods:")).toBe(true);
    expect(StartWatch).toHaveBeenCalledWith("kind", "core.v1.pods", "", "");
  });
});
