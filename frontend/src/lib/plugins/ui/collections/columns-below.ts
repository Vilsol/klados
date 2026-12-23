import type {Action, TableColumn, TableRow, Value} from "../model";
import {columnWidth} from "./column-width";
import {valueText} from "./rows";

// Which columns of a rows table have no room beside the others, in px.

interface Font {
  /** As in RowsTable: text-sm, font-mono, and text-xs of headers and chips. */
  css: () => string;
  /** The usual width of a character, for long texts and where nothing can be measured (tests). */
  char: number;
}

const style = (name: string) => getComputedStyle(document.documentElement).getPropertyValue(name);
const TEXT: Font = {css: () => `14px ${getComputedStyle(document.body).fontFamily}`, char: 7.4};
const MONO: Font = {css: () => `14px ${style("--font-mono") || "monospace"}`, char: 8.6};
const SMALL: Font = {css: () => `600 12px ${getComputedStyle(document.body).fontFamily}`, char: 6.9};
const PADDING = 16;
/** Of the padding behind the last cell, which nobody misses. */
const SLACK = 4;
/** A cell's most (RowsTable's max-width). */
export const MOST = 384;
/** How wide a text that wraps may ask to be; one of three lines or less asks for no more than those. */
const LINE = 240;
const LINES = 3;
/** What of a text is looked at. */
const LOOKED_AT = 2000;

/** The id that stands for the row's actions; no column has it. */
export const ACTIONS = "";

/** The least width at which a value can be read, and the one that it has by itself. */
interface Width {
  least: number;
  whole: number;
}

const canvas = typeof CanvasRenderingContext2D === "undefined" ? null : document.createElement("canvas").getContext("2d");
const fonts = new Map<Font, string>();

/** The width of a text on one line. A cell takes no more than MOST, so a longer one need not be exact. */
function measure(text: string, font: Font): number {
  if (!canvas || text.length > 80) {
    return text.length * font.char;
  }
  const css = fonts.get(font) ?? font.css();
  fonts.set(font, css);
  canvas.font = css;
  return Math.ceil(canvas.measureText(text).width);
}

const fixed = (n: number): Width => ({least: n, whole: n});
const widest = (all: Width[]): Width => ({least: Math.max(0, ...all.map((w) => w.least)), whole: Math.max(0, ...all.map((w) => w.whole))});

function wrapped(text: string, font: Font): Width {
  const seen = text.slice(0, LOOKED_AT);
  const word = seen.split(/\s+/).reduce((a, b) => (b.length > a.length ? b : a), "");
  const whole = measure(seen, font);
  return {least: Math.max(measure(word, font), Math.min(LINE, whole / LINES)), whole};
}

function flowing(items: string[]): Width {
  const each = widest(items.map((text) => wrapped(text, SMALL)));
  return {least: 14 + each.least, whole: items.reduce((sum, text) => sum + 18 + measure(text, SMALL), 0)};
}

function widthOf(v: Value | undefined): Width {
  if (!v || (v.state && v.state !== "stale")) {
    return fixed(10);
  }
  switch (v.t) {
    case "text": {
      const font = v.mono ? MONO : TEXT;
      return (v.maxLines ?? 1) === 1 ? fixed(measure(v.text ?? "", font)) : wrapped(v.text ?? "", font);
    }
    case "chips":
      return v.variant === "square" ? fixed(80) : flowing((v.items ?? []).map((i) => i.text ?? ""));
    case "labels":
      return flowing((v.items ?? []).map((i) => `${i.key}=${i.value}`));
    case "ref":
      return wrapped(v.text ?? v.ref?.name ?? "", TEXT);
    case "badge":
      return fixed(14 + measure(valueText(v), SMALL));
    case "time":
      return fixed(80);
    case "meter":
      // A bar of 32 px at least, and its label.
      return {least: 40 + measure(valueText(v), SMALL), whole: 72 + measure(valueText(v), SMALL)};
    case "progress":
      return fixed(136 + measure(valueText(v), SMALL));
    case "sparkline":
      return fixed(120);
    default:
      return fixed(measure(valueText(v), TEXT));
  }
}

const widthOfActions = (list: readonly Action[] = []): Width =>
  fixed(list.slice(0, 2).reduce((sum, a) => sum + 28 + measure(a.label, SMALL), list.length > 2 ? 32 : 0));

export interface Room {
  /** Ids of the columns, and ACTIONS, in the order in which a row shows them. */
  beside: string[];
  below: string[];
  /** Widths of those beside each other, as shares. */
  shares: number[];
}

/**
 * What a row has beside each other in a box of that width, and what below: the
 * column that would be the widest goes first, never the first one. taken is the
 * width of other cells. An unknown width (0) has room for all.
 */
export function roomFor(columns: readonly {column: TableColumn; index: number}[], rows: readonly TableRow[], box: number, taken: number, actions: boolean): Room {
  const all = columns.map(({column, index}) => {
    const {least, whole} = widest([fixed(14 + measure(column.label, SMALL)), ...(box > 0 ? rows.map((r) => widthOf(r.cells[index])) : [])]);
    return {id: column.id, least: Math.min(columnWidth(column) ?? MOST, PADDING + least), whole};
  });
  if (actions) {
    const {least, whole} = widest(rows.map((r) => widthOfActions(r.actions)));
    all.push({id: ACTIONS, least: PADDING + least, whole});
  }
  const beside = new Set(all);
  let total = all.reduce((sum, {least}) => sum + least, taken);
  while (box > 0 && total > box + SLACK && beside.size > 1) {
    const next = [...beside].slice(1).reduce((a, b) => (b.whole > a.whole ? b : a));
    beside.delete(next);
    total -= next.least;
  }
  return {beside: [...beside].map((c) => c.id), below: all.filter((c) => !beside.has(c)).map((c) => c.id), shares: [...beside].map((c) => Math.round(c.least))};
}
