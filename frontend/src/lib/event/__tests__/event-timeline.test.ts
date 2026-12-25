import {describe, it, expect} from "vitest";
import {bucketize, pickBucketSize, BUCKET_SIZES_MS, rangeWords, timelineOf} from "../event-timeline";

describe("pickBucketSize", () => {
  it("returns a bucket size that fits the range/target ratio", () => {
    expect(pickBucketSize(60 * 60 * 1000, 60)).toBe(60_000);
    expect(pickBucketSize(24 * 60 * 60 * 1000, 60)).toBe(3_600_000);
    expect(pickBucketSize(10 * 60 * 1000, 60)).toBe(15_000);
  });
  it("clamps to the max for very long ranges", () => {
    expect(pickBucketSize(Number.MAX_SAFE_INTEGER, 60)).toBe(BUCKET_SIZES_MS.at(-1));
  });
  it("returns the smallest bucket for very small ranges", () => {
    expect(pickBucketSize(0, 60)).toBe(BUCKET_SIZES_MS[0]);
    expect(pickBucketSize(1000, 60)).toBe(BUCKET_SIZES_MS[0]);
  });
});

describe("bucketize", () => {
  it("counts warnings and normals into correct buckets", () => {
    const from = Date.parse("2026-04-15T10:00:00Z");
    const to = from + 5 * 60_000;
    const items = [
      {type: "Warning", lastTimestamp: "2026-04-15T10:00:30Z", involvedObject: {}},
      {type: "Normal",  lastTimestamp: "2026-04-15T10:02:15Z", involvedObject: {}},
      {type: "Warning", lastTimestamp: "2026-04-15T10:04:59Z", involvedObject: {}},
    ];
    const result = bucketize(items as any, from, to, 60_000);
    expect(result).toHaveLength(5);
    expect(result[0].warn).toBe(1);
    expect(result[2].normal).toBe(1);
    expect(result[4].warn).toBe(1);
  });
  it("drops events outside the range", () => {
    const from = Date.parse("2026-04-15T10:00:00Z");
    const to = from + 60_000;
    const items = [{type: "Warning", lastTimestamp: "2026-04-15T09:00:00Z", involvedObject: {}}];
    expect(bucketize(items as any, from, to, 60_000)[0].warn).toBe(0);
  });
  it("returns empty buckets when items array is empty", () => {
    const from = Date.parse("2026-04-15T10:00:00Z");
    const to = from + 5 * 60_000;
    const result = bucketize([], from, to, 60_000);
    expect(result).toHaveLength(5);
    expect(result.every((b) => b.warn === 0 && b.normal === 0)).toBe(true);
  });
});

describe("ranges", () => {
  const at = (h: number, m: number, d = 1) => new Date(2026, 10, d, h, m).getTime();

  it("reads a range by the clock and the calendar, as the native client does", () => {
    expect(rangeWords({from: at(11, 8), to: at(11, 12)}, at(12, 0))).toBe("11:08 to 11:12");
    expect(rangeWords({from: at(23, 0, 1), to: at(1, 0, 2)}, at(12, 0, 2))).toBe("1 Nov 23:00 to 01:00");
    expect(rangeWords({from: at(9, 0, 1), to: at(10, 0, 1)}, at(12, 0, 2))).toBe("1 Nov 09:00 to 10:00");
  });

  it("counts with all events of a step what the filter hides", () => {
    const now = at(12, 0);
    const seen = (min: number, type: string) => ({type, lastTimestamp: new Date(now - min * 60_000).toISOString()});
    const all = [seen(1, "Warning"), seen(0.9, "Normal"), seen(14, "Normal")];
    const t = timelineOf(all.slice(0, 1), all, 15 * 60_000, now);
    expect(t.step).toBe(15_000);
    expect(t.bins.filter((b) => b.all > 0)).toEqual([
      {warnings: 0, normal: 0, all: 1},
      {warnings: 1, normal: 0, all: 2},
    ].sort((a, b) => a.all - b.all));
  });
});
