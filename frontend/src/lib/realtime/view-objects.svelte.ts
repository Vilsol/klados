// ViewObjects: the full objects of a small view, for consumers that render
// whole objects rather than cells (the events of one object, the namespace
// list, the Related tab). The window covers the first `limit` rows; objects
// come from FetchObjects for rows that are new or changed, cached by
// uid@version, so the webview holds at most one window of objects.

import {ErrorCode, type FetchedObject, ObjectFidelity, type ObjectKey, type Row, type SubError, type ViewStatus, type WindowState} from "../../gen/klados/v1/realtime_pb";
import type {ConnectionState, RealtimeClient, ViewHandle, ViewQueryInit} from "./client";
import {type ListStatus, listStatus} from "./list-status";
import type {K8sObject} from "./object-store.svelte";
import type {FilterTermInit} from "./search";
import {WindowModel} from "./window-model";

export interface ObjectsQuery {
  context: string;
  gvr: string;
  /** Empty means all namespaces. */
  namespaces: string[];
  fieldSelector?: string;
  terms?: FilterTermInit[];
  cel?: string;
  sort?: {columnId: string; descending: boolean};
  /** Cells each row carries besides the object; ViewObjects itself needs none. */
  columnIds?: string[];
}

export interface ViewObjectsOptions {
  client: RealtimeClient;
  /** Rows to keep, from the top of the order; clamped to the Session's window limit. */
  limit?: number;
  /** False keeps rows only (namespace and name), without fetching objects. */
  objects?: boolean;
  /** Called after every window the view applied. */
  onWindow?: () => void;
}

interface Cached<T> {
  version: bigint;
  /** Undefined when the server had no bytes for it (rows-only Store). */
  obj: T | undefined;
  fidelity: ObjectFidelity;
}

/** A FetchedObject's fidelity; servers that predate the field send bytes only in full. */
function fetchedFidelity(f: FetchedObject): ObjectFidelity {
  if (f.unavailable || f.objectJson.length === 0) {
    return ObjectFidelity.NONE;
  }
  return f.fidelity === ObjectFidelity.UNSPECIFIED ? ObjectFidelity.FULL : f.fidelity;
}

const DEFAULT_LIMIT = 500;
const DEFAULT_MAX_FETCH = 1000;
const decoder = new TextDecoder();

function toViewQuery(q: ObjectsQuery): ViewQueryInit {
  return {
    context: q.context,
    gvr: q.gvr,
    namespaces: q.namespaces,
    fieldSelector: q.fieldSelector ?? "",
    filter: {terms: q.terms ?? [], cel: q.cel ?? ""},
    sort: q.sort,
    columnIds: q.columnIds ?? [],
  };
}

export class ViewObjects<T extends object = K8sObject> {
  /** Objects of the window's rows, in view order; rows whose object has not arrived yet are left out. */
  items = $state.raw<T[]>([]);
  /** Rows of the window, in view order. */
  rows = $state.raw<Row[]>([]);
  /** Rows matching the query, which may exceed the window. */
  total = $state(0);
  connection = $state<ConnectionState>("connecting");
  status = $state.raw<ViewStatus | undefined>(undefined);
  error = $state.raw<SubError | undefined>(undefined);
  /** The current query delivered a window and every object of it has been fetched. */
  loaded = $state(false);
  /** Rows the server could not send an object for. */
  unavailable = $state(0);
  /**
   * Rows whose object is metadata only (a metadata-first load still filling
   * in, a Helm release Secret); left out of items, which hold whole objects.
   * Their Record version changes when the full object arrives, which refetches them.
   */
  partial = $state(0);

  readonly #client: RealtimeClient;
  readonly #limit: number;
  readonly #objects: boolean;
  readonly #windowListener: (() => void) | undefined;
  readonly #model = new WindowModel();
  readonly #cache = new Map<string, Cached<T>>();
  #handle: ViewHandle | undefined;
  #query: ObjectsQuery | undefined;
  #fetching = false;
  #dirty = false;
  #unsubscribeState: (() => void) | undefined;

  constructor(opts: ViewObjectsOptions) {
    this.#client = opts.client;
    this.#limit = opts.limit ?? DEFAULT_LIMIT;
    this.#objects = opts.objects ?? true;
    this.#windowListener = opts.onWindow;
  }

  get listStatus(): ListStatus {
    return listStatus(this.connection, this.status, this.error, this.rows.length > 0);
  }

  get query(): ObjectsQuery | undefined {
    return this.#query;
  }

  /** Opens the view, or replaces its query when it is open. */
  open(query: ObjectsQuery): void {
    if (this.#query && JSON.stringify(this.#query) === JSON.stringify(query) && this.#handle) {
      return;
    }
    if (!this.#unsubscribeState) {
      this.connection = this.#client.state;
      this.#unsubscribeState = this.#client.onState((s) => {
        this.connection = s;
      });
    }
    this.#query = query;
    this.loaded = false;
    this.error = undefined;
    const window = {offset: 0, limit: Math.min(this.#limit, this.#client.limits?.maxWindowRows || this.#limit)};
    if (this.#handle) {
      this.#handle.update(toViewQuery(query), window);
      return;
    }
    this.#model.reset();
    this.#handle = this.#client.openView(toViewQuery(query), window, {
      reset: () => {
        this.#model.reset();
        this.loaded = false;
      },
      status: (s) => {
        this.status = s;
      },
      window: (w) => this.#onWindow(w),
      error: (e) => this.#onError(e),
    });
  }

  close(): void {
    this.#handle?.close();
    this.#handle = undefined;
    this.#unsubscribeState?.();
    this.#unsubscribeState = undefined;
  }

  #onError(error: SubError): void {
    this.#handle = undefined;
    const query = this.#query;
    // A view that exhausted its row ids is closed by the server and reopened by the client (section 7.8).
    if (error.code === ErrorCode.RESOURCE_EXHAUSTED && this.loaded && query) {
      this.#query = undefined;
      this.open(query);
      return;
    }
    this.error = error;
  }

  #onWindow(state: WindowState): void {
    if (!this.#model.apply(state).applied) {
      return;
    }
    this.total = state.total;
    const rows: Row[] = [];
    const keep = new Set<string>();
    for (const id of this.#model.rowIds) {
      const row = this.#model.rows.get(id);
      if (row) {
        rows.push(row);
        keep.add(row.uid);
      }
    }
    for (const uid of this.#cache.keys()) {
      if (!keep.has(uid)) {
        this.#cache.delete(uid);
      }
    }
    this.rows = rows;
    if (this.#objects) {
      this.#publish();
      this.#dirty = true;
      void this.#fetch();
    } else {
      this.loaded = true;
    }
    this.#windowListener?.();
  }

  /** How much of uid's object was fetched; UNSPECIFIED when it has not been. */
  fidelity(uid: string): ObjectFidelity {
    return this.#cache.get(uid)?.fidelity ?? ObjectFidelity.UNSPECIFIED;
  }

  /** Every key matching the query (not only the window), from one view version. */
  resolveKeys(): Promise<ObjectKey[]> {
    const handle = this.#handle;
    return handle ? this.#client.resolveKeys(handle) : Promise.reject(new Error("the view is not open"));
  }

  #missing(): Row[] {
    return this.rows.filter((r) => this.#cache.get(r.uid)?.version !== r.version);
  }

  async #fetch(): Promise<void> {
    if (this.#fetching) {
      return;
    }
    this.#fetching = true;
    try {
      while (this.#dirty) {
        this.#dirty = false;
        const handle = this.#handle;
        const missing = this.#missing();
        if (!handle || missing.length === 0) {
          continue;
        }
        const max = this.#client.limits?.maxFetchObjects || DEFAULT_MAX_FETCH;
        for (let i = 0; i < missing.length; i += max) {
          const chunk = missing.slice(i, i + max);
          let fetched: FetchedObject[];
          try {
            // biome-ignore lint/performance/noAwaitInLoops: one request in flight per view; the Session caps requests
            fetched = await this.#client.fetchObjects(
              handle,
              chunk.map((r) => r.rowId),
            );
          } catch {
            // The query changed or the Session ended: the next window starts over.
            break;
          }
          if (handle !== this.#handle) {
            break;
          }
          const current = new Map(this.rows.map((r) => [r.rowId, r]));
          for (const f of fetched) {
            const row = current.get(f.rowId);
            if (!row || row.uid !== f.uid) {
              continue;
            }
            const fidelity = fetchedFidelity(f);
            if (fidelity === ObjectFidelity.NONE) {
              this.#cache.set(row.uid, {version: row.version, obj: undefined, fidelity});
              continue;
            }
            try {
              this.#cache.set(row.uid, {version: f.version, obj: JSON.parse(decoder.decode(f.objectJson)) as T, fidelity});
            } catch {
              this.#cache.set(row.uid, {version: f.version, obj: undefined, fidelity: ObjectFidelity.NONE});
            }
          }
          this.#publish();
        }
      }
    } finally {
      this.#fetching = false;
    }
  }

  #publish(): void {
    const items: T[] = [];
    let unavailable = 0;
    let partial = 0;
    let complete = true;
    for (const row of this.rows) {
      const cached = this.#cache.get(row.uid);
      if (!cached) {
        complete = false;
        continue;
      }
      if (cached.obj && cached.fidelity === ObjectFidelity.METADATA) {
        partial++;
      } else if (cached.obj) {
        items.push(cached.obj);
      } else {
        unavailable++;
      }
      if (cached.version !== row.version) {
        complete = false;
      }
    }
    this.items = items;
    this.unavailable = unavailable;
    this.partial = partial;
    if (complete) {
      this.loaded = true;
    }
  }
}
