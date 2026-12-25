import {Code, ConnectError} from "@connectrpc/connect";
import {afterEach, describe, expect, it, vi} from "vitest";
import {ErrorCode, SourceState, SubKind} from "../../../gen/klados/v1/realtime_pb";
import {type ConnectionState, RealtimeClient, SubscriptionError} from "../client";
import {FakeScheduler, FakeServer, tick} from "./fake";

const clients: RealtimeClient[] = [];

function setup(opts: {unauthorized?: () => Promise<boolean>} = {}) {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({
    transport: server.transport,
    label: "test",
    scheduler,
    random: () => 1,
    unauthorized: opts.unauthorized,
  });
  const states: ConnectionState[] = [];
  client.onState((s) => states.push(s));
  clients.push(client);
  client.start();
  return {server, scheduler, client, states};
}

afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
  vi.restoreAllMocks();
});

const query = {context: "c", gvr: "core.v1.pods", columnIds: ["name"]};

describe("RealtimeClient", () => {
  it("says Hello and goes live on Welcome", async () => {
    const {server, client, states} = setup();
    const s = await server.session(0);
    await s.waitFor("hello");
    expect(s.of("hello")[0]).toMatchObject({protocolVersion: 1, clientLabel: "test"});
    expect(client.state).toBe("connecting");
    s.welcome();
    await tick();
    expect(states).toEqual(["live"]);
  });

  it("answers pings and acks on animation frames only", async () => {
    const {server, scheduler} = setup();
    const s = await server.session(0);
    s.welcome();
    s.send({case: "ping", value: {}});
    await s.waitFor("pong");
    expect(s.of("pong")[0]?.pingSeq).toBe(2n);
    expect(s.of("ack")).toHaveLength(0);

    scheduler.runFrames();
    await s.waitFor("ack");
    expect(s.of("ack")[0]?.appliedSeq).toBe(2n);
    scheduler.runFrames();
    await tick();
    expect(s.of("ack")).toHaveLength(1);
  });

  it("isolates a throwing callback", async () => {
    const {server, client} = setup();
    const errors = vi.fn((e: ErrorEvent) => e.preventDefault());
    window.addEventListener("error", errors);
    const s = await server.session(0);
    s.welcome();
    const bad = client.openView(
      query,
      {limit: 10},
      {
        window: () => {
          throw new Error("boom");
        },
      },
    );
    const seen: number[] = [];
    const good = client.openView(query, {limit: 10}, {window: (w) => seen.push(w.total)});
    await s.waitFor("openView", 2);

    for (const id of [bad.id, good.id, bad.id, good.id]) {
      s.send({case: "windowState", value: {viewId: id, queryRev: 1, total: 3}});
    }
    await tick();
    expect(seen).toEqual([3, 3]);
    expect(errors).toHaveBeenCalledTimes(2);
    window.removeEventListener("error", errors);
    expect(client.state).toBe("live");
    expect(server.sessions).toHaveLength(1);
  });

  it("drops states for an older query revision", async () => {
    const {server, client} = setup();
    const s = await server.session(0);
    s.welcome();
    const revs: number[] = [];
    const view = client.openView(query, {limit: 5}, {window: (w) => revs.push(w.queryRev)});
    await tick();
    view.update({...query, gvr: "apps.v1.deployments"});
    await s.waitFor("updateView");
    expect(s.of("updateView")[0]?.queryRev).toBe(2);
    s.send({case: "windowState", value: {viewId: view.id, queryRev: 1}});
    s.send({case: "windowState", value: {viewId: view.id, queryRev: 2}});
    await tick();
    expect(revs).toEqual([2]);
  });

  it("reconnects with backoff and replays subscriptions with the same ids", async () => {
    const {server, scheduler, client, states} = setup();
    const s0 = await server.session(0);
    s0.welcome();
    await tick();
    const resets: number[] = [];
    const view = client.openView(query, {limit: 5}, {reset: () => resets.push(view.id)});
    const topics = client.subscribeTopics(["config:updated"], {});
    await s0.waitFor("subscribeTopics");
    view.setWindow({offset: 40, limit: 20, anchorUid: "u", anchorIndex: 45});
    await s0.waitFor("setWindow");

    s0.end();
    await tick();
    expect(client.state).toBe("reconnecting");
    expect(server.sessions).toHaveLength(1);
    await scheduler.advance(249);
    expect(server.sessions).toHaveLength(1);
    await scheduler.advance(1);
    const s1 = await server.session(1);
    await s1.waitFor("hello");
    expect(s1.of("openView")).toHaveLength(0);

    s1.welcome();
    await s1.waitFor("openView");
    await s1.waitFor("subscribeTopics");
    expect(s1.of("openView")[0]).toMatchObject({viewId: view.id, queryRev: 1, window: {offset: 40, limit: 20}});
    expect(s1.of("subscribeTopics")[0]).toMatchObject({subId: topics.id, topics: ["config:updated"]});
    expect(resets).toEqual([view.id]);
    expect(states).toEqual(["live", "reconnecting", "live"]);
  });

  it("reconnects when the server goes silent past the heartbeat timeout", async () => {
    const {server, scheduler, client} = setup();
    const s0 = await server.session(0);
    s0.welcome(3);
    await tick();
    await scheduler.advance(2000);
    s0.send({case: "ping", value: {}});
    await tick();
    await scheduler.advance(2500);
    expect(client.state).toBe("live");
    await scheduler.advance(1000);
    expect(client.state).toBe("reconnecting");
    await scheduler.advance(300);
    await server.session(1);
  });

  it("resets the Session on a seq gap", async () => {
    const {server, scheduler} = setup();
    const s0 = await server.session(0);
    s0.welcome();
    s0.send({case: "ping", value: {}}, 5n);
    await tick();
    await scheduler.advance(300);
    await server.session(1);
  });

  it("fails without retrying when the token is rejected", async () => {
    const {server, client, scheduler} = setup({unauthorized: async () => true});
    const s0 = await server.session(0);
    s0.end();
    await tick();
    await tick();
    expect(client.state).toBe("failed");
    await scheduler.advance(10_000);
    expect(server.sessions).toHaveLength(1);
  });

  it("fails when the server refuses the protocol", async () => {
    const {server, client} = setup();
    const errors = vi.spyOn(console, "error").mockImplementation(() => {});
    const s0 = await server.session(0);
    s0.end(new ConnectError("unsupported protocol version", Code.FailedPrecondition));
    await tick();
    expect(client.state).toBe("failed");
    expect(client.lastError?.code).toBe(Code.FailedPrecondition);
    expect(errors).toHaveBeenCalled();
  });

  it("routes sub errors and closes the subscription", async () => {
    const {server, client} = setup();
    const s = await server.session(0);
    s.welcome();
    const failures: ErrorCode[] = [];
    const statuses: SourceState[] = [];
    const view = client.openView(
      query,
      {limit: 1},
      {
        error: (e) => failures.push(e.code),
        status: (st) => statuses.push(st.state),
      },
    );
    await s.waitFor("openView");
    s.send({case: "viewStatus", value: {viewId: view.id, queryRev: 1, state: SourceState.LIVE}});
    s.send({case: "subError", value: {kind: SubKind.VIEW, id: view.id, code: ErrorCode.PERMISSION_DENIED, message: "no"}});
    s.send({case: "viewStatus", value: {viewId: view.id, queryRev: 1, state: SourceState.LIVE}});
    await tick();
    expect(statuses).toEqual([SourceState.LIVE]);
    expect(failures).toEqual([ErrorCode.PERMISSION_DENIED]);
  });

  it("resolves requests from pages and rejects them when the Session ends", async () => {
    const {server, client} = setup();
    const s = await server.session(0);
    s.welcome();
    await tick();
    const view = client.openView(query, {limit: 1}, {});
    const keys = client.resolveKeys(view);
    await s.waitFor("resolveKeys");
    const requestId = s.of("resolveKeys")[0]?.requestId ?? 0;
    s.send({case: "keysPage", value: {requestId, keys: [{uid: "a"}]}});
    s.send({case: "keysPage", value: {requestId, keys: [{uid: "b"}], last: true}});
    expect((await keys).map((k) => k.uid)).toEqual(["a", "b"]);

    const refused = client.fetchObjects(view, [1]);
    await s.waitFor("fetchObjects");
    const fetchId = s.of("fetchObjects")[0]?.requestId ?? 0;
    s.send({case: "subError", value: {kind: SubKind.REQUEST, id: fetchId, code: ErrorCode.INVALID_ARGUMENT, message: "bad row"}});
    await expect(refused).rejects.toBeInstanceOf(SubscriptionError);

    const pending = client.getFacets(view, []);
    await s.waitFor("getFacets");
    s.end();
    await expect(pending).rejects.toMatchObject({code: Code.Unavailable});
  });

  it("refuses an oversized message locally", async () => {
    const {server, client} = setup();
    const s = await server.session(0);
    s.welcome();
    await tick();
    const huge = {...query, namespaces: ["x".repeat(1 << 20)]};
    expect(() => client.openView(huge, {limit: 1}, {})).toThrow(RangeError);
    const view = client.openView(query, {limit: 1}, {});
    expect(() => view.update(huge)).toThrow(RangeError);
    expect(view.queryRev).toBe(1);
  });
  it("settles a view's requests when the view closes or fails", async () => {
    const {server, client} = setup();
    const s = await server.session(0);
    s.welcome();
    await tick();
    const closed = client.openView(query, {limit: 1}, {});
    const pending = client.resolveKeys(closed);
    await s.waitFor("resolveKeys");
    closed.close();
    await expect(pending).rejects.toMatchObject({code: Code.Canceled});

    const failed = client.openView(query, {limit: 1}, {});
    const facets = client.getFacets(failed, []);
    await s.waitFor("getFacets");
    s.send({case: "subError", value: {kind: SubKind.VIEW, id: failed.id, code: ErrorCode.RESOURCE_EXHAUSTED, message: "gone"}});
    await expect(facets).rejects.toBeInstanceOf(SubscriptionError);
  });

  it("re-subscribes after an overflow once a frame runs", async () => {
    const {server, client, scheduler} = setup();
    const s = await server.session(0);
    s.welcome();
    await tick();
    const order: string[] = [];
    const sub = client.subscribeTopics(["a"], {
      overflow: () => order.push("overflow"),
      subscribed: () => order.push("subscribed"),
    });
    await s.waitFor("subscribeTopics");
    s.send({case: "topicsSubscribed", value: {subId: sub.id}});
    s.send({case: "topicOverflow", value: {subId: sub.id}});
    await tick();
    expect(s.of("subscribeTopics")).toHaveLength(1);
    scheduler.runFrames();
    await s.waitFor("subscribeTopics", 2);
    s.send({case: "topicsSubscribed", value: {subId: sub.id}});
    await tick();
    expect(order).toEqual(["subscribed", "overflow", "subscribed"]);
  });

  it("exposes the Welcome limits, credit and features", async () => {
    const {server, client} = setup();
    expect(client.limits).toBeUndefined();
    const s = await server.session(0);
    s.send({
      case: "welcome",
      value: {creditBytes: 4096n, limits: {maxWindowRows: 500, maxClientMessageBytes: 1 << 20}, features: ["x"]},
    });
    await tick();
    expect(client.limits?.maxWindowRows).toBe(500);
    expect(client.creditBytes).toBe(4096);
    expect(client.hasFeature("x")).toBe(true);
    expect(client.hasFeature("y")).toBe(false);
  });
});
