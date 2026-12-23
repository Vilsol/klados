import type {Tick} from "./unit";

// Times are seconds since 1970, shown by the clock of the user.

const DAY = 86_400;
const STEPS = [1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 10_800, 21_600, 43_200];
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

const two = (n: number) => String(n).padStart(2, "0");
const date = (d: Date) => `${d.getDate()} ${MONTHS[d.getMonth()]}`;
const minutes = (d: Date) => `${two(d.getHours())}:${two(d.getMinutes())}`;
const seconds = (d: Date) => `${minutes(d)}:${two(d.getSeconds())}`;
const at = (t: number) => new Date(t * 1000);

/** With the date if the chart shows more than one. */
export function clock(t: number, from: number, to: number): string {
  const d = at(t);
  return at(from).toDateString() === at(to).toDateString() ? seconds(d) : `${date(d)}, ${minutes(d)}`;
}

export const full = (t: number): string => `${date(at(t))}, ${seconds(at(t))}`;

/** At most n round times. The first one of a day has its date. */
export function timeTicks(from: number, to: number, n: number): Tick[] {
  const raw = (to - from) / Math.max(n, 1);
  if (!(raw > 0 && Number.isFinite(raw))) {
    return [];
  }
  const step = STEPS.find((s) => s >= raw);
  const days = step ? 0 : ([1, 2, 7, 14, 28].find((d) => d >= raw / DAY) ?? Math.ceil(raw / DAY));
  const first = at(from);
  const [y, m, d] = [first.getFullYear(), first.getMonth(), first.getDate()];
  const out: Tick[] = [];
  const midnight = new Date(y, m, d).getTime() / 1000;
  // By the clock, so that the hours are round on the days it is changed, too.
  for (let i = step ? Math.max(0, Math.floor((from - midnight) / step) - Math.ceil(3600 / step)) : 0; ; i++) {
    const when = step ? new Date(y, m, d, 0, 0, i * step) : new Date(y, m, d + i * days);
    const t = when.getTime() / 1000;
    if (t > to) {
      return out;
    }
    if (t >= from && t > (out.at(-1)?.at ?? Number.NEGATIVE_INFINITY)) {
      const newDay = when.getHours() === 0 && when.getMinutes() === 0 && when.getSeconds() === 0;
      const time = (step ?? DAY) < 60 ? seconds : minutes;
      out.push({at: t, label: (newDay ? date : time)(when)});
    }
  }
}
