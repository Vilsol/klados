import type {TimeSeries} from "./types";

type Column = (number | null)[];

/**
 * The series as uPlot's columns: the timestamps of all of them, then each
 * one's values, null where it has no sample. Samples on a regular grid (a
 * Prometheus range) also get a null for the ones missing from every series,
 * so that the line breaks there instead of bridging the gap.
 */
export function toColumnar(series: TimeSeries[]): [number[], ...Column[]] {
  const times = [...new Set(series.flatMap((s) => (s.points ?? []).map((p) => p.t)))].sort((a, b) => a - b);
  const steps = times.slice(1).map((t, i) => t - times[i]);
  const step = steps.reduce((a, b) => Math.min(a, b), Number.POSITIVE_INFINITY);
  if (steps.every((d) => d % step === 0)) {
    for (const [i, d] of steps.entries()) {
      if (d > step) {
        times.push(times[i] + step);
      }
    }
    times.sort((a, b) => a - b);
  }
  return [
    times,
    ...series.map((s) => {
      const values = new Map((s.points ?? []).map((p) => [p.t, p.v]));
      return times.map((t) => values.get(t) ?? null);
    }),
  ];
}
