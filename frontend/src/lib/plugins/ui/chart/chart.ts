import type {BlockChart, Tone} from "../model";
import type {Range} from "./span.svelte";
import {clock} from "./time";
import {format, least, type Unit} from "./unit";

// A chart without its drawing, as internal/ui/chart has it for the native client:
// series with their gaps, stacks, axes, what the cursor reads, and all in words.

export interface Point {
  t: number;
  v: number;
}
export interface Series {
  name: string;
  points: Point[];
}
export interface Marker {
  value: number;
  label: string;
  tone?: Tone;
}
export interface Run {
  points: Point[];
  /** The lower edge of a stacked one, for each point. */
  base?: number[];
}
export interface Reading {
  t: number;
  values: (number | undefined)[];
}

type Hidden = (series: string) => boolean;

/** Series and markers that a summary names. */
const TOLD = 8;

const NONE = Number.NEGATIVE_INFINITY;

const titled = (names: string[]): string => names.slice(0, 3).join(", ") + (names.length > 3 ? ` and ${names.length - 3} more` : "");

function tidy(points: {t: string; v: number}[]): Point[] {
  const sorted = points.map((p) => ({t: Date.parse(p.t) / 1000, v: p.v})).filter((p) => Number.isFinite(p.t) && Number.isFinite(p.v));
  sorted.sort((a, b) => a.t - b.t);
  return sorted.filter((p, i) => sorted[i + 1]?.t !== p.t);
}

/** The first point that is not before t. */
function from(points: Point[], t: number): number {
  let [lo, hi] = [0, points.length];
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if ((points[mid] as Point).t < t) {
      lo = mid + 1;
    } else {
      hi = mid;
    }
  }
  return lo;
}

export class Chart {
  readonly series: Series[] = [];
  readonly markers: Marker[];
  readonly unit: Unit;
  readonly kind: NonNullable<BlockChart["kind"]>;
  readonly title: string;
  readonly #fromZero: boolean;
  /** Two samples further apart have a gap between them. */
  readonly #apart: number;
  /** Between two samples, usually. */
  readonly step: number;

  constructor(block: BlockChart) {
    const drawn = (block.series ?? []).filter((s) => !s.state || (s.points ?? []).length > 0);
    const names = new Set<string>();
    for (const s of drawn) {
      let name = s.label;
      for (let n = 2; names.has(name); n++) {
        name = `${s.label} (${n})`;
      }
      names.add(name);
      this.series.push({name, points: tidy(s.points ?? [])});
    }
    this.title = titled(drawn.map((s) => s.label));
    this.kind = block.kind ?? "line";
    this.markers = block.markers ?? [];
    this.#fromZero = block.min !== "auto";
    const units = [block.unit, ...(block.unit && block.unit !== "auto" ? [] : drawn.map((s) => s.unit))];
    this.unit = units.find((u): u is Unit => u === "cpu" || u === "bytes" || u === "ratio") ?? "";
    [this.step, this.#apart] = this.#steps();
  }

  /**
   * Samples on a grid, as those of a range of Prometheus, have a gap where one is missing. Others come when they come,
   * and have one where nothing came for a while.
   */
  #steps(): [step: number, apart: number] {
    const steps = this.series.flatMap((s) => s.points.slice(1).map((p, i) => p.t - (s.points[i] as Point).t)).sort((a, b) => a - b);
    const [step] = steps;
    if (step === undefined) {
      return [1, 1.5];
    }
    const grid = steps.every((d) => Math.abs(d / step - Math.round(d / step)) <= 1e-6);
    const usual = steps[steps.length >> 1] as number;
    return grid ? [step, 1.5 * step] : [usual, 4 * usual];
  }

  /** The time from the first sample to the last; none without any. */
  extent(): Range | undefined {
    const some = this.series.filter((s) => s.points.length > 0);
    return some.length > 0
      ? {from: Math.min(...some.map((s) => (s.points[0] as Point).t)), to: Math.max(...some.map((s) => (s.points.at(-1) as Point).t))}
      : undefined;
  }

  /** The value at t on the line through points; none in a gap. */
  #between(points: Point[], t: number): number | undefined {
    const i = from(points, t);
    const [a, b] = [points[i - 1], points[i]];
    if (b?.t === t) {
      return b.v;
    }
    return a && b && b.t - a.t <= this.#apart ? a.v + ((b.v - a.v) * (t - a.t)) / (b.t - a.t) : undefined;
  }

  /** The series in r as they are drawn, none for a hidden one. */
  shapes(r: Range, hidden: Hidden): Run[][] {
    return this.kind === "stackedArea" ? this.#stacked(r, hidden) : this.series.map((s) => (hidden(s.name) ? [] : this.#runs(s, r)));
  }

  /** Each run is without a gap, with an edge where it goes on beyond r. */
  #runs({points}: Series, r: Range): Run[] {
    const inside = points.slice(from(points, r.from), from(points, r.to + 1e-9));
    if (this.kind !== "bar") {
      for (const [t, at] of [
        [r.from, "unshift"],
        [r.to, "push"],
      ] as const) {
        const v = this.#between(points, t);
        if (v !== undefined && !inside.some((p) => p.t === t)) {
          inside[at]({t, v});
        }
      }
    }
    const out: Run[] = [];
    let last = NONE;
    for (const p of inside) {
      if (p.t - last > this.#apart) {
        out.push({points: []});
      }
      out.at(-1)?.points.push(p);
      last = p.t;
    }
    return out;
  }

  /** The series on each other, at the times that any of them has a sample: one without has what lies between its own. */
  #stacked(r: Range, hidden: Hidden): Run[][] {
    const shown = this.series.filter((s) => !hidden(s.name));
    const inner = shown.flatMap((s) => s.points.map((p) => p.t)).filter((t) => t > r.from && t < r.to);
    const times = [...new Set([r.from, ...inner, r.to])].sort((a, b) => a - b);
    const height = times.map(() => 0);
    return this.series.map((s) => {
      const runs: Run[] = [];
      let open = false;
      for (const [j, t] of hidden(s.name) ? [] : times.entries()) {
        const v = this.#between(s.points, t);
        if (v === undefined) {
          open = false;
          continue;
        }
        if (!open) {
          runs.push({points: [], base: []});
          open = true;
        }
        const run = runs.at(-1);
        const base = height[j] as number;
        run?.base?.push(base);
        height[j] = base + v;
        run?.points.push({t, v: base + v});
      }
      return runs;
    });
  }

  /** The axis of the values for what is drawn. */
  axis(shapes: Run[][]): Range {
    let [lo, hi] = [Number.POSITIVE_INFINITY, NONE];
    for (const p of shapes.flat().flatMap((run) => run.points)) {
      [lo, hi] = [Math.min(lo, p.v), Math.max(hi, p.v)];
    }
    if (!this.#fromZero && this.kind === "line") {
      const room = (hi - lo) * 0.05 || Math.max(Math.abs(hi) * 0.05, least(this.unit));
      return lo > hi ? {from: 0, to: 1} : {from: lo - room, to: hi + room};
    }
    for (const m of this.#fromZero ? this.markers : []) {
      [lo, hi] = [Math.min(lo, m.value), Math.max(hi, m.value)];
    }
    if (lo > hi) {
      return {from: 0, to: 1};
    }
    [lo, hi] = [Math.min(lo, 0) * 1.05, Math.max(hi, 0) * 1.05];
    return {from: lo, to: lo === hi ? least(this.unit) : hi};
  }

  /** The samples nearest to t; none without any. */
  at(t: number, hidden: Hidden): Reading | undefined {
    const nearest = (points: Point[], to: number): Point | undefined => {
      const i = from(points, to);
      const [a, b] = [points[i - 1], points[i]];
      return a && (!b || to - a.t <= b.t - to) ? a : b;
    };
    let best: number | undefined;
    for (const s of this.series) {
      const p = hidden(s.name) ? undefined : nearest(s.points, t);
      if (p && (best === undefined || Math.abs(p.t - t) < Math.abs(best - t))) {
        best = p.t;
      }
    }
    if (best === undefined) {
      return;
    }
    const at = best;
    return {
      t: at,
      values: this.series.map((s) => {
        const p = nearest(s.points, at);
        return p && Math.abs(p.t - at) <= this.#apart / 2 ? p.v : undefined;
      }),
    };
  }

  /** The times of all samples in r, in order. */
  times(r: Range, hidden: Hidden): number[] {
    const all = this.series.flatMap((s) => (hidden(s.name) ? [] : s.points.map((p) => p.t)));
    return [...new Set(all.filter((t) => t >= r.from && t <= r.to))].sort((a, b) => a - b);
  }

  /** The chart in words, for who cannot see it. */
  summary(r: Range, hidden: Hidden): string {
    const f = (v: number) => format(this.unit, v);
    const shown = this.series.filter((s) => !hidden(s.name));
    let empty = true;
    const parts = shown.slice(0, TOLD).map((s) => {
      const values = s.points.filter((p) => p.t >= r.from && p.t <= r.to).map((p) => p.v);
      if (values.length === 0) {
        return `${s.name}: no values.`;
      }
      empty = false;
      return `${s.name}: ${f(values.at(-1) as number)} at the end, lowest ${f(Math.min(...values))}, highest ${f(Math.max(...values))}.`;
    });
    if (empty) {
      return "No values.";
    }
    if (shown.length > TOLD) {
      parts.push(`${shown.length - TOLD} more series.`);
    }
    parts.push(...this.markers.slice(0, TOLD).map((m) => `${m.label}: ${f(m.value)}.`));
    return `From ${clock(r.from, r.from, r.to)} to ${clock(r.to, r.from, r.to)}. ${parts.join(" ")}`;
  }

  /** A reading in words. */
  says(at: Reading, r: Range, hidden: Hidden): string {
    const values = this.series.flatMap((s, i) => (hidden(s.name) ? [] : [`${s.name} ${format(this.unit, at.values[i])}`]));
    return [clock(at.t, r.from, r.to), ...values].join(", ");
  }
}
