import {afterEach, describe, expect, it, vi} from "vitest";
import {ObjectEvent_Type, ObjectFidelity} from "../../../gen/klados/v1/realtime_pb";
import {realtimeObjectStream, type ObjectStreamEvent} from "$lib/plugins/object-stream";
import {RealtimeClient} from "$lib/realtime/client";
import {FakeScheduler, FakeServer, tick} from "$lib/realtime/__tests__/fake";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  ListResourcesWithVersion: vi.fn(),
  StartWatch: vi.fn(),
  StopWatch: vi.fn(),
}));

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
});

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
});
