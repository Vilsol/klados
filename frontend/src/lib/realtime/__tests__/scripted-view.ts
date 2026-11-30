// A server-side view for FakeServer tests: an ordered row list answering
// windows by the WindowState rules of realtime.proto (row ids per view that
// are never reused, rows resent only when new or changed, forgets for rows
// that leave the window, anchoring by uid with nearest-neighbour fallback).

import {create, type MessageInitShape} from "@bufbuild/protobuf";
import {type CellSchema, type ClientMessage, type ObjectFidelity, type RowSchema, WindowStateSchema, type WindowState} from "../../../gen/klados/v1/realtime_pb";
import type {FakeSession} from "./fake";

export interface ScriptRow {
  uid: string;
  name: string;
  namespace?: string;
  version?: bigint;
  /** Per cell id; ids without an entry are null cells. */
  cells?: Record<string, MessageInitShape<typeof CellSchema>>;
  /** Row.fidelity; unset as for full rows and older servers. */
  fidelity?: ObjectFidelity;
}

type WindowMsg = {offset: number; limit: number; anchorUid: string; anchorIndex: number};
type ViewQueryMsg = Extract<ClientMessage["msg"], {case: "openView"}>["value"]["query"];

export function row(i: number, prefix = "uid"): ScriptRow {
  const name = `pod-${String(i).padStart(7, "0")}`;
  return {uid: `${prefix}-${String(i).padStart(7, "0")}`, name, namespace: "default", cells: {Name: {v: {case: "s", value: name}}}};
}

export function rows(n: number, prefix = "uid"): ScriptRow[] {
  return Array.from({length: n}, (_, i) => row(i, prefix));
}

export class ScriptedView {
  rows: ScriptRow[];
  queryRev = 1;
  /** Sent as WindowState.provisional_order. */
  provisional = false;
  columnIds: string[] = [];
  window: WindowMsg = {offset: 0, limit: 0, anchorUid: "", anchorIndex: 0};
  private readonly ids = new Map<string, number>();
  private nextId = 1;
  /** row id → version last sent for the current revision. */
  private sent = new Map<number, bigint>();
  private lastRowIds: number[] = [];
  private lastOffset = 0;
  private version = 0n;
  private anchorPos: number | undefined;
  private processed = 0;

  constructor(
    private readonly session: FakeSession,
    readonly viewId: number,
    initial: ScriptRow[],
  ) {
    this.rows = initial;
  }

  /** Processes the client's OpenView, UpdateView and SetWindow messages for this view received since the last call. */
  syncQuery(): void {
    const fresh = this.session.received.slice(this.processed);
    this.processed = this.session.received.length;
    for (const m of fresh) {
      if (m.msg.case === "openView" && m.msg.value.viewId === this.viewId) {
        this.setQuery(m.msg.value.queryRev, m.msg.value.query, m.msg.value.window);
      } else if (m.msg.case === "updateView" && m.msg.value.viewId === this.viewId) {
        this.setQuery(m.msg.value.queryRev, m.msg.value.query, m.msg.value.window);
      } else if (m.msg.case === "setWindow" && m.msg.value.viewId === this.viewId && m.msg.value.window) {
        this.setWindow(m.msg.value.window);
      }
    }
  }

  setQuery(rev: number, query: ViewQueryMsg, window: WindowMsg | undefined): void {
    if (rev !== this.queryRev) {
      this.queryRev = rev;
      this.sent = new Map();
      this.lastRowIds = [];
    }
    this.columnIds = query?.columnIds ?? [];
    if (window) {
      this.setWindow(window);
    }
  }

  setWindow(window: WindowMsg): void {
    this.window = {offset: window.offset, limit: window.limit, anchorUid: window.anchorUid, anchorIndex: window.anchorIndex};
    this.anchorPos = window.anchorUid ? window.anchorIndex - window.offset : undefined;
  }

  /** The WindowState for the current rows and window, as the Session would send it. */
  state(): WindowState {
    this.version++;
    let offset = this.window.offset;
    let anchorRowId = 0;
    if (this.anchorPos !== undefined) {
      const anchor = this.findAnchor();
      if (anchor !== undefined) {
        offset = Math.max(0, anchor.index - this.anchorPos);
        anchorRowId = this.idFor(anchor.uid);
        this.window.anchorUid = anchor.uid;
      }
    }
    const slice = this.rows.slice(offset, offset + this.window.limit);
    const rowIds = slice.map((r) => this.idFor(r.uid));
    const send: MessageInitShape<typeof RowSchema>[] = [];
    for (const [i, r] of slice.entries()) {
      const id = rowIds[i] as number;
      const version = r.version ?? 1n;
      if (this.sent.get(id) !== version) {
        this.sent.set(id, version);
        send.push({
          rowId: id,
          uid: r.uid,
          name: r.name,
          namespace: r.namespace ?? "",
          version,
          cells: this.columnIds.map((c) => r.cells?.[c] ?? {}),
          fidelity: r.fidelity,
        });
      }
    }
    const keep = new Set(rowIds);
    const forget: number[] = [];
    for (const id of this.sent.keys()) {
      if (!keep.has(id)) {
        forget.push(id);
      }
    }
    for (const id of forget) {
      this.sent.delete(id);
      for (const [uid, rid] of this.ids) {
        if (rid === id) {
          this.ids.delete(uid);
        }
      }
    }
    this.lastRowIds = rowIds;
    this.lastOffset = offset;
    return create(WindowStateSchema, {
      viewId: this.viewId,
      queryRev: this.queryRev,
      viewVersion: this.version,
      total: this.rows.length,
      offset,
      rowIds,
      rows: send,
      forgetRowIds: forget,
      anchorRowId,
      provisionalOrder: this.provisional,
    });
  }

  /** Processes pending client messages, then sends state() to the client. */
  push(): WindowState {
    this.syncQuery();
    const s = this.state();
    this.session.send({case: "windowState", value: s});
    return s;
  }

  private idFor(uid: string): number {
    let id = this.ids.get(uid);
    if (id === undefined) {
      id = this.nextId++;
      this.ids.set(uid, id);
    }
    return id;
  }

  /** The anchor, or its nearest surviving neighbour from the last window (next, previous, second next, ...). */
  private findAnchor(): {uid: string; index: number} | undefined {
    const index = (uid: string) => this.rows.findIndex((r) => r.uid === uid);
    const direct = index(this.window.anchorUid);
    if (direct >= 0) {
      return {uid: this.window.anchorUid, index: direct};
    }
    const lastUids = this.lastRowIds.map((id) => [...this.ids].find(([, rid]) => rid === id)?.[0]);
    const at = lastUids.indexOf(this.window.anchorUid);
    if (at < 0) {
      return undefined;
    }
    for (let d = 1; d < lastUids.length; d++) {
      for (const j of [at + d, at - d]) {
        const uid = lastUids[j];
        if (uid !== undefined) {
          const i = index(uid);
          if (i >= 0) {
            this.anchorPos = (this.anchorPos ?? 0) + (j - at);
            return {uid, index: i};
          }
        }
      }
    }
    return undefined;
  }

  get offset(): number {
    return this.lastOffset;
  }

  /** The uid a row id currently stands for, if the client may still hold it. */
  uidOf(rowId: number): string | undefined {
    for (const [uid, id] of this.ids) {
      if (id === rowId) {
        return uid;
      }
    }
    return ;
  }
}
