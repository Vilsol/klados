// The real TypeScript transport (connect-bidi-web) against the real Go
// Session and WebSocket handler, so a library upgrade or fork is checked by
// the gate. vitest.contract.setup.ts builds and starts the server,
// internal/realtime/transport/contractserver.

import {create} from "@bufbuild/protobuf";
import {Code, ConnectError, createClient} from "@connectrpc/connect";
import {afterEach, describe, expect, inject, it} from "vitest";
import {
  CellState,
  type ClientMessage,
  ClientMessageSchema,
  ErrorCode,
  ObjectEvent_Type,
  ObjectFidelity,
  RealtimeService,
  SourceState,
  type SubError,
  type WindowState,
} from "../../../gen/klados/v1/realtime_pb";
import {type ConnectionState, RealtimeClient, type Scheduler} from "../client";
import {createRealtimeTransport} from "../transport";
import {ObjectStore} from "../object-store.svelte";
import {PanelStore} from "../panel-store.svelte";
import {ViewObjects} from "../view-objects.svelte";
import {ViewStore} from "../view-store.svelte";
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

/** What a test needs of Node's process; the frontend has no types of Node. */
interface NodeProcess {
  memoryUsage(): {arrayBuffers: number};
  getBuiltinModule(name: "node:v8"): {setFlagsFromString(flags: string): void};
  getBuiltinModule(name: "node:vm"): {runInNewContext(code: string): unknown};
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

    await sleep(3_000);
    expect(states).toEqual(["live"]);
  }, 20_000);

  // patches/@sudorandom__connect-bidi-web@0.3.0.patch
  it("does not keep what it received for as long as the Session lasts", async () => {
    const frames = new ManualFrames();
    const {client} = connect(frames);
    await until(() => client.state === "live");
    let subscribed = 0;
    let received = 0;
    client.subscribeTopics(["config:updated"], {
      subscribed: () => subscribed++,
      events: (e) => {
        received += e.events.length;
      },
    });
    await until(() => subscribed === 1);
    const {process} = globalThis as unknown as {process: NodeProcess};
    process.getBuiltinModule("node:v8").setFlagsFromString("--expose-gc");
    const gc = process.getBuiltinModule("node:vm").runInNewContext("gc") as () => void;
    const held = () => {
      gc();
      return process.memoryUsage().arrayBuffers;
    };
    const before = held();
    const payload = "7".repeat(64 << 10);
    for (let i = 1; i <= 200; i++) {
      await control(`publish?topic=config:updated&payload=${payload}`);
      await until(() => received === i);
      frames.run();
    }
    // V8 frees them after the collection, on another thread.
    await expect.poll(() => held() - before, {timeout: 5_000}).toBeLessThan(20 * payload.length);
  }, 30_000);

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
    await until(() => states.includes("reconnecting"));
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

// ViewStore over the real Session: what the list's scroll correction sees
// when rows churn above the viewport, and across a reconnect.
describe("view store contract", () => {
  const ROWS = 20;

  /** The uids on screen, top to bottom, for a viewport starting at first. */
  function screen(store: ViewStore, first: number): (string | undefined)[] {
    return Array.from({length: ROWS}, (_, i) => store.rowAt(first + i)?.uid);
  }

  /** A ViewStore plus the list's part of the contract: first visible row moves by every anchor shift. */
  async function openStore(gvr: string) {
    const frames = new ManualFrames();
    const {client, states} = connect(frames);
    await until(() => client.state === "live");
    const store = new ViewStore({client, scheduler: frames});
    let first = 0;
    store.onAnchorShift((rows) => {
      first += rows;
    });
    store.open({context: "", gvr, namespaces: [], terms: [], sort: null, columnIds: ["name"]});
    return {
      client,
      states,
      store,
      get first() {
        return first;
      },
      scrollTo(index: number) {
        first = index;
        store.setViewport(index, ROWS);
        frames.run();
      },
      async settle(cond: () => boolean) {
        await until(() => {
          frames.run();
          return cond();
        });
      },
      /** Until the window carries an anchor on the first visible row. */
      async anchored() {
        await until(() => {
          frames.run();
          return store.rowAt(first) !== undefined && client.state === "live";
        });
        await sleep(50);
        frames.run();
        await sleep(50);
      },
    };
  }

  it("keeps the visible rows in place through inserts and removals above, including the anchor's own removal", async () => {
    await control("rows?gvr=churn&n=2000&version=1");
    const env = await openStore("churn");
    await env.settle(() => env.store.total === 2000);

    env.scrollTo(500);
    await env.anchored();
    const reading = screen(env.store, env.first);
    expect(reading[0]).toBe("uid-00500");
    expect(reading.every(Boolean)).toBe(true);

    await control("rows?gvr=churn&n=2000&version=1&insert=5");
    await env.settle(() => env.store.total === 2005);
    expect(env.first).toBe(505);
    expect(screen(env.store, env.first)).toEqual(reading);

    await control("rows?gvr=churn&n=2000&version=1&drop=3&del=10,11");
    await env.settle(() => env.store.total === 1995);
    expect(env.first).toBe(495);
    expect(screen(env.store, env.first)).toEqual(reading);

    // The anchor goes: its nearest neighbour keeps its own place, the rows above fill the gap.
    await control("rows?gvr=churn&n=2000&version=1&drop=3&del=10,11,500");
    await env.settle(() => env.store.total === 1994);
    expect(screen(env.store, env.first).slice(1)).toEqual(reading.slice(1));
  }, 20_000);

  it("survives random churn above the viewport", async () => {
    await control("rows?gvr=random&n=3000&version=1");
    const env = await openStore("random");
    await env.settle(() => env.store.total === 3000);
    env.scrollTo(1500);
    await env.anchored();
    const reading = screen(env.store, env.first);

    let seed = 7;
    const rand = (n: number) => {
      seed = (seed * 1103515245 + 12345) % 2 ** 31;
      return seed % n;
    };
    for (let step = 0; step < 12; step++) {
      const insert = rand(40);
      const drop = rand(300);
      await control(`rows?gvr=random&n=3000&version=1&insert=${insert}&drop=${drop}`);
      await env.settle(() => env.store.total === insert + 3000 - drop);
      expect(screen(env.store, env.first)).toEqual(reading);
    }
  }, 30_000);

  it("keeps the rows on screen, stale, through a reconnect and lands on the same rows", async () => {
    await control("rows?gvr=reconnect&n=1000&version=1");
    const env = await openStore("reconnect");
    await env.settle(() => env.store.total === 1000);
    env.scrollTo(300);
    await env.anchored();
    const reading = screen(env.store, env.first);

    // Stalled first, so the inserted rows can only reach the client in the next Session.
    await control("stall");
    await control("rows?gvr=reconnect&n=1000&version=1&insert=4");
    await until(() => env.states.includes("reconnecting"), 3_000);
    // Dimmed only once reconnecting held for SETTLE_MS; the status is stale at once.
    expect(env.store.listStatus.stale).toBe(true);
    expect(env.store.total).toBe(1000);
    expect(screen(env.store, env.first)).toEqual(reading);

    await env.settle(() => env.client.state === "live" && env.store.total === 1004);
    expect(env.first).toBe(304);
    expect(screen(env.store, env.first)).toEqual(reading);
    expect(env.store.stale).toBe(false);
  }, 20_000);

  it("freezes a selection with ResolveKeys: a replacement afterwards is a different key, not the frozen one", async () => {
    await control("rows?gvr=bulk&n=3&version=1");
    const frames = new ManualFrames();
    const {client} = connect(frames);
    await until(() => client.state === "live");
    let total = 0;
    const view = client.openView({gvr: "bulk"}, {limit: 10}, {window: (w) => { total = w.total; }});
    await until(() => total === 3);
    const frozen = await client.resolveKeys(view);
    expect(frozen.map((k) => k.uid)).toEqual(["uid-00000", "uid-00001", "uid-00002"]);

    // uid-00001 goes away and a new object arrives: what runs is still the frozen list.
    await control("rows?gvr=bulk&n=3&version=2&del=1&insert=1");
    frames.run();
    await sleep(100);
    const now = await client.resolveKeys(view);
    expect(now.map((k) => k.uid)).toEqual(["ins-00000", "uid-00000", "uid-00002"]);
    expect(frozen.map((k) => k.uid)).toEqual(["uid-00000", "uid-00001", "uid-00002"]);
  }, 20_000);

  it("keeps a rows-only ViewObjects (the namespace list, the Related tab) equal to the server's set", async () => {
    await control("rows?gvr=namespaces&n=2&version=1");
    const frames = new ManualFrames();
    const {client} = connect(frames);
    await until(() => client.state === "live");
    const list = new ViewObjects({client, objects: false});
    list.open({context: "", gvr: "namespaces", namespaces: []});
    const names = () => list.rows.map((r) => r.name);
    await until(() => names().length === 2);
    await control("rows?gvr=namespaces&n=3&version=2");
    frames.run();
    await until(() => names().length === 3);
    await control("rows?gvr=namespaces&n=3&version=3&del=0");
    frames.run();
    await until(() => names().length === 2);
    expect(names()).toEqual(["pod-00001", "pod-00002"]);
    list.close();
  }, 20_000);
});

/** Pushes into the Sources of the real object watches; retries until the watch's Source runs. */
async function pushObject(pathAndQuery: string): Promise<void> {
  const deadline = Date.now() + 5_000;
  for (;;) {
    const res = await fetch(`${controlUrl}/${pathAndQuery}`, {method: "POST"});
    expect(res.ok).toBe(true);
    const {matched} = (await res.json()) as {matched: number};
    if (matched > 0) {
      return;
    }
    if (Date.now() > deadline) {
      throw new Error(`no Source for ${pathAndQuery}`);
    }
    await sleep(10);
  }
}

describe("object watch contract", () => {
  const pod = "gvr=core.v1.pods&ns=a&name=web";

  it("follows one object through changes, deletion and recreation under its name", async () => {
    const frames = new ManualFrames();
    const {client} = connect(frames);
    await until(() => client.state === "live");
    const store = new ObjectStore({client});
    store.open({context: "c", gvr: "core.v1.pods", namespace: "a", name: "web", cellIds: ["spec.n", "overview:Node", "nope"]});

    await pushObject(`object/live?${pod}`);
    await until(() => store.status.phase === "missing");
    expect(store.exists).toBe(false);

    await pushObject(`object?${pod}&uid=u1&rv=1&n=3`);
    frames.run();
    await until(() => store.exists && store.status.phase === "live");
    expect(store.uid).toBe("u1");
    expect(store.object?.metadata?.name).toBe("web");
    expect(store.cell("spec.n")?.v).toEqual({case: "i", value: 3n});
    expect(store.cell("nope")?.v.case).toBe("state");

    await pushObject(`object?${pod}&uid=u1&rv=2&n=4`);
    frames.run();
    await until(() => store.cell("spec.n")?.v.value === 4n);

    await pushObject(`object/delete?${pod}&uid=u1`);
    frames.run();
    await until(() => store.deleted);
    expect(store.object?.metadata?.uid).toBe("u1");

    await pushObject(`object?${pod}&uid=u2&rv=5&n=1`);
    frames.run();
    await until(() => store.exists && store.uid === "u2");
    expect(store.deleted).toBe(false);
    store.close();
  }, 20_000);

  it("shows the object again, current, after the connection drops", async () => {
    const frames = new ManualFrames();
    const {client, states} = connect(frames);
    await until(() => client.state === "live");
    const store = new ObjectStore({client});
    store.open({context: "c", gvr: "core.v1.pods", namespace: "b", name: "db"});
    await pushObject("object?gvr=core.v1.pods&ns=b&name=db&uid=d1&rv=1&n=1");
    frames.run();
    await until(() => store.exists);

    await control("drop");
    await until(() => states.includes("reconnecting"));
    expect(store.object?.metadata?.uid).toBe("d1");
    await until(() => client.state === "live", 10_000);
    await pushObject("object?gvr=core.v1.pods&ns=b&name=db&uid=d1&rv=2&n=7");
    frames.run();
    const n = () => (store.object?.spec as {n?: number} | undefined)?.n;
    await until(() => store.exists && store.status.phase === "live" && n() === 7, 10_000);
    store.close();
  }, 30_000);
});

describe("object stream contract", () => {
  it("streams a snapshot then changes, and fails past the cap", async () => {
    const frames = new ManualFrames();
    const {client} = connect(frames);
    await until(() => client.state === "live");
    expect(client.hasFeature("object_stream")).toBe(true);
    const objects = new Map<string, string>();
    let snapshotEnd = false;
    let error: SubError | undefined;
    client.watchObjects(
      {context: "c", gvr: "core.v1.configmaps", namespace: "", plugin: "p"},
      {
        reset: () => objects.clear(),
        events: (e) => {
          snapshotEnd ||= e.snapshotEnd;
          for (const ev of e.events) {
            if (ev.type === ObjectEvent_Type.DELETED) {
              objects.delete(ev.uid);
            } else {
              objects.set(ev.uid, ev.name);
            }
          }
        },
        error: (e) => {
          error = e;
        },
      },
    );
    const cm = (i: number) => `object?gvr=core.v1.configmaps&ns=a&name=cm${i}&uid=c${i}&rv=1&n=${i}`;
    await pushObject(cm(1));
    frames.run();
    await until(() => snapshotEnd && objects.get("c1") === "cm1");
    await pushObject("object/delete?gvr=core.v1.configmaps&ns=a&name=cm1&uid=c1");
    frames.run();
    await until(() => !objects.has("c1"));
    for (let i = 2; i <= 7; i++) {
      await pushObject(cm(i));
      frames.run();
    }
    await until(() => error !== undefined);
    expect(error?.code).toBe(ErrorCode.RESOURCE_EXHAUSTED);
  }, 20_000);
});

async function panels(op: string): Promise<number> {
  const res = await fetch(`${controlUrl}/panel/${op}`, {method: "POST"});
  expect(res.ok).toBe(true);
  return Number(await res.text());
}

describe("panel contract", () => {
  it("opens a panel, gets its first model at once, follows it through a drop and learns when it ends", async () => {
    const frames = new ManualFrames();
    const {client} = connect(frames);
    await until(() => client.state === "live");
    expect(client.hasFeature("panels")).toBe(true);
    expect(client.hasFeature("model/1.0")).toBe(true);
    const store = new PanelStore(client);
    store.open({plugin: "p", slot: "detailTab", templateId: "t", context: "k1", object: {gvr: "core.v1.nodes", name: "worker-a"}});
    await until(() => store.status.phase === "loading");
    expect(await panels("echo")).toBe(1);
    await until(() => store.status.phase === "live");
    expect(JSON.stringify(store.model)).toContain("worker-a #2");

    // Other namespaces are another evaluation; the same again joins no newer one.
    const live = store.state?.revision ?? 0n;
    store.setHost({namespaces: ["a"], locale: "de"});
    await until(() => store.status.phase === "loading");
    expect(store.state?.revision).not.toBe(live);
    await panels("echo");
    await until(() => store.status.phase === "live");

    // The new Session opens the panel again and gets a full state.
    await control("drop");
    await until(() => store.status.phase === "reconnecting");
    expect(store.model).toBeDefined();
    await until(() => client.state === "live" && store.state !== undefined);
    const reopened = store.state?.revision ?? 0n;
    await panels("echo");
    await until(() => (store.state?.revision ?? 0n) > reopened && store.status.phase === "live");
    expect(JSON.stringify(store.model)).toContain("worker-a #");

    expect(await panels("end?message=cluster%20k1%20was%20disconnected")).toBe(1);
    await until(() => store.status.phase === "failed");
    expect(store.status.message).toBe("cluster k1 was disconnected");
    store.close();
  }, 20_000);
});

// A slow load through the real View (internal/realtime/view) and Session:
// the server's provisional order, status ordering and progress, and the
// client's pinning and display rules, together. e2e/browser.mjs checks the
// same in Chromium against `--fake-cluster ttfb_ms=…,bytes_per_s=…`.
describe("slow load contract", () => {
  it("appends below the rows shown, never says empty, then sorts once keeping the pinned row in place", async () => {
    const frames = new ManualFrames();
    const {client} = connect(frames);
    await until(() => client.state === "live");
    const store = new ViewStore({client, scheduler: frames});
    let pinned = 5;
    const shifts: number[] = [];
    store.setPin(() => pinned);
    store.onAnchorShift((n) => {
      shifts.push(n);
      pinned += n;
    });
    let first = 0;
    store.onAnchorShift((n) => {
      first += n;
    });
    const SCREEN = 20;
    const screen = () => Array.from({length: SCREEN}, (_, i) => store.rowAt(first + i)?.uid);
    const shown: string[] = [];
    const sample = () => {
      const s = `${store.body}/${store.shownStatus.phase}`;
      if (shown.at(-1) !== s) {
        shown.push(s);
      }
      if (store.status?.state === SourceState.LIVE) {
        expect(store.total).toBe(300);
      }
    };
    const pump = (cond: () => boolean) =>
      until(() => {
        frames.run();
        sample();
        return cond();
      });
    store.open({context: "c", gvr: "core.v1.secrets", namespaces: [], terms: [], sort: {columnId: "spec.n", descending: true}, columnIds: ["metadata.name", "spec.n"]});
    store.setViewport(0, SCREEN);
    await pushObject("load?gvr=core.v1.secrets&op=begin&expected=300");
    await pump(() => store.loaded && store.status?.state === SourceState.SYNCING);
    await sleep(200);
    await pump(() => true);

    let before = screen();
    for (let batch = 0; batch < 6; batch++) {
      await pushObject(`load?gvr=core.v1.secrets&op=rows&from=${batch * 50}&to=${(batch + 1) * 50}&expected=300`);
      await pump(() => store.total === (batch + 1) * 50 && store.status?.loaded === (batch + 1) * 50);
      const now = screen();
      before.forEach((uid, i) => {
        if (uid !== undefined) {
          expect(now[i]).toBe(uid);
        }
      });
      expect(store.provisional).toBe(true);
      expect(store.shownStatus.label).toBe(`Syncing ${((batch + 1) * 50).toLocaleString()} of 300`);
      before = now;
      await sleep(20);
    }
    const pinnedUid = store.rowAt(pinned)?.uid;
    expect(pinnedUid).toBe("s-00005");
    await sleep(50);
    frames.run();
    await sleep(50);

    await pushObject("load?gvr=core.v1.secrets&op=end&expected=300");
    await pump(() => store.status?.state === SourceState.LIVE && store.sortApplied === 1);
    // Sorted by spec.n, highest first, in one state: s-00005 moved from 5 to 294.
    expect(store.provisional).toBe(false);
    expect(store.rowAt(294)?.uid).toBe("s-00005");
    expect(pinned).toBe(294);
    expect(shifts.reduce((a, b) => a + b, 0)).toBe(289);
    expect(store.rowAt(first + 5)?.uid).toBe(pinnedUid);
    expect(shown).toEqual(["skeleton/syncing", "rows/syncing", "rows/live"]);
  }, 30_000);

  /**
   * 300 rows loaded in six batches under a sort by spec.n, highest first,
   * with the list at the given position (first row at least partly visible,
   * first row fully visible) from the third batch on and nothing pinned. The
   * list's part: its position moves by every anchor shift.
   */
  async function scrolledLoad(gvr: string, at: {first: number; full: number}) {
    const frames = new ManualFrames();
    const {client} = connect(frames);
    await until(() => client.state === "live");
    const store = new ViewStore({client, scheduler: frames});
    let shift = 0;
    store.onAnchorShift((n) => {
      shift += n;
    });
    const pump = (cond: () => boolean) =>
      until(() => {
        frames.run();
        return cond();
      });
    store.open({context: "c", gvr, namespaces: [], terms: [], sort: {columnId: "spec.n", descending: true}, columnIds: ["metadata.name", "spec.n"]});
    store.setViewport(0, 20);
    await pushObject(`load?gvr=${gvr}&op=begin&expected=300`);
    let seen: string | undefined;
    for (let batch = 0; batch < 6; batch++) {
      await pushObject(`load?gvr=${gvr}&op=rows&from=${batch * 50}&to=${(batch + 1) * 50}&expected=300`);
      await pump(() => store.total === (batch + 1) * 50);
      if (batch === 2) {
        store.setViewport(at.first, 20, at.full);
        await pump(() => store.rowAt(at.full) !== undefined);
        seen = store.rowAt(at.full)?.uid;
      }
      if (batch >= 2) {
        // Rows already shown do not move while the load runs.
        expect(store.rowAt(at.full + shift)?.uid).toBe(seen);
        expect(shift).toBe(0);
      }
      await sleep(50);
      frames.run();
    }
    await pushObject(`load?gvr=${gvr}&op=end&expected=300`);
    await pump(() => store.status?.state === SourceState.LIVE && store.sortApplied === 1);
    return {store, seen, shift};
  }

  it("keeps the first fully visible row in place when the sort applies and nothing is pinned", async () => {
    // Row 40 is cut off at the top of the screen, 41 the first one fully visible.
    const {store, seen, shift} = await scrolledLoad("batch.v1.jobs", {first: 40, full: 41});
    expect(seen).toBe("s-00041");
    // Sorted by spec.n, highest first: s-00041 moved from 41 to 258, and the list with it.
    expect(shift).toBe(258 - 41);
    expect(store.rowAt(41 + shift)?.uid).toBe(seen);
    store.close();
  }, 30_000);

  it("shows the first rows of the sorted list when the sort applies at the top", async () => {
    const {store, shift} = await scrolledLoad("batch.v1.cronjobs", {first: 0, full: 0});
    expect(shift).toBe(0);
    expect(store.rowAt(0)?.uid).toBe("s-00299");
    store.close();
  }, 30_000);
});

// Load plans through the real View, reference Stores and Session: a
// metadata-first load whose details fill in place under a sort that needs
// them, and details that wait for demand (section 22.9).
describe("details contract", () => {
  async function matched(pathAndQuery: string): Promise<number> {
    const res = await fetch(`${controlUrl}/${pathAndQuery}`, {method: "POST"});
    expect(res.ok).toBe(true);
    return ((await res.json()) as {matched: number}).matched;
  }

  const firstSweep = async (gvr: string, n: number, pump: (cond: () => boolean) => Promise<void>, store: ViewStore) => {
    await pushObject(`load?gvr=${gvr}&step=first&op=begin&expected=${n}`);
    await pushObject(`load?gvr=${gvr}&step=first&op=rows&from=0&to=${n}&expected=${n}`);
    await pushObject(`load?gvr=${gvr}&step=first&op=end&expected=${n}`);
    await pump(() => store.total === n && store.status?.state === SourceState.LIVE && (store.status?.detailsPending ?? 0) === n);
  };

  it("fills details in place under a sort that needs them, then sorts once keeping the pinned row", async () => {
    const gvr = "apps.v1.deployments";
    await control(`plan?context=c&gvr=${gvr}&sweep=always`);
    const frames = new ManualFrames();
    const {client} = connect(frames);
    await until(() => client.state === "live");
    expect(client.hasFeature("load_details")).toBe(true);
    const store = new ViewStore({client, scheduler: frames});
    let pinned = 5;
    let first = 0;
    store.setPin(() => pinned);
    store.onAnchorShift((n) => {
      pinned += n;
      first += n;
    });
    const SCREEN = 20;
    const screen = () => Array.from({length: SCREEN}, (_, i) => store.rowAt(first + i)?.uid);
    const pump = (cond: () => boolean) =>
      until(() => {
        frames.run();
        return cond();
      });
    store.open({context: "c", gvr, namespaces: [], terms: [], sort: {columnId: "spec.n", descending: true}, columnIds: ["metadata.name", "spec.n"]});
    store.setViewport(0, SCREEN);
    await firstSweep(gvr, 100, pump, store);

    // Rows are complete; spec.n waits for details, so the sort does too.
    expect(store.details).toMatchObject({kind: "loading", label: "Loading details 0 of 100"});
    expect(store.listStatus).toMatchObject({phase: "live", details: "loading"});
    expect(store.provisional).toBe(true);
    const r5 = store.rowAt(5);
    expect(r5 && store.cell(r5, "spec.n")?.v).toEqual({case: "state", value: CellState.PENDING});
    expect(r5?.fidelity).toBe(ObjectFidelity.METADATA);
    const pinnedUid = store.rowAt(pinned)?.uid;

    // The full sweep starts once the metadata sweep has loaded.
    await pushObject(`load?gvr=${gvr}&op=begin&expected=100`);
    let before = screen();
    for (let batch = 0; batch < 4; batch++) {
      await pushObject(`load?gvr=${gvr}&op=rows&from=${batch * 25}&to=${(batch + 1) * 25}&expected=100`);
      if (batch < 3) {
        await pump(() => {
          const r = store.rowAt(batch * 25);
          return !!r && store.cell(r, "spec.n")?.v.case === "i";
        });
        expect(screen()).toEqual(before);
        expect(store.provisional).toBe(true);
        before = screen();
      }
      await sleep(20);
    }
    await pushObject(`load?gvr=${gvr}&op=end&expected=100`);
    await pump(() => store.sortApplied === 1 && store.details === undefined);
    // Sorted by spec.n, highest first, in one state: the pinned row moved from 5 to 94 and stayed in place on screen.
    expect(store.provisional).toBe(false);
    expect(store.rowAt(94)?.uid).toBe(pinnedUid);
    expect(pinned).toBe(94);
    expect(store.rowAt(first + 5)?.uid).toBe(pinnedUid);
    expect(store.rowAt(94)?.fidelity).toBe(ObjectFidelity.UNSPECIFIED);
    expect(store.listStatus.label).toBe("Live");
    store.close();
  }, 30_000);

  it("keeps the first fully visible row in place when a sort waiting for details applies and nothing is pinned", async () => {
    const gvr = "apps.v1.statefulsets";
    await control(`plan?context=c&gvr=${gvr}&sweep=always`);
    const frames = new ManualFrames();
    const {client} = connect(frames);
    await until(() => client.state === "live");
    const store = new ViewStore({client, scheduler: frames});
    let shift = 0;
    store.onAnchorShift((n) => {
      shift += n;
    });
    const pump = (cond: () => boolean) =>
      until(() => {
        frames.run();
        return cond();
      });
    store.open({context: "c", gvr, namespaces: [], terms: [], sort: {columnId: "spec.n", descending: true}, columnIds: ["metadata.name", "spec.n"]});
    store.setViewport(0, 20);
    await firstSweep(gvr, 100, pump, store);
    expect(store.provisional).toBe(true);
    // Row 40 is cut off at the top of the screen, 41 the first one fully visible.
    store.setViewport(40, 20, 41);
    await pump(() => store.rowAt(41) !== undefined);
    await sleep(50);
    frames.run();
    const seen = store.rowAt(41)?.uid;
    expect(seen).toBe("s-00041");

    await pushObject(`load?gvr=${gvr}&op=begin&expected=100`);
    await pushObject(`load?gvr=${gvr}&op=rows&from=0&to=100&expected=100`);
    await pushObject(`load?gvr=${gvr}&op=end&expected=100`);
    await pump(() => store.sortApplied === 1 && store.details === undefined);
    // Sorted by spec.n, highest first: s-00041 moved from 41 to 58, and the list with it.
    expect(shift).toBe(58 - 41);
    expect(store.rowAt(41 + shift)?.uid).toBe(seen);
    store.close();
  }, 30_000);

  it("waits for Load details when the full sweep is on demand", async () => {
    const gvr = "apps.v1.replicasets";
    await control(`plan?context=c&gvr=${gvr}&sweep=onDemand`);
    const frames = new ManualFrames();
    const {client} = connect(frames);
    await until(() => client.state === "live");
    const store = new ViewStore({client, scheduler: frames});
    const pump = (cond: () => boolean) =>
      until(() => {
        frames.run();
        return cond();
      });
    store.open({context: "c", gvr, namespaces: [], terms: [], sort: {columnId: "metadata.name", descending: false}, columnIds: ["metadata.name", "spec.n"]});
    store.setViewport(0, 20);
    await firstSweep(gvr, 20, pump, store);
    await pump(() => store.details?.kind === "on-demand");
    expect(store.listStatus).toMatchObject({phase: "live", label: "Details not loaded", details: "on-demand"});
    // Sorted by a metadata column: not provisional, and nothing asks for details.
    expect(store.provisional).toBe(false);
    await sleep(100);
    expect(await matched(`load?gvr=${gvr}&op=begin&expected=20`)).toBe(0);

    store.loadDetails();
    await pushObject(`load?gvr=${gvr}&op=begin&expected=20`);
    await pump(() => store.details?.kind === "loading");
    await pushObject(`load?gvr=${gvr}&op=rows&from=0&to=20&expected=20`);
    await pushObject(`load?gvr=${gvr}&op=end&expected=20`);
    await pump(() => store.details === undefined);
    const r = store.rowAt(3);
    expect(r && store.cell(r, "spec.n")?.v).toEqual({case: "i", value: 3n});
    store.close();
  }, 30_000);
});
