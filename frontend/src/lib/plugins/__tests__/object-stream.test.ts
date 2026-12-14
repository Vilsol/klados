import {afterEach, describe, expect, it, vi} from "vitest";
import {createPluginContext} from "$lib/plugins/context.js";
import {setObjectStreamTransport} from "$lib/plugins/object-stream";
import type {PluginManifest} from "$lib/plugins/types/manifest.js";

afterEach(() => {
  setObjectStreamTransport(null);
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

describe("ctx.k8s.watch", () => {
  it("goes through the registered transport with the plugin's identity", () => {
    const watch = vi.fn(() => vi.fn());
    setObjectStreamTransport({watch});
    const ctx = pluginCtx();
    ctx.k8s?.watch("core.v1.pods", "prod", vi.fn());
    expect(watch).toHaveBeenCalledWith({context: "kind", gvr: "core.v1.pods", namespace: "prod", plugin: "p"}, expect.any(Function), expect.any(Function));
    expect(() => ctx.k8s?.watch("apps.v1.deployments", "", vi.fn())).toThrow();
  });

  it("watches all namespaces when none is given", () => {
    const watch = vi.fn(() => vi.fn());
    setObjectStreamTransport({watch});
    pluginCtx().k8s?.watch("core.v1.pods", undefined as unknown as string, vi.fn());
    expect(watch).toHaveBeenCalledWith(expect.objectContaining({namespace: ""}), expect.any(Function), expect.any(Function));
  });
});
