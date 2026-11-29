import {afterEach, describe, expect, it} from "vitest";
import {FilterTerm_Field} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import {ViewSelection} from "../view-selection.svelte";
import {type ListQuery, ViewStore} from "../view-store.svelte";
import {FakeScheduler, FakeServer, type FakeSession, tick} from "./fake";
import {ScriptedView, rows} from "./scripted-view";

const query = (over: Partial<ListQuery> = {}): ListQuery => ({
  context: "kind",
  gvr: "core.v1.pods",
  namespaces: [],
  terms: [],
  sort: null,
  columnIds: ["Name"],
  ...over,
});

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
});

async function flush(scheduler: FakeScheduler) {
  await tick();
  await tick();
  scheduler.runFrames();
  await tick();
}

async function setup(total: number) {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome();
  await tick();
  const store = new ViewStore({client, scheduler});
  store.open(query());
  await session.waitFor("openView");
  const view = new ScriptedView(session, session.of("openView")[0]?.viewId ?? 0, rows(total));
  view.push();
  await flush(scheduler);
  return {session, scheduler, store, view, selection: new ViewSelection(store)};
}

/** Answers the next ResolveKeys like the Session: keys of the current order, in pages of 1,000. */
async function answerResolve(session: FakeSession, view: ScriptedView, n: number) {
  await session.waitFor("resolveKeys", n);
  const req = session.of("resolveKeys")[n - 1];
  if (!req) {
    throw new Error("no ResolveKeys");
  }
  const end = req.limit === 0 ? view.rows.length : Math.min(view.rows.length, req.offset + req.limit);
  const keys = view.rows.slice(req.offset, end).map((r) => ({uid: r.uid, namespace: r.namespace ?? "", name: r.name}));
  for (let i = 0; i < keys.length || i === 0; i += 1000) {
    session.send({
      case: "keysPage",
      value: {requestId: req.requestId, viewVersion: 7n, total: view.rows.length, keys: keys.slice(i, i + 1000), last: i + 1000 >= keys.length},
    });
  }
  return req;
}

describe("ViewSelection", () => {
  it("select all covers rows that were never loaded; exclusions and resolve name exact objects", async () => {
    const env = await setup(25_000);
    expect(env.store.rowAt(20_000)).toBeUndefined();

    env.selection.selectAll();
    expect(env.selection.allMatching).toBe(true);
    expect(env.selection.count).toBe(25_000);
    expect(env.selection.isSelected("uid-0020000")).toBe(true);

    const first = env.store.rowAt(0);
    const second = env.store.rowAt(1);
    if (!(first && second)) {
      throw new Error("rows not loaded");
    }
    env.selection.toggle(first, 0);
    env.selection.toggle(second, 1);
    env.selection.toggle(second, 1);
    expect(env.selection.isSelected(first.uid)).toBe(false);
    expect(env.selection.isSelected(second.uid)).toBe(true);
    expect(env.selection.count).toBe(24_999);

    const resolved = env.selection.resolve();
    const req = await answerResolve(env.session, env.view, 1);
    expect(req).toMatchObject({queryRev: env.store.queryRev, offset: 0, limit: 0});
    const keys = await resolved;
    expect(keys).toHaveLength(24_999);
    expect(keys.some((k) => k.uid === first.uid)).toBe(false);
    expect(keys.at(-1)).toMatchObject({uid: "uid-0024999", name: "pod-0024999", namespace: "default"});
  });

  it("a change of the matching set clears select-all; a re-sort keeps it", async () => {
    const env = await setup(500);
    env.selection.selectAll();
    env.store.update(query({sort: {columnId: "Name", descending: true}}));
    env.selection.sync();
    expect(env.selection.allMatching).toBe(true);

    env.store.update(query({sort: {columnId: "Name", descending: true}, terms: [{field: FilterTerm_Field.NAME, value: "web"}]}));
    env.selection.sync();
    expect(env.selection.allMatching).toBe(false);
    expect(env.selection.count).toBe(0);
  });

  it("refuses to resolve select-all against a query it was not made for", async () => {
    const env = await setup(10);
    env.selection.selectAll();
    env.store.update(query({terms: [{field: FilterTerm_Field.NAMESPACE, value: "kube-system"}]}));
    await expect(env.selection.resolve()).rejects.toThrow(/query changed/);
  });

  it("explicit selections survive a filter change but not a namespace change", async () => {
    const env = await setup(10);
    const r = env.store.rowAt(2);
    if (!r) {
      throw new Error("row not loaded");
    }
    env.selection.sync();
    env.selection.toggle(r, 2);
    env.store.update(query({terms: [{field: FilterTerm_Field.NAME, value: "pod"}]}));
    env.selection.sync();
    expect(env.selection.count).toBe(1);
    expect(await env.selection.resolve()).toEqual([expect.objectContaining({uid: r.uid, name: r.name})]);

    env.store.update(query({namespaces: ["prod"]}));
    env.selection.sync();
    expect(env.selection.count).toBe(0);
  });

  it("a shift range over rows that are not loaded is resolved by the server", async () => {
    const env = await setup(5_000);
    const r = env.store.rowAt(10);
    if (!r) {
      throw new Error("row not loaded");
    }
    env.selection.toggle(r, 10);
    const range = env.selection.selectRange(3_010);
    const req = await answerResolve(env.session, env.view, 1);
    expect(req).toMatchObject({offset: 10, limit: 3_001});
    await range;
    expect(env.selection.count).toBe(3_001);
    expect(env.selection.isSelected("uid-0003010")).toBe(true);
    expect(env.selection.isSelected("uid-0003011")).toBe(false);

    const five = env.store.rowAt(5);
    if (!five) {
      throw new Error("row not loaded");
    }
    env.selection.toggle(five, 5);
    await env.selection.selectRange(8);
    expect(env.session.of("resolveKeys")).toHaveLength(1);
    expect(env.selection.count).toBe(3_001 + 4);
  });
});
