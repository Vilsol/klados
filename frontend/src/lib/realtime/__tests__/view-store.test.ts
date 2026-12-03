import {Code, ConnectError} from "@connectrpc/connect";
import {afterEach, describe, expect, it} from "vitest";
import {ErrorCode, SourceState, SubKind} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import {type ListQuery, SETTLE_MS, ViewStore} from "../view-store.svelte";
import {FakeScheduler, FakeServer, type FakeSession, tick} from "./fake";
import {ScriptedView, row, rows} from "./scripted-view";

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

async function setup(initial = rows(1000)) {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome();
  await tick();
  const store = new ViewStore({client, scheduler});
  store.open(query());
  await session.waitFor("openView");
  const view = new ScriptedView(session, session.of("openView")[0]?.viewId ?? 0, initial);
  view.syncQuery();
  return {server, scheduler, client, session, store, view};
}

/** Lets the client apply what the fake sent. */
async function flush(scheduler: FakeScheduler) {
  await tick();
  await tick();
  scheduler.runFrames();
  await tick();
}

async function scrollTo(env: {store: ViewStore; scheduler: FakeScheduler; session: FakeSession; view: ScriptedView}, first: number, count = 20) {
  const before = env.session.of("setWindow").length;
  env.store.setViewport(first, count);
  env.scheduler.runFrames();
  await env.session.waitFor("setWindow", before + 1);
  env.view.syncQuery();
}

describe("ViewStore", () => {
  it("opens with a window sized from the server's limit and applies it", async () => {
    const env = await setup();
    const open = env.session.of("openView")[0];
    expect(open?.query?.columnIds).toEqual(["Name"]);
    expect(open?.window?.offset).toBe(0);
    env.view.push();
    await flush(env.scheduler);
    expect(env.store.total).toBe(1000);
    expect(env.store.loaded).toBe(true);
    expect(env.store.pendingQuery).toBe(false);
    expect(env.store.rowAt(3)?.name).toBe("pod-0000003");
    const r = env.store.rowAt(3);
    expect(r && env.store.cell(r, "Name")?.v).toEqual({case: "s", value: "pod-0000003"});
    expect(env.store.rowAt(999)).toBeUndefined();
  });

  it("follows the viewport once per frame, with overscan and the first loaded row as anchor", async () => {
    const env = await setup();
    env.view.push();
    await flush(env.scheduler);

    env.store.setViewport(10, 20);
    env.store.setViewport(30, 20);
    env.scheduler.runFrames();
    await env.session.waitFor("setWindow");
    expect(env.session.of("setWindow")).toHaveLength(1);
    const w = env.session.of("setWindow")[0]?.window;
    expect(w).toMatchObject({offset: 0, limit: 90, anchorUid: "uid-0000030", anchorIndex: 30});

    env.store.setViewport(30, 20);
    env.scheduler.runFrames();
    await tick();
    expect(env.session.of("setWindow")).toHaveLength(1);

    env.store.setViewport(0, 20);
    env.scheduler.runFrames();
    await env.session.waitFor("setWindow", 2);
    expect(env.session.of("setWindow")[1]?.window).toMatchObject({offset: 0, anchorUid: ""});
  });

  it("scrolls through a large total with windows arriving late and in bursts", async () => {
    const env = await setup(rows(1_000_000));
    env.view.push();
    await flush(env.scheduler);

    const stops = [5_000, 250_000, 999_990, 600_000];
    const states = [];
    for (const first of stops) {
      await scrollTo(env, first);
      states.push(env.view.state());
    }
    for (const index of stops) {
      expect(env.store.rowAt(index)).toBeUndefined();
    }
    // The server answers every request, late; each state is the whole window.
    for (const s of states) {
      env.session.send({case: "windowState", value: s});
    }
    await flush(env.scheduler);
    expect(env.store.total).toBe(1_000_000);
    expect(env.store.rowAt(600_000)?.uid).toBe("uid-0600000");
    expect(env.store.rowAt(5_000)).toBeUndefined();
    expect(env.store.rowAt(999_990)).toBeUndefined();
  });

  it("reports anchor shifts when rows are inserted or removed above the viewport", async () => {
    const env = await setup();
    env.view.push();
    await flush(env.scheduler);
    const shifts: number[] = [];
    env.store.onAnchorShift((n) => shifts.push(n));

    await scrollTo(env, 100);
    env.view.push();
    await flush(env.scheduler);
    expect(env.store.rowAt(100)?.uid).toBe("uid-0000100");

    env.view.rows = [...rows(5, "new"), ...env.view.rows];
    env.view.push();
    await flush(env.scheduler);
    expect(shifts).toEqual([5]);
    expect(env.store.rowAt(105)?.uid).toBe("uid-0000100");
    expect(env.store.total).toBe(1005);

    env.view.rows = env.view.rows.filter((r) => !r.uid.startsWith("new") && r.uid !== "uid-0000010");
    env.view.push();
    await flush(env.scheduler);
    expect(shifts).toEqual([5, -6]);
    expect(env.store.rowAt(99)?.uid).toBe("uid-0000100");

    // A scroll after the shift names the corrected position: no duplicate request.
    const sent = env.session.of("setWindow").length;
    env.store.setViewport(99, 20);
    env.scheduler.runFrames();
    await tick();
    expect(env.session.of("setWindow")).toHaveLength(sent);
  });

  it("drops windows of a superseded query and keeps old rows dimmed until the new one arrives", async () => {
    const env = await setup();
    env.view.push();
    await flush(env.scheduler);
    await scrollTo(env, 200);
    const inFlight = env.view.state();
    const positionRev = env.store.positionRev;

    env.store.update(query({sort: {columnId: "Name", descending: true}}));
    expect(env.store.pendingQuery).toBe(true);
    expect(env.store.stale).toBe(true);
    expect(env.store.positionRev).toBe(positionRev + 1);
    await env.session.waitFor("updateView");
    const upd = env.session.of("updateView")[0];
    expect(upd?.queryRev).toBe(2);
    expect(upd?.window).toMatchObject({offset: 0, anchorUid: ""});

    env.session.send({case: "windowState", value: inFlight});
    await flush(env.scheduler);
    expect(env.store.pendingQuery).toBe(true);
    expect(env.store.rowAt(200)).toBeUndefined();

    env.view.syncQuery();
    env.view.rows = [...env.view.rows].reverse();
    env.view.push();
    await flush(env.scheduler);
    expect(env.store.pendingQuery).toBe(false);
    expect(env.store.rowAt(0)?.uid).toBe("uid-0000999");
  });

  it("keeps the window when only the cells change", async () => {
    const env = await setup();
    env.view.push();
    await flush(env.scheduler);
    await scrollTo(env, 300);
    const positionRev = env.store.positionRev;
    env.store.update(query({columnIds: ["Age", "Name"]}));
    await env.session.waitFor("updateView");
    expect(env.session.of("updateView")[0]?.window?.offset).toBe(env.session.of("setWindow").at(-1)?.window?.offset);
    expect(env.store.positionRev).toBe(positionRev);

    env.view.syncQuery();
    env.view.rows[300] = {...row(300), cells: {Name: {v: {case: "s", value: "renamed"}}, Age: {v: {case: "s", value: "2026-01-01T00:00:00Z"}}}};
    env.view.push();
    await flush(env.scheduler);
    const r = env.store.rowAt(300);
    expect(r && env.store.cell(r, "Name")?.v).toEqual({case: "s", value: "renamed"});
    expect(r && env.store.cell(r, "Age")?.v.case).toBe("s");
  });

  it("shows the last rows as stale across a reconnect and keeps the anchor in place", async () => {
    const env = await setup();
    env.view.push();
    await flush(env.scheduler);
    await scrollTo(env, 400);
    env.view.push();
    await flush(env.scheduler);
    const shifts: number[] = [];
    env.store.onAnchorShift((n) => shifts.push(n));

    env.session.end(new ConnectError("dropped", Code.Unavailable));
    await flush(env.scheduler);
    expect(env.store.connection).toBe("reconnecting");
    expect(env.store.listStatus.phase).toBe("reconnecting");
    // Drawn, and dimmed, only once it held (a quick reconnect never flashes).
    expect(env.store.stale).toBe(false);
    await env.scheduler.advance(SETTLE_MS);
    expect(env.store.stale).toBe(true);
    await env.scheduler.advance(1_000);
    const next = await env.server.session(1);
    next.welcome();
    await next.waitFor("openView");
    expect(env.store.rowAt(400)?.uid).toBe("uid-0000400");
    expect(env.store.total).toBe(1000);

    const replay = next.of("openView")[0];
    expect(replay?.window?.anchorUid).toBe("uid-0000400");
    const view = new ScriptedView(next, replay?.viewId ?? 0, [...rows(3, "while-away"), ...rows(1000)]);
    view.syncQuery();
    view.push();
    await flush(env.scheduler);
    expect(shifts).toEqual([3]);
    expect(env.store.rowAt(403)?.uid).toBe("uid-0000400");
    expect(env.store.listStatus.stale).toBe(false);
  });

  it("maps every view status, the connection and SubError to what the list shows", async () => {
    const env = await setup();
    const status = (state: SourceState, message = "", synced = 0) => {
      env.session.send({case: "viewStatus", value: {viewId: env.view.viewId, queryRev: 1, state, message, synced}});
    };
    expect(env.store.listStatus.phase).toBe("connecting");
    const cases: [SourceState, string, number, string, boolean][] = [
      [SourceState.SYNCING, "", 4312, "syncing", false],
      [SourceState.SYNCING, "computing 120 rows", 0, "computing", false],
      [SourceState.LIVE, "", 0, "live", false],
      [SourceState.RELISTING, "", 0, "relisting", true],
      [SourceState.PARTIAL, "Showing 3 of 40 namespaces", 0, "partial", false],
      [SourceState.POLLING, "", 0, "polling", false],
      [SourceState.FORBIDDEN, "", 0, "forbidden", true],
      [SourceState.UNSUPPORTED, "", 0, "unsupported", true],
      [SourceState.DISCONNECTED, "", 0, "disconnected", true],
      [SourceState.TOO_LARGE, "", 0, "too-large", true],
      [SourceState.ERROR, "", 0, "error", true],
      [SourceState.INVALID_QUERY, "undeclared reference to 'x'", 0, "invalid-query", false],
    ];
    for (const [state, message, synced, phase, stale] of cases) {
      status(state, message, synced);
      await flush(env.scheduler);
      expect([env.store.listStatus.phase, env.store.listStatus.stale]).toEqual([phase, stale]);
    }
    status(SourceState.SYNCING, "", 4312);
    await flush(env.scheduler);
    expect(env.store.listStatus.label).toBe(`Syncing ${(4312).toLocaleString()} objects…`);
    status(SourceState.INVALID_QUERY, "bad");
    await flush(env.scheduler);
    expect(env.store.listStatus).toMatchObject({message: "bad", blocking: true});

    env.session.send({case: "subError", value: {kind: SubKind.VIEW, id: env.view.viewId, code: ErrorCode.UNIMPLEMENTED, message: ""}});
    await flush(env.scheduler);
    expect(env.store.listStatus).toMatchObject({phase: "failed", blocking: true});
    expect(env.store.listStatus.message).toMatch(/does not serve lists/);
  });

  it("reopens once a view whose row ids ran out", async () => {
    const env = await setup();
    env.view.push();
    await flush(env.scheduler);
    env.session.send({case: "subError", value: {kind: SubKind.VIEW, id: env.view.viewId, code: ErrorCode.RESOURCE_EXHAUSTED, message: "row ids"}});
    await flush(env.scheduler);
    await env.session.waitFor("openView", 2);
    expect(env.store.error).toBeUndefined();
    expect(env.store.rowAt(0)?.uid).toBe("uid-0000000");
    const reopened = env.session.of("openView")[1];
    expect(reopened?.viewId).not.toBe(env.view.viewId);

    env.session.send({case: "subError", value: {kind: SubKind.VIEW, id: reopened?.viewId ?? 0, code: ErrorCode.RESOURCE_EXHAUSTED, message: "views"}});
    await flush(env.scheduler);
    expect(env.store.error?.message).toBe("views");
    expect(env.session.of("openView")).toHaveLength(2);
  });

  describe("while a list loads", () => {
    const status = (env: {session: FakeSession; view: ScriptedView}, state: SourceState, extra: {message?: string; loaded?: number; expected?: number; queryRev?: number} = {}) => {
      env.session.send({case: "viewStatus", value: {viewId: env.view.viewId, queryRev: extra.queryRev ?? 1, state, message: extra.message ?? "", loaded: extra.loaded ?? 0, expected: extra.expected ?? 0}});
    };

    it("shows syncing, never the empty message, until the view is live", async () => {
      const env = await setup([]);
      expect(env.store.body).toBe("skeleton");
      expect(env.store.shownStatus.phase).toBe("syncing");
      status(env, SourceState.SYNCING);
      env.view.push();
      await flush(env.scheduler);
      await env.scheduler.advance(10 * SETTLE_MS);
      expect([env.store.body, env.store.loaded, env.store.total]).toEqual(["skeleton", true, 0]);
      status(env, SourceState.LIVE);
      await flush(env.scheduler);
      expect(env.store.body).toBe("empty");
    });

    it("draws nothing for a state that is replaced within the settle time, and errors at once", async () => {
      const env = await setup([]);
      const seen = new Set<string>();
      const sample = () => seen.add(`${env.store.shownStatus.phase}/${env.store.body}`);
      status(env, SourceState.UNSUPPORTED, {message: "unknown resource core.v1.pods"});
      env.view.push();
      await flush(env.scheduler);
      sample();
      await env.scheduler.advance(SETTLE_MS - 50);
      sample();
      status(env, SourceState.SYNCING);
      await flush(env.scheduler);
      await env.scheduler.advance(SETTLE_MS);
      sample();
      expect([...seen]).toEqual(["syncing/skeleton"]);

      status(env, SourceState.FORBIDDEN);
      await flush(env.scheduler);
      expect(env.store.body).toBe("skeleton");
      await env.scheduler.advance(SETTLE_MS);
      expect([env.store.shownStatus.phase, env.store.body]).toEqual(["forbidden", "status"]);

      status(env, SourceState.INVALID_QUERY, {message: "undeclared reference to 'x'"});
      await flush(env.scheduler);
      expect([env.store.shownStatus.phase, env.store.body]).toEqual(["invalid-query", "status"]);
    });

    it("shows a filter's empty answer on a loaded list without a skeleton in between", async () => {
      const env = await setup(rows(5));
      env.view.push();
      status(env, SourceState.LIVE);
      await flush(env.scheduler);
      expect(env.store.body).toBe("rows");
      env.store.update(query({terms: [{field: 1, value: "nothing", negated: false}]}));
      await env.session.waitFor("updateView");
      env.view.rows = [];
      env.view.push();
      await flush(env.scheduler);
      expect(env.store.body).toBe("empty");
    });

    it("reports load progress and the provisional order, and when the sort is applied", async () => {
      const env = await setup(rows(3));
      status(env, SourceState.SYNCING, {loaded: 3, expected: 1159});
      env.view.provisional = true;
      env.view.push();
      await flush(env.scheduler);
      expect(env.store.shownStatus).toMatchObject({label: `Syncing 3 of ${(1159).toLocaleString()}`, progress: 3 / 1159});
      expect([env.store.provisional, env.store.sortApplied]).toEqual([true, 0]);
      env.view.rows = [...env.view.rows].reverse();
      env.view.provisional = false;
      env.view.push();
      status(env, SourceState.LIVE);
      await flush(env.scheduler);
      expect([env.store.provisional, env.store.sortApplied, env.store.shownStatus.phase]).toEqual([false, 1, "live"]);

      // A new query that starts out sorted is no re-sort.
      env.store.update(query({sort: {columnId: "Name", descending: true}}));
      await env.session.waitFor("updateView");
      env.view.provisional = true;
      env.view.push();
      await flush(env.scheduler);
      env.store.update(query({sort: {columnId: "Name", descending: false}}));
      await env.session.waitFor("updateView", 2);
      env.view.provisional = false;
      env.view.push();
      await flush(env.scheduler);
      expect(env.store.sortApplied).toBe(1);
    });

    describe("when the sort is applied at the end of a load", () => {
      /** 60 rows in load order, the viewport set as given, then the sort (the reverse here) in one state. */
      async function sortAfter(viewport: {first: number; full?: number}, pin?: number) {
        const env = await setup(rows(60));
        env.view.provisional = true;
        env.view.push();
        await flush(env.scheduler);
        const shifts: number[] = [];
        env.store.onAnchorShift((n) => shifts.push(n));
        if (pin !== undefined) {
          env.store.setPin(() => pin);
        }
        env.store.setViewport(viewport.first, 10, viewport.full);
        env.scheduler.runFrames();
        await env.session.waitFor("setWindow");
        env.view.syncQuery();
        const sent = env.session.of("setWindow").at(-1)?.window;
        env.view.rows = [...env.view.rows].reverse();
        env.view.provisional = false;
        env.view.push();
        await flush(env.scheduler);
        expect(env.store.sortApplied).toBe(1);
        return {env, sent, shift: shifts.reduce((a, b) => a + b, 0)};
      }

      it("keeps the first fully visible row in place when no row is pinned", async () => {
        // Row 12 is cut off at the top; 13 is the first row the user sees whole.
        const {env, sent, shift} = await sortAfter({first: 12, full: 13});
        expect(sent).toMatchObject({anchorUid: "uid-0000013", anchorIndex: 13});
        expect(shift).toBe(46 - 13);
        expect(env.store.rowAt(13 + shift)?.uid).toBe("uid-0000013");
      });

      it("keeps the pinned row in place over the first visible one", async () => {
        const {env, sent, shift} = await sortAfter({first: 12, full: 13}, 15);
        expect(sent).toMatchObject({anchorUid: "uid-0000015", anchorIndex: 15});
        expect(env.store.rowAt(15 + shift)?.uid).toBe("uid-0000015");
      });

      it("stays at the top, on the first rows of the sorted list, when the list was not scrolled", async () => {
        const {env, sent, shift} = await sortAfter({first: 0});
        expect(sent?.anchorUid).toBe("");
        expect(shift).toBe(0);
        expect(env.store.rowAt(0)?.uid).toBe("uid-0000059");
      });
    });

    it("anchors the pinned row, also at the top of the list, and only while it is on screen", async () => {
      const env = await setup(rows(50));
      env.view.push();
      await flush(env.scheduler);
      // Like ViewTable's pin, the index follows the shift.
      let pinned = 3;
      env.store.setPin(() => pinned);
      const shifts: number[] = [];
      env.store.onAnchorShift((n) => {
        shifts.push(n);
        pinned += n;
      });
      await scrollTo(env, 0, 10);
      expect(env.session.of("setWindow").at(-1)?.window).toMatchObject({offset: 0, anchorUid: "uid-0000003", anchorIndex: 3});

      env.view.rows = [...rows(2, "new"), ...env.view.rows];
      env.view.push();
      await flush(env.scheduler);
      expect(shifts).toEqual([2]);
      expect(env.store.rowAt(5)?.uid).toBe("uid-0000003");
      const sent = env.session.of("setWindow").length;

      // Off screen: the first visible row anchors instead.
      pinned = 40;
      env.store.pinChanged();
      env.scheduler.runFrames();
      await env.session.waitFor("setWindow", sent + 1);
      expect(env.session.of("setWindow").at(-1)?.window?.anchorUid).toBe("uid-0000000");
    });
  });
});
