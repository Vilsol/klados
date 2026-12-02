import {describe, expect, it} from "vitest";
import {OVERSCAN_ROWS, renderRange, visibleRange} from "../scroll-map";

describe("renderRange", () => {
  it("adds overscan below the visible rows, or above them when scrolling back", () => {
    const visible = visibleRange(10_000, 36, 360, 500 * 36);
    expect(renderRange(visible, 10_000, 10, 500)).toEqual({first: 500, count: visible.count + OVERSCAN_ROWS});
    expect(renderRange(visible, 10_000, 10, 500, true)).toEqual({first: 500 - OVERSCAN_ROWS, count: visible.count + OVERSCAN_ROWS});
  });

  it("stops at the ends of the list", () => {
    expect(renderRange(visibleRange(100, 36, 360, 0), 100, 10, 500, true)).toEqual({first: 0, count: 11});
    expect(renderRange(visibleRange(20, 36, 360, 10 * 36), 20, 10, 500)).toEqual({first: 10, count: 10});
  });

  it("never reaches past the overscan the server window keeps", () => {
    // A 60-row window around 50 visible rows leaves 5 rows on each side.
    const visible = visibleRange(10_000, 36, 50 * 36, 1000 * 36);
    expect(renderRange(visible, 10_000, 50, 60)).toEqual({first: 1000, count: visible.count + 5});
    // A tiny viewport keeps at most two viewports, as the window does.
    expect(renderRange(visibleRange(10_000, 36, 36, 1000 * 36), 10_000, 1, 500, true)).toEqual({first: 998, count: 2 + 2});
  });

  it("renders nothing for an empty list", () => {
    expect(renderRange(visibleRange(0, 36, 360, 0), 0, 10, 500)).toEqual({first: 0, count: 0});
  });
});
