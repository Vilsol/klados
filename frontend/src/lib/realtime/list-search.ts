// A search handed to the list page that is about to open, taken once.

let handed: {key: string; search: string; types?: ("Normal" | "Warning")[]} | undefined;

const keyOf = (context: string, gvr: string) => `${context}\n${gvr}`;

/** types: for the page of the events, only those. */
export function handSearch(context: string, gvr: string, search: string, types?: ("Normal" | "Warning")[]): void {
  handed = {key: keyOf(context, gvr), search, types};
}

export function takeSearch(context: string, gvr: string): string {
  return take(context, gvr)?.search ?? "";
}

export function take(context: string, gvr: string): typeof handed {
  const h = handed;
  handed = undefined;
  return h?.key === keyOf(context, gvr) ? h : undefined;
}
