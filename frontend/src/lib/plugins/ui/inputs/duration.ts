// Go's time.ParseDuration, which is what the host and Kubernetes read.

export interface Duration {
  /** Nanoseconds times 10^9, so that fractions of a unit stay exact enough to compare. */
  scaled: bigint;
}

const UNIT_NS: Record<string, bigint> = {
  ns: 1n,
  us: 1000n,
  µs: 1000n,
  μs: 1000n,
  ms: 1_000_000n,
  s: 1_000_000_000n,
  m: 60_000_000_000n,
  h: 3_600_000_000_000n,
};
const SCALE = 1_000_000_000n;
const MAX = ((1n << 63n) - 1n) * SCALE;
const PART = /(\d*)(?:\.(\d*))?(ns|us|µs|μs|ms|s|m|h)/y;
const LONG = /^(\d+(?:\.\d+)?)\s*(d|w)$/i;

export function parseDuration(text: string): Duration | {problem: string} {
  const t = text.trim();
  const body = t.replace(/^[+-]/, "");
  if (body === "0") {
    return {scaled: 0n};
  }
  if (/^\d+(\.\d+)?$/.test(body)) {
    return {problem: `Add a unit, such as ${body}m or ${body}s.`};
  }
  const long = LONG.exec(body);
  if (long) {
    const days = long[2]?.toLowerCase() === "d";
    return {problem: `${days ? "Days" : "Weeks"} are not supported. Write ${Number((Number(long[1]) * (days ? 24 : 168)).toFixed(3))}h.`};
  }
  let scaled = 0n;
  let at = 0;
  while (at < body.length) {
    PART.lastIndex = at;
    const m = PART.exec(body);
    if (!m || (!m[1] && !m[2])) {
      return {problem: "Not a duration. Write it like 30s, 10m or 1h30m."};
    }
    const ns = UNIT_NS[m[3] as string] as bigint;
    const fraction = (m[2] ?? "").slice(0, 9).padEnd(9, "0");
    scaled += BigInt(m[1] || "0") * ns * SCALE + BigInt(fraction) * ns;
    at = PART.lastIndex;
  }
  if (at === 0) {
    return {problem: "Not a duration. Write it like 30s, 10m or 1h30m."};
  }
  if (scaled > MAX) {
    return {problem: "Too long: at most 292 years."};
  }
  return {scaled: t.startsWith("-") ? -scaled : scaled};
}

export function compareDuration(a: Duration, b: Duration): number {
  return a.scaled === b.scaled ? 0 : a.scaled > b.scaled ? 1 : -1;
}
