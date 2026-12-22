import type {BlockTable, TableColumn, TableRow, Value} from "../model";

// What a rows table does with the rows it was given: order, search and names.
// Pure, so it is tested without a DOM.

export interface TableSort {
  column: string;
  desc: boolean;
}

/** The order the user chose (PanelMemory.sort), else the template's. */
export function tableSort(block: BlockTable, chosen: string | undefined): TableSort | undefined {
  if (chosen !== undefined) {
    return {column: chosen.replace(/^-/, ""), desc: chosen.startsWith("-")};
  }
  return block.defaultSort && {column: block.defaultSort.column, desc: block.defaultSort.desc === true};
}

const words = new Intl.Collator(undefined, {numeric: true, sensitivity: "base"});

/** Numbers by size, false before true, texts as words with their numbers read as numbers; mixed kinds by kind. */
function compare(a: string | number | boolean, b: string | number | boolean): number {
  if (typeof a === "string" && typeof b === "string") {
    return words.compare(a, b);
  }
  if (typeof a === typeof b) {
    return Number(a) - Number(b);
  }
  return typeof a < typeof b ? -1 : 1;
}

/** Whether any row has something to sort column index by. */
export function sortable(rows: readonly TableRow[], index: number): boolean {
  return rows.some((r) => (r.cells[index]?.sort ?? null) !== null);
}

/** The rows in order; those with nothing in the column last, whichever way it goes, and equal ones as they were given. */
export function sorted(rows: readonly TableRow[], index: number, desc: boolean): TableRow[] {
  return [...rows].sort((a, b) => {
    const x = a.cells[index]?.sort ?? null;
    const y = b.cells[index]?.sort ?? null;
    if (x === null || y === null) {
      return Number(x === null) - Number(y === null);
    }
    return desc ? compare(y, x) : compare(x, y);
  });
}

/** The text of a value, as the search reads it. */
export function valueText(v: Value): string {
  if (v.state && v.state !== "stale") {
    return "";
  }
  switch (v.t) {
    case "chips":
      return (v.items ?? []).map((i) => i.text).join(" ");
    case "labels":
      return (v.items ?? []).map((i) => `${i.key}=${i.value}`).join(" ");
    case "link":
      return `${v.text ?? ""} ${v.url ?? ""}`;
    case "progress":
    case "meter":
    case "icon":
      return v.label ?? "";
    case "time":
      return v.at ?? "";
    case "image":
      return v.alt ?? "";
    case "secret":
      return v.key ?? "";
    case "sparkline":
      return "";
    default:
      return v.text ?? "";
  }
}

/** The rows that have every word of the search in some cell. */
export function searched(rows: TableRow[], search: string): TableRow[] {
  const wanted = search.toLowerCase().split(/\s+/).filter(Boolean);
  if (wanted.length === 0) {
    return rows;
  }
  return rows.filter((r) => {
    const text = r.cells.map(valueText).join("\n").toLowerCase();
    return wanted.every((w) => text.includes(w));
  });
}

/**
 * What a selected row is remembered by, next to its key. Without a rowKey the
 * keys are positions, and after an update another row may stand at one: it
 * must not be selected in the first one's place.
 */
export function rowIdentity(rows: readonly TableRow[]): (row: TableRow) => string {
  const positions = rows.every((r, i) => r.k === String(i));
  return positions ? (row) => row.cells.map(valueText).join("\n") : () => "";
}

/** How many rows the host left out. */
export const missingRows = (block: BlockTable): number => Math.max(0, (block.total ?? 0) - (block.rows?.length ?? 0));

const WIDTHS = {xs: 64, s: 96, m: 160, l: 256, xl: 384};

/** A column's width in px; undefined for auto. */
export const columnWidth = (c: TableColumn): number | undefined => (c.width && c.width !== "auto" ? WIDTHS[c.width] : undefined);
