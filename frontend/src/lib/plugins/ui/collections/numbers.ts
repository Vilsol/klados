// Numbers and quantities as texts, by the host's rules (internal/plugin/ui
// format.go, internal/celenv): a view table's cells carry values, and its
// column must read like the same column of a rows table.

export interface QuantityValue {
  /** In base units: cores, bytes, or a count. */
  value: number;
  suffix: string;
  /** Written as 1e3. */
  exponent?: boolean;
}

const BINARY = ["B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"];
const DECIMAL = ["B", "kB", "MB", "GB", "TB", "PB", "EB"];
const COUNT = ["", "k", "M", "G", "T", "P", "E"];
const SUFFIXES: Record<string, number> = {
  "": 1, n: 1e-9, u: 1e-6, m: 1e-3, k: 1e3, M: 1e6, G: 1e9, T: 1e12, P: 1e15, E: 1e18,
  Ki: 1024, Mi: 1024 ** 2, Gi: 1024 ** 3, Ti: 1024 ** 4, Pi: 1024 ** 5, Ei: 1024 ** 6,
};

export function parseQuantity(v: unknown): QuantityValue | undefined {
  if (typeof v === "number") {
    return Number.isFinite(v) ? {value: v, suffix: thousands(v)} : undefined;
  }
  const m = typeof v === "string" ? /^([+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?)([numkMGTPE]|[KMGTPE]i)?$/.exec(v.trim()) : null;
  if (!m) {
    return undefined;
  }
  const value = Number(m[1]) * SUFFIXES[m[2] ?? ""];
  const exponent = /e/i.test(m[1]);
  return {value, suffix: m[2] ?? (exponent ? "" : thousands(value)), exponent};
}

/** Kubernetes writes 1000 as 1k, and the host reads the unit from that. */
const thousands = (v: number): string => (v !== 0 && v % 1000 === 0 ? "k" : "");

/** In the largest unit it reaches, one decimal at most. */
function scaled(f: number, base: number, units: string[], sep: string): string {
  const size = Math.abs(f);
  let n = size;
  let i = 0;
  while (n >= base && i < units.length - 1) {
    n /= base;
    i++;
  }
  let r = Math.round(n * 10) / 10;
  if (r >= base && i < units.length - 1) {
    r = Math.round((r / base) * 10) / 10;
    i++;
  }
  return `${f < 0 ? "-" : ""}${r}${sep}${units[i]}`;
}

export function quantityText(q: QuantityValue, unit: "cpu" | "bytes" | "count" | "auto" = "auto", base?: "binary" | "decimal"): string {
  const binary = q.suffix.endsWith("i");
  const big = !binary && q.suffix !== "" && "kMGTPE".includes(q.suffix);
  const as = unit !== "auto" ? unit : binary || big ? "bytes" : q.exponent ? "count" : "cpu";
  if (as === "bytes") {
    const decimal = base ? base === "decimal" : unit === "auto" && big;
    return decimal ? scaled(q.value, 1000, DECIMAL, " ") : scaled(q.value, 1024, BINARY, " ");
  }
  if (as === "count") {
    return scaled(q.value, 1000, COUNT, "");
  }
  const size = Math.abs(q.value);
  const milli = Math.round(size * 1000);
  if (size > 0 && size < 1 && milli < 1000) {
    return `${q.value < 0 ? "-" : ""}${milli}m`;
  }
  const cores = Math.round(q.value * 100) / 100;
  return size < 1 ? String(cores) : `${cores} ${cores === 1 ? "core" : "cores"}`;
}

export function numberText(v: number, format: "integer" | "decimal" | "percent" | "compact" = Number.isInteger(v) ? "integer" : "decimal", precision?: number): string {
  if (format === "compact") {
    return scaled(v, 1000, COUNT, "");
  }
  const digits = precision ?? (format === "decimal" ? 2 : 0);
  const n = new Intl.NumberFormat(undefined, {minimumFractionDigits: digits, maximumFractionDigits: digits}).format(format === "percent" ? v * 100 : v);
  return format === "percent" ? `${n}%` : n;
}
