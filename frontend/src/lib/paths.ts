// Kubernetes namespaces are DNS labels, so "_" can never collide with a real one.
const NO_NAMESPACE = "_";

const enc = encodeURIComponent;

export const routePatterns = {
  page: "/c/:ctx/p/:plugin/:page",
  detail: "/c/:ctx/:gvr/:ns/:name",
  events: "/c/:ctx/events",
  portForwards: "/c/:ctx/port-forwards",
  list: "/c/:ctx/:gvr",
  cluster: "/c/:ctx",
} as const;

export const paths = {
  cluster: (ctx: string) => `/c/${enc(ctx)}`,
  events: (ctx: string) => `${paths.cluster(ctx)}/events`,
  portForwards: (ctx: string) => `${paths.cluster(ctx)}/port-forwards`,
  list: (ctx: string, gvr: string) => `${paths.cluster(ctx)}/${enc(gvr)}`,
  /** tab is the one to open, the first one if it is not given. */
  detail: (ctx: string, gvr: string, namespace: string, name: string, tab?: string) =>
    `${paths.list(ctx, gvr)}/${namespace ? enc(namespace) : NO_NAMESPACE}/${enc(name)}${tab ? `?tab=${enc(tab)}` : ""}`,
  /** A page of a plugin; no kind is called "p". */
  page: (ctx: string, plugin: string, page: string, params: Record<string, unknown> = {}) =>
    `${paths.cluster(ctx)}/p/${enc(plugin)}/${enc(page)}${pageQuery(params)}`,
  /** section names the part of the page to begin at. */
  clusterSettings: (ctx: string, section?: "tls") => `/settings/clusters/${enc(ctx)}${section ? `?${section}` : ""}`,
  pluginSettings: (plugin: string) => `/settings/plugins/${enc(plugin)}`,
};

function parseParam(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}

/** Text stands in the address as it is, unless it would read as JSON; everything else is JSON. */
function pageQuery(params: Record<string, unknown>): string {
  const query = new URLSearchParams(
    Object.entries(params).map(([k, v]) => [k, typeof v === "string" && parseParam(v) === v ? v : JSON.stringify(v)]),
  ).toString();
  return query && `?${query}`;
}

/** What a path in a cluster shows, in a sentence. */
export function placeName(path: string): string {
  const object = parseDetailPath(path);
  if (object) {
    return object.name;
  }
  const [, , , second] = path.split("?")[0].split("/");
  if (!second) {
    return "the overview";
  }
  return second === "p" ? "the page" : (decodeURIComponent(second).split(".").at(-1) ?? second);
}

/** Whether a path is the list of a kind, or an object of it. */
export function isKindAt(path: string, ctx: string, gvr: string): boolean {
  const list = paths.list(ctx, gvr);
  return path === list || path.startsWith(`${list}/`);
}

/** The params in the address of a plugin's page. */
export function pageParams(query: string | undefined): Record<string, unknown> {
  return Object.fromEntries([...new URLSearchParams(query)].map(([k, v]) => [k, parseParam(v)]));
}

/** Whether path is that of a plugin's page. */
export function isPagePath(path: string, plugin: string, page: string): boolean {
  const m = path.match(/^\/c\/[^/]+\/p\/([^/]+)\/([^/]+)$/);
  return m !== null && decodeURIComponent(m[1]) === plugin && decodeURIComponent(m[2]) === page;
}

export function namespaceFromParam(ns: string | null | undefined): string {
  return !ns || ns === NO_NAMESPACE ? "" : ns;
}

export interface DetailRoute {
  ctx: string;
  gvr: string;
  namespace: string;
  name: string;
}

export function parseDetailPath(path: string): DetailRoute | null {
  const m = path.match(/^\/c\/([^/]+)\/([^/]+)\/([^/]+)\/([^/?]+)(?:\?.*)?$/);
  if (!m || m[2] === "p") {
    return null;
  }
  return {
    ctx: decodeURIComponent(m[1]),
    gvr: decodeURIComponent(m[2]),
    namespace: namespaceFromParam(decodeURIComponent(m[3])),
    name: decodeURIComponent(m[4]),
  };
}
