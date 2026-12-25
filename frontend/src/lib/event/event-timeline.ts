import type {EventItem} from "./event-types";
import {classifySeverity, eventTimestamp} from "./event-columns";

export interface TimelineBucket {
  t0: number; // bucket start (ms)
  t1: number; // bucket end (ms)
  warn: number;
  normal: number;
}

export const BUCKET_SIZES_MS = [
  15_000,
  30_000,
  60_000,
  300_000,
  900_000,
  3_600_000,
];

export function pickBucketSize(rangeMs: number, targetBuckets = 60): number {
  const ideal = rangeMs / targetBuckets;
  for (const size of BUCKET_SIZES_MS) {
    if (size >= ideal) return size;
  }
  return BUCKET_SIZES_MS[BUCKET_SIZES_MS.length - 1];
}

export function bucketize(
  items: EventItem[],
  fromMs: number,
  toMs: number,
  bucketSizeMs: number,
): TimelineBucket[] {
  const buckets: TimelineBucket[] = [];
  for (let t = fromMs; t < toMs; t += bucketSizeMs) {
    buckets.push({t0: t, t1: Math.min(t + bucketSizeMs, toMs), warn: 0, normal: 0});
  }
  for (const e of items) {
    const ts = Date.parse(eventTimestamp(e));
    if (!Number.isFinite(ts) || ts < fromMs || ts >= toMs) continue;
    const idx = Math.min(buckets.length - 1, Math.floor((ts - fromMs) / bucketSizeMs));
    if (classifySeverity(e) === "Warning") buckets[idx].warn++;
    else buckets[idx].normal++;
  }
  return buckets;
}

export interface TimeRange {
  from: number;
  to: number;
}

/** When events were last seen, in equal steps: events.Timeline of the server, or timelineOf. */
export interface Timeline {
  /** Unix time in milliseconds. */
  from: number;
  step: number;
  /** When the oldest event was; nothing is known of what was before. 0 if that is not to be shown. */
  oldest: number;
  /** all has those too that are filtered away. */
  bins: {warnings: number; normal: number; all: number}[];
  most: number;
  /** Times to write below, at steps from the start. */
  ticks: {at: number; label: string}[];
}

/** The timeline of the events that are here. */
export function timelineOf(chosen: EventItem[], all: EventItem[], rangeMs: number, now: number): Timeline {
  const step = pickBucketSize(rangeMs);
  const every = bucketize(all, now - rangeMs, now, step);
  const bins = bucketize(chosen, now - rangeMs, now, step).map((b, i) => ({warnings: b.warn, normal: b.normal, all: every[i].warn + every[i].normal}));
  return {from: now - rangeMs, step, oldest: 0, bins, most: Math.max(1, ...bins.map((b) => b.all)), ticks: []};
}

/** A range that is being chosen: from the step that it began in to the one that it is at, which may be before. */
export interface Brush {
  from: number;
  at: number;
}

export function rangeOf(t: Timeline, b: Brush): TimeRange {
  return {from: t.from + Math.min(b.from, b.at) * t.step, to: t.from + (Math.max(b.from, b.at) + 1) * t.step};
}

/** The brush that has chosen r, undefined if the timeline has nothing of it. */
export function brushOf(t: Timeline, r: TimeRange | null): Brush | undefined {
  const last = t.bins.length - 1;
  if (!r || r.to <= t.from || r.from >= t.from + (last + 1) * t.step) {
    return undefined;
  }
  const step = (ms: number) => Math.min(Math.max(Math.floor((ms - t.from) / t.step), 0), last);
  return {from: step(r.from), at: step(r.to - 1)};
}

const two = (n: number) => String(n).padStart(2, "0");
const day = (d: Date) => `${d.getDate()} ${d.toLocaleString("en-US", {month: "short"})}`;
const clock = (d: Date) => `${two(d.getHours())}:${two(d.getMinutes())}${d.getSeconds() ? `:${two(d.getSeconds())}` : ""}`;

/** r as a user reads it: 11:08 to 11:12, or 2 Jan 23:00 to 3 Jan 01:00. */
export function rangeWords(r: TimeRange, now: number): string {
  const [from, to, today] = [new Date(r.from), new Date(r.to), new Date(now)];
  const same = (a: Date, b: Date) => a.toDateString() === b.toDateString();
  const moment = (d: Date) => (same(d, today) ? clock(d) : `${day(d)} ${clock(d)}`);
  return `${moment(from)} to ${same(from, to) ? clock(to) : moment(to)}`;
}

/** r with what the filter leaves in it. */
export function rangeSaid(t: Timeline, r: TimeRange, now: number): string {
  const b = brushOf(t, r);
  const bins = b ? t.bins.slice(Math.min(b.from, b.at), Math.max(b.from, b.at) + 1) : [];
  const sum = (of: "warnings" | "normal") => bins.reduce((n, bin) => n + bin[of], 0);
  const warnings = sum("warnings");
  return `${rangeWords(r, now)}: ${warnings.toLocaleString()} warning${warnings === 1 ? "" : "s"}, ${sum("normal").toLocaleString()} normal`;
}
