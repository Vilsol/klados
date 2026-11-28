import {describe, it, expect, afterEach} from "vitest";
import {render, waitFor, cleanup} from "@testing-library/svelte";
import Router, {push, type RouteDetailLoaded} from "svelte-spa-router";
import RouteProbe from "./RouteProbe.svelte";
import {paths, routePatterns, parseDetailPath, namespaceFromParam} from "$lib/paths";

const NAMES = [
  "plain",
  "arn:aws:eks:us-east-1:123456789012:cluster/prod",
  "100%done",
  "my context",
  "クラスタ-ü",
];

const NAMESPACED_GVR = "networking.k8s.io.v1.ingresses";
const CLUSTER_GVR = "rbac.authorization.k8s.io.v1.clusterroles";

async function navigate(path: string): Promise<RouteDetailLoaded> {
  let loaded: RouteDetailLoaded | null = null;
  const routes: Record<string, typeof RouteProbe> = {};
  for (const pattern of Object.values(routePatterns)) {
    routes[pattern] = RouteProbe;
  }
  routes["*"] = RouteProbe;
  await push(path);
  render(Router, {
    props: {
      routes,
      onRouteLoaded: (d: RouteDetailLoaded) => {
        loaded = d;
      },
    },
  });
  await waitFor(() => expect(loaded?.location).toBe(path));
  return loaded!;
}

describe("route paths", () => {
  afterEach(() => {
    cleanup();
    window.location.hash = "";
  });

  for (const name of NAMES) {
    it(`round-trips list routes for ${JSON.stringify(name)}`, async () => {
      const loaded = await navigate(paths.list(name, NAMESPACED_GVR));
      expect(loaded.route).toBe(routePatterns.list);
      expect(loaded.params).toEqual({ctx: name, gvr: NAMESPACED_GVR});
    });

    it(`round-trips namespaced detail routes for ${JSON.stringify(name)}`, async () => {
      const path = paths.detail(name, NAMESPACED_GVR, name, name);
      const loaded = await navigate(path);
      expect(loaded.route).toBe(routePatterns.detail);
      expect(loaded.params).toEqual({ctx: name, gvr: NAMESPACED_GVR, ns: name, name});
      expect(parseDetailPath(path)).toEqual({ctx: name, gvr: NAMESPACED_GVR, namespace: name, name});
    });

    it(`round-trips cluster-scoped detail routes for ${JSON.stringify(name)}`, async () => {
      const path = paths.detail(name, CLUSTER_GVR, "", name);
      const loaded = await navigate(path);
      expect(loaded.route).toBe(routePatterns.detail);
      expect(namespaceFromParam(loaded.params?.ns)).toBe("");
      expect(loaded.params?.name).toBe(name);
      expect(parseDetailPath(path)).toEqual({ctx: name, gvr: CLUSTER_GVR, namespace: "", name});
    });

    it(`round-trips cluster, events and port-forward routes for ${JSON.stringify(name)}`, async () => {
      expect((await navigate(paths.cluster(name))).params).toEqual({ctx: name});
      cleanup();
      const events = await navigate(paths.events(name));
      expect(events.route).toBe(routePatterns.events);
      expect(events.params).toEqual({ctx: name});
      cleanup();
      const pf = await navigate(paths.portForwards(name));
      expect(pf.route).toBe(routePatterns.portForwards);
      expect(pf.params).toEqual({ctx: name});
    });
  }

  it("does not parse non-detail paths", () => {
    expect(parseDetailPath(paths.list("a", NAMESPACED_GVR))).toBeNull();
  });
});
