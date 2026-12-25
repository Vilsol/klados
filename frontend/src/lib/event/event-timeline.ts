import type {EventItem} from "./event-types";
import {classifySeverity, eventTimestamp} from "./event-columns";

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

const MINUTE = 60_000;
const STEPS = [0.5, 1, 2, 5, 10, 15, 30, 60, 180, 360, 720, 1440].map((minutes) => minutes * MINUTE);
const FEWEST = 60; // steps
const MOST = 100;
/** How far the clock of a cluster may be ahead of this one's. */
const AHEAD = 5 * MINUTE;

const lastSeen = (e: EventItem) => Date.parse(eventTimestamp(e));

/** The timeline of the events that are here, as events.TimelineOf has it: testdata/events/timeline.json has both do the same. */
export function timelineOf(events: readonly EventItem[], now: number): Timeline {
  const seen = events.map((e) => ({at: lastSeen(e), warns: classifySeverity(e) === "Warning"})).filter((e) => !Number.isNaN(e.at));
  const times = seen.map((e) => e.at);
  const end = Math.max(now, ...times.filter((at) => at <= now + AHEAD));
  const oldest = times.length > 0 ? Math.min(...times) : 0;
  // At most one in a hundred is from before the first step.
  const step = STEPS.find((s) => times.filter((at) => end - at <= s * (MOST - 1)).length * 100 >= times.length * 99) ?? STEPS[STEPS.length - 1];
  const to = Math.floor(end / step) * step + step;
  const count = oldest ? Math.min(Math.max(Math.ceil((to - oldest) / step), FEWEST), MOST) : FEWEST;
  const from = to - count * step;
  const bins = Array.from({length: count}, () => ({warnings: 0, normal: 0, all: 0}));
  for (const {at, warns} of seen) {
    if (at >= from) {
      const bin = bins[Math.min(Math.floor((at - from) / step), count - 1)];
      bin.all++;
      bin[warns ? "warnings" : "normal"]++;
    }
  }
  return {from, step, oldest, bins, most: Math.max(...bins.map((b) => b.all)), ticks: []};
}

/** Whether an event is in the range: also one after its end, if that is the end of the timeline, as a clock is ahead. */
export function during(r: TimeRange, t: Timeline, e: EventItem): boolean {
  const at = lastSeen(e);
  return at >= r.from && (at < r.to || r.to >= t.from + t.bins.length * t.step);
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
