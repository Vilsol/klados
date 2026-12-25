import {create, type MessageInitShape, toBinary} from "@bufbuild/protobuf";
import {afterEach, beforeEach, expect, it, vi} from "vitest";
import {EventsFrameSchema} from "../../../gen/klados/v1/eventspage_pb";
import {type ListQuery, ViewStore} from "$lib/realtime/view-store.svelte";
import {FakeScheduler} from "$lib/realtime/__tests__/fake";
import {ALL_EVENTS, EventStream} from "../event-stream.svelte";

let sent: any[] = [];
let socket: {onopen?: () => void; onmessage?: (e: {data: ArrayBuffer}) => void};
const frame = (f: MessageInitShape<typeof EventsFrameSchema>) => socket.onmessage?.({data: toBinary(EventsFrameSchema, create(EventsFrameSchema, f)).slice().buffer as ArrayBuffer});
/** Rows from so many on, each with its number as uid. */
const rows = (from: number, n: number) => Array.from({length: n}, (_, i) => ({rowId: from + i + 1, uid: String(from + i), version: 1n}));

let stream: EventStream;
let store: ViewStore;
const scheduler = new FakeScheduler();
const query = (over: Partial<ListQuery> = {}): ListQuery => ({context: "c", gvr: "core.v1.events", namespaces: [], terms: [], sort: null, columnIds: [], events: ALL_EVENTS, ...over});

beforeEach(() => {
  sent = [];
  vi.stubGlobal("WebSocket", class {
    static readonly OPEN = 1;
    readyState = 1;
    onopen?: () => void;
    onmessage?: (e: {data: ArrayBuffer}) => void;
    constructor() { socket = this; }
    send(data: string) { sent.push(JSON.parse(data)); }
    close() {}
  });
  stream = new EventStream();
  store = new ViewStore({client: stream, scheduler});
  store.open(query());
  socket.onopen?.();
});
afterEach(() => {
  store.close();
  stream.close();
  vi.restoreAllMocks();
});

it("lets nothing of the query before move the list", () => {
  const all = rows(0, 100);
  frame({window: {queryRev: 1, total: 1000, rowIds: all.map((r) => r.rowId), rows: all}});
  store.setViewport(50, 20);
  scheduler.runFrames();
  const shifts: number[] = [];
  store.onAnchorShift((n) => shifts.push(n));

  store.update(query({events: {...ALL_EVENTS, hideNormal: true}}));
  // Three events came before the server heard of the filter.
  const at = 50 - 3;
  frame({window: {queryRev: 1, total: 1003, offset: 3, rowIds: all.map((r) => r.rowId), anchorRowId: at + 1}, answer: {all: 1003}});
  expect(stream.answer?.all).toBe(1003);
  expect(sent.at(-1)).toEqual({type: "taken"});
  expect(shifts).toEqual([]);
  expect(store.pendingQuery).toBe(true);
  scheduler.runFrames();
  expect(sent.filter((m) => m.window).at(-1).window).toMatchObject({offset: 0, anchorUid: ""});

  frame({window: {queryRev: 2, total: 1, rowIds: [200], rows: [{rowId: 200, uid: "w", version: 1n}]}});
  expect(store.pendingQuery).toBe(false);
  expect(store.rowAt(0)?.uid).toBe("w");
});

it("tells the server when the clock is put forward", () => {
  const minutes = 0 - new Date().getTimezoneOffset();
  expect(sent[0]).toMatchObject({zone: minutes, query: {context: "c"}});
  frame({answer: {all: 1}});
  expect(sent.at(-1)).toEqual({type: "taken"});
  vi.spyOn(Date.prototype, "getTimezoneOffset").mockReturnValue(-(minutes + 60));
  frame({answer: {all: 2}});
  frame({answer: {all: 3}});
  expect(sent.filter((m) => m.zone !== undefined).map((m) => m.zone)).toEqual([minutes, minutes + 60]);
});

it("goes on after a message that it cannot read", () => {
  vi.stubGlobal("failsOnPurpose", true);
  const taken = sent.length;
  socket.onmessage?.({data: new Uint8Array([255, 255, 255]).buffer});
  expect(sent.slice(taken)).toEqual([{type: "taken"}]);
  frame({answer: {all: 7}});
  expect(stream.answer?.all).toBe(7);
});
