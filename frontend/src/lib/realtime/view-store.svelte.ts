// ViewStore: one list view over the Session (docs/REALTIME_REDESIGN.md, 10.2).
// The server holds the objects, sorts and filters; this holds the window the
// list can see, in a WindowModel, and asks for new windows as the list scrolls.

import type {Cell, ObjectKey, Row, SubError, ViewStatus, FacetResult, FetchedObject, WindowState} from "../../gen/klados/v1/realtime_pb";
import {ErrorCode} from "../../gen/klados/v1/realtime_pb";
import {
  browserScheduler,
  type ConnectionState,
  type FacetRequestInit,
  type RealtimeClient,
  type Scheduler,
  type ViewHandle,
  type ViewHandlers,
  type ViewQueryInit,
  type WindowInit,
} from "./client";
import type {EventsFilter} from "$lib/event/event-stream.svelte";
import {type Shown, ViewDiag, visibleChange} from "./diag";
import {type DetailsStatus, detailsStatus, type ListPhase, type ListStatus, listStatus} from "./list-status";
import type {FilterTermInit} from "./search";
import {WindowModel} from "./window-model";

export interface ListSort {
  columnId: string;
  descending: boolean;
}

export interface ListQuery {
  context: string;
  gvr: string;
  /** Empty means all namespaces. */
  namespaces: string[];
  terms: FilterTermInit[];
  cel?: string;
  sort: ListSort | null;
  /** Cell ids each row carries; order is irrelevant to the list, which looks cells up by id. */
  columnIds: string[];
  fieldSelector?: string;
  /** What the page of the events filters by. A Session does not know it. */
  events?: EventsFilter;
}

export type RowsHandle = Pick<ViewHandle, "id" | "queryRev" | "update" | "setWindow" | "loadDetails" | "close">;

/** Whoever has the rows: the window's Session, or the page of the events (event-stream.svelte.ts). */
export interface RowsClient extends Pick<RealtimeClient, "state" | "onState" | "limits" | "hasFeature" | "debugLog" | "sessionId"> {
  openView(query: ViewQueryInit & Pick<ListQuery, "events">, window: WindowInit, handlers: ViewHandlers): RowsHandle;
  resolveKeys(view: RowsHandle, offset?: number, limit?: number): Promise<ObjectKey[]>;
  fetchObjects(view: RowsHandle, rowIds: number[]): Promise<FetchedObject[]>;
  getFacets(view: RowsHandle, requests: FacetRequestInit[]): Promise<FacetResult[]>;
}

export interface Viewport {
  /** The first row at least partly visible. */
  first: number;
  count: number;
  /** The first row fully visible: where the anchor is looked for when no row is pinned. */
  full: number;
}

interface RequestedWindow {
  offset: number;
  limit: number;
  anchorUid: string;
  anchorIndex: number;
}

interface StaleWindow {
  offset: number;
  rows: Row[];
}

const DEFAULT_MAX_WINDOW_ROWS = 500;
const DEFAULT_VIEWPORT: Viewport = {first: 0, count: 50, full: 0};

export function toViewQuery(q: ListQuery): ViewQueryInit & Pick<ListQuery, "events"> {
  return {
    context: q.context,
    gvr: q.gvr,
    namespaces: q.namespaces,
    fieldSelector: q.fieldSelector ?? "",
    filter: {terms: q.terms, cel: q.cel ?? ""},
    sort: q.sort ? {columnId: q.sort.columnId, descending: q.sort.descending} : undefined,
    columnIds: q.columnIds,
    ...(q.events && {events: q.events}),
  };
}

/** Identity of the set of objects a query matches; order and cells do not change it. */
function matchKey(q: ListQuery): string {
  return JSON.stringify([q.context, q.gvr, [...q.namespaces].sort(), q.fieldSelector ?? "", q.terms, q.cel ?? "", q.events]);
}

function scopeKey(q: ListQuery): string {
  return JSON.stringify([q.context, q.gvr, [...q.namespaces].sort(), q.fieldSelector ?? ""]);
}

function queryKey(q: ListQuery): string {
  return JSON.stringify([matchKey(q), q.sort, q.columnIds]);
}

function sameWindow(a: RequestedWindow | undefined, b: RequestedWindow): boolean {
  return !!a && a.offset === b.offset && a.limit === b.limit && a.anchorUid === b.anchorUid && a.anchorIndex === b.anchorIndex;
}

export interface ViewStoreOptions {
  client: RowsClient;
  /** SetWindow is sent from animation frames, statuses settle on timers; tests pass FakeScheduler. */
  scheduler?: Pick<Scheduler, "frame" | "setTimeout">;
}

/** How long a status must hold before the list draws it, unless it is drawn at once. */
export const SETTLE_MS = 400;

/**
 * Drawn at once: the way towards rows and the rows' own health, and errors
 * the user has to act on (a failed view, a refused connection, a query that
 * does not compile). Everything else (connecting, reconnecting, relisting,
 * forbidden, unsupported, too large, a retrying error, disconnected) is drawn
 * only once it has held for SETTLE_MS, so a state that is about to change is
 * never put on screen.
 */
const AT_ONCE = new Set<ListPhase>(["syncing", "computing", "live", "partial", "polling", "failed", "invalid-query"]);

const LIVE_PHASES = new Set<ListPhase>(["live", "partial", "polling"]);
/** A list that completed a load stays known through these; its empty message stays too. */
const KNOWN_PHASES = new Set<ListPhase>(["relisting", "reconnecting", "disconnected", "error"]);

const PLACEHOLDER: ListStatus = {phase: "syncing", label: "Syncing…", message: "", stale: false, blocking: false};

export class ViewStore {
  /** Rows matching the query. */
  total = $state(0);
  connection = $state<ConnectionState>("connecting");
  status = $state.raw<ViewStatus | undefined>(undefined);
  /** The server closed the view. */
  error = $state.raw<SubError | undefined>(undefined);
  /** A query message the client refused to send (over the size limit). */
  queryError = $state<string | undefined>(undefined);
  /** A query change is in flight: the rows on screen belong to the previous query. */
  pendingQuery = $state(false);
  /** The current query has delivered a window. */
  loaded = $state(false);
  /** Bumped by every query change; the server's query_rev for this view. */
  queryRev = $state(0);
  /** Changes when the set of matching objects changes (not on sort or column changes). */
  matchKey = $state("");
  /** Changes with context, kind, namespaces or field selector. */
  scopeKey = $state("");
  /** The first row that is fully in view. */
  top = $state(0);
  /** Bumped when a query change moves the window back to the top; the list scrolls with it. */
  positionRev = $state(0);
  /** The status the list draws: listStatus once it settled (SETTLE_MS), or at once for the phases in AT_ONCE. */
  shownStatus = $state.raw<ListStatus>(PLACEHOLDER);
  /** What the list body draws. "empty" only once the current query is live with no rows. */
  body = $state<Shown>("skeleton");
  /** The rows are in load order, not the requested sort: the first load still runs (WindowState.provisional_order). */
  provisional = $state(false);
  /** Bumped when the requested sort was applied at the end of a load. */
  sortApplied = $state(0);
  /** Load details was asked for and no status has answered yet. */
  detailsRequested = $state(false);

  readonly #client: RowsClient;
  readonly #scheduler: Pick<Scheduler, "frame" | "setTimeout">;
  #settle: {phase: ListPhase; cancel: () => void} | undefined;
  /** A load of the current scope completed: its rows are known even while a relist or reconnect runs. */
  #scopeLoaded = false;
  #pin: (() => number | undefined) | undefined;
  readonly #model = new WindowModel();
  readonly #shiftListeners = new Set<(rows: number) => void>();
  readonly #revQueries = new Map<number, ListQuery>();
  #version = $state(0);
  #handle: RowsHandle | undefined;
  #dead = false;
  #reopened = false;
  #query: ListQuery | undefined;
  #viewport: Viewport = DEFAULT_VIEWPORT;
  #requested: RequestedWindow | undefined;
  #frameScheduled = false;
  #columnIndex = new Map<string, number>();
  #stale: StaleWindow | undefined;
  #unsubscribeState: (() => void) | undefined;
  /** Debug diagnostics of the current query revision (diag.ts). */
  #diag: ViewDiag | undefined;

  constructor(opts: ViewStoreOptions) {
    this.#client = opts.client;
    this.#scheduler = opts.scheduler ?? browserScheduler;
  }

  get listStatus(): ListStatus {
    return listStatus(this.connection, this.status, this.error, this.total > 0, this.#client.hasFeature("load_details"));
  }

  /**
   * How the details of a metadata-first load fare (section 22.9), from the
   * current query's status; undefined against servers without load plans and
   * while every row has its details.
   */
  get details(): DetailsStatus | undefined {
    const s = this.status;
    if (!s || s.queryRev !== this.queryRev || !this.#client.hasFeature("load_details")) {
      return ;
    }
    return detailsStatus(s);
  }

  /** The full sweep waits for demand (ViewStatus.details_on_demand), whatever else details report. */
  get detailsOnDemand(): boolean {
    const s = this.status;
    return !!s && s.queryRev === this.queryRev && s.detailsOnDemand && this.#client.hasFeature("load_details");
  }

  /** The Load details button: starts the full sweep that waits for demand. */
  loadDetails(): void {
    const handle = this.#live();
    if (!handle) {
      return;
    }
    handle.loadDetails();
    this.detailsRequested = true;
  }

  /** True while the rows on screen may not be what the server has now. */
  get stale(): boolean {
    return this.shownStatus.stale || this.pendingQuery;
  }

  /**
   * pin returns the index of the row to keep in place on screen while rows
   * move (the hovered, focused or selected row), or undefined; it is read
   * when a window is requested. Without a pin the first fully visible row
   * anchors once the list is scrolled.
   */
  setPin(pin: (() => number | undefined) | undefined): void {
    this.#pin = pin;
  }

  /** The pinned row may have changed; the window follows on the next frame. */
  pinChanged(): void {
    if (this.#pin) {
      this.#scheduleWindow();
    }
  }

  get maxWindowRows(): number {
    return this.#client.limits?.maxWindowRows || DEFAULT_MAX_WINDOW_ROWS;
  }

  get query(): ListQuery | undefined {
    return this.#query;
  }

  /** The row shown at index, or undefined for a row that has not arrived (a skeleton). */
  rowAt(index: number): Row | undefined {
    void this.#version;
    if (this.#stale) {
      return this.#stale.rows[index - this.#stale.offset];
    }
    return this.#model.rowAt(index);
  }

  /** The cell of row for a column id of the query that row was sent for. */
  cell(row: Row, columnId: string): Cell | undefined {
    void this.#version;
    const i = this.#columnIndex.get(columnId);
    return i === undefined ? undefined : row.cells[i];
  }

  /** Calls listener with the rows the anchor moved by; the list adds rows × rowHeight to its scroll offset. */
  onAnchorShift(listener: (rows: number) => void): () => void {
    this.#shiftListeners.add(listener);
    return () => this.#shiftListeners.delete(listener);
  }

  open(query: ListQuery): void {
    if (this.#handle && !this.#dead) {
      this.update(query);
      return;
    }
    if (!this.#unsubscribeState) {
      this.connection = this.#client.state;
      this.#unsubscribeState = this.#client.onState((s) => {
        this.connection = s;
        this.#refresh();
      });
    }
    this.#query = query;
    this.#dead = false;
    this.error = undefined;
    this.queryError = undefined;
    this.#keepStale();
    this.#model.reset();
    const window = this.#windowFor(this.#viewport);
    try {
      this.#handle = this.#client.openView(toViewQuery(query), window, {
        reset: () => this.#onReset(),
        status: (s) => {
          this.status = s;
          this.detailsRequested = false;
          if (this.#client.debugLog && this.#diag?.rev === s.queryRev && this.#client.hasFeature("load_details")) {
            this.#diag.details(s.detailsPending);
          }
          this.#refresh();
        },
        window: (w) => this.#onWindow(w),
        error: (e) => this.#onError(e),
      });
    } catch (err) {
      this.#handle = undefined;
      this.queryError = String(err);
      return;
    }
    this.#requested = window;
    this.#setRev(this.#handle.queryRev, query);
    this.pendingQuery = true;
    this.loaded = false;
    this.#startDiag("reopened");
    this.#refresh();
  }

  /** Replaces the query. Anything but a change of cells starts again from the top. */
  update(query: ListQuery): void {
    const handle = this.#handle;
    if (!handle || this.#dead) {
      this.open(query);
      return;
    }
    const prev = this.#query;
    if (prev && queryKey(prev) === queryKey(query)) {
      return;
    }
    const keepPosition = !!prev && matchKey(prev) === matchKey(query) && JSON.stringify(prev.sort) === JSON.stringify(query.sort);
    const window: RequestedWindow = keepPosition
      ? {...(this.#requested ?? this.#windowFor(this.#viewport))}
      : this.#windowFor({first: 0, count: this.#viewport.count, full: 0});
    try {
      handle.update(toViewQuery(query), window);
    } catch (err) {
      this.queryError = String(err);
      return;
    }
    this.queryError = undefined;
    this.#query = query;
    this.#requested = window;
    if (!keepPosition) {
      this.#viewport = {first: 0, count: this.#viewport.count, full: 0};
      this.positionRev++;
    }
    this.#setRev(handle.queryRev, query);
    this.pendingQuery = true;
    this.#startDiag("query_changed");
    this.#refresh();
  }

  /**
   * The list's visible rows changed; the window follows on the next animation
   * frame. full is the first row fully visible, when the top one is cut off.
   */
  setViewport(first: number, count: number, full = first): void {
    first = Math.max(0, first);
    this.#viewport = {first, count: Math.max(1, count), full: Math.max(first, full)};
    this.top = this.#viewport.full;
    this.#scheduleWindow();
  }

  /** Goes to the first row. */
  toTop(): void {
    this.setViewport(0, this.#viewport.count);
    this.positionRev++;
  }

  #scheduleWindow(): void {
    if (this.#frameScheduled) {
      return;
    }
    this.#frameScheduled = true;
    this.#scheduler.frame(() => {
      this.#frameScheduled = false;
      this.#sendWindow();
    });
  }

  close(): void {
    this.#diag?.end("closed");
    this.#diag = undefined;
    this.#handle?.close();
    this.#handle = undefined;
    this.#dead = true;
    this.#unsubscribeState?.();
    this.#unsubscribeState = undefined;
    this.#shiftListeners.clear();
    this.#settle?.cancel();
    this.#settle = undefined;
  }

  resolveKeys(offset = 0, limit = 0): Promise<ObjectKey[]> {
    const handle = this.#live();
    return handle ? this.#client.resolveKeys(handle, offset, limit) : Promise.reject(new Error("the view is not open"));
  }

  fetchObjects(rowIds: number[]): Promise<FetchedObject[]> {
    const handle = this.#live();
    return handle ? this.#client.fetchObjects(handle, rowIds) : Promise.reject(new Error("the view is not open"));
  }

  facets(requests: FacetRequestInit[]): Promise<FacetResult[]> {
    const handle = this.#live();
    return handle ? this.#client.getFacets(handle, requests) : Promise.reject(new Error("the view is not open"));
  }

  #live(): RowsHandle | undefined {
    return this.#dead ? undefined : this.#handle;
  }

  #setRev(rev: number, query: ListQuery): void {
    this.#revQueries.set(rev, query);
    this.queryRev = rev;
    this.matchKey = matchKey(query);
    if (this.scopeKey !== scopeKey(query)) {
      this.#scopeLoaded = false;
    }
    this.scopeKey = scopeKey(query);
  }

  #sendWindow(): void {
    const handle = this.#live();
    if (!handle) {
      return;
    }
    const window = this.#windowFor(this.#viewport);
    if (sameWindow(this.#requested, window)) {
      return;
    }
    this.#requested = window;
    handle.setWindow(window satisfies WindowInit);
  }

  #windowFor(viewport: Viewport): RequestedWindow {
    const max = this.maxWindowRows;
    const visible = Math.min(viewport.count, max);
    const overscan = Math.max(0, Math.min(2 * visible, Math.floor((max - visible) / 2)));
    const offset = Math.max(0, viewport.first - overscan);
    const limit = Math.min(max, viewport.first - offset + visible + overscan);
    let anchorUid = "";
    let anchorIndex = 0;
    const pinned = this.#pin?.();
    const pinnedRow = pinned !== undefined && pinned >= viewport.first && pinned < viewport.first + visible ? this.rowAt(pinned) : undefined;
    if (pinned !== undefined && pinnedRow) {
      anchorUid = pinnedRow.uid;
      anchorIndex = pinned;
    } else if (viewport.first > 0) {
      for (let i = viewport.full; i < viewport.first + visible; i++) {
        const row = this.rowAt(i);
        if (row) {
          anchorUid = row.uid;
          anchorIndex = i;
          break;
        }
      }
    }
    return {offset, limit, anchorUid, anchorIndex};
  }

  #keepStale(): void {
    if (this.#stale || this.#model.rowIds.length === 0) {
      return;
    }
    const rows: Row[] = [];
    for (const id of this.#model.rowIds) {
      const row = this.#model.rows.get(id);
      if (!row) {
        break;
      }
      rows.push(row);
    }
    this.#stale = {offset: this.#model.offset, rows};
  }

  #onReset(): void {
    this.#keepStale();
    this.#model.reset();
    this.#version++;
  }

  #startDiag(reason: string): void {
    this.#diag?.end(reason);
    const handle = this.#handle;
    const query = this.#query;
    if (!handle || !query) {
      this.#diag = undefined;
      return;
    }
    const client = this.#client;
    this.#diag = new ViewDiag(
      () => ({session: client.sessionId, view: handle.id, context: query.context, gvr: query.gvr, namespaces: query.namespaces}),
      handle.queryRev,
    );
  }

  #visibleUids(): (string | undefined)[] {
    const out: (string | undefined)[] = [];
    for (let i = this.#viewport.first; i < this.#viewport.first + this.#viewport.count; i++) {
      out.push(this.rowAt(i)?.uid);
    }
    return out;
  }

  /** Brings shownStatus and body up to date with the view's state. */
  #refresh(): void {
    const raw = this.listStatus;
    const own = this.status?.queryRev === this.queryRev;
    if (own && LIVE_PHASES.has(raw.phase)) {
      this.#scopeLoaded = true;
    }
    if (AT_ONCE.has(raw.phase) || raw.phase === this.shownStatus.phase) {
      this.#settle?.cancel();
      this.#settle = undefined;
      this.shownStatus = raw;
    } else if (this.#settle?.phase !== raw.phase) {
      this.#settle?.cancel();
      const phase = raw.phase;
      this.#settle = {
        phase,
        cancel: this.#scheduler.setTimeout(() => {
          this.#settle = undefined;
          const now = this.listStatus;
          if (now.phase === phase) {
            this.shownStatus = now;
          }
          this.#refresh();
        }, SETTLE_MS),
      };
    }
    this.body = this.#bodyNow();
    this.#noteDisplay();
  }

  #bodyNow(): Shown {
    if (this.total > 0) {
      return "rows";
    }
    if (this.shownStatus.blocking) {
      return "status";
    }
    return this.loaded && this.#knownEmpty() ? "empty" : "skeleton";
  }

  /** The current query has no rows, as opposed to none having arrived yet. */
  #knownEmpty(): boolean {
    if (this.status?.queryRev !== this.queryRev) {
      // A new query over a scope that already loaded: its window is the answer.
      return this.#scopeLoaded;
    }
    const phase = this.listStatus.phase;
    return LIVE_PHASES.has(phase) || (this.#scopeLoaded && KNOWN_PHASES.has(phase));
  }

  /** What the list draws, for the debug log. */
  #noteDisplay(): void {
    const diag = this.#diag;
    if (!diag || !this.#client.debugLog) {
      return;
    }
    const ls = this.shownStatus;
    diag.display(this.body, ls.label, ls.message, ls.phase);
    const raw = this.listStatus;
    if (LIVE_PHASES.has(raw.phase) && this.status?.queryRev === diag.rev) {
      diag.reachedLive(raw.phase);
    }
  }

  #onWindow(state: WindowState): void {
    const stale = this.#stale;
    const diag = this.#client.debugLog && this.#diag?.rev === state.queryRev ? this.#diag : undefined;
    const seen = diag ? this.#visibleUids() : undefined;
    const detailsLoading = this.details?.kind === "loading";
    const sameRev = state.queryRev === this.#model.queryRev;
    const resorted = sameRev && this.provisional && !state.provisionalOrder;
    const result = this.#model.apply(state);
    if (!result.applied) {
      return;
    }
    this.provisional = state.provisionalOrder;
    if (resorted) {
      this.sortApplied++;
    }
    let shift = result.scrollRows;
    if (stale && state.anchorRowId !== 0) {
      const uid = this.#model.rows.get(state.anchorRowId)?.uid;
      const before = stale.rows.findIndex((r) => r.uid === uid);
      const after = state.rowIds.indexOf(state.anchorRowId);
      shift = uid !== undefined && before >= 0 && after >= 0 ? state.offset + after - (stale.offset + before) : 0;
    }
    this.#stale = undefined;
    if (result.missing.length > 0) {
      // biome-ignore lint/suspicious/noConsole: main.ts forwards console output to the server log
      console.error("realtime: window referenced rows the client never received", result.missing);
    }
    const query = this.#revQueries.get(state.queryRev);
    if (query) {
      this.#columnIndex = new Map(query.columnIds.map((id, i) => [id, i]));
      for (const rev of this.#revQueries.keys()) {
        if (rev < state.queryRev) {
          this.#revQueries.delete(rev);
        }
      }
    }
    this.total = state.total;
    this.pendingQuery = false;
    this.loaded = true;
    this.#reopened = false;
    this.#version++;
    // A jump into rows that had not arrived went out unanchored; anchor it now that they have.
    if (this.#requested && !this.#requested.anchorUid && this.#viewport.first > 0) {
      this.#scheduleWindow();
    }
    if (shift !== 0) {
      if (this.#requested) {
        this.#requested = {
          ...this.#requested,
          offset: Math.max(0, this.#requested.offset + shift),
          anchorIndex: this.#requested.anchorUid ? this.#requested.anchorIndex + shift : 0,
        };
      }
      this.#viewport = {
        first: Math.max(0, this.#viewport.first + shift),
        count: this.#viewport.count,
        full: Math.max(0, this.#viewport.full + shift),
      };
      for (const listener of this.#shiftListeners) {
        try {
          listener(shift);
        } catch (err) {
          // biome-ignore lint/suspicious/noConsole: main.ts forwards console output to the server log
          console.error("realtime: anchor listener threw", err);
        }
      }
    }
    if (diag && seen) {
      // After the anchor shift: these are the rows the list now shows.
      const after = this.#visibleUids();
      diag.window(state.total, visibleChange(seen, after), after.some((u) => u !== undefined), (cb) => this.#scheduler.frame(cb), resorted, detailsLoading);
    }
    this.#refresh();
    // The row under the pointer may be another one now (the pinned row went).
    this.pinChanged();
  }

  #onError(error: SubError): void {
    this.#dead = true;
    // A view that exhausted its row ids is closed by the server and reopened
    // by the client (section 7.8); once, so a Session at its view limit does not loop.
    if (error.code === ErrorCode.RESOURCE_EXHAUSTED && this.loaded && !this.#reopened && this.#query) {
      this.#reopened = true;
      this.#handle = undefined;
      this.open(this.#query);
      return;
    }
    this.error = error;
    this.#refresh();
  }
}
