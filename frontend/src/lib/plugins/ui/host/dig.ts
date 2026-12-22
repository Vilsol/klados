// The host's dig() (internal/celenv/data.go): a.b[0]['c.d']["e"], a leading dot allowed.
const STEP = /\.?([^.[\]]+)|\[(?:'([^\]]*)'|"([^\]]*)"|(\d+))\]/y;

/** The value at path; undefined when any step is missing. Throws on a malformed path. */
export function dig(value: unknown, path: string): unknown {
  let at = value;
  STEP.lastIndex = 0;
  while (STEP.lastIndex < path.length) {
    const from = STEP.lastIndex;
    const m = STEP.exec(path);
    if (!m) {
      throw new Error(`the path ${path} is malformed at ${from}`);
    }
    const index = m[4];
    if (index === undefined) {
      const key = m[1] ?? m[2] ?? m[3] ?? "";
      at = at && typeof at === "object" && !Array.isArray(at) && Object.hasOwn(at, key) ? (at as Record<string, unknown>)[key] : undefined;
    } else {
      at = Array.isArray(at) ? at[Number(index)] : undefined;
    }
  }
  return at;
}
