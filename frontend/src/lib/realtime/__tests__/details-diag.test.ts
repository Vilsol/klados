import {afterEach, describe, expect, it, vi} from "vitest";
import {SourceState} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import {ViewStore} from "../view-store.svelte";
import {FakeScheduler, FakeServer, tick} from "./fake";
import {ScriptedView, rows} from "./scripted-view";

const lines: {msg: string; attrs: Record<string, unknown>}[] = [];
vi.mock("$lib/logger", () => ({log: {debug: (msg: string, attrs: Record<string, unknown>) => lines.push({msg, attrs})}}));

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
  lines.length = 0;
});

async function flush(scheduler: FakeScheduler) {
  for (let i = 0; i < 3; i++) {
    await tick();
    scheduler.runFrames();
  }
  await tick();
}

async function setup(features: string[]) {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome(45, features);
  await tick();
  const store = new ViewStore({client, scheduler});
  store.open({context: "kind", gvr: "core.v1.pods", namespaces: [], terms: [], sort: {columnId: "Status", descending: false}, columnIds: ["Name"]});
  store.setViewport(0, 10);
  await session.waitFor("openView");
  const view = new ScriptedView(session, session.of("openView")[0]?.viewId ?? 0, rows(20));
  view.syncQuery();
  const status = (detailsPending: number, detailsOnDemand = false) =>
    session.send({case: "viewStatus", value: {viewId: view.viewId, queryRev: 1, state: SourceState.LIVE, detailsPending, detailsLoaded: 20 - detailsPending, detailsOnDemand}});
  return {session, scheduler, store, view, status};
}

describe("details diagnostics", () => {
  it("counts windows applied while details load, those that moved visible rows, and logs when details complete", async () => {
    const env = await setup(["load_details", "debug_log"]);
    env.view.provisional = true;
    env.view.push();
    env.status(20);
    await flush(env.scheduler);

    // Details fill in place: versions change, rows stay.
    for (let i = 0; i < 3; i++) {
      env.view.rows = env.view.rows.map((r) => ({...r, version: BigInt(i + 2)}));
      env.view.push();
      env.status(20 - 5 * (i + 1));
      await flush(env.scheduler);
    }
    // One update that moves rows on screen while details load.
    env.view.rows = [...env.view.rows.slice(1), ...env.view.rows.slice(0, 1)];
    env.view.push();
    await flush(env.scheduler);
    // The deferred sort, applied once: not a disturbance.
    env.view.rows = [...env.view.rows].reverse();
    env.view.provisional = false;
    env.view.push();
    await flush(env.scheduler);
    expect(env.store.sortApplied).toBe(1);
    env.status(0);
    await flush(env.scheduler);
    env.status(0);
    await flush(env.scheduler);

    const done = lines.filter((l) => l.msg === "rt.fe.view.details");
    expect(done).toHaveLength(1);
    expect(done[0]?.attrs).toMatchObject({details_updates: 4, details_disturbed: 1, resorts: 1});
    expect(typeof done[0]?.attrs.details_ms).toBe("number");
    env.store.close();
    await tick();
    const end = lines.find((l) => l.msg === "rt.fe.view.end");
    expect(end?.attrs).toMatchObject({details_updates: 4, details_disturbed: 1});
  });

  it("does not count windows while details wait for demand, nor without load plans", async () => {
    const env = await setup(["load_details", "debug_log"]);
    env.view.push();
    env.status(20, true);
    await flush(env.scheduler);
    env.view.rows = env.view.rows.map((r) => ({...r, version: 2n}));
    env.view.push();
    await flush(env.scheduler);
    env.store.close();
    await tick();
    expect(lines.find((l) => l.msg === "rt.fe.view.end")?.attrs).toMatchObject({details_updates: 0, details_disturbed: 0});
    expect(lines.some((l) => l.msg === "rt.fe.view.details")).toBe(false);

    lines.length = 0;
    const old = await setup(["debug_log"]);
    old.view.push();
    old.status(20);
    await flush(old.scheduler);
    old.view.rows = old.view.rows.map((r) => ({...r, version: 2n}));
    old.view.push();
    old.status(0);
    await flush(old.scheduler);
    old.store.close();
    await tick();
    expect(lines.find((l) => l.msg === "rt.fe.view.end")?.attrs).toMatchObject({details_updates: 0});
    expect(lines.some((l) => l.msg === "rt.fe.view.details")).toBe(false);
  });

  it("sends LoadDetails for the view and clears the request when a status answers", async () => {
    const env = await setup(["load_details"]);
    env.view.push();
    env.status(20, true);
    await flush(env.scheduler);
    expect(env.store.details).toMatchObject({kind: "on-demand"});
    env.store.loadDetails();
    expect(env.store.detailsRequested).toBe(true);
    await env.session.waitFor("loadDetails");
    expect(env.session.of("loadDetails")[0]?.viewId).toBe(env.view.viewId);
    env.status(20);
    await flush(env.scheduler);
    expect(env.store.detailsRequested).toBe(false);
    expect(env.store.details).toMatchObject({kind: "loading"});
  });
});
