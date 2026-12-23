export interface ControllerRef {
  apiVersion: string;
  kind: string;
  name: string;
  uid: string;
}

import type { APIResource } from "$api/github.com/Vilsol/klados/internal/cluster/index.js";
export type { APIResource };

export function gvrToApiVersion(gvr: string): string {
  const parts = gvr.split(".");
  const version = parts.at(-2) ?? "";
  const group = parts.slice(0, -2).join(".");
  if (group === "core" || group === "") {
    return version;
  }
  return `${group}/${version}`;
}

export function buildKindGVRMap(resources: APIResource[]): Map<string, string> {
  const map = new Map<string, string>();
  for (const r of resources) {
    const apiVersion = gvrToApiVersion(r.gvr);
    map.set(`${apiVersion}:${r.kind}`, r.gvr);
  }
  return map;
}

export function resolveGVR(map: Map<string, string>, apiVersion: string, kind: string): string | undefined {
  return map.get(`${apiVersion}:${kind}`);
}
