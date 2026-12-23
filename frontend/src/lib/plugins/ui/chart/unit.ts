// The units of a chart, as internal/ui/chart has them for the native client.

export type Unit = "cpu" | "bytes" | "ratio" | "";

export interface Tick {
  at: number;
  label: string;
}

const THOUSANDS = /\B(?=(\d{3})+(?!\d))/g;
const ZEROS = /0+$/;
const SIZES = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];

/** No more than so many digits after the point, and no zeros there. */
function number(v: number, digits: number): string {
  const s = v.toFixed(digits);
  const [whole = "", rest = ""] = s.split(".");
  const grouped = whole.replace(THOUSANDS, ",");
  const tail = rest.replace(ZEROS, "");
  const out = tail ? `${grouped}.${tail}` : grouped;
  return out === "-0" ? "0" : out;
}

const precise = (v: number) => String(Number(v.toPrecision(2)));

/** A value as it is read: "250m", "1.5 GiB", "12.5%". */
export function format(unit: Unit, v: number | undefined): string {
  if (v === undefined || !Number.isFinite(v)) {
    return "—";
  }
  const abs = Math.abs(v);
  if (unit === "cpu") {
    const milli = abs * 1000;
    if (abs >= 1) {
      return number(v, 2);
    }
    return milli > 0 && milli < 1 ? `${precise(v * 1000)}m` : `${number(v * 1000, 2)}m`;
  }
  if (unit === "bytes") {
    let i = 0;
    let size = 1;
    for (; i < SIZES.length - 1 && abs >= 1024 * size; i++) {
      size *= 1024;
    }
    return `${number(v / size, 2)} ${SIZES[i]}`;
  }
  if (unit === "ratio") {
    return `${number(v * 100, 1)}%`;
  }
  return abs > 0 && abs < 0.01 ? precise(v) : number(v, 2);
}

/** The height of an axis on which nothing happens. */
export const least = (unit: Unit): number => ({cpu: 0.01, bytes: 1024, ratio: 0.01, "": 1})[unit];

function roundStep(unit: Unit, raw: number): number {
  if (unit === "bytes") {
    return 2 ** Math.ceil(Math.log2(Math.max(raw, 1)) - 1e-9);
  }
  const ten = 10 ** Math.floor(Math.log10(raw));
  return ([1, 2, 5].find((m) => m * ten >= raw * (1 - 1e-9)) ?? 10) * ten;
}

/** At most n round values between two, all in one unit. */
export function ticks(unit: Unit, from: number, to: number, n: number): Tick[] {
  const step = roundStep(unit, (to - from) / Math.max(n, 1));
  if (!(step > 0 && Number.isFinite(step))) {
    return [];
  }
  const top = Math.max(Math.abs(from), Math.abs(to));
  const digits = (s: number) => Math.max(0, Math.ceil(-Math.log10(s) - 1e-9));
  let size = 1;
  let after = digits(step);
  let name = "";
  if (unit === "cpu" && !(top >= 1 && step >= 0.01 * (1 - 1e-9))) {
    [size, after, name] = [0.001, digits(step * 1000), "m"];
  } else if (unit === "cpu") {
    after = 2;
  } else if (unit === "bytes") {
    let i = 0;
    // An eighth of the larger unit is still easy to read.
    for (; i < SIZES.length - 1 && top >= size * 1024 && step * 8 >= size * 1024; i++) {
      size *= 1024;
    }
    [after, name] = [3, ` ${SIZES[i]}`];
  } else if (unit === "ratio") {
    [size, after, name] = [0.01, digits(step * 100), "%"];
  }
  const out: Tick[] = [];
  const first = Math.ceil(from / step - 1e-9);
  for (let i = 0; i <= n; i++) {
    const at = (first + i) * step;
    // There are no numbers between two very large ones.
    if (at > to + step * 1e-9 || at <= (out.at(-1)?.at ?? Number.NEGATIVE_INFINITY)) {
      break;
    }
    out.push({at, label: at === 0 ? "0" : number(at / size, after) + name});
  }
  return out;
}
