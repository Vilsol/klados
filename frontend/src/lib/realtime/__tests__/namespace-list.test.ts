import {afterEach, describe, expect, it} from "vitest";
import {SourceState} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import {LiveNamespaces} from "../namespace-list.svelte";
import {FakeScheduler, FakeServer, tick} from "./fake";
import {ScriptedView} from "./scripted-view";

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
});

const ns = (...names: string[]) => names.map((name) => ({uid: `ns-${name}`, name}));

async function setup() {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5, backoff: {initialMs: 10, maxMs: 10}});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome();
  await tick();
  const seen: string[][] = [];
  const list = new LiveNamespaces(client, "kind", (names) => seen.push(names));
  await session.waitFor("openView");
  return {server, scheduler, session, list, seen};
}

describe("LiveNamespaces", () => {
  it("follows adds and deletes, survives a reconnect and reports a forbidden list", async () => {
    const {server, scheduler, session, list, seen} = await setup();
    const open = session.of("openView")[0];
    expect(open?.query).toMatchObject({context: "kind", gvr: "core.v1.namespaces", namespaces: []});
    const view = new ScriptedView(session, open?.viewId ?? 0, ns("default", "kube-system"));
    view.push();
    await tick();
    expect(seen.at(-1)).toEqual(["default", "kube-system"]);

    view.rows = ns("default", "kube-system", "team-a");
    view.push();
    await tick();
    expect(seen.at(-1)).toEqual(["default", "kube-system", "team-a"]);

    view.rows = ns("default", "team-a");
    view.push();
    await tick();
    expect(seen.at(-1)).toEqual(["default", "team-a"]);

    session.end();
    await tick();
    await scheduler.advance(20);
    const next = await server.session(1);
    next.welcome();
    await next.waitFor("openView");
    const again = new ScriptedView(next, next.of("openView")[0]?.viewId ?? 0, ns("default"));
    again.push();
    await tick();
    expect(seen.at(-1)).toEqual(["default"]);

    next.send({case: "viewStatus", value: {viewId: again.viewId, queryRev: 1, state: SourceState.FORBIDDEN, message: "namespaces is forbidden"}});
    await tick();
    expect(list.view.listStatus.phase).toBe("forbidden");
    list.close();
  });

  it("reads every name through ResolveKeys when there are more than a window holds", async () => {
    const {session, seen} = await setup();
    const open = session.of("openView")[0];
    const view = new ScriptedView(session, open?.viewId ?? 0, ns("a", "b", "c"));
    view.setWindow({offset: 0, limit: 2, anchorUid: "", anchorIndex: 0});
    session.send({case: "windowState", value: view.state()});
    await session.waitFor("resolveKeys");
    const req = session.of("resolveKeys")[0];
    session.send({
      case: "keysPage",
      value: {requestId: req?.requestId ?? 0, total: 3, last: true, keys: ["c", "a", "b"].map((n) => ({uid: `ns-${n}`, name: n}))},
    });
    await tick();
    expect(seen.at(-1)).toEqual(["a", "b", "c"]);
  });
});
