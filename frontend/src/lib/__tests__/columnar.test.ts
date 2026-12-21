import {describe, expect, it} from "vitest";
import {toColumnar} from "$lib/components/charts/columnar";

const series = (...points: [number, number][]) => ({labels: {}, points: points.map(([t, v]) => ({t, v}))});

describe("toColumnar", () => {
  it("puts each sample at its own time, whichever series starts first", () => {
    expect(toColumnar([series([30, 1], [45, 2]), series([15, 7], [30, 8], [45, 9])])).toEqual([
      [15, 30, 45],
      [null, 1, 2],
      [7, 8, 9],
    ]);
  });

  it("breaks the line where a sample of the grid is missing", () => {
    expect(toColumnar([series([0, 1], [15, 2], [60, 3], [75, 4])])).toEqual([
      [0, 15, 30, 60, 75],
      [1, 2, null, 3, 4],
    ]);
  });

  it("does not break live samples, which come at irregular times", () => {
    expect(toColumnar([series([0, 1], [14, 2], [45, 3])])).toEqual([
      [0, 14, 45],
      [1, 2, 3],
    ]);
  });

  it("keeps a zero, and has a column for a series without samples", () => {
    expect(toColumnar([series([0, 0]), series()])).toEqual([[0], [0], [null]]);
    expect(toColumnar([])).toEqual([[]]);
  });
});
