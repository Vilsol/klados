// Contexts are addressed by id (docs/KUBECONFIG_IDENTITY.md); a name is only
// for display, or arrives from an old URL, tab or setting.

export interface ListedContext {
  id: string;
  name: string;
  displayName?: string;
  sourcePath?: string;
}

export type ContextRefMatch<C extends ListedContext = ListedContext> =
  | {kind: "id"; context: C}
  | {kind: "name"; context: C}
  | {kind: "ambiguous"; candidates: C[]}
  | {kind: "unknown"};

/**
 * What a reference from a URL or stored state means: a listed id, else the
 * one listed context with that name. Several contexts of the name are
 * ambiguous; nothing is picked for the user.
 */
export function matchContextRef<C extends ListedContext>(contexts: C[], ref: string): ContextRefMatch<C> {
  const byId = contexts.find((c) => c.id === ref);
  if (byId) {
    return {kind: "id", context: byId};
  }
  const named = contexts.filter((c) => c.name === ref);
  if (named.length === 1) {
    return {kind: "name", context: named[0]};
  }
  if (named.length > 1) {
    return {kind: "ambiguous", candidates: named};
  }
  return {kind: "unknown"};
}

/**
 * The key GetConfig and GetSession keep a context's state under: its name
 * while the name is held and the context is the first listed one of that
 * name (the one the backend applies held state to), else its id.
 */
export function stateKeyOf(contexts: ListedContext[], held: readonly string[], id: string): string {
  const ctx = contexts.find((c) => c.id === id);
  if (ctx && held.includes(ctx.name) && contexts.find((c) => c.name === ctx.name) === ctx) {
    return ctx.name;
  }
  return id;
}

/**
 * The listed context a key from GetConfig or GetSession belongs to: the one
 * with that id, or for a held name the first listed context of the name.
 * Undefined for a key no listed context has (a context not loaded now).
 */
export function contextOfStateKey<C extends ListedContext>(contexts: C[], held: readonly string[], key: string): C | undefined {
  const byId = contexts.find((c) => c.id === key);
  if (byId) {
    return byId;
  }
  return held.includes(key) ? contexts.find((c) => c.name === key) : undefined;
}

/**
 * The id a context reference stored before ids (an open tab, a startup
 * cluster) means now: a listed id as it is, a held name or a name one
 * listed context has as that context's id. Anything else stays as it is.
 */
export function migrateContextRef(contexts: ListedContext[], held: readonly string[], ref: string): string {
  const owner = contextOfStateKey(contexts, held, ref);
  if (owner) {
    return owner.id;
  }
  const m = matchContextRef(contexts, ref);
  return m.kind === "name" ? m.context.id : ref;
}

/** The label of a context for people: its display name, never its id. */
export function contextLabel(ctx: ListedContext | undefined): string {
  if (!ctx) {
    return "Unlisted cluster";
  }
  return ctx.displayName || ctx.name;
}

const CONTEXT_PATH = /^\/(c|settings\/clusters)\/([^/?]+)(.*)$/;

/** The context reference a route addresses, and the path around it. */
export function contextOfPath(path: string): {ref: string; prefix: string; rest: string} | null {
  const m = CONTEXT_PATH.exec(path);
  if (!m) {
    return null;
  }
  let ref: string;
  try {
    ref = decodeURIComponent(m[2]);
  } catch {
    ref = m[2];
  }
  return {ref, prefix: `/${m[1]}/`, rest: m[3]};
}

/** path with its context reference replaced by id. */
export function withContext(path: string, id: string): string {
  const p = contextOfPath(path);
  return p ? `${p.prefix}${encodeURIComponent(id)}${p.rest}` : path;
}
