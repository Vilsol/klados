// Objects the realtime cache hands out are not the cluster's: Secret values
// and ConfigMap binaryData are blanked and last-applied-configuration and
// managedFields are dropped (internal/realtime/store/record.go). Saving is a
// full replace, so UpdateResourceRaw refuses anything built from one.
//
// The mark is a non-enumerable symbol on the object and on every object and
// array nested in it, so JSON, YAML and the wire never see it and shallow
// copies that keep a nested part are still caught. A deep copy (JSON,
// structuredClone, YAML text) loses it: editors pass the object they started
// from as the save's base for that reason.

const CACHED = Symbol("klados.realtime.cached");

export const CACHED_SAVE_REFUSED =
  "Not saved: this edit started from the list cache's copy, which blanks Secret values and binaryData and drops last-applied-configuration. Reopen the object and edit it again.";

export function markCached<T>(value: T): T {
  if (value && typeof value === "object" && !Object.hasOwn(value, CACHED)) {
    Object.defineProperty(value, CACHED, {value: true});
    for (const v of Object.values(value)) {
      markCached(v);
    }
  }
  return value;
}

/** Whether value is, or holds anything taken from, an object the realtime cache handed out. */
export function fromCache(value: unknown): boolean {
  const seen = new Set<object>();
  const walk = (v: unknown): boolean => {
    if (!v || typeof v !== "object" || seen.has(v)) {
      return false;
    }
    seen.add(v);
    return (v as Record<symbol, unknown>)[CACHED] === true || Object.values(v).some(walk);
  };
  return walk(value);
}
