import {afterEach, describe, expect, it, vi} from "vitest";
import {create} from "@bufbuild/protobuf";
import {ErrorCode, ObjectFidelity, ObjectStateSchema, SourceState, SubKind} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import {fromCache} from "../cache-marks";
import {cellValue} from "../cells";
import {ObjectStore, objectStatus} from "../object-store.svelte";
import {FakeScheduler, FakeServer, type FakeSession, tick} from "./fake";
import {type Obj, sendObject} from "./scripted-objects";

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
});

function pod(uid: string, phase = "Running"): Obj {
  return {kind: "Pod", metadata: {uid, name: "web-1", namespace: "default"}, status: {phase}};
}

async function setup(fallback?: () => Promise<Obj | undefined>) {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5, backoff: {initialMs: 10, maxMs: 10}});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome();
  await tick();
  const store = new ObjectStore({client, fallback});
  store.open({context: "kind", gvr: "core.v1.pods", namespace: "default", name: "web-1", cellIds: ["overview:Status", "action:restart"]});
  await session.waitFor("watchObject");
  return {server, scheduler, client, session, store};
}

function watchId(session: FakeSession): number {
  return session.of("watchObject").at(-1)?.watchId ?? 0;
}

describe("ObjectStore", () => {
  it("asks for the object and the detail cells, then follows add, change and delete", async () => {
    const {session, store} = await setup();
    expect(session.of("watchObject")[0]).toMatchObject({
      context: "kind",
      gvr: "core.v1.pods",
      namespace: "default",
      name: "web-1",
      includeObject: true,
      cellIds: ["overview:Status", "action:restart"],
    });
    const id = watchId(session);

    sendObject(session, id, {state: SourceState.SYNCING});
    await tick();
    expect(store.status.phase).toBe("syncing");
    expect(store.object).toBeUndefined();

    sendObject(session, id, {object: pod("u1"), version: 1n, cells: [{v: {case: "s", value: "Running"}}, {v: {case: "b", value: false}}]});
    await tick();
    expect(store.status.phase).toBe("live");
    expect(store.object?.metadata?.uid).toBe("u1");
    expect(cellValue(store.cell("overview:Status"))).toBe("Running");
    expect(cellValue(store.cell("action:restart"))).toBe(false);

    sendObject(session, id, {object: pod("u1", "Failed"), version: 2n, cells: [{v: {case: "s", value: "Failed"}}, {v: {case: "b", value: true}}]});
    await tick();
    expect((store.object?.status as {phase: string}).phase).toBe("Failed");
    expect(cellValue(store.cell("overview:Status"))).toBe("Failed");
    expect(cellValue(store.cell("action:restart"))).toBe(true);

    sendObject(session, id, {});
    await tick();
    expect(store.deleted).toBe(true);
    expect(store.status.phase).toBe("deleted");
    expect(store.object?.metadata?.uid).toBe("u1");

    sendObject(session, id, {object: pod("u2"), version: 3n});
    await tick();
    expect(store.deleted).toBe(false);
    expect(store.uid).toBe("u2");
    expect(store.object?.metadata?.uid).toBe("u2");
  });

  it("keeps the last object through a reconnect and replays the watch", async () => {
    const {server, scheduler, session, store} = await setup();
    sendObject(session, watchId(session), {object: pod("u1"), version: 1n});
    await tick();
    session.end();
    await tick();
    expect(store.status.phase).toBe("reconnecting");
    expect(store.status.stale).toBe(true);
    expect(store.object?.metadata?.uid).toBe("u1");

    await scheduler.advance(20);
    const next = await server.session(1);
    next.welcome();
    await next.waitFor("watchObject");
    expect(next.of("watchObject")[0]?.name).toBe("web-1");
    expect(store.status.phase).toBe("connecting");
    expect(store.object?.metadata?.uid).toBe("u1");

    sendObject(next, watchId(next), {object: pod("u1", "Succeeded"), version: 5n});
    await tick();
    expect(store.status.phase).toBe("live");
    expect((store.object?.status as {phase: string}).phase).toBe("Succeeded");
  });

  it("tells a missing object from a deleted one and reports forbidden", async () => {
    const {session, store} = await setup();
    const id = watchId(session);
    sendObject(session, id, {});
    await tick();
    expect(store.status.phase).toBe("missing");
    expect(store.deleted).toBe(false);

    sendObject(session, id, {state: SourceState.FORBIDDEN, message: "pods is forbidden"});
    await tick();
    expect(store.status).toMatchObject({phase: "forbidden", message: "pods is forbidden"});
  });

  it("surfaces a refused watch", async () => {
    const {session, store} = await setup();
    session.send({case: "subError", value: {kind: SubKind.OBJECT_WATCH, id: watchId(session), code: ErrorCode.UNIMPLEMENTED, message: ""}});
    await tick();
    expect(store.status.phase).toBe("failed");
  });

  it("reads the object through the fallback when the Store keeps no bytes", async () => {
    const fallback = vi.fn().mockResolvedValue(pod("u1", "Pending"));
    const {session, store} = await setup(fallback);
    const id = watchId(session);
    sendObject(session, id, {object: pod("u1"), version: 1n, rowsOnly: true});
    await tick();
    expect(fallback).toHaveBeenCalledTimes(1);
    expect((store.object?.status as {phase: string}).phase).toBe("Pending");

    sendObject(session, id, {object: pod("u1"), version: 1n, rowsOnly: true});
    await tick();
    expect(fallback).toHaveBeenCalledTimes(1);
    sendObject(session, id, {object: pod("u1"), version: 2n, rowsOnly: true});
    await tick();
    expect(fallback).toHaveBeenCalledTimes(2);
  });

  it("drops a fallback read of the previous target that answers after a re-target", async () => {
    let answer: (o: Obj) => void = () => undefined;
    const fallback = vi.fn(() => new Promise<Obj | undefined>((resolve) => (answer = resolve)));
    const {session, store} = await setup(fallback);
    sendObject(session, watchId(session), {object: pod("u1"), version: 1n, rowsOnly: true});
    await tick();
    expect(fallback).toHaveBeenCalledTimes(1);

    store.open({context: "other", gvr: "core.v1.pods", namespace: "default", name: "web-1"});
    await session.waitFor("watchObject", 2);
    answer(pod("u1", "Pending"));
    await tick();
    expect(store.object).toBeUndefined();
  });

  it("re-targets by unwatching the old name", async () => {
    const {session, store} = await setup();
    const first = watchId(session);
    store.open({context: "kind", gvr: "core.v1.pods", namespace: "default", name: "web-2"});
    await session.waitFor("watchObject", 2);
    expect(session.of("unwatch").map((u) => u.watchId)).toEqual([first]);
    sendObject(session, first, {object: pod("stale"), version: 9n});
    await tick();
    expect(store.object).toBeUndefined();
    store.close();
    await session.waitFor("unwatch", 2);
  });

  it("exposes fidelity and the redacted fields, reading an unset fidelity with bytes as full", async () => {
    const {session, store} = await setup();
    const id = watchId(session);
    expect(store.fidelity).toBe(ObjectFidelity.UNSPECIFIED);
    sendObject(session, id, {object: pod("u1"), version: 1n});
    await tick();
    expect(store.fidelity).toBe(ObjectFidelity.FULL);
    expect(store.redactedFields).toEqual([]);
    sendObject(session, id, {object: pod("u1"), version: 2n, fidelity: ObjectFidelity.METADATA, redactedFields: ["data", "stringData"]});
    await tick();
    expect(store.fidelity).toBe(ObjectFidelity.METADATA);
    expect(store.redactedFields).toEqual(["data", "stringData"]);
  });

  it("never shows a metadata object as the object: it waits for the full one", async () => {
    const {session, store} = await setup();
    const id = watchId(session);
    const meta: Obj = {kind: "Pod", metadata: {uid: "u1", name: "web-1", namespace: "default"}};
    sendObject(session, id, {object: meta, version: 1n, fidelity: ObjectFidelity.METADATA});
    await tick();
    expect(store.exists).toBe(true);
    expect(store.fidelity).toBe(ObjectFidelity.METADATA);
    expect(store.metadataObject?.metadata?.uid).toBe("u1");
    expect(store.object).toBeUndefined();

    sendObject(session, id, {object: pod("u1"), version: 2n, fidelity: ObjectFidelity.FULL});
    await tick();
    expect((store.object?.status as {phase: string}).phase).toBe("Running");
    expect(store.metadataObject).toBeUndefined();

    // Back to metadata (a restart of the covering Store): the last whole object stays.
    sendObject(session, id, {object: meta, version: 3n, fidelity: ObjectFidelity.METADATA});
    await tick();
    expect((store.object?.status as {phase: string}).phase).toBe("Running");
  });

  it("marks what the cache sent, whole or metadata-only, so it cannot be saved", async () => {
    const {session, store} = await setup();
    const id = watchId(session);
    sendObject(session, id, {object: pod("u1"), version: 1n, fidelity: ObjectFidelity.METADATA});
    await tick();
    expect(fromCache(store.metadataObject)).toBe(true);
    sendObject(session, id, {object: pod("u1"), version: 2n, fidelity: ObjectFidelity.FULL});
    await tick();
    expect(fromCache(store.object)).toBe(true);
    expect(fromCache(store.object?.status)).toBe(true);
  });
});

describe("objectStatus", () => {
  const state = (s: SourceState, exists: boolean) => create(ObjectStateSchema, {state: s, exists, message: "loading 300 of 1159"});

  it("shows an object from a list still on its first load as live", () => {
    expect(objectStatus("live", state(SourceState.SYNCING, true), undefined, true)).toEqual({phase: "live", message: "loading 300 of 1159", stale: false});
  });

  it("keeps syncing without the object, and relisting as before", () => {
    expect(objectStatus("live", state(SourceState.SYNCING, false), undefined, false)).toMatchObject({phase: "syncing", stale: false});
    expect(objectStatus("live", state(SourceState.SYNCING, false), undefined, true)).toMatchObject({phase: "syncing", stale: true});
    expect(objectStatus("live", state(SourceState.RELISTING, true), undefined, true)).toMatchObject({phase: "syncing", stale: true});
  });
});
