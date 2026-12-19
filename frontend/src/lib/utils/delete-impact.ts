// Deleting some objects takes far more with it than the object itself; those
// get a confirmation that says what goes and asks for the name (or, for a
// bulk delete, the count) to be typed.

/** A bulk delete of more objects than this asks for the count to be typed. */
export const BULK_DELETE_TYPED_THRESHOLD = 10;

const consequences: Record<string, (name: string) => string> = {
  "core.v1.namespaces": (name) =>
    `Deletes namespace ${name} and everything in it: every workload, Pod, Service, Secret, ConfigMap, PersistentVolumeClaim and custom resource.`,
  "core.v1.nodes": (name) =>
    `Removes node ${name} from the cluster. Its pods are deleted and their controllers reschedule them elsewhere; the machine keeps running.`,
  "apiextensions.k8s.io.v1.customresourcedefinitions": (name) =>
    `Deletes the ${name} resource type and every object of that kind in every namespace.`,
  "core.v1.persistentvolumes": (name) =>
    `Deletes PersistentVolume ${name}. Under a Delete reclaim policy the storage behind it, and its data, are deleted too.`,
};

const bulkConsequences: Record<string, string> = {
  "core.v1.namespaces": "Deletes these namespaces and everything in them.",
  "core.v1.nodes": "Removes these nodes from the cluster; their pods are deleted.",
  "apiextensions.k8s.io.v1.customresourcedefinitions": "Deletes these resource types and every object of each kind in every namespace.",
  "core.v1.persistentvolumes": "Deletes these PersistentVolumes; under a Delete reclaim policy their storage and data go too.",
};

/** What deleting this object takes with it, or null for an ordinary delete. */
export function deleteConsequence(gvr: string, name: string): string | null {
  return consequences[gvr]?.(name) ?? null;
}

/** Whether a bulk delete of count objects of gvr asks for the count to be typed. */
export function bulkDeleteNeedsTyping(gvr: string, count: number): boolean {
  return count > BULK_DELETE_TYPED_THRESHOLD || gvr in consequences;
}

export function bulkDeleteConsequence(gvr: string, count: number, clusterLabel: string): string {
  const what = `Deletes ${count.toLocaleString()} ${count === 1 ? "object" : "objects"} in cluster ${clusterLabel}. This cannot be undone.`;
  const extra = bulkConsequences[gvr];
  return extra ? `${extra} ${what}` : what;
}
