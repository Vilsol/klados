import {describe, expect, it} from "vitest";
import {visibleChange} from "../diag";

describe("visibleChange", () => {
  it("sees nothing when the visible rows stay put", () => {
    expect(visibleChange(["a", "b", "c"], ["a", "b", "c"])).toEqual({moved: 0, insertedAbove: 0, replaced: false});
  });

  it("does not count rows appended below or filling skeletons", () => {
    expect(visibleChange(["a", "b", undefined], ["a", "b", "c"])).toEqual({moved: 0, insertedAbove: 0, replaced: false});
  });

  it("counts rows inserted above or between rows that stayed", () => {
    expect(visibleChange(["a", "b", "c"], ["x", "a", "y"])).toEqual({moved: 1, insertedAbove: 1, replaced: false});
    expect(visibleChange(["a", "b", "c"], ["a", "x", "b"])).toEqual({moved: 1, insertedAbove: 1, replaced: false});
  });

  it("reports a screen whose rows were all replaced", () => {
    expect(visibleChange(["a", "b"], ["x", "y"])).toEqual({moved: 0, insertedAbove: 0, replaced: true});
    expect(visibleChange([undefined, undefined], ["x", "y"]).replaced).toBe(false);
  });
});
