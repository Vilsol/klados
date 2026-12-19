import {afterEach, describe, it, expect, vi} from "vitest";
import {createPluginContext} from "$lib/plugins/context.js";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";
import type {PluginManifest} from "$lib/plugins/types/manifest.js";
import type {HostServices} from "$lib/plugins/context.js";

const makeHost = (): HostServices => ({
  contextId: "k3f2a91c04e",
  clusterVersion: "1.29.0",
  namespace: "default",
  listResources: vi.fn().mockResolvedValue([]),
  getResource: vi.fn().mockResolvedValue({}),
});

const manifestWithResources: PluginManifest = {
  schemaVersion: 1,
  name: "my-plugin",
  version: "0.1.0",
  displayName: "My Plugin",
  minHostVersion: "0.1.0",
  permissions: {
    resources: [{group: "apps", version: "v1", resource: "deployments", verbs: ["list", "get"]}],
  },
};

const manifestNoPermissions: PluginManifest = {
  schemaVersion: 1,
  name: "minimal",
  version: "0.1.0",
  displayName: "Minimal",
  minHostVersion: "0.1.0",
};

describe("createPluginContext", () => {
  it("always includes cluster and namespace", () => {
    clusterStore.contexts = [{id: "k3f2a91c04e", name: "test-cluster"}] as unknown as KubeContext[];
    const ctx = createPluginContext(manifestNoPermissions, makeHost());
    clusterStore.contexts = [];
    expect(ctx.cluster.name).toBe("test-cluster");
    expect(ctx.namespace).toBe("default");
  });

  describe("cluster identity", () => {
    afterEach(() => {
      clusterStore.contexts = [];
    });

    const listed = (...entries: Array<{id: string; name: string; displayName?: string}>) => {
      clusterStore.contexts = entries as unknown as KubeContext[];
    };

    it("gives the id and name of the listed context the app passes", () => {
      listed({id: "kaaaaaaaaaa", name: "other"}, {id: "k3f2a91c04e", name: "test-cluster"});
      const ctx = createPluginContext(manifestNoPermissions, makeHost());
      expect(ctx.cluster).toEqual({id: "k3f2a91c04e", name: "test-cluster", displayName: "test-cluster", version: "1.29.0"});
    });

    it("tells two contexts of one name apart by id", () => {
      listed({id: "kbbbbbbbbbb", name: "prod", displayName: "prod · a.yaml"}, {id: "kcccccccccc", name: "prod", displayName: "prod · b.yaml"});
      const ctx = createPluginContext(manifestNoPermissions, {...makeHost(), contextId: "kcccccccccc"});
      expect(ctx.cluster).toEqual({id: "kcccccccccc", name: "prod", displayName: "prod · b.yaml", version: "1.29.0"});
    });

    it("leaves id and name empty for a context that is not listed", () => {
      const ctx = createPluginContext(manifestNoPermissions, makeHost());
      expect(ctx.cluster).toEqual({id: "", name: "", displayName: "", version: "1.29.0"});
    });

    it("never treats a name as the context", () => {
      listed({id: "k3f2a91c04e", name: "test-cluster"});
      const ctx = createPluginContext(manifestNoPermissions, {...makeHost(), contextId: "test-cluster"});
      expect(ctx.cluster).toEqual({id: "", name: "", displayName: "", version: "1.29.0"});
    });
  });

  it("attaches k8s when resources declared", () => {
    const ctx = createPluginContext(manifestWithResources, makeHost());
    expect(ctx.k8s).toBeDefined();
  });

  it("omits k8s when no resources declared", () => {
    const ctx = createPluginContext(manifestNoPermissions, makeHost());
    expect(ctx.k8s).toBeUndefined();
  });

  it("returns a frozen context", () => {
    const ctx = createPluginContext(manifestWithResources, makeHost());
    expect(() => {
      (ctx as unknown as Record<string, unknown>).newProp = "bad";
    }).toThrow();
  });

  it("k8s.list delegates to host after permission check", async () => {
    const host = makeHost();
    const ctx = createPluginContext(manifestWithResources, host);
    await ctx.k8s?.list("apps.v1.deployments" as Parameters<typeof ctx.k8s.list>[0]);
    expect(host.listResources).toHaveBeenCalledWith("apps.v1.deployments", undefined);
  });

  it("k8s.list throws for unpermitted GVR", () => {
    const ctx = createPluginContext(manifestWithResources, makeHost());
    expect(() => (ctx.k8s?.list as (gvr: string) => unknown)("core.v1.pods")).toThrow();
  });

  it("k8s context is frozen", () => {
    const ctx = createPluginContext(manifestWithResources, makeHost());
    expect(() => {
      (ctx.k8s as unknown as Record<string, unknown>).newProp = "bad";
    }).toThrow();
  });
});
