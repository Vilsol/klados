import type {Action, TableColumn, TableRow, Value} from "../model";
import {columnWidth, LEAST} from "./column-width";
import {valueText} from "./rows";

// Which columns of a rows table have no room beside the others. The widths are
// estimates, in px, a little too wide: a column that goes below its row for
// nothing can be read, one behind the edge cannot.

const CHAR = 7.4;
const MONO = 8.6;
const SMALL = 6.9;
const PADDING = 16;
/** A cell's most (RowsTable's max-width). */
export const MOST = 384;
/** The least of a text that wraps: a few words a line. */
const LINE = 240;
const CHIP = 160;
/** What of a text is looked at. */
const LOOKED_AT = 2000;

/** The id that stands for the row's actions; no column has it. */
export const ACTIONS = "";

function wrapped(text: string, char: number, line: number): number {
  const seen = text.slice(0, LOOKED_AT);
  const word = Math.max(0, ...seen.split(/\s+/).map((w) => w.length));
  return Math.min(seen.length * char, Math.max(word * char, line));
}

function need(v: Value | undefined): number {
  if (!v || (v.state && v.state !== "stale")) {
    return CHAR;
  }
  switch (v.t) {
    case "text": {
      const char = v.mono ? MONO : CHAR;
      return (v.maxLines ?? 1) === 1 ? (v.text ?? "").length * char : wrapped(v.text ?? "", char, LINE);
    }
    case "chips":
      return v.variant === "square" ? CHIP : Math.max(0, ...(v.items ?? []).map((i) => 14 + wrapped(i.text ?? "", SMALL, CHIP)));
    case "labels":
      return Math.max(0, ...(v.items ?? []).map((i) => 14 + wrapped(`${i.key}=${i.value}`, SMALL, CHIP)));
    case "ref":
      return wrapped(v.text ?? v.ref?.name ?? "", CHAR, CHIP);
    case "badge":
      return 14 + valueText(v).length * SMALL;
    case "time":
      return 80;
    default:
      return LEAST[v.t] ?? valueText(v).length * CHAR;
  }
}

const needOfActions = (list: readonly Action[] = []): number =>
  list.slice(0, 2).reduce((sum, a) => sum + 28 + a.label.length * SMALL, list.length > 2 ? 32 : 0);

export interface Room {
  /** Ids of the columns, and ACTIONS, in the order in which a row shows them. */
  beside: string[];
  below: string[];
  /** Widths of those beside each other, as shares. */
  shares: number[];
}

/**
 * What a row has beside each other in a box of that width, and what below: the
 * widest go first, never the first column. fixed is taken by other cells. An
 * unknown width (0) has room for all.
 */
export function roomFor(columns: readonly {column: TableColumn; index: number}[], rows: readonly TableRow[], box: number, fixed: number, actions: boolean): Room {
  const all = columns.map(({column, index}) => ({
    id: column.id,
    n: Math.min(columnWidth(column) ?? MOST, PADDING + Math.max(18 + column.label.length * SMALL, ...(box > 0 ? rows.map((r) => need(r.cells[index])) : []))),
  }));
  if (actions) {
    all.push({id: ACTIONS, n: PADDING + Math.max(0, ...rows.map((r) => needOfActions(r.actions)))});
  }
  const beside = new Set(all);
  let total = all.reduce((sum, {n}) => sum + n, fixed);
  while (box > 0 && total > box && beside.size > 1) {
    const widest = [...beside].slice(1).reduce((a, b) => (b.n > a.n ? b : a));
    beside.delete(widest);
    total -= widest.n;
  }
  return {beside: [...beside].map((c) => c.id), below: all.filter((c) => !beside.has(c)).map((c) => c.id), shares: [...beside].map((c) => Math.round(c.n))};
}
