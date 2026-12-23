import css from "@klados/ui/theme.css?raw";
import {describe, expect, it} from "vitest";
import type {BlockChart} from "../../model";
import {Chart} from "../chart";
import {Span} from "../span.svelte";
import {ChartState} from "../state.svelte";
import {timeTicks} from "../time";
import {format, ticks} from "../unit";

const none = () => false;
const iso = (t: number) => new Date(t * 1000).toISOString();
const points = (...of: [number, number][]) => of.map(([t, v]) => ({t: iso(t), v}));
const block = (series: BlockChart["series"], more: Partial<BlockChart> = {}): BlockChart => ({t: "chart", k: "0", series, ...more});
const flat = (chart: Chart, from: number, to: number, hidden: (series: string) => boolean = none) =>
  chart.shapes({from, to}, hidden).map((runs) => runs.map((r) => r.points.map((p) => `${p.t}:${p.v}`).join(" ")).join(" | "));

describe("a chart", () => {
  it("reads values as the native one does", () => {
    const read = (unit: Parameters<typeof format>[0], ...v: number[]) => v.map((x) => format(unit, x));
    expect(read("cpu", 0, 0.000_35, 0.25, 1, 12.345)).toEqual(["0m", "0.35m", "250m", "1", "12.35"]);
    expect(read("bytes", 0, 1023, 1536, 5 * 1024 ** 3)).toEqual(["0 B", "1,023 B", "1.5 KiB", "5 GiB"]);
    expect(read("ratio", 0.125, 1)).toEqual(["12.5%", "100%"]);
    expect(read("", 1_234_567, 0.001, -0.5)).toEqual(["1,234,567", "0.001", "-0.5"]);
    expect(format("", undefined)).toBe("—");
  });

  // Between two very large numbers there is none to put a line at, and a loop to find one has no end.
  it("ends its axis whatever the values are", () => {
    for (const unit of ["", "cpu", "bytes", "ratio"] as Parameters<typeof ticks>[0][]) {
      for (const v of [1e15, 1e16, 1e17, -1e17, 1e300, Number.MAX_VALUE, Number.MIN_VALUE]) {
        for (const by of [1, 16, 64, Math.abs(v)]) {
          expect(ticks(unit, v - 1, v + by, 5).length).toBeLessThan(8);
        }
      }
    }
  });

  it("has round ticks in one unit", () => {
    const labels = (...a: Parameters<typeof ticks>) => ticks(...a).map((t) => t.label);
    expect(labels("cpu", 0, 0.5, 5)).toEqual(["0", "100m", "200m", "300m", "400m", "500m"]);
    expect(labels("bytes", 0, 3 * 1024 ** 2, 4)).toEqual(["0", "1 MiB", "2 MiB", "3 MiB"]);
    expect(labels("ratio", 0, 0.1, 2)).toEqual(["0", "5%", "10%"]);
    expect(labels("", 0, 0, 4)).toEqual([]);
    const day = new Date(2026, 0, 31, 22, 0).getTime() / 1000;
    expect(timeTicks(day, day + 4 * 3600, 4).map((t) => t.label)).toEqual(["22:00", "23:00", "1 Feb", "01:00", "02:00"]);
    expect(timeTicks(day, day + 8 * 86_400, 5).map((t) => t.label)).toEqual(["2 Feb", "4 Feb", "6 Feb", "8 Feb"]);
  });

  it("has a gap where a sample is missing, and goes on beyond the edges", () => {
    const chart = new Chart(block([{label: "a", points: points([0, 1], [10, 2], [20, 3], [50, 6], [60, 7])}]));
    expect(flat(chart, 0, 60)).toEqual(["0:1 10:2 20:3 | 50:6 60:7"]);
    expect(flat(chart, 5, 15)).toEqual(["5:1.5 10:2 15:2.5"]);
    expect(flat(chart, 25, 45)).toEqual([""]);
  });

  it("puts series on each other", () => {
    const chart = new Chart(
      block(
        [
          {label: "a", points: points([0, 1], [10, 1], [20, 1])},
          {label: "b", points: points([0, 2], [10, 3], [20, 4])},
        ],
        {kind: "stackedArea"},
      ),
    );
    expect(flat(chart, 0, 20)).toEqual(["0:1 10:1 20:1", "0:3 10:4 20:5"]);
    expect(flat(chart, 0, 20, (s) => s === "a")).toEqual(["", "0:2 10:3 20:4"]);
    expect(chart.axis(chart.shapes({from: 0, to: 20}, none))).toEqual({from: 0, to: 5.25});
  });

  it("has room for its markers from zero, and only for its values without", () => {
    const series = [{label: "a", points: points([0, 10], [10, 20])}];
    const axis = (more: Partial<BlockChart>) => {
      const chart = new Chart(block(series, {markers: [{value: 100, label: "limit"}], ...more}));
      return chart.axis(chart.shapes({from: 0, to: 10}, none));
    };
    expect(axis({})).toEqual({from: 0, to: 105});
    expect(axis({min: "auto"})).toEqual({from: 9.5, to: 20.5});
  });

  it("reads the nearest samples", () => {
    const chart = new Chart(block([{label: "a", points: points([0, 1], [10, 2])}, {label: "a", points: points([10, 5])}, {label: "c"}]));
    expect(chart.series.map((s) => s.name)).toEqual(["a", "a (2)", "c"]);
    expect(chart.at(7, none)).toEqual({t: 10, values: [2, 5, undefined]});
    expect(chart.at(2, none)).toEqual({t: 0, values: [1, undefined, undefined]});
    expect(new Chart(block([{label: "c"}])).at(2, none)).toBeUndefined();
  });

  it("shares the zoom, within what there is", () => {
    const span = new Span();
    span.set("a", {from: 0, to: 1000});
    span.set("b", {from: 500, to: 3600});
    expect(span.shown).toEqual({from: 0, to: 3600});
    span.zoom(400, 100);
    expect(span.shown).toEqual({from: 100, to: 400});
    span.pan(-1);
    expect(span.shown).toEqual({from: 0, to: 300});
    span.zoom(3590, 3595);
    expect(span.shown).toEqual({from: 3540, to: 3600});
    span.cursor = 100;
    span.follow();
    expect(span.shown).toEqual({from: 70, to: 130});
    span.zoomBy(100, 100);
    expect(span.zoomed).toBe(false);
    expect(span.first).toBe("a");
    span.leave("a");
    expect(span.first).toBe("b");
  });

  it("keeps the look of a series when others go", () => {
    const state = new ChartState();
    expect(state.looks(["a", "b", "c"])).toEqual([0, 1, 2]);
    expect(state.looks(["c", "d", "e"])).toEqual([2, 0, 1]);
  });
});

describe("the colours of a chart", () => {
  const rgb = (hex: string) =>
    [1, 3, 5]
      .map((i) => Number.parseInt(hex.slice(i, i + 2), 16) / 255)
      .map((c) => (c <= 0.039_28 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
  const light = (hex: string) => rgb(hex).reduce((sum, c, i) => sum + c * ([0.2126, 0.7152, 0.0722][i] as number), 0);
  const contrast = (a: string, b: string) => {
    const [x, y] = [light(a), light(b)];
    return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
  };
  const token = (part: string, name: string) => new RegExp(`--color-${name}:\\s*(#[0-9a-f]{6})`).exec(part)?.[1] as string;
  it.each([
    [
      "light",
      css.slice(css.indexOf("@theme"), css.indexOf(".dark")),
      css.slice(css.indexOf("\n.plugin-ui {"), css.indexOf("\n.dark .plugin-ui")),
    ],
    [
      "dark",
      css.slice(css.indexOf(".dark"), css.indexOf("@media")),
      css.slice(css.indexOf("\n.dark .plugin-ui"), css.indexOf(":root:not(.light) .plugin-ui")),
    ],
  ])("are seen in the %s theme", (_, app, panel) => {
    for (let i = 1; i <= 8; i++) {
      for (const under of ["bg", "surface"]) {
        expect(contrast(token(panel, `series-${i}`), token(app, under))).toBeGreaterThanOrEqual(3);
      }
    }
  });
});
