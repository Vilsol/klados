// What a list row already knows about an object, shown by the drawer or the
// detail page until the object watch delivers the object itself.

import type {Cell} from "../../gen/klados/v1/realtime_pb";
import type {ViewColumn} from "./view-columns.svelte";

export interface PreviewCell {
  column: ViewColumn;
  cell: Cell | undefined;
  /** The Name column's `Name:health` input. */
  health?: Cell;
}

export interface RowPreview {
  /** Empty when the object was opened from a link and no row was seen. */
  uid: string;
  namespace: string;
  name: string;
  /** The visible, non-plugin columns of the row, in list order. */
  cells: PreviewCell[];
}

export interface HandedOff {
  preview: RowPreview;
  /** performance.now() of the click that handed it over. */
  at: number;
}

export function linkPreview(namespace: string, name: string): RowPreview {
  return {uid: "", namespace, name, cells: []};
}

export function previewKey(context: string, gvr: string, namespace: string, name: string): string {
  return JSON.stringify([context, gvr, namespace, name]);
}

let slot: (HandedOff & {key: string}) | undefined;

/** Leaves preview for the next page that takes key; replaces any earlier handoff. */
export function handOffPreview(key: string, preview: RowPreview): void {
  slot = {key, preview, at: performance.now()};
}

/** The preview handed off for key, once; a handoff for another key is dropped. */
export function takePreview(key: string): HandedOff | undefined {
  const s = slot;
  slot = undefined;
  return s?.key === key ? {preview: s.preview, at: s.at} : undefined;
}
