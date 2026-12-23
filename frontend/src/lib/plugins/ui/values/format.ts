import {formatAge} from "$lib/utils/age";

// The renderer's own formatting (PLUGIN_UI.md 2.3): relative time from a
// timestamp, the elapsed part of a time range, and what follows from them.
// Everything else arrives formatted by the host.

const absoluteFmt = new Intl.DateTimeFormat(undefined, {dateStyle: "medium", timeStyle: "medium"});
const dateFmt = new Intl.DateTimeFormat(undefined, {dateStyle: "medium"});
const relativeFmt = new Intl.RelativeTimeFormat(undefined, {numeric: "always"});

export function absoluteTime(at: string): string {
  const t = Date.parse(at);
  return Number.isNaN(t) ? at : absoluteFmt.format(t);
}

export function dateOnly(at: string): string {
  const t = Date.parse(at);
  return Number.isNaN(t) ? at : dateFmt.format(t);
}

/** "3d" in tables, "3d ago" elsewhere, "in 3d" for the future. */
export function relativeTime(at: string, now: number, table = false): string {
  const text = formatAge(at, now, true);
  if (table || text.startsWith("in ") || Number.isNaN(Date.parse(at))) {
    return text;
  }
  return `${text} ago`;
}

const UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
  ["day", 86_400],
  ["hour", 3600],
  ["minute", 60],
  ["second", 1],
];

/** The accessible name of a relative time, in full words: "3 days ago", "in 29 days". */
export function relativeWords(at: string, now: number): string {
  const t = Date.parse(at);
  if (Number.isNaN(t)) {
    return at;
  }
  const seconds = (t - now) / 1000;
  const abs = Math.abs(seconds);
  const [unit, size] = UNITS.find(([, s]) => abs >= s) ?? ["second", 1];
  const n = Math.floor(abs / size);
  return relativeFmt.format(seconds < 0 ? -n : n, unit);
}

/** The elapsed fraction of [start, end] at now, clamped to 0..1. */
export function elapsedFraction(start: string, end: string, now: number): number {
  const s = Date.parse(start);
  const e = Date.parse(end);
  if (Number.isNaN(s) || Number.isNaN(e) || e <= s) {
    return now >= e ? 1 : 0;
  }
  return Math.min(1, Math.max(0, (now - s) / (e - s)));
}

const SPANS: [string, number][] = [
  ["d", 86_400],
  ["h", 3600],
  ["m", 60],
  ["s", 1],
];

/** "2h30m" with at most `precision` units, largest first. */
export function formatDuration(seconds: number, precision = 2): string {
  let rest = Math.max(0, Math.floor(seconds));
  const parts: string[] = [];
  for (const [unit, size] of SPANS) {
    if (parts.length === precision) {
      break;
    }
    const n = Math.floor(rest / size);
    if (n > 0 || (parts.length > 0 && rest > 0)) {
      parts.push(`${n}${unit}`);
      rest -= n * size;
    }
  }
  return parts.length ? parts.join("") : "0s";
}

/** Seconds of a live duration: since a time (counting up) or until one (counting down, floored at 0). */
export function liveSeconds(since: string | undefined, until: string | undefined, now: number): number | undefined {
  if (since) {
    const t = Date.parse(since);
    return Number.isNaN(t) ? undefined : (now - t) / 1000;
  }
  if (until) {
    const t = Date.parse(until);
    return Number.isNaN(t) ? undefined : Math.max(0, (t - now) / 1000);
  }
  return undefined;
}

export function percent(fraction: number): number {
  return Math.round(Math.min(1, Math.max(0, fraction)) * 100);
}

const BINARY = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
const numberFmt = new Intl.NumberFormat(undefined, {maximumFractionDigits: 1});

/** A number in base units (cores, bytes) as the list's usage columns read it. */
export function formatUnit(v: number, unit: "cpu" | "bytes" | "count" | "auto" = "auto"): string {
  if (unit === "cpu") {
    return v < 1 ? `${Math.round(v * 1000)}m` : `${numberFmt.format(v)} cores`;
  }
  if (unit === "bytes") {
    let i = 0;
    let n = v;
    while (Math.abs(n) >= 1024 && i < BINARY.length - 1) {
      n /= 1024;
      i++;
    }
    return `${numberFmt.format(n)} ${BINARY[i]}`;
  }
  return numberFmt.format(v);
}

/** A URL as host and path, the default text of a link. */
export function hostPath(url: string): string {
  try {
    const u = new URL(url);
    return u.host + (u.pathname === "/" ? "" : u.pathname);
  } catch {
    return url;
  }
}

export function isWebUrl(url: string): boolean {
  return /^https?:\/\//i.test(url);
}

const utf8 = new TextDecoder("utf-8", {fatal: true});
const lenient = new TextDecoder("utf-8");

/** A Secret value for display: text when asked or when it is valid UTF-8, else a hex preview. */
export interface SecretText {
  text: string;
  isText: boolean;
  /** Of the value itself. */
  bytes: number;
}

export function decodeSecretValue(b64: string, decode: "text" | "hex" | "auto" = "auto"): SecretText {
  let bytes: Uint8Array;
  try {
    bytes = Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
  } catch {
    return {text: "(not base64)", isText: false, bytes: 0};
  }
  if (decode === "text") {
    return {text: lenient.decode(bytes), isText: true, bytes: bytes.length};
  }
  if (decode === "auto") {
    try {
      return {text: utf8.decode(bytes), isText: true, bytes: bytes.length};
    } catch {
      // Not UTF-8: a hex preview.
    }
  }
  const hex = Array.from(bytes.subarray(0, 32), (b) => b.toString(16).padStart(2, "0")).join(" ");
  return {text: bytes.length > 32 ? `${hex} …` : hex, isText: false, bytes: bytes.length};
}

/** How much of a revealed value is drawn (SecretChars and SecretLines in internal/ui/panelview). */
const SECRET_CHARS = 64 << 10;
const SECRET_LINES = 1000;

/** What to draw of a value, and a note when that is not all of it. */
export function secretStart({text, isText, bytes}: SecretText): {text: string; note?: string} {
  const size = `${bytes.toLocaleString("en")} ${bytes === 1 ? "byte" : "bytes"}`;
  if (!isText) {
    return bytes ? {text, note: `Not text, ${size}. Copy gives its base64`} : {text};
  }
  let end = Math.min(text.length, SECRET_CHARS);
  for (let at = -1, lines = 0; lines < SECRET_LINES; lines++) {
    at = text.indexOf("\n", at + 1);
    if (at < 0) {
      break;
    }
    if (lines === SECRET_LINES - 1 && at < text.length - 1) {
      end = Math.min(end, at);
    }
  }
  return end < text.length ? {text: text.slice(0, end), note: `This is the beginning of ${size}. Copy gives all of it`} : {text};
}
