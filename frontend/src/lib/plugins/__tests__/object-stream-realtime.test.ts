import {Events} from "@wailsio/runtime";
import {afterEach, describe, expect, it, vi} from "vitest";
import {ErrorCode, ObjectEvent_Type, ObjectFidelity, SubKind} from "../../../gen/klados/v1/realtime_pb";
import {ListResourcesWithVersion} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import {
  realtimeObjectStream,
  sessionObjectStream,
  setObjectStreamTransport,
  watchObjects,
  type ObjectStreamEvent,
} from "$lib/plugins/object-stream";
import {RealtimeClient} from "$lib/realtime/client";
import {FakeScheduler, FakeServer, type FakeSession, tick} from "$lib/realtime/__tests__/fake";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  ListResourcesWithVersion: vi.fn(() => new Promise(() => {})),
  StartWatch: vi.fn(),
  StopWatch: vi.fn(),
}));

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
  setObjectStreamTransport(null);
  vi.mocked(ListResourcesWithVersion).mockClear();
  vi.mocked(Events.On).mockClear();
});

async function connected(features = ["object_stream"]) {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome(45, features);
  await tick();
  return {server, scheduler, client, session};
}

const params = (gvr = "core.v1.secrets") => ({context: "kind", gvr, namespace: "", plugin: "p"});
const uidOf = (e: ObjectStreamEvent) => (e.object as {metadata?: {uid?: string}} | undefined)?.metadata?.uid;
const trace = (events: ObjectStreamEvent[]) => events.map((e) => (uidOf(e) ? `${e.type}:${uidOf(e)}` : e.type));

function snapshot(session: FakeSession, streamId: number, uids: string[]) {
  session.send({
    case: "objectEvents",
    value: {
      streamId,
      snapshotEnd: true,
      events: uids.map((uid) => ({type: ObjectEvent_Type.ADDED, uid, namespace: "a", name: uid, objectJson: encode(secret(uid)), fidelity: ObjectFidelity.FULL})),
    },
  });
}

function streamError(session: FakeSession, streamId: number, code: ErrorCode, message: string) {
  session.send({case: "subError", value: {kind: SubKind.OBJECT_STREAM, id: streamId, code, message}});
}

const encode = (v: unknown) => new TextEncoder().encode(JSON.stringify(v));
const secret = (uid: string, extra: Record<string, unknown> = {}) => ({apiVersion: "v1", kind: "Secret", metadata: {uid, name: uid, namespace: "a"}, ...extra});

describe("realtime plugin object stream", () => {
  it("delivers the snapshot and changes, marking metadata-only objects partial", async () => {
    const server = new FakeServer();
    const client = new RealtimeClient({transport: server.transport, scheduler: new FakeScheduler(), random: () => 0.5});
    clients.push(client);
    client.start();
    const session = await server.session(0);
    session.welcome(45, ["object_stream", "load_details"]);
    await tick();

    const events: ObjectStreamEvent[] = [];
    const onError = vi.fn();
    const stop = realtimeObjectStream(client).watch({context: "kind", gvr: "core.v1.secrets", namespace: "", plugin: "p"}, (e) => events.push(e), onError);
    await session.waitFor("watchObjects");
    const req = session.of("watchObjects")[0];
    expect(req).toMatchObject({context: "kind", gvr: "core.v1.secrets", namespace: "", plugin: "p"});
    const streamId = req?.streamId ?? 0;

    session.send({
      case: "objectEvents",
      value: {
        streamId,
        snapshotEnd: true,
        events: [
          {type: ObjectEvent_Type.ADDED, uid: "h1", namespace: "a", name: "h1", objectJson: encode(secret("h1", {type: "helm.sh/release.v1"})), fidelity: ObjectFidelity.METADATA},
          {type: ObjectEvent_Type.ADDED, uid: "o1", namespace: "a", name: "o1", objectJson: encode(secret("o1", {data: {k: ""}})), fidelity: ObjectFidelity.FULL},
          {type: ObjectEvent_Type.ADDED, uid: "x1", namespace: "a", name: "x1", objectJson: encode(secret("x1"))},
        ],
      },
    });
    await tick();
    await tick();
    expect(events.map((e) => [e.type, (e.object as {metadata?: {uid?: string}} | undefined)?.metadata?.uid, e.partial])).toEqual([
      ["SNAPSHOT_BEGIN", undefined, undefined],
      ["ADDED", "h1", true],
      ["ADDED", "o1", undefined],
      ["ADDED", "x1", undefined],
      ["SNAPSHOT_END", undefined, undefined],
    ]);
    expect(Object.hasOwn(events[2] ?? {}, "partial")).toBe(false);

    session.send({
      case: "objectEvents",
      value: {
        streamId,
        events: [
          {type: ObjectEvent_Type.MODIFIED, uid: "h1", namespace: "a", name: "h1", objectJson: encode(secret("h1", {data: {release: ""}})), fidelity: ObjectFidelity.FULL},
          {type: ObjectEvent_Type.DELETED, uid: "o1", namespace: "a", name: "o1"},
        ],
      },
    });
    await tick();
    await tick();
    expect(events.slice(5).map((e) => [e.type, (e.object as {metadata?: {uid?: string}} | undefined)?.metadata?.uid, e.partial])).toEqual([
      ["MODIFIED", "h1", undefined],
      ["DELETED", "o1", undefined],
    ]);

    stop();
    await session.waitFor("unwatchObjects");
    expect(onError).not.toHaveBeenCalled();
  });

  it("tells the plugin when the server ends a watch past the object cap, and delivers nothing after", async () => {
    const {client, session} = await connected();
    const events: ObjectStreamEvent[] = [];
    const onError = vi.fn();
    const stop = realtimeObjectStream(client).watch(params(), (e) => events.push(e), onError);
    await session.waitFor("watchObjects");
    const id = session.of("watchObjects")[0]?.streamId ?? 0;
    snapshot(session, id, ["a"]);
    streamError(session, id, ErrorCode.RESOURCE_EXHAUSTED, "too many objects for an object stream: more than 2000 objects; use a view");
    snapshot(session, id, ["b"]);
    await tick();
    await tick();

    expect(trace(events)).toEqual(["SNAPSHOT_BEGIN", "ADDED:a", "SNAPSHOT_END"]);
    expect(onError).toHaveBeenCalledTimes(1);
    expect(onError.mock.calls[0]?.[0]).toBeInstanceOf(Error);
    expect(onError.mock.calls[0]?.[0].message).toBe("too many objects for an object stream: more than 2000 objects; use a view");
    stop();
    await tick();
    expect(session.of("unwatchObjects")).toEqual([]);
  });

  it("refuses a watch past the server's stream limit without disturbing the others", async () => {
    const {client, session} = await connected();
    const transport = realtimeObjectStream(client);
    const seen: ObjectStreamEvent[][] = [];
    const errors: Error[][] = [];
    for (let i = 0; i < 17; i++) {
      seen.push([]);
      errors.push([]);
      transport.watch(params(), (e) => seen[i]?.push(e), (err) => errors[i]?.push(err));
    }
    await session.waitFor("watchObjects", 17);
    const ids = session.of("watchObjects").map((w) => w.streamId);
    streamError(session, ids[16] ?? 0, ErrorCode.RESOURCE_EXHAUSTED, "at most 16 object streams per window");
    for (const id of ids.slice(0, 16)) {
      snapshot(session, id, ["a"]);
    }
    await tick();
    await tick();

    expect(errors[16]?.map((e) => e.message)).toEqual(["at most 16 object streams per window"]);
    expect(seen[16]).toEqual([]);
    for (let i = 0; i < 16; i++) {
      expect(errors[i]).toEqual([]);
      expect(trace(seen[i] ?? [])).toEqual(["SNAPSHOT_BEGIN", "ADDED:a", "SNAPSHOT_END"]);
    }
  });

  it("releases the stream on unsubscribe and ignores its late events", async () => {
    const {client, session} = await connected();
    const events: ObjectStreamEvent[] = [];
    const stop = realtimeObjectStream(client).watch(params(), (e) => events.push(e), vi.fn());
    await session.waitFor("watchObjects");
    const id = session.of("watchObjects")[0]?.streamId ?? 0;
    stop();
    await session.waitFor("unwatchObjects");
    expect(session.of("unwatchObjects")).toEqual([expect.objectContaining({streamId: id})]);
    snapshot(session, id, ["a"]);
    await tick();
    await tick();
    expect(events).toEqual([]);
  });

  it("replays a full snapshot after a Session reconnect, so the plugin rebuilds instead of missing changes", async () => {
    const {server, scheduler, client, session} = await connected();
    const events: ObjectStreamEvent[] = [];
    realtimeObjectStream(client).watch(params(), (e) => events.push(e), vi.fn());
    await session.waitFor("watchObjects");
    const id = session.of("watchObjects")[0]?.streamId ?? 0;
    snapshot(session, id, ["a", "b"]);
    await tick();
    await tick();

    session.end();
    await tick();
    await scheduler.advance(5000);
    const next = await server.session(1);
    next.welcome(45, ["object_stream"]);
    await next.waitFor("watchObjects");
    expect(next.of("watchObjects")[0]?.streamId).toBe(id);
    snapshot(next, id, ["b", "c"]);
    await tick();
    await tick();

    expect(trace(events)).toEqual(["SNAPSHOT_BEGIN", "ADDED:a", "ADDED:b", "SNAPSHOT_END", "SNAPSHOT_BEGIN", "ADDED:b", "ADDED:c", "SNAPSHOT_END"]);
  });

  it("keeps delivering to every watch when one plugin's callback throws", async () => {
    const {client, session} = await connected();
    setObjectStreamTransport(sessionObjectStream(() => client));
    const bad: ObjectStreamEvent[] = [];
    const good: ObjectStreamEvent[] = [];
    watchObjects(params(), (e) => {
      bad.push(e);
      throw new Error("plugin bug");
    }, vi.fn());
    watchObjects(params(), (e) => good.push(e), vi.fn());
    await session.waitFor("watchObjects", 2);
    const [first, second] = session.of("watchObjects").map((w) => w.streamId);
    snapshot(session, first ?? 0, ["a"]);
    snapshot(session, second ?? 0, ["a"]);
    await tick();
    await tick();

    expect(trace(bad)).toEqual(["SNAPSHOT_BEGIN", "ADDED:a", "SNAPSHOT_END"]);
    expect(trace(good)).toEqual(["SNAPSHOT_BEGIN", "ADDED:a", "SNAPSHOT_END"]);
    expect(client.state).toBe("live");
  });
});

describe("plugin watch transport choice", () => {
  it("uses the Session's object stream when the Session offers it, waiting for the first Welcome", async () => {
    const server = new FakeServer();
    const client = new RealtimeClient({transport: server.transport, scheduler: new FakeScheduler(), random: () => 0.5});
    clients.push(client);
    client.start();
    const events: ObjectStreamEvent[] = [];
    sessionObjectStream(() => client).watch(params(), (e) => events.push(e), vi.fn());
    const session = await server.session(0);
    await tick();
    expect(session.of("watchObjects")).toEqual([]);

    session.welcome(45, ["object_stream"]);
    await session.waitFor("watchObjects");
    await tick();
    expect(session.of("watchObjects")).toHaveLength(1);
    snapshot(session, session.of("watchObjects")[0]?.streamId ?? 0, ["a"]);
    await tick();
    await tick();
    expect(trace(events)).toEqual(["SNAPSHOT_BEGIN", "ADDED:a", "SNAPSHOT_END"]);
    expect(ListResourcesWithVersion).not.toHaveBeenCalled();
    expect(vi.mocked(Events.On).mock.calls.filter((c) => String(c[0]).startsWith("watch:"))).toEqual([]);
  });

  it("falls back to the list-and-watch stream when the Session does not offer it", async () => {
    const {client, session} = await connected([]);
    sessionObjectStream(() => client).watch(params(), vi.fn(), vi.fn());
    await tick();
    expect(session.of("watchObjects")).toEqual([]);
    expect(ListResourcesWithVersion).toHaveBeenCalledWith("kind", "core.v1.secrets", "");
  });

  it("does not open a stream for a watch stopped before the first Welcome", async () => {
    const server = new FakeServer();
    const client = new RealtimeClient({transport: server.transport, scheduler: new FakeScheduler(), random: () => 0.5});
    clients.push(client);
    client.start();
    const stop = sessionObjectStream(() => client).watch(params(), vi.fn(), vi.fn());
    stop();
    const session = await server.session(0);
    session.welcome(45, ["object_stream"]);
    await tick();
    await tick();
    expect(session.of("watchObjects")).toEqual([]);
  });

  it("tells a waiting watch when the Session is gone for good", async () => {
    const server = new FakeServer();
    const client = new RealtimeClient({transport: server.transport, scheduler: new FakeScheduler(), random: () => 0.5});
    clients.push(client);
    client.start();
    const onError = vi.fn();
    sessionObjectStream(() => client).watch(params(), vi.fn(), onError);
    client.close();
    expect(onError).toHaveBeenCalledWith(expect.objectContaining({message: "watching core.v1.secrets failed: the realtime session is unavailable"}));
  });
});
