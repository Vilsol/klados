import {describe, expect, it} from "vitest";
import {numberText, parseQuantity, quantityText} from "../numbers";

// What the host's quantityText (internal/plugin/ui/format.go) gives.
const CASES: [string, Parameters<typeof quantityText>[1], "" | "binary" | "decimal", string][] = [
  ["250m", "auto", "", "250m"],
  ["1", "auto", "", "1 core"],
  ["1500m", "auto", "", "1.5 cores"],
  ["1000", "auto", "", "1 kB"],
  ["1500", "auto", "", "1500 cores"],
  ["0", "auto", "", "0"],
  ["1e3", "auto", "", "1k"],
  ["512Mi", "auto", "", "512 MiB"],
  ["0.5Gi", "auto", "", "512 MiB"],
  ["1536Mi", "auto", "decimal", "1.6 GB"],
  ["5G", "auto", "", "5 GB"],
  ["1500k", "auto", "binary", "1.4 MiB"],
  ["1073741824", "bytes", "", "1 GiB"],
  ["5G", "bytes", "", "4.7 GiB"],
  ["999", "bytes", "decimal", "999 B"],
  ["2500", "count", "", "2.5k"],
  ["999.96m", "cpu", "", "1"],
  ["3", "cpu", "", "3 cores"],
  ["-250m", "cpu", "", "-250m"],
  ["1Ki", "count", "", "1k"],
  ["100u", "cpu", "", "0m"],
];

describe("numbers", () => {
  for (const [q, unit, base, text] of CASES) {
    it(`reads ${q} as the host does (${unit}${base && `, ${base}`})`, () => {
      const parsed = parseQuantity(q);
      expect(parsed && quantityText(parsed, unit, base || undefined)).toBe(text);
    });
  }

  it("is not a quantity", () => {
    for (const v of ["", "abc", "1 Gi", null, undefined, {}, Number.NaN]) {
      expect(parseQuantity(v)).toBeUndefined();
    }
  });

  it("formats numbers", () => {
    expect(numberText(3)).toBe("3");
    expect(numberText(3.14159)).toBe("3.14");
    expect(numberText(0.256, "percent", 1)).toBe("25.6%");
    expect(numberText(1250, "compact")).toBe("1.3k");
    expect(numberText(1250, "integer")).toBe("1,250");
  });
});
