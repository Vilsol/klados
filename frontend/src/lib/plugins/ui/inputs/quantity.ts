// Kubernetes quantities (apimachinery's resource.Quantity grammar) for the
// quantity input. Compared exactly: the value is a BigInt mantissa and a power
// of ten, so 9007199254740993 and 1n keep every digit.

export type QuantityUnit = "cpu" | "bytes" | "any";

export interface Quantity {
  /** value = mantissa * 10^exp10. */
  mantissa: bigint;
  exp10: number;
}

const BINARY: Record<string, bigint> = {Ki: 1n << 10n, Mi: 1n << 20n, Gi: 1n << 30n, Ti: 1n << 40n, Pi: 1n << 50n, Ei: 1n << 60n};
const DECIMAL: Record<string, number> = {n: -9, u: -6, m: -3, "": 0, k: 3, M: 6, G: 9, T: 12, P: 15, E: 18};

/** The units each kind offers, in the order of the select. */
export const UNITS: Record<QuantityUnit, string[]> = {
  cpu: ["", "m"],
  bytes: ["Ki", "Mi", "Gi", "Ti", "Pi", "", "k", "M", "G", "T", "P"],
  any: ["", "m", "k", "M", "G", "T", "P", "E", "Ki", "Mi", "Gi", "Ti", "Pi", "Ei", "u", "n"],
};

const NUMBER = String.raw`[+-]?(?:\d+(?:\.\d*)?|\.\d+)`;
const SHAPE = new RegExp(`^(${NUMBER})(.*)$`, "s");
const EXPONENT = /^[eE][+-]?\d{1,3}$/;

/** What people write for a unit that Kubernetes does not have. */
function unitProblem(suffix: string, unit: QuantityUnit): string {
  if (unit === "cpu") {
    return `${suffix} is not a CPU unit. Use cores (0.5) or m (500m).`;
  }
  const letter = suffix.charAt(0).toUpperCase();
  const binary = BINARY[`${letter}i`];
  if (binary && /^[a-z]i?b?$/i.test(suffix)) {
    const decimal = letter === "K" ? "k" : letter;
    return `${suffix} is not a unit. Use ${letter}i (${binary.toLocaleString("en-US")}) or ${decimal} (${(10n ** BigInt(DECIMAL[decimal] as number)).toLocaleString("en-US")}).`;
  }
  return "Not a quantity. Write a number and a unit, such as 512Mi, 1.5Gi or 100m.";
}

export function parseQuantity(text: string, unit: QuantityUnit): Quantity | {problem: string} {
  const m = SHAPE.exec(text.trim());
  if (!m) {
    return {
      problem:
        unit === "cpu"
          ? "Not a quantity. Write cores (0.5) or millicores (500m)."
          : "Not a quantity. Write a number and a unit, such as 512Mi, 1.5Gi or 100m.",
    };
  }
  const [, num, suffix] = m as unknown as [string, string, string];
  const exponent = EXPONENT.test(suffix) ? Number(suffix.slice(1)) : undefined;
  const decimal = Object.hasOwn(DECIMAL, suffix) ? DECIMAL[suffix] : exponent;
  const binary = Object.hasOwn(BINARY, suffix) ? BINARY[suffix] : undefined;
  if (decimal === undefined && binary === undefined) {
    return {problem: unitProblem(suffix, unit)};
  }
  if (unit === "bytes" && ["m", "u", "n"].includes(suffix)) {
    return {problem: suffix === "m" ? "m means thousandths, not mega. Use Mi or M." : unitProblem(suffix, unit)};
  }
  if (unit === "cpu" && binary !== undefined) {
    return {problem: unitProblem(suffix, unit)};
  }
  const fraction = num.split(".")[1] ?? "";
  const q = {mantissa: BigInt(num.replace(/[+.]/g, "") || "0") * (binary ?? 1n), exp10: (decimal ?? 0) - fraction.length};
  if (unit !== "any" && q.mantissa < 0n) {
    return {problem: "Must not be negative."};
  }
  if (unit === "cpu" && q.exp10 < -3 && q.mantissa % 10n ** BigInt(-3 - q.exp10) !== 0n) {
    return {problem: "CPU cannot be finer than 1m."};
  }
  return q;
}

export function compareQuantity(a: Quantity, b: Quantity): number {
  const exp = Math.min(a.exp10, b.exp10);
  const x = a.mantissa * 10n ** BigInt(a.exp10 - exp);
  const y = b.mantissa * 10n ** BigInt(b.exp10 - exp);
  return x === y ? 0 : x > y ? 1 : -1;
}

/** The number and the unit of a quantity, for the two controls. An exponent stays with the number. */
export function splitQuantity(text: string): {n: string; unit: string} {
  const t = text.trim();
  const m = SHAPE.exec(t);
  const suffix = m?.[2] ?? "";
  return m && (Object.hasOwn(DECIMAL, suffix) || Object.hasOwn(BINARY, suffix)) ? {n: m[1] as string, unit: suffix} : {n: t, unit: ""};
}

/** The quantity of the two controls; a unit typed with the number wins. */
export function joinQuantity(n: string, unit: string): string {
  const t = n.trim();
  const m = SHAPE.exec(t);
  return t === "" || (m && m[2] !== "") ? t : t + unit;
}
