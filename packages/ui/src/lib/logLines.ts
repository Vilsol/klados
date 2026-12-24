/** A line of a log. */
export interface LogLine {
  text: string
  /** When it was written, "" if the log does not say. Of lines that are put in by time all are written the same way. */
  time: string
  /** Whose line it is, if the log is of several. */
  source?: unknown
  /** A remark of klados' own. */
  note?: boolean
}

const TIME = /^(\d{4}-\d{2}-\d{2}T[\d:.]+(?:Z|[+-]\d{2}:\d{2})) /

/** A line as the kubelet writes it, with its time or without. */
export function parseLogLine(raw: string): LogLine {
  const time = TIME.exec(raw)?.[1] ?? ''
  return { time, text: time ? raw.slice(time.length + 1) : raw }
}

/** Where lines go: behind all others, before them, or among them by time. */
export type LogPlace = 'end' | 'start' | 'time'

/**
 * all with more lines, and how many of the oldest were dropped of it: beyond keep it is a
 * tenth at once, as every removal moves all that follow. The arrays are not changed.
 */
export function putLines(all: LogLine[], place: LogPlace, lines: LogLine[], keep: number, incomplete = false): { lines: LogLine[]; dropped: number } {
  let next = place === 'time' ? merged(all, lines, incomplete) : place === 'start' ? [...lines, ...all] : [...all, ...lines]
  let dropped = 0
  if (next.length > keep) {
    dropped = next.length - Math.floor(keep * 0.9)
    next = next.slice(dropped)
  }
  return { lines: next, dropped }
}

/**
 * Puts lines, which are in the order of their times, each behind the last one of its time or before it.
 * One without a time stays with the one before. What is older than a log whose first lines were dropped is left out.
 */
function merged(all: LogLine[], lines: LogLine[], incomplete: boolean): LogLine[] {
  const oldest = incomplete ? (all.find((l) => l.time)?.time ?? '') : ''
  const more = oldest ? lines.filter((l) => l.time >= oldest) : lines
  let from = all.length
  for (let i = from - 1; i >= 0 && more.length > 0; i--) {
    if (all[i].time > more[0].time) from = i
    else if (all[i].time) break
  }
  const out = all.slice(0, from)
  let i = from
  for (const line of more) {
    while (i < all.length && all[i].time <= line.time) out.push(all[i++])
    out.push(line)
  }
  for (; i < all.length; i++) out.push(all[i])
  return out
}
