// The client half of the WindowState contract (proto/klados/v1/realtime.proto,
// WindowState and Window): the per-view row cache, forgets, query revisions
// and the scroll correction for anchored windows. Not reactive; ViewStore
// wraps it in runes. The contract test runs it against the real Go Session.

import type {Row, WindowState} from "../../gen/klados/v1/realtime_pb";

export interface ApplyResult {
  /** False when the state was for an older query revision and was dropped. */
  applied: boolean;
  /**
   * Rows the anchor row moved by: add `scrollRows × rowHeight` to scrollTop to
   * keep it in place on screen. 0 when unanchored or the anchor was not shown.
   */
  scrollRows: number;
  /** Row ids the state referenced but the cache lacks: a protocol violation. */
  missing: number[];
}

export class WindowModel {
  queryRev = 0;
  total = 0;
  offset = 0;
  rowIds: number[] = [];
  /** The row cache, keyed by row id. */
  readonly rows = new Map<number, Row>();

  /** A new Session: everything cached belongs to the old one. */
  reset(): void {
    this.queryRev = 0;
    this.total = 0;
    this.offset = 0;
    this.rowIds = [];
    this.rows.clear();
  }

  /** The row at absolute index, or undefined when it is outside the window. */
  rowAt(index: number): Row | undefined {
    const id = this.rowIds[index - this.offset];
    return id === undefined ? undefined : this.rows.get(id);
  }

  apply(state: WindowState): ApplyResult {
    if (state.queryRev < this.queryRev) {
      return {applied: false, scrollRows: 0, missing: []};
    }
    let scrollRows = 0;
    if (state.queryRev > this.queryRev) {
      this.rows.clear();
    } else if (state.anchorRowId !== 0) {
      const before = this.rowIds.indexOf(state.anchorRowId);
      const after = state.rowIds.indexOf(state.anchorRowId);
      if (before >= 0 && after >= 0) {
        scrollRows = state.offset + after - (this.offset + before);
      }
    }
    for (const id of state.forgetRowIds) {
      this.rows.delete(id);
    }
    for (const row of state.rows) {
      this.rows.set(row.rowId, row);
    }
    this.queryRev = state.queryRev;
    this.total = state.total;
    this.offset = state.offset;
    this.rowIds = state.rowIds;
    return {applied: true, scrollRows, missing: state.rowIds.filter((id) => !this.rows.has(id))};
  }
}
