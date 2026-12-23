import {CellState, type Cell} from "../../../../gen/klados/v1/realtime_pb";
import {cellJson, cellState, cellText, cellTimeMs, cellValue} from "$lib/realtime/cells";
import type {Ref, TableColumn, Tone, Value} from "../model";
import {formatDuration, isWebUrl} from "../values/format";
import {numberText, parseQuantity, quantityText} from "./numbers";

type Spec = NonNullable<TableColumn["cell"]>;
type Unit = "cpu" | "bytes" | "count" | "auto";
const UNITS = new Set<string>(["cpu", "bytes", "count", "auto"]);

const TONES = new Set<unknown>(["neutral", "ok", "warn", "error", "info"]);

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);

function isEmpty(v: unknown): boolean {
  return v === undefined || v === null || v === "" || (Array.isArray(v) && v.length === 0) || (isObject(v) && Object.keys(v).length === 0);
}

/** An instant as the model writes them: numbers are seconds. */
function instant(cell: Cell | undefined): string | undefined {
  const v = cellValue(cell);
  const ms = typeof v === "number" ? v * 1000 : cellTimeMs(cell);
  return ms === undefined || Number.isNaN(new Date(ms).getTime()) ? undefined : new Date(ms).toISOString();
}

const GO_UNITS: Record<string, number> = {ns: 1e-9, us: 1e-6, "µs": 1e-6, ms: 1e-3, s: 1, m: 60, h: 3600};

/** Seconds of a number of seconds or a Go duration. */
export function seconds(v: unknown): number | undefined {
  if (typeof v === "number") {
    return v;
  }
  if (typeof v !== "string" || !/^[+-]?(\d+(\.\d*)?(ns|us|µs|ms|s|m|h))+$/.test(v)) {
    return undefined;
  }
  const total = [...v.matchAll(/([\d.]+)(ns|us|µs|ms|s|m|h)/g)].reduce((sum, [, n, unit]) => sum + Number(n) * GO_UNITS[unit], 0);
  return v.startsWith("-") ? -total : total;
}

/**
 * A view table's cell as a value of the model: what the host would have sent
 * had it computed the row (PLUGIN_UI.md 4.6.1, "What a view table's column
 * carries"). cell gives the row's Cell of a view column id. Undefined draws
 * nothing.
 */
export function columnValue(spec: Spec, cell: (id: string) => Cell | undefined): Value | undefined {
  const parts = spec.parts as Record<string, string>;
  const options = spec.options as Record<string, unknown> & {empty?: string; tone?: Tone; copy?: boolean};
  const part = (name: string) => (parts[name] === undefined ? undefined : cell(parts[name]));
  const read = (name: string) => cellValue(part(name));

  if (parts.when !== undefined && read("when") === false) {
    return undefined;
  }
  const {t} = spec;
  const main = "main" in spec && spec.main !== undefined ? part(spec.main) : undefined;
  switch (cellState(main)) {
    case CellState.PENDING:
      return {t, state: "pending"};
    case CellState.ERROR:
      return {t, state: "error", error: "The expression failed for this object"};
    case CellState.UNAVAILABLE:
      return {t, state: "unavailable", error: "This column is not computed now"};
    default:
  }
  const raw = cellValue(main);
  const empty: Value = {t, state: "empty", empty: options.empty ?? "—"};
  const bare = t === "icon" || t === "image" || t === "sparkline";
  if (!bare && isEmpty(raw)) {
    return empty;
  }
  const wrong = (what: string): Value => ({t, state: "error", error: `${JSON.stringify(raw)?.slice(0, 60)} is not ${what}`});

  const tone = TONES.has(read("tone")) ? (read("tone") as Tone) : options.tone;
  const base = {
    ...(tone && {tone}),
    ...(isEmpty(read("tooltip")) ? {} : {tooltip: cellText(part("tooltip"))}),
  };
  /** A text the host would have written, with the copy button that copies it. */
  const textual = (text: string) => ({text, ...(options.copy && {copy: text})});
  const text = (name: string) => (parts[name] === undefined ? (options[name] as string | undefined) : cellText(part(name)) || undefined);

  switch (spec.t) {
    case "text":
      return {t: "text", ...base, ...textual(typeof raw === "number" ? numberText(raw) : listText(raw, main)), mono: spec.options.mono, maxLines: spec.options.maxLines};
    case "badge":
      return {t: "badge", ...base, ...textual(listText(raw, main)), variant: spec.options.variant};
    case "bool":
      return {t: "bool", ...base, value: raw === true, ...textual((spec.options.labels ?? ["Yes", "No"])[raw === true ? 0 : 1])};
    case "time": {
      const at = instant(main);
      const format = (spec.options.format ?? read("format")) as "relative";
      return at ? {t: "time", ...base, at, format, ...(options.copy && {copy: at})} : wrong("a time");
    }
    case "duration": {
      const {precision} = spec.options;
      if (spec.main === "duration") {
        const s = seconds(raw);
        return s === undefined ? wrong("a duration") : {t: "duration", ...base, seconds: s, ...textual(formatDuration(s, precision)), precision};
      }
      const at = instant(main);
      return at ? {t: "duration", ...base, [spec.main]: at, precision} : wrong("a time");
    }
    case "number": {
      if (typeof raw !== "number") {
        return wrong("a number");
      }
      const format = (spec.options.format ?? read("format")) as Parameters<typeof numberText>[1];
      const unit = text("unit");
      const n = numberText(raw, format, spec.options.precision);
      return {t: "number", ...base, value: raw, ...textual(unit ? `${n} ${unit}` : n)};
    }
    case "quantity": {
      const q = parseQuantity(raw);
      if (!UNITS.has(text("unit") ?? "auto")) {
        return wrong(`shown in ${text("unit")}: a unit is cpu, bytes, count or auto`);
      }
      return q ? {t: "quantity", ...base, value: q.value, raw: String(raw), ...textual(quantityText(q, text("unit") as Unit, text("base") as typeof spec.options.base))} : wrong("a quantity");
    }
    case "progress": {
      const label = text("label");
      const indeterminate = read("indeterminate") === true;
      if (spec.main === "timeRange.end") {
        const start = instant(part("timeRange.start"));
        const end = instant(main);
        return start && end ? {t: "progress", ...base, timeRange: {start, end}, label, indeterminate} : wrong("a time");
      }
      const value = parseQuantity(raw)?.value;
      const max = spec.main === "value" ? parseQuantity(read("max"))?.value : 1;
      return value === undefined || max === undefined
        ? wrong("a number")
        : {t: "progress", ...base, fraction: max > 0 ? Math.min(1, Math.max(0, value / max)) : 0, label, indeterminate};
    }
    case "meter": {
      const {thresholds, markers} = spec.options;
      const unit = text("unit") as Unit;
      const value = parseQuantity(raw);
      const max = parseQuantity(read("meter.max"));
      if (!value || !max || !UNITS.has(unit ?? "auto")) {
        return isEmpty(read("meter.max")) ? empty : wrong("a number");
      }
      const min = parseQuantity(read("meter.min"))?.value ?? 0;
      const fraction = (v: number) => (max.value > min ? Math.min(1, Math.max(0, (v - min) / (max.value - min))) : 0);
      return {
        t: "meter",
        ...base,
        value: value.value,
        min,
        max: max.value,
        fraction: fraction(value.value),
        label: text("label") ?? `${quantityText(value, unit)} / ${quantityText(max, unit)}`,
        thresholds,
        markers: markers?.flatMap((m, i) => {
          const at = parseQuantity(read(`markers.${i}.at`));
          return at ? [{at: fraction(at.value), label: m.label}] : [];
        }),
      };
    }
    case "ref": {
      const ref = refOf(raw);
      return ref ? {t: "ref", ...base, ref, text: ref.text ?? ref.name, showKind: spec.options.showKind} : wrong("a reference");
    }
    case "link": {
      const url = String(raw);
      return {t: "link", ...base, url, text: text("text"), safe: isWebUrl(url), ...(options.copy && {copy: url})};
    }
    case "chips": {
      const all = (Array.isArray(raw) ? raw : [raw]).map((item) => {
        const ref = refOf(item);
        return ref ? {text: ref.text ?? ref.name, ref} : {text: typeof item === "object" ? JSON.stringify(item) : String(item)};
      });
      const max = spec.options.max ?? 20;
      return {t: "chips", ...base, items: all.slice(0, max), more: Math.max(0, all.length - max) || undefined, variant: spec.options.variant};
    }
    case "labels": {
      if (!isObject(raw)) {
        return wrong("a map");
      }
      const all = Object.entries(raw).map(([key, value]) => ({key, value: String(value)}));
      const {max = 20, filterLink, gvr} = spec.options;
      return {t: "labels", ...base, items: all.slice(0, max), more: Math.max(0, all.length - max) || undefined, filterLink, gvr};
    }
    case "secret":
      return {t: "secret", ...base, key: String(raw), name: text("secret.name"), namespace: text("secret.namespace"), decode: spec.options.decode};
    case "icon":
      return {t: "icon", ...base, icon: spec.options.icon, label: text("label")};
    case "image":
      return {t: "image", ...base, src: spec.options.src, alt: text("alt"), size: spec.options.size};
    case "sparkline": {
      const points = cellJson(part("sparkline.points"));
      return {
        t: "sparkline",
        ...base,
        usage: spec.options.usage,
        unit: spec.options.unit as Unit,
        points: Array.isArray(points) ? points.filter((p) => typeof p === "number") : undefined,
      };
    }
    default:
      return undefined;
  }
}

function listText(raw: unknown, cell: Cell | undefined): string {
  return Array.isArray(raw) ? raw.map((v) => (typeof v === "object" ? JSON.stringify(v) : String(v))).join(", ") : cellText(cell);
}

function refOf(v: unknown): Ref | undefined {
  return isObject(v) && typeof v.name === "string" && v.name !== "" ? (v as unknown as Ref) : undefined;
}
