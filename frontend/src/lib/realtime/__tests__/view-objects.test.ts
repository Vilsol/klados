import {afterEach, describe, expect, it} from "vitest";
import {ObjectFidelity} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import {ViewObjects} from "../view-objects.svelte";
import {FakeScheduler, FakeServer, tick} from "./fake";
import {FetchResponder, type Obj} from "./scripted-objects";
import {ScriptedView, rows} from "./scripted-view";

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
});

async function settle() {
  for (let i = 0; i < 6; i++) {
    await tick();
  }
}

describe("ViewObjects", () => {
  it("keeps metadata-only objects out of items, counts them, and refetches when the row's version changes", async () => {
    const server = new FakeServer();
    const scheduler = new FakeScheduler();
    const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
    clients.push(client);
    client.start();
    const session = await server.session(0);
    session.welcome(45, ["load_details"]);
    await tick();
    const objects = new ViewObjects({client});
    objects.open({context: "kind", gvr: "core.v1.secrets", namespaces: []});
    await session.waitFor("openView");
    const view = new ScriptedView(session, session.of("openView")[0]?.viewId ?? 0, rows(3));
    const fetch = new FetchResponder(session, view);
    const obj = (i: number, full: boolean): Obj => ({kind: "Secret", metadata: {uid: `uid-000000${i}`, name: `pod-000000${i}`}, ...(full ? {type: "Opaque"} : {})});
    const store = new Map<string, {obj: Obj; version: bigint; fidelity?: ObjectFidelity}>([
      ["uid-0000000", {obj: obj(0, false), version: 1n, fidelity: ObjectFidelity.METADATA}],
      ["uid-0000001", {obj: obj(1, true), version: 1n, fidelity: ObjectFidelity.FULL}],
      ["uid-0000002", {obj: obj(2, true), version: 1n}],
    ]);
    view.push();
    await session.waitFor("fetchObjects");
    fetch.answer(store);
    await settle();
    expect(objects.items.map((o) => o.metadata?.uid)).toEqual(["uid-0000001", "uid-0000002"]);
    expect(objects.partial).toBe(1);
    expect(objects.unavailable).toBe(0);
    expect(objects.loaded).toBe(true);
    expect(objects.fidelity("uid-0000000")).toBe(ObjectFidelity.METADATA);
    expect(objects.fidelity("uid-0000002")).toBe(ObjectFidelity.FULL);

    // The full sweep reaches the object: a new Record version, refetched.
    view.rows[0] = {...(view.rows[0] ?? {uid: "", name: ""}), version: 2n};
    store.set("uid-0000000", {obj: obj(0, true), version: 2n, fidelity: ObjectFidelity.FULL});
    view.push();
    await session.waitFor("fetchObjects", 2);
    fetch.answer(store);
    await settle();
    expect(objects.items.map((o) => o.metadata?.uid)).toEqual(["uid-0000000", "uid-0000001", "uid-0000002"]);
    expect(objects.partial).toBe(0);
    objects.close();
  });
});
