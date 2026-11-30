// Debug diagnostics of realtime lists (docs/REALTIME_REDESIGN.md, section 21).
// Lines go to the server log through the frontend logger, only while the
// server logs at debug level (Welcome feature "debug_log"); otherwise nothing
// here measures or sends anything beyond one timestamp per query.

type Attrs = Record<string, unknown>;

let sink: Promise<(msg: string, attrs: Attrs) => void> | undefined;

/** Sends one rt.fe.* line. The logger loads on first use, so tests that never enable diagnostics never import it. */
export function diagLog(msg: string, attrs: Attrs): void {
  sink ??= import("$lib/logger").then((m) => (line: string, a: Attrs) => m.log.debug(line, a));
  void sink.then((send) => send(msg, attrs)).catch(() => {
    /* empty */
  });
}

function ms(v: number): number {
  return Math.round(v * 100) / 100;
}

/** How visible rows changed across one window update. */
export interface VisibleChange {
  /** Rows on screen before and after that are at a different screen position. */
  moved: number;
  /** New rows that landed above or between rows that stayed on screen. */
  insertedAbove: number;
  /** Rows were on screen before and none of them is now. */
  replaced: boolean;
}

/** Compares the uids shown at viewport positions before and after an update. */
export function visibleChange(before: (string | undefined)[], after: (string | undefined)[]): VisibleChange {
  const pos = new Map<string, number>();
  before.forEach((uid, i) => {
    if (uid !== undefined) {
      pos.set(uid, i);
    }
  });
  let moved = 0;
  let lastKept = -1;
  for (let i = 0; i < after.length; i++) {
    const uid = after[i];
    const was = uid === undefined ? undefined : pos.get(uid);
    if (was !== undefined) {
      lastKept = i;
      if (was !== i) {
        moved++;
      }
    }
  }
  let insertedAbove = 0;
  for (let i = 0; i < lastKept; i++) {
    const uid = after[i];
    if (uid !== undefined && !pos.has(uid)) {
      insertedAbove++;
    }
  }
  return {moved, insertedAbove, replaced: pos.size > 0 && lastKept < 0 && after.some((u) => u !== undefined)};
}

/** What the list body shows, as ViewTable decides it. */
export type Shown = "status" | "skeleton" | "empty" | "rows";

/** One query revision of a view, from open to live and close. */
export class ViewDiag {
  readonly opened = performance.now();
  private firstWindow = -1;
  private firstRows = -1;
  private painted = -1;
  private live = -1;
  private updates = 0;
  private loadingUpdates = 0;
  private disturbed = 0;
  private loadingDisturbed = 0;
  private insertedAbove = 0;
  private moved = 0;
  private replaced = 0;
  private resorts = 0;
  private resortMoved = 0;
  private detailsUpdates = 0;
  private detailsDisturbed = 0;
  private detailsSeen = false;
  private detailsDone = -1;
  private shown: string | undefined;
  private shownAt = 0;
  private displays = 0;
  private ended = false;

  constructor(
    private readonly ids: () => Attrs,
    readonly rev: number,
  ) {}

  private since(): number {
    return ms(performance.now() - this.opened);
  }

  private line(msg: string, attrs: Attrs): void {
    diagLog(msg, {...this.ids(), rev: this.rev, since_open_ms: this.since(), ...attrs});
  }

  /**
   * One applied WindowState; frame runs a callback after the next paint.
   * resorted marks the one state that applied the requested sort at the end
   * of a load: its moves are counted apart (resorts, resort_moved), not as
   * disturbances of the load. detailsLoading: the window arrived while the
   * details of a metadata-first load were filling in (details_updates,
   * details_disturbed: rows that moved meanwhile; the goal is 0).
   */
  window(
    total: number,
    change: VisibleChange | undefined,
    rowsOnScreen: boolean,
    frame: (cb: () => void) => void,
    resorted = false,
    detailsLoading = false,
  ): void {
    this.updates++;
    const loading = this.live < 0;
    const disturbing = !!change && (change.moved > 0 || change.insertedAbove > 0 || change.replaced);
    if (detailsLoading && !resorted) {
      this.detailsUpdates++;
      if (disturbing) {
        this.detailsDisturbed++;
      }
    }
    if (resorted) {
      this.resorts++;
      this.resortMoved += change?.moved ?? 0;
    } else if (loading) {
      this.loadingUpdates++;
    }
    if (!resorted && change && disturbing) {
      this.disturbed++;
      if (loading) {
        this.loadingDisturbed++;
      }
      this.insertedAbove += change.insertedAbove;
      this.moved += change.moved;
      if (change.replaced) {
        this.replaced++;
      }
    }
    if (this.firstWindow < 0) {
      this.firstWindow = this.since();
      this.line("rt.fe.view.first_window", {total});
    }
    if (this.firstRows < 0 && total > 0 && rowsOnScreen) {
      this.firstRows = this.since();
      frame(() => {
        this.painted = this.since();
        this.line("rt.fe.view.first_rows", {total, applied_ms: this.firstRows, painted_ms: this.painted});
      });
    }
  }

  /** The body and status chip as the user sees them; logs each change with how long the previous one was visible. */
  display(shown: Shown, label: string, message: string, phase: string): void {
    const key = `${shown}|${label}|${message}`;
    if (key === this.shown) {
      return;
    }
    const now = performance.now();
    const prev = this.shown;
    const visible = prev === undefined ? 0 : ms(now - this.shownAt);
    this.shown = key;
    this.shownAt = now;
    this.displays++;
    this.line("rt.fe.view.display", {shown, label, message, phase, prev, prev_visible_ms: visible});
  }

  /** The view reached live (or partial/polling) for this revision. */
  reachedLive(phase: string): void {
    if (this.live >= 0) {
      return;
    }
    this.live = this.since();
    this.line("rt.fe.view.live", {phase, ...this.totals()});
  }

  /** Details still pending for this revision (load plans); their end is logged once, as rt.fe.view.details. */
  details(pending: number): void {
    if (pending > 0) {
      this.detailsSeen = true;
      return;
    }
    if (!this.detailsSeen || this.detailsDone >= 0) {
      return;
    }
    this.detailsDone = this.since();
    this.line("rt.fe.view.details", {details_ms: this.detailsDone, ...this.totals()});
  }

  end(reason: string): void {
    if (this.ended) {
      return;
    }
    this.ended = true;
    this.line("rt.fe.view.end", {reason, live_ms: this.live, ...this.totals()});
  }

  private totals(): Attrs {
    return {
      first_window_ms: this.firstWindow,
      first_rows_ms: this.firstRows,
      painted_ms: this.painted,
      updates: this.updates,
      loading_updates: this.loadingUpdates,
      disturbed: this.disturbed,
      loading_disturbed: this.loadingDisturbed,
      inserted_above: this.insertedAbove,
      moved: this.moved,
      replaced: this.replaced,
      resorts: this.resorts,
      resort_moved: this.resortMoved,
      details_updates: this.detailsUpdates,
      details_disturbed: this.detailsDisturbed,
      displays: this.displays,
    };
  }
}

export type DetailFrom = "row" | "link";
export type DetailEnd = "closed" | "replaced" | "missing" | "failed" | "destroyed";

/** One selection of a drawer or detail page, from the click to its end. */
export class DetailDiag {
  private shownAt = -1;
  private completed = -1;
  private ended = false;

  constructor(
    private readonly ids: () => Attrs,
    readonly from: DetailFrom,
    readonly started = performance.now(),
  ) {}

  private since(): number {
    return ms(performance.now() - this.started);
  }

  private line(msg: string, attrs: Attrs): void {
    diagLog(msg, {...this.ids(), from: this.from, ...attrs});
  }

  /** The drawer or page painted for the first time; preview: with the row's content instead of the object. */
  shown(preview: boolean): void {
    if (this.ended || this.shownAt >= 0) {
      return;
    }
    this.shownAt = this.since();
    this.line("rt.fe.detail.shown", {preview, shown_ms: this.shownAt});
  }

  /** The matching object is shown for the first time. */
  complete(fidelity: string, redacted: string[], phase: string): void {
    if (this.ended || this.completed >= 0) {
      return;
    }
    this.completed = this.since();
    this.line("rt.fe.detail.complete", {complete_ms: this.completed, fidelity, redacted: redacted.join(","), phase});
  }

  end(reason: DetailEnd): void {
    if (this.ended) {
      return;
    }
    this.ended = true;
    this.line("rt.fe.detail.end", {reason, open_ms: this.since(), completed: this.completed >= 0, complete_ms: this.completed});
  }
}

