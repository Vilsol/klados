// A panel's update is a whole new model (PLUGIN_UI.md 3.11). share() gives
// the parts that did not change the identity they had in the model shown
// before, so that Svelte sees an unchanged block as the same block and does
// nothing for it. A cost linear in the model, once per update.

type Json = Record<string, unknown>;

const isObject = (v: unknown): v is Json => typeof v === "object" && v !== null && !Array.isArray(v);

/** What names an element among its siblings: a node's k, a tab's id, a field's label. */
function siblingKey(v: unknown): string | undefined {
  const key = isObject(v) ? (v.k ?? v.id ?? v.label) : undefined;
  return typeof key === "string" ? key : undefined;
}

function shareArray(prev: unknown[], next: unknown[]): unknown[] {
  const byKey = new Map<string, unknown>();
  for (const p of prev) {
    const key = siblingKey(p);
    if (key !== undefined && !byKey.has(key)) {
      byKey.set(key, p);
    }
  }
  let same = prev.length === next.length;
  const out = next.map((n, i) => {
    const key = siblingKey(n);
    const shared = share(key === undefined ? prev[i] : byKey.get(key), n);
    same &&= Object.is(shared, prev[i]);
    return shared;
  });
  return same ? prev : out;
}

function shareObject(prev: Json, next: Json): Json {
  const names = Object.keys(next);
  let same = names.length === Object.keys(prev).length;
  const out: Json = {};
  for (const name of names) {
    out[name] = share(prev[name], next[name]);
    same &&= Object.is(out[name], prev[name]) && name in prev;
  }
  return same ? prev : out;
}

/** next, with every subtree that equals its counterpart in prev replaced by that one. */
export function share<T>(prev: unknown, next: T): T {
  if (Array.isArray(next)) {
    return (Array.isArray(prev) ? shareArray(prev, next) : next) as T;
  }
  if (isObject(next)) {
    return (isObject(prev) ? shareObject(prev, next) : next) as T;
  }
  return next;
}

/** Keys for a keyed each: the names, with "~2" and so on after a repeated one. */
export function uniqueKeys<T>(items: readonly T[], name: (item: T) => string): string[] {
  const seen = new Set<string>();
  return items.map((item) => {
    const base = name(item);
    let key = base;
    for (let n = 2; seen.has(key); n++) {
      key = `${base}~${n}`;
    }
    seen.add(key);
    return key;
  });
}
