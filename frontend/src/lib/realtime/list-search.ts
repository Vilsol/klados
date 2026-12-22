// A search handed to the list page that is about to open, taken once.

let handed: {key: string; search: string} | undefined;

const keyOf = (context: string, gvr: string) => `${context}\n${gvr}`;

export function handSearch(context: string, gvr: string, search: string): void {
  handed = {key: keyOf(context, gvr), search};
}

export function takeSearch(context: string, gvr: string): string {
  const h = handed;
  handed = undefined;
  return h?.key === keyOf(context, gvr) ? h.search : "";
}
