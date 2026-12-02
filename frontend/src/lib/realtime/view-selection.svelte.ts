// Selection over a ViewStore (docs/REALTIME_REDESIGN.md, 10.4). The list
// holds only a window, so a selection is either explicit UIDs or "every row
// matching the query" minus exclusions; resolve() turns either into the exact
// objects through the protocol's ResolveKeys.

import {create} from "@bufbuild/protobuf";
import {type ObjectKey, ObjectKeySchema, type Row} from "../../gen/klados/v1/realtime_pb";
import type {ViewStore} from "./view-store.svelte";

export type SelectionState =
  | {mode: "explicit"; keys: ReadonlyMap<string, ObjectKey>}
  | {mode: "all"; matchKey: string; except: ReadonlyMap<string, ObjectKey>};

function keyOf(row: Row): ObjectKey {
  return create(ObjectKeySchema, {uid: row.uid, namespace: row.namespace, name: row.name});
}

const EMPTY: SelectionState = {mode: "explicit", keys: new Map()};

export interface ShownSelection {
  context: string;
  gvr: string;
  selection: ViewSelection;
}

let shown: ShownSelection | null = null;

/** Makes entry the selection of the list on screen, for commands from outside it ("Browse volume"); returns its removal. */
export function showSelection(entry: ShownSelection): () => void {
  shown = entry;
  return () => {
    if (shown === entry) {
      shown = null;
    }
  };
}

export function shownSelection(): ShownSelection | null {
  return shown;
}

export class ViewSelection {
  state = $state.raw<SelectionState>(EMPTY);
  readonly #store: ViewStore;
  #lastIndex: number | undefined;
  #scopeKey = "";

  constructor(store: ViewStore) {
    this.#store = store;
  }

  get allMatching(): boolean {
    return this.state.mode === "all";
  }

  /** Selected rows. Under "all" this is the view's total minus exclusions, so exact only once resolved. */
  get count(): number {
    const s = this.state;
    return s.mode === "explicit" ? s.keys.size : Math.max(0, this.#store.total - s.except.size);
  }

  get empty(): boolean {
    return this.count === 0;
  }

  /** The only selected object when exactly one was picked row by row; an "all matching" selection never names one. */
  single(): ObjectKey | undefined {
    const s = this.state;
    return s.mode === "explicit" && s.keys.size === 1 ? s.keys.values().next().value : undefined;
  }

  isSelected(uid: string): boolean {
    const s = this.state;
    return s.mode === "explicit" ? s.keys.has(uid) : !s.except.has(uid);
  }

  toggle(row: Row, index: number): void {
    this.#lastIndex = index;
    const s = this.state;
    if (s.mode === "explicit") {
      const keys = new Map(s.keys);
      if (keys.has(row.uid)) {
        keys.delete(row.uid);
      } else {
        keys.set(row.uid, keyOf(row));
      }
      this.state = {mode: "explicit", keys};
      return;
    }
    const except = new Map(s.except);
    if (except.has(row.uid)) {
      except.delete(row.uid);
    } else {
      except.set(row.uid, keyOf(row));
    }
    this.state = {...s, except};
  }

  /** Every row matching the current query, loaded or not. */
  selectAll(): void {
    this.#scopeKey = this.#store.scopeKey;
    this.state = {mode: "all", matchKey: this.#store.matchKey, except: new Map()};
  }

  clear(): void {
    this.#lastIndex = undefined;
    this.state = EMPTY;
  }

  /**
   * Selects from the last toggled row to index. Rows outside the loaded window
   * are resolved by the server; a query change while that runs discards it.
   */
  async selectRange(index: number): Promise<void> {
    const from = this.#lastIndex ?? index;
    this.#lastIndex = index;
    const lo = Math.min(from, index);
    const hi = Math.max(from, index);
    const loaded: ObjectKey[] = [];
    for (let i = lo; i <= hi; i++) {
      const row = this.#store.rowAt(i);
      if (!row) {
        loaded.length = 0;
        break;
      }
      loaded.push(keyOf(row));
    }
    if (loaded.length === hi - lo + 1) {
      this.#add(loaded);
      return;
    }
    const rev = this.#store.queryRev;
    const keys = await this.#store.resolveKeys(lo, hi - lo + 1);
    if (rev === this.#store.queryRev) {
      this.#add(keys);
    }
  }

  /** Drops what a query change invalidated; the list calls it whenever the store's keys change. */
  sync(): void {
    const scope = this.#store.scopeKey;
    if (this.#scopeKey !== scope) {
      this.#scopeKey = scope;
      this.clear();
      return;
    }
    const s = this.state;
    if (s.mode === "all" && s.matchKey !== this.#store.matchKey) {
      this.clear();
    }
  }

  /**
   * The selected objects, exactly: explicit keys as selected, or every key
   * matching the view's current query minus the exclusions, frozen at the
   * moment the server answers.
   */
  async resolve(): Promise<ObjectKey[]> {
    const s = this.state;
    if (s.mode === "explicit") {
      return [...s.keys.values()];
    }
    if (s.matchKey !== this.#store.matchKey) {
      throw new Error("the query changed since everything was selected");
    }
    const keys = await this.#store.resolveKeys();
    return keys.filter((k) => !s.except.has(k.uid));
  }

  #add(keys: ObjectKey[]): void {
    const s = this.state;
    if (s.mode === "explicit") {
      const next = new Map(s.keys);
      for (const k of keys) {
        next.set(k.uid, k);
      }
      this.state = {mode: "explicit", keys: next};
      return;
    }
    const except = new Map(s.except);
    for (const k of keys) {
      except.delete(k.uid);
    }
    this.state = {...s, except};
  }
}
