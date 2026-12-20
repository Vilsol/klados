import {describe, expect, it} from "vitest";
import {formatAge} from "../age";

const NOW = Date.parse("2026-12-01T12:00:00Z");
const ago = (s: number) => new Date(NOW - s * 1000).toISOString();

describe("formatAge", () => {
  it("reads past ages as before", () => {
    expect([0, 59, 60, 3599, 3600, 86_399, 86_400, 30 * 86_400].map((s) => formatAge(ago(s), NOW))).toEqual([
      "0s",
      "59s",
      "1m",
      "59m",
      "1h",
      "23h",
      "1d",
      "30d",
    ]);
    expect(formatAge("", NOW)).toBe("");
    expect(formatAge("yesterday", NOW)).toBe("yesterday");
  });

  it("clamps the future to 0s unless asked for it, and treats under a minute ahead as skew", () => {
    expect(formatAge(ago(-5), NOW)).toBe("0s");
    expect([-0.5, -5, -59, -60, -90, -7200, -30 * 86_400].map((s) => formatAge(ago(s), NOW, true))).toEqual([
      "0s",
      "0s",
      "0s",
      "in 1m",
      "in 1m",
      "in 2h",
      "in 30d",
    ]);
    expect(formatAge(ago(120), NOW, true)).toBe("2m");
  });
});
