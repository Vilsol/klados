// What the user has put into an input (a draft), and its value for the host
// (PLUGIN_UI.md 4.8.4). A draft keeps the user's own text, readable or not; the
// value is what it reads as, and undefined when it does not read.
import type {Input} from "../model";
import {compareDuration, type Duration, parseDuration} from "./duration";
import {formatProblem} from "./formats";
import {compareQuantity, joinQuantity, parseQuantity, type Quantity, type QuantityUnit, splitQuantity} from "./quantity";

export interface ObjectRef {
  gvr?: string;
  namespace?: string;
  name: string;
}
export interface QuantityDraft {
  n: string;
  unit: string;
}
/** Local date and time, or UTC's date for a dateOnly input. bad: the control holds something incomplete. */
export interface DatetimeDraft {
  date: string;
  time: string;
  bad?: boolean;
}
/** id is stable while the row exists, so that removing one never moves the caret of another. */
export interface PairDraft {
  id: number;
  key: string;
  value: string;
}
export interface ItemDraft {
  id: number;
  value: string;
}
export interface FileDraft {
  name: string;
  size: number;
  content: string;
}
export type Draft =
  | string
  | boolean
  | string[]
  | QuantityDraft
  | DatetimeDraft
  | PairDraft[]
  | ItemDraft[]
  | ObjectRef[]
  | FileDraft
  | null;

export interface Problem {
  message: string;
  /** The part to focus and mark: a row's control, as `<row id>-key` or `<row id>-value`. */
  at?: string;
  /** Shown at once, without waiting for the user to leave the field: the choice was taken away. */
  gone?: boolean;
}

let rowSerial = 0;
export const nextRow = (): number => ++rowSerial;

const str = (v: unknown): string => (v === undefined || v === null ? "" : typeof v === "object" ? JSON.stringify(v) : String(v));
const list = (v: unknown): unknown[] => (Array.isArray(v) ? v : v === undefined || v === null || v === "" ? [] : [v]);
const isMap = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);

const pad = (n: number, width = 2) => String(n).padStart(width, "0");

function datetimeDraft(input: Input, value: unknown): DatetimeDraft {
  const at = new Date(str(value));
  if (Number.isNaN(at.getTime())) {
    return {date: "", time: ""};
  }
  if (input.dateOnly) {
    return {date: at.toISOString().slice(0, 10), time: ""};
  }
  const seconds = at.getSeconds() ? `:${pad(at.getSeconds())}` : "";
  return {
    date: `${pad(at.getFullYear(), 4)}-${pad(at.getMonth() + 1)}-${pad(at.getDate())}`,
    time: `${pad(at.getHours())}:${pad(at.getMinutes())}${seconds}`,
  };
}

function refs(value: unknown): ObjectRef[] {
  return list(value).filter((r): r is ObjectRef & Record<string, unknown> => isMap(r) && typeof r.name === "string" && r.name !== "");
}

export function toDraft(input: Input, value: unknown): Draft {
  switch (input.type) {
    case "toggle":
      return value === true;
    case "quantity": {
      const q = splitQuantity(str(value));
      return q.n === "" ? {n: "", unit: input.unit === "bytes" ? "Mi" : ""} : q;
    }
    case "datetime":
      return datetimeDraft(input, value);
    case "multiSelect":
      return list(value).map(str);
    case "namespacePicker":
      return input.multi ? list(value).map(str) : str(value);
    case "resourcePicker":
      return refs(value);
    case "keyValue":
      return isMap(value) ? Object.entries(value).map(([key, v]) => ({id: nextRow(), key, value: str(v)})) : [];
    case "stringList":
      return list(value).map((v) => ({id: nextRow(), value: str(v)}));
    case "file":
      return typeof value === "string" && value !== "" ? {name: "Current content", size: contentSize(input, value), content: value} : null;
    default:
      return str(value);
  }
}

function contentSize(input: Input, content: string): number {
  return input.as === "base64" ? Math.floor((content.replace(/=+$/, "").length * 3) / 4) : new TextEncoder().encode(content).length;
}

const pairs = (d: Draft) => (d as PairDraft[]).filter((r) => r.key !== "" || r.value !== "");
const items = (d: Draft) => (d as ItemDraft[]).filter((r) => r.value !== "");

export function isEmpty(input: Input, draft: Draft): boolean {
  switch (input.type) {
    case "toggle":
      return false;
    case "quantity":
      return (draft as QuantityDraft).n.trim() === "";
    case "datetime": {
      const d = draft as DatetimeDraft;
      return !(d.bad || d.date || d.time);
    }
    case "keyValue":
      return pairs(draft).length === 0;
    case "stringList":
      return items(draft).length === 0;
    case "file":
      return draft === null;
    case "number":
    case "duration":
      return (draft as string).trim() === "";
    default:
      return (draft as string | unknown[]).length === 0;
  }
}

const NUMBER = /^[+-]?(\d+(\.\d*)?|\.\d+)(e[+-]?\d+)?$/i;

export function parseNumber(text: string): number | undefined {
  const t = text.trim();
  const n = NUMBER.test(t) ? Number(t) : Number.NaN;
  return Number.isFinite(n) ? n : undefined;
}

const TIME_GAP = Symbol("gap");

/** The RFC 3339 value; TIME_GAP for a local time the clock skips. */
function datetimeValue(input: Input, d: DatetimeDraft): string | typeof TIME_GAP | undefined {
  if (d.bad || !d.date || !(d.time || input.dateOnly)) {
    return undefined;
  }
  const at = new Date(input.dateOnly ? `${d.date}T00:00:00Z` : `${d.date}T${d.time}`);
  if (Number.isNaN(at.getTime())) {
    return undefined;
  }
  if (!input.dateOnly && `${pad(at.getHours())}:${pad(at.getMinutes())}` !== d.time.slice(0, 5)) {
    return TIME_GAP;
  }
  return at.toISOString().replace(/\.\d+Z$/, "Z");
}

/**
 * The value of a draft: null for an empty number, quantity, duration, datetime,
 * file or single object, whose type has no empty value; undefined when the
 * draft does not read as its type.
 */
export function toValue(input: Input, draft: Draft): unknown {
  switch (input.type) {
    case "number":
      return isEmpty(input, draft) ? null : parseNumber(draft as string);
    case "quantity": {
      const d = draft as QuantityDraft;
      const text = joinQuantity(d.n, d.unit);
      return text === "" ? null : "problem" in parseQuantity(text, "any") ? undefined : text;
    }
    case "duration": {
      const text = (draft as string).trim();
      return text === "" ? null : "problem" in parseDuration(text) ? undefined : text;
    }
    case "datetime": {
      if (isEmpty(input, draft)) {
        return null;
      }
      const v = datetimeValue(input, draft as DatetimeDraft);
      return v === TIME_GAP ? undefined : v;
    }
    case "resourcePicker":
      return input.multi ? draft : ((draft as ObjectRef[])[0] ?? null);
    case "keyValue":
      return Object.fromEntries(pairs(draft).map((r) => [r.key, r.value]));
    case "stringList":
      return items(draft).map((r) => r.value);
    case "file":
      return (draft as FileDraft | null)?.content ?? null;
    default:
      return draft;
  }
}

/** Code points, as the host counts, not UTF-16 units. */
function longer(text: string, max: number): boolean {
  return text.length > max && (text.length > max * 2 || [...text].length > max);
}

const count = (n: number, one: string, many = `${one}s`) => `${n.toLocaleString("en-US")} ${n === 1 ? one : many}`;

function textProblem(input: Input, text: string): string | undefined {
  if (input.minLength !== undefined && !longer(text, input.minLength - 1)) {
    return `At least ${count(input.minLength, "character")}.`;
  }
  if (input.maxLength !== undefined && longer(text, input.maxLength)) {
    return `At most ${count(input.maxLength, "character")}.`;
  }
  return formatProblem(input.format, text);
}

function numberProblem(input: Input, text: string): string | undefined {
  const n = parseNumber(text);
  if (n === undefined) {
    return "Not a number.";
  }
  if (input.integer && !Number.isInteger(n)) {
    return "Must be a whole number.";
  }
  if (Number.isInteger(n) && !Number.isSafeInteger(n)) {
    return "Too large.";
  }
  if (typeof input.min === "number" && n < input.min) {
    return `Must be at least ${input.min}.`;
  }
  return typeof input.max === "number" && n > input.max ? `Must be at most ${input.max}.` : undefined;
}

/** Checks value against min and max; a bound that does not read is left to the host. */
function rangeProblem<T extends object>(
  input: Input,
  value: T,
  parse: (s: string) => T | {problem: string},
  compare: (a: T, b: T) => number,
): string | undefined {
  for (const [bound, sign, words] of [
    [input.min, -1, "at least"],
    [input.max, 1, "at most"],
  ] as const) {
    const b = bound === undefined ? undefined : parse(str(bound));
    if (b && !("problem" in b) && compare(value, b) === sign) {
      return `Must be ${words} ${str(bound)}.`;
    }
  }
  return undefined;
}

function datetimeProblem(input: Input, d: DatetimeDraft): string | undefined {
  const v = datetimeValue(input, d);
  if (v === TIME_GAP) {
    return "The clock skips this time on that day.";
  }
  if (v === undefined) {
    return d.date && !d.bad ? "Add the time." : d.time && !d.bad ? "Add the date." : "Not a complete date.";
  }
  const at = Date.parse(v);
  const words = (bound: unknown) =>
    input.dateOnly
      ? new Date(str(bound)).toLocaleDateString(undefined, {timeZone: "UTC", dateStyle: "medium"})
      : new Date(str(bound)).toLocaleString(undefined, {dateStyle: "medium", timeStyle: "short"});
  if (input.min !== undefined && at < Date.parse(str(input.min))) {
    return `Must not be before ${words(input.min)}.`;
  }
  return input.max !== undefined && at > Date.parse(str(input.max)) ? `Must not be after ${words(input.max)}.` : undefined;
}

function countProblem(input: Input, n: number): string | undefined {
  if (input.minItems !== undefined && n < input.minItems) {
    return `Choose at least ${input.minItems}.`;
  }
  return input.maxItems !== undefined && n > input.maxItems ? `Choose at most ${input.maxItems}.` : undefined;
}

/** The chosen values the options no longer have. */
export function missingChoices(input: Input, draft: Draft): string[] {
  if ((input.type !== "select" && input.type !== "multiSelect") || input.allowCustom || !input.options) {
    return [];
  }
  const known = new Set(input.options.map((o) => o.value));
  return (Array.isArray(draft) ? (draft as string[]) : [draft as string]).filter((v) => v !== "" && !known.has(v));
}

function pairsProblem(input: Input, draft: Draft): Problem | undefined {
  const rows = pairs(draft);
  if (rows.length > (input.maxEntries ?? 64)) {
    return {message: `At most ${count(input.maxEntries ?? 64, "entry", "entries")}.`};
  }
  const seen = new Set<string>();
  for (const r of rows) {
    if (r.key === "") {
      return {message: "Add the key.", at: `${r.id}-key`};
    }
    if (seen.has(r.key)) {
      return {message: `The key “${r.key}” is there twice.`, at: `${r.id}-key`};
    }
    seen.add(r.key);
    const key = formatProblem(input.keyFormat, r.key);
    if (key) {
      return {message: `Key “${r.key}”: ${key}`, at: `${r.id}-key`};
    }
    const value = formatProblem(input.valueFormat, r.value);
    if (value) {
      return {message: `Value of “${r.key}”: ${value}`, at: `${r.id}-value`};
    }
  }
  return undefined;
}

function itemsProblem(input: Input, draft: Draft): Problem | undefined {
  const rows = items(draft);
  if (rows.length > (input.maxItems ?? 64)) {
    return {message: `At most ${count(input.maxItems ?? 64, "item")}.`};
  }
  for (const r of rows) {
    const p = formatProblem(input.itemFormat, r.value);
    if (p) {
      return {message: input.sensitive ? p : `“${r.value}”: ${p}`, at: `${r.id}-value`};
    }
  }
  return undefined;
}

/**
 * What the renderer can tell is wrong with a draft, for quick feedback. It only
 * reports what the host would refuse too; pattern and validate are the host's.
 */
export function draftProblem(input: Input, draft: Draft): Problem | undefined {
  if (isEmpty(input, draft)) {
    return input.required ? {message: "This field is required."} : undefined;
  }
  const say = (message: string | undefined): Problem | undefined => (message ? {message} : undefined);
  switch (input.type) {
    case "text":
    case "textarea":
    case "code":
      return say(textProblem(input, draft as string));
    case "number":
      return say(numberProblem(input, draft as string));
    case "quantity": {
      const d = draft as QuantityDraft;
      const q = parseQuantity(joinQuantity(d.n, d.unit), (input.unit ?? "any") as QuantityUnit);
      return say("problem" in q ? q.problem : rangeProblem<Quantity>(input, q, (s) => parseQuantity(s, "any"), compareQuantity));
    }
    case "duration": {
      const d = parseDuration(draft as string);
      return say("problem" in d ? d.problem : rangeProblem<Duration>(input, d, parseDuration, compareDuration));
    }
    case "datetime":
      return say(datetimeProblem(input, draft as DatetimeDraft));
    case "select":
    case "multiSelect": {
      const missing = missingChoices(input, draft);
      if (missing.length > 0) {
        const names = missing.map((v) => `“${v}”`).join(", ");
        return {message: `${names} ${missing.length === 1 ? "is" : "are"} no longer available. Choose again.`, gone: true};
      }
      return Array.isArray(draft) ? say(countProblem(input, draft.length)) : undefined;
    }
    case "keyValue":
      return pairsProblem(input, draft);
    case "stringList":
      return itemsProblem(input, draft);
    default:
      return undefined;
  }
}
