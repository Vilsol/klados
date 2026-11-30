// Full objects for plugin columns that declare needsObject. Cells mount only
// for rendered rows, so fetches follow the window. One fetch per uid@version,
// shared by every column of the row; rows asked for in the same tick go out as
// one FetchObjects, because the Session caps requests in flight. The cache
// holds about a window plus overscan.

import {type FetchedObject, ObjectFidelity, type Row} from "../../gen/klados/v1/realtime_pb";

export const OBJECT_CACHE_SIZE = 300;
const MAX_IDS_PER_FETCH = 200;

export interface ObjectSource {
  fetchObjects(rowIds: number[]): Promise<FetchedObject[]>;
}

interface Waiter {
  rowId: number;
  resolve: (obj: unknown) => void;
  reject: (err: unknown) => void;
}

const decoder = new TextDecoder();

/** A metadata-only object (load plans) is not the object; its row's version changes when the whole one arrives. */
function decode(obj: FetchedObject | undefined): unknown {
  if (!obj || obj.unavailable || obj.objectJson.length === 0 || obj.fidelity === ObjectFidelity.METADATA) {
    return ;
  }
  return JSON.parse(decoder.decode(obj.objectJson));
}

export class ObjectCache {
  readonly #entries = new Map<string, Promise<unknown>>();
  readonly #source: ObjectSource;
  readonly #max: number;
  #queue: Waiter[] = [];

  constructor(source: ObjectSource, max = OBJECT_CACHE_SIZE) {
    this.#source = source;
    this.#max = max;
  }

  /** The row's object at its version; undefined when it is gone. A failed fetch is not cached. */
  get(row: Row): Promise<unknown> {
    const key = `${row.uid}@${row.version}`;
    const hit = this.#entries.get(key);
    if (hit) {
      this.#entries.delete(key);
      this.#entries.set(key, hit);
      return hit;
    }
    const pending = new Promise<unknown>((resolve, reject) => {
      if (this.#queue.length === 0) {
        queueMicrotask(() => this.#flush());
      }
      this.#queue.push({rowId: row.rowId, resolve, reject});
    }).catch(() => {
      if (this.#entries.get(key) === pending) {
        this.#entries.delete(key);
      }
    });
    this.#entries.set(key, pending);
    for (const oldest of this.#entries.keys()) {
      if (this.#entries.size <= this.#max) {
        break;
      }
      this.#entries.delete(oldest);
    }
    return pending;
  }

  #flush(): void {
    const queue = this.#queue;
    this.#queue = [];
    for (let i = 0; i < queue.length; i += MAX_IDS_PER_FETCH) {
      const batch = queue.slice(i, i + MAX_IDS_PER_FETCH);
      this.#source.fetchObjects([...new Set(batch.map((w) => w.rowId))]).then(
        (objects) => {
          const byRow = new Map(objects.map((o) => [o.rowId, o]));
          for (const w of batch) {
            try {
              w.resolve(decode(byRow.get(w.rowId)));
            } catch (e) {
              w.reject(e);
            }
          }
        },
        (err: unknown) => {
          for (const w of batch) {
            w.reject(err);
          }
        },
      );
    }
  }
}

const caches = new WeakMap<ObjectSource, ObjectCache>();

export function objectCacheFor(source: ObjectSource): ObjectCache {
  let cache = caches.get(source);
  if (!cache) {
    cache = new ObjectCache(source);
    caches.set(source, cache);
  }
  return cache;
}
