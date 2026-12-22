import {describe, expect, it} from "vitest";
import {compareDuration, parseDuration} from "../duration";
import {formatProblem} from "../formats";
import {compareQuantity, joinQuantity, parseQuantity, splitQuantity} from "../quantity";

const ok = <T extends object>(r: T | {problem: string}): T => {
  if ("problem" in r) {
    throw new Error(r.problem);
  }
  return r as T;
};
const problem = (r: object) => (r as {problem?: string}).problem;

describe("quantity", () => {
  it("accepts every form the Kubernetes grammar has", () => {
    for (const q of [
      "0",
      "1",
      "+1",
      "-1",
      ".5",
      "1.",
      "1.5Gi",
      "512Mi",
      "100m",
      "250u",
      "3n",
      "2k",
      "1M",
      "1G",
      "1T",
      "1P",
      "1E",
      "1Ei",
      "1e3",
      "1E3",
      "1e-3",
      "1E+2",
    ]) {
      expect(problem(parseQuantity(q, "any")), q).toBeUndefined();
    }
  });

  it("refuses what the grammar has not", () => {
    for (const q of ["", ".", "-", "1 Gi", "1,5", "1.2.3", "Mi", "0x10", "1e", "1e1.5", "1_000", "∞", "NaN"]) {
      expect(problem(parseQuantity(q, "any")), q).toBeTruthy();
    }
  });

  it("says what was probably meant", () => {
    expect(problem(parseQuantity("512K", "bytes"))).toBe("K is not a unit. Use Ki (1,024) or k (1,000).");
    expect(problem(parseQuantity("512MB", "bytes"))).toBe("MB is not a unit. Use Mi (1,048,576) or M (1,000,000).");
    expect(problem(parseQuantity("512m", "bytes"))).toBe("m means thousandths, not mega. Use Mi or M.");
    expect(problem(parseQuantity("2Gi", "cpu"))).toBe("Gi is not a CPU unit. Use cores (0.5) or m (500m).");
  });

  it("refuses negative CPU and bytes, and CPU finer than 1m", () => {
    expect(problem(parseQuantity("-1", "cpu"))).toBe("Must not be negative.");
    expect(problem(parseQuantity("-1Gi", "bytes"))).toBe("Must not be negative.");
    expect(problem(parseQuantity("0.0005", "cpu"))).toBe("CPU cannot be finer than 1m.");
    expect(problem(parseQuantity("0.001", "cpu"))).toBeUndefined();
  });

  it("compares exactly across units and beyond 2^53", () => {
    const q = (s: string) => ok(parseQuantity(s, "any"));
    expect(compareQuantity(q("1Gi"), q("1024Mi"))).toBe(0);
    expect(compareQuantity(q("0.5"), q("500m"))).toBe(0);
    expect(compareQuantity(q("1e3"), q("1k"))).toBe(0);
    expect(compareQuantity(q("9007199254740993"), q("9007199254740992"))).toBe(1);
    expect(compareQuantity(q("1n"), q("1u"))).toBe(-1);
    expect(problem(parseQuantity("1e999999999", "any"))).toBeTruthy();
  });

  it("splits into number and unit and joins again, byte for byte", () => {
    for (const s of ["512Mi", "0.5", "100m", "1e3", "-2k", "+1Gi"]) {
      const {n, unit} = splitQuantity(s);
      expect(joinQuantity(n, unit)).toBe(s);
    }
    expect(splitQuantity("512Mi")).toEqual({n: "512", unit: "Mi"});
    expect(splitQuantity("1e3")).toEqual({n: "1e3", unit: ""});
    expect(splitQuantity("abc")).toEqual({n: "abc", unit: ""});
  });

  it("a unit typed with the number wins over the select", () => {
    expect(joinQuantity(" 2Gi ", "Mi")).toBe("2Gi");
    expect(joinQuantity("2", "Mi")).toBe("2Mi");
    expect(joinQuantity("", "Mi")).toBe("");
  });
});

describe("duration", () => {
  it("accepts Go durations", () => {
    for (const d of ["0", "10m", "1h30m", "1.5h", "-5m", "+3s", "300ms", "2us", "2µs", "2μs", "1ns", ".5s", "720h"]) {
      expect(problem(parseDuration(d)), d).toBeUndefined();
    }
  });

  it("refuses the rest with a hint", () => {
    expect(problem(parseDuration("10"))).toBe("Add a unit, such as 10m or 10s.");
    expect(problem(parseDuration("1d"))).toBe("Days are not supported. Write 24h.");
    expect(problem(parseDuration("2w"))).toBe("Weeks are not supported. Write 336h.");
    expect(problem(parseDuration("1.5d"))).toBe("Days are not supported. Write 36h.");
    for (const d of ["", "m", "1h 30m", "abc", "1h30", ".s", "300000000h"]) {
      expect(problem(parseDuration(d)), d).toBeTruthy();
    }
  });

  it("compares", () => {
    const d = (s: string) => ok(parseDuration(s));
    expect(compareDuration(d("60m"), d("1h"))).toBe(0);
    expect(compareDuration(d("1.5h"), d("90m"))).toBe(0);
    expect(compareDuration(d("1ns"), d("0"))).toBe(1);
  });
});

describe("formats", () => {
  const valid: Record<string, string[]> = {
    dns1123Label: ["a", "web-1", "0", "a".repeat(63)],
    dns1123Subdomain: ["a", "a.b-c.d", "a".repeat(253)],
    labelKey: ["app", "app.kubernetes.io/name", "A_b.c-d", `${"a".repeat(253)}/${"b".repeat(63)}`],
    labelValue: ["", "v1.2_3", "A"],
    email: ["a@b", "a.b+c@example.com"],
    url: ["https://example.com", "http://x:80/a?b=c", "oci://registry/chart"],
    any: ["anything at all"],
    fromTheFuture: ["anything at all"],
  };
  const invalid: Record<string, string[]> = {
    dns1123Label: ["", "A", "-a", "a-", "a.b", "a_b", "a".repeat(64), "é", "a\n"],
    dns1123Subdomain: ["", "a..b", ".a", "a.", "A.b", "a".repeat(254), "a.-b"],
    labelKey: ["", "/name", "a/", "a/b/c", "UPPER.io/name", "-a", "a".repeat(64), "a b"],
    labelValue: ["-a", "a-", "a b", "a".repeat(64), "a/b"],
    email: ["a", "@b", "a@", "a b@c"],
    url: ["example.com", "/path", "http://", "://x"],
  };
  for (const [f, list] of Object.entries(valid)) {
    it(`${f} accepts`, () => {
      for (const v of list) {
        expect(formatProblem(f, v), JSON.stringify(v)).toBeUndefined();
      }
    });
  }
  for (const [f, list] of Object.entries(invalid)) {
    it(`${f} refuses`, () => {
      for (const v of list) {
        expect(formatProblem(f, v), JSON.stringify(v)).toBeTruthy();
      }
    });
  }
});
