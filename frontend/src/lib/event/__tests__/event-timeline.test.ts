import {describe, it, expect} from "vitest";
import table from "../../../../../testdata/events/timeline.json" with {type: "json"};
import type {EventItem} from "../event-types";
import {during, rangeWords, timelineOf} from "../event-timeline";

// internal/ui/events runs the same cases.
describe("timelineOf", () => {
  it.each(table.cases)("$name", (c) => {
    const now = Date.parse(c.now);
    const repeated = Array.from({length: c.times ?? 0}, (_, i) => [i * (c.every ?? 0), "Normal"]);
    const events = [...c.events, ...repeated].map(
      ([ago, type]) => ({type, ...(ago !== null && {lastTimestamp: new Date(now - Number(ago) * 1000).toISOString()})}) as EventItem,
    );
    const t = timelineOf(events, now);
    const {want} = c;
    expect([t.from, t.from + t.bins.length * t.step, t.oldest]).toEqual([Date.parse(want.from), Date.parse(want.to), want.oldest ? Date.parse(want.oldest) : 0]);
    expect([t.step / 1000, t.bins.length, t.most]).toEqual([want.step, want.steps, want.most]);
    const bins = t.bins.flatMap((b, i) => (b.all > 0 ? [[i, b.warnings, b.normal]] : []));
    expect(want.bins ? bins : bins.reduce((n, [, w, normal]) => n + w + normal, 0)).toEqual(want.bins ?? want.sum);
    if (c.range) {
      const [from, to] = c.range.map((at) => Date.parse(at));
      expect(events.filter((e) => during({from, to}, t, e))).toHaveLength(c.in ?? 0);
    }
  });
});

describe("ranges", () => {
  const at = (h: number, m: number, d = 1) => new Date(2026, 10, d, h, m).getTime();

  it("reads a range by the clock and the calendar, as the native client does", () => {
    expect(rangeWords({from: at(11, 8), to: at(11, 12)}, at(12, 0))).toBe("11:08 to 11:12");
    expect(rangeWords({from: at(23, 0, 1), to: at(1, 0, 2)}, at(12, 0, 2))).toBe("1 Nov 23:00 to 01:00");
    expect(rangeWords({from: at(9, 0, 1), to: at(10, 0, 1)}, at(12, 0, 2))).toBe("1 Nov 09:00 to 10:00");
  });
});
