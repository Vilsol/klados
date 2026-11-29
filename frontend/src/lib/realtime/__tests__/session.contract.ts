// The real TypeScript transport (connect-bidi-web) against the real Go
// Session and WebSocket handler, so a library upgrade or fork is checked by
// the gate. vitest.contract.setup.ts builds and starts the server,
// internal/realtime/transport/contractserver.

import {create} from "@bufbuild/protobuf";
import {Code, ConnectError, createClient} from "@connectrpc/connect";
import {afterEach, describe, expect, inject, it} from "vitest";
import {type ClientMessage, ClientMessageSchema, RealtimeService, type WindowState} from "../../../gen/klados/v1/realtime_pb";
import {type ConnectionState, RealtimeClient, type Scheduler} from "../client";
import {createRealtimeTransport} from "../transport";
import {type ApplyResult, WindowModel} from "../window-model";

declare module "vitest" {
  export interface ProvidedContext {
    realtimeUrl: string;
    realtimeControl: string;
  }
}

const url = inject("realtimeUrl");
const controlUrl = inject("realtimeControl");

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
});

/** Real timers, animation frames run only when the test says so. */
class ManualFrames implements Scheduler {
  private readonly queue: (() => void)[] = [];
  frame(cb: () => void): void {
    this.queue.push(cb);
  }
  run(): void {
    for (const cb of this.queue.splice(0)) {
      cb();
    }
  }
  setTimeout(cb: () => void, ms: number): () => void {
    const handle = setTimeout(cb, ms);
    return () => clearTimeout(handle);
  }
  now(): number {
    return Date.now();
  }
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

async function until(cond: () => boolean, ms = 5_000): Promise<void> {
  const deadline = Date.now() + ms;
  while (!cond()) {
    if (Date.now() > deadline) {
      throw new Error("timed out");
    }
    await sleep(5);
  }
}

async function control(pathAndQuery: string): Promise<void> {
  const res = await fetch(`${controlUrl}/${pathAndQuery}`, {method: "POST"});
  expect(res.ok).toBe(true);
}

function connect(frames: Scheduler, creditBytes = 0) {
  const client = new RealtimeClient({transport: createRealtimeTransport(url), scheduler: frames, creditBytes});
  const states: ConnectionState[] = [];
  client.onState((s) => states.push(s));
  clients.push(client);
  client.start();
  return {client, states};
}

describe("realtime contract", () => {
  it("runs a Session and stops sending view data while the client does not ack", async () => {
    await control("rows?gvr=pods&n=50&version=1");
    const frames = new ManualFrames();
    const {client} = connect(frames, 1);
    await until(() => client.state === "live");

    const windows: WindowState[] = [];
    client.openView({gvr: "pods", columnIds: ["name", "n"]}, {limit: 50}, {window: (w) => windows.push(w)});
    await until(() => windows.length === 1);
    expect(windows[0]?.total).toBe(50);
    expect(windows[0]?.rows[1]?.cells[0]?.v).toEqual({case: "s", value: "pod-00001"});
    expect(windows[0]?.rows[1]?.cells[1]?.v).toEqual({case: "i", value: 1n});

    for (const version of [2, 3, 4, 5]) {
      await control(`rows?gvr=pods&n=50&version=${version}`);
    }
    await sleep(300);
    expect(windows).toHaveLength(1);
    expect(client.state).toBe("live");

    frames.run();
    await until(() => windows.length === 2);
    expect(windows[1]?.rows[0]?.version).toBe(5n);
    frames.run();
    await sleep(200);
    expect(windows).toHaveLength(2);
  }, 20_000);

  it("keeps a Session alive on heartbeats and delivers topics", async () => {
    const {client, states} = connect(new ManualFrames());
    await until(() => client.state === "live");
    const events: string[] = [];
    let subscribed = 0;
    client.subscribeTopics(["config:updated"], {
      subscribed: () => subscribed++,
      events: (e) => events.push(...e.events.map((ev) => new TextDecoder().decode(ev.payloadJson))),
    });
    await until(() => subscribed === 1);
    await control("publish?topic=config:updated&payload=42");
    await until(() => events.length === 1);
    expect(events).toEqual(["42"]);

    await sleep(1_500);
    expect(states).toEqual(["live"]);
  }, 20_000);

  it("reconnects and replays after the connection drops", async () => {
    await control("rows?gvr=nodes&n=3&version=1");
    const frames = new ManualFrames();
    const {client, states} = connect(frames);
    await until(() => client.state === "live");
    let resets = 0;
    const windows: WindowState[] = [];
    client.openView({gvr: "nodes"}, {limit: 10}, {reset: () => resets++, window: (w) => windows.push(w)});
    await until(() => windows.length === 1);

    await control("drop");
    await until(() => states.includes("reconnecting"));
    await until(() => windows.length === 2);
    expect(resets).toBe(1);
    expect(windows[1]?.rowIds).toEqual([1, 2, 3]);
    expect(states.at(-1)).toBe("live");
  }, 20_000);

  it("reconnects when the server goes silent", async () => {
    const {client, states} = connect(new ManualFrames());
    await until(() => client.state === "live");
    await control("stall");
    await until(() => states.includes("reconnecting"), 3_000);
    await until(() => states.at(-1) === "live");
  }, 20_000);

  it("ends a Session that sends an oversized message", async () => {
    const rpc = createClient(RealtimeService, createRealtimeTransport(url));
    let release = () => {};
    const done = new Promise<void>((resolve) => {
      release = resolve;
    });
    async function* requests(): AsyncIterable<ClientMessage> {
      yield create(ClientMessageSchema, {msg: {case: "hello", value: {protocolVersion: 1}}});
      yield create(ClientMessageSchema, {
        msg: {case: "subscribeTopics", value: {subId: 1, topics: ["x".repeat(1_100_000)]}},
      });
      await done;
    }
    let code: Code | undefined;
    try {
      for await (const _ of rpc.session(requests())) {
        // drain until the server ends the Session
      }
    } catch (err) {
      code = ConnectError.from(err).code;
    } finally {
      release();
    }
    expect(code).toBe(Code.ResourceExhausted);
  }, 20_000);
});

// The WindowState rules as the frontend applies them (WindowModel), against
// the row ids, forgets and anchors the real Session computes.
describe("window model contract", () => {
  it("keeps the cache invariant and corrects scroll for anchored windows", async () => {
    await control("rows?gvr=anchored&n=100&version=1");
    const frames = new ManualFrames();
    const {client} = connect(frames);
    await until(() => client.state === "live");
    const model = new WindowModel();
    const results: ApplyResult[] = [];
    let resets = 0;
    const view = client.openView(
      {gvr: "anchored", columnIds: ["name"]},
      {offset: 10, limit: 20, anchorUid: "uid-00012", anchorIndex: 12},
      {
        reset: () => {
          resets++;
          model.reset();
        },
        window: (w) => {
          results.push(model.apply(w));
          frames.run();
        },
      },
    );
    await until(() => results.length === 1);
    expect(model.rowAt(12)?.uid).toBe("uid-00012");
    expect(model.rows.size).toBe(20);

    await control("rows?gvr=anchored&n=100&version=2&insert=3");
    await until(() => results.length === 2);
    expect(results[1]).toEqual({applied: true, scrollRows: 3, missing: []});
    expect(model.rowAt(15)?.uid).toBe("uid-00012");
    expect(model.total).toBe(103);

    view.setWindow({offset: 60, limit: 20});
    await until(() => results.length === 3);
    expect(results[2]?.missing).toEqual([]);
    expect(model.rows.size).toBe(20);
    expect(model.rowAt(60)?.uid).toBe("uid-00057");

    view.update({gvr: "anchored", columnIds: ["n"]}, {offset: 0, limit: 5});
    await until(() => results.length === 4);
    expect(model.queryRev).toBe(2);
    expect(model.rows.size).toBe(5);
    expect(model.rowAt(0)?.cells).toHaveLength(1);

    await control("drop");
    await until(() => resets === 1 && results.length === 5);
    expect(results[4]?.missing).toEqual([]);
    expect(model.rowAt(0)?.uid).toBe("ins-00000");
  }, 20_000);
});
