import type {TableColumn} from "../model";

const WIDTHS = {xs: 64, s: 96, m: 160, l: 256, xl: 384};
/** The least width of a column that has none, by its values. */
export const LEAST: Partial<Record<string, number>> = {text: 120, badge: 110, ref: 120, link: 120, chips: 140, labels: 160, progress: 190, meter: 220, sparkline: 120};

/** A column's width in px; undefined for auto. */
export const columnWidth = (c: TableColumn): number | undefined => (c.width && c.width !== "auto" ? WIDTHS[c.width] : undefined);

/** The width of a column of a virtualised table, which cannot size itself by its cells. */
export const viewColumnWidth = (c: TableColumn): number => columnWidth(c) ?? Math.max(LEAST[c.cell?.t ?? ""] ?? 72, 32 + 9 * c.label.length);

export const COLUMN_ALIGN = {start: "left", center: "center", end: "right"} as const;
