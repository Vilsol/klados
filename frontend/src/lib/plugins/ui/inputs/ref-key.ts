import type {ObjectRef} from "./draft";

/** An object of one kind as one string: "namespace/name", or "name" for a cluster-scoped one. */
export function refKey(r: Pick<ObjectRef, "namespace" | "name">): string {
  return r.namespace ? `${r.namespace}/${r.name}` : r.name;
}

export function parseRefKey(key: string): Pick<ObjectRef, "namespace" | "name"> {
  const at = key.indexOf("/");
  return at < 0 ? {name: key} : {namespace: key.slice(0, at), name: key.slice(at + 1)};
}
