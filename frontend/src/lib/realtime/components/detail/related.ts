import {FilterTerm_Field} from "../../../../gen/klados/v1/realtime_pb";
import type {ObjectsQuery} from "../../view-objects.svelte";

/**
 * Kinds whose objects a controller of the key kind owns directly (section 9).
 * The Related tab opens one owner-UID view per child kind, namespace-scoped
 * and released with the tab, so it is complete for these and empty for
 * owners not listed here.
 */
export const KNOWN_CHILDREN: Readonly<Record<string, readonly string[]>> = {
  "apps.v1.deployments": ["apps.v1.replicasets"],
  "apps.v1.replicasets": ["core.v1.pods"],
  "apps.v1.statefulsets": ["core.v1.pods", "apps.v1.controllerrevisions"],
  "apps.v1.daemonsets": ["core.v1.pods", "apps.v1.controllerrevisions"],
  "batch.v1.cronjobs": ["batch.v1.jobs"],
  "batch.v1.jobs": ["core.v1.pods"],
  "core.v1.services": ["discovery.k8s.io.v1.endpointslices"],
};

/** Child kinds the tab may watch at once. */
export const MAX_RELATED_VIEWS = 4;

export function childKinds(ownerGvr: string): string[] {
  return (KNOWN_CHILDREN[ownerGvr] ?? []).slice(0, MAX_RELATED_VIEWS);
}

export function ownedBy(context: string, gvr: string, namespace: string, ownerUid: string): ObjectsQuery {
  return {
    context,
    gvr,
    namespaces: namespace ? [namespace] : [],
    terms: [{field: FilterTerm_Field.OWNER_UID, value: ownerUid}],
  };
}
