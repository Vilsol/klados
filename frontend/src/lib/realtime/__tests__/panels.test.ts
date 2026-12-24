import {afterEach, describe, expect, it, vi} from "vitest";
import {ErrorCode, type PanelState, PanelStatus, SubKind} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import {PANEL_MODEL_VERSION, PanelStore, parsePanelModel} from "../panel-store.svelte";
import {FakeScheduler, FakeServer, tick} from "./fake";

const clients: RealtimeClient[] = [];

function setup() {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, label: "test", scheduler, random: () => 1});
  clients.push(client);
  client.start();
  return {server, scheduler, client};
}

afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
  vi.restoreAllMocks();
});

const PANELS = ["panels", "model/1.0", "ui/1.0"];
const target = {
  plugin: "node-annotator",
  slot: "detailTab",
  templateId: "info",
  context: "k0123456789",
  target: {gvr: "core.v1.nodes", name: "worker-a"},
  caps: {model: "model/1.0"},
};
const model = (text: string) =>
  new TextEncoder().encode(JSON.stringify({model: "model/1.0", slot: "detailTab", template: "info", blocks: [{t: "text", k: "b0", text}]}));

describe("RealtimeClient panels", () => {
  it("opens a panel, delivers its states and closes it", async () => {
    const {server, client} = setup();
    const s = await server.session(0);
    s.welcome(45, PANELS);
    await tick();
    const states: PanelState[] = [];
    const panel = client.openPanel(target, {state: (st) => states.push(st)});
    await s.waitFor("openPanel");
    expect(s.of("openPanel")[0]).toMatchObject({
      panelId: panel.id,
      plugin: "node-annotator",
      templateId: "info",
      caps: {model: "model/1.0"},
    });

    s.send({case: "panelState", value: {panelId: panel.id, revision: 1n, status: PanelStatus.LOADING}});
    s.send({case: "panelState", value: {panelId: panel.id, revision: 2n, status: PanelStatus.LIVE, modelJson: model("hi")}});
    s.send({case: "panelState", value: {panelId: 999, revision: 9n, status: PanelStatus.LIVE}});
    await tick();
    expect(states.map((st) => st.revision)).toEqual([1n, 2n]);

    panel.close();
    await s.waitFor("closePanel");
    expect(s.of("closePanel")[0]?.panelId).toBe(panel.id);
    s.send({case: "panelState", value: {panelId: panel.id, revision: 3n, status: PanelStatus.LIVE}});
    await tick();
    expect(states).toHaveLength(2);
  });

  it("waits for Welcome, then replays the panel with the same id after a reconnect", async () => {
    const {server, client, scheduler} = setup();
    const resets = vi.fn();
    const panel = client.openPanel(target, {reset: resets});
    const s0 = await server.session(0);
    await s0.waitFor("hello");
    expect(s0.of("openPanel")).toHaveLength(0);
    s0.welcome(45, PANELS);
    await s0.waitFor("openPanel");
    s0.end();
    await tick();
    await scheduler.advance(1000);
    const s1 = await server.session(1);
    s1.welcome(45, PANELS);
    await s1.waitFor("openPanel");
    expect(s1.of("openPanel")[0]?.panelId).toBe(panel.id);
    expect(resets).toHaveBeenCalledTimes(2);
  });

  it("sends the window's inputs when they change and opens with the newest after a reconnect", async () => {
    const {server, client, scheduler} = setup();
    const s0 = await server.session(0);
    s0.welcome(45, PANELS);
    await tick();
    const panel = client.openPanel({...target, host: {namespaces: ["a"], locale: "de"}}, {});
    await s0.waitFor("openPanel");
    expect(s0.of("openPanel")[0]?.host).toMatchObject({namespaces: ["a"], locale: "de", hidden: false});
    panel.setHost({namespaces: ["a", "b"], locale: "de", hidden: true});
    await s0.waitFor("updatePanelHost");
    expect(s0.of("updatePanelHost")[0]).toMatchObject({panelId: panel.id, host: {namespaces: ["a", "b"], locale: "de", hidden: true}});

    s0.end();
    await tick();
    panel.setHost({namespaces: ["c"]});
    await scheduler.advance(1000);
    const s1 = await server.session(1);
    s1.welcome(45, PANELS);
    await s1.waitFor("openPanel");
    expect(s1.of("openPanel")[0]?.host).toMatchObject({namespaces: ["c"], locale: "", hidden: false});
    expect(s1.of("updatePanelHost")).toHaveLength(0);

    panel.close();
    panel.setHost({});
    await s1.waitFor("closePanel");
    expect(s1.of("updatePanelHost")).toHaveLength(0);
  });

  it("reports an older server as unavailable instead of waiting, and opens on a newer one", async () => {
    const {server, client, scheduler} = setup();
    const s0 = await server.session(0);
    s0.welcome(45, ["object_stream"]);
    await tick();
    const unavailable = vi.fn();
    client.openPanel(target, {unavailable});
    await tick();
    expect(unavailable).toHaveBeenCalledWith(expect.stringContaining("too old"));
    expect(s0.of("openPanel")).toHaveLength(0);

    s0.end();
    await tick();
    await scheduler.advance(1000);
    const s1 = await server.session(1);
    s1.welcome(45, PANELS);
    await s1.waitFor("openPanel");
    expect(unavailable).toHaveBeenCalledTimes(1);
  });

  it("reports a server of another model major as unavailable", async () => {
    const {server, client} = setup();
    const s = await server.session(0);
    s.welcome(45, ["panels", "model/2.3"]);
    await tick();
    const unavailable = vi.fn();
    client.openPanel(target, {unavailable});
    await tick();
    expect(unavailable).toHaveBeenCalledWith("This window draws model/1.0; this klados produces model/2.3");
    expect(s.of("openPanel")).toHaveLength(0);
  });

  it("closes a refused panel and does not replay it", async () => {
    const {server, client, scheduler} = setup();
    const s0 = await server.session(0);
    s0.welcome(45, PANELS);
    const errors: ErrorCode[] = [];
    const panel = client.openPanel(target, {error: (e) => errors.push(e.code)});
    await s0.waitFor("openPanel");
    s0.send({case: "subError", value: {kind: SubKind.PANEL, id: panel.id, code: ErrorCode.NOT_FOUND, message: "gone"}});
    await tick();
    expect(errors).toEqual([ErrorCode.NOT_FOUND]);
    s0.end();
    await tick();
    await scheduler.advance(1000);
    const s1 = await server.session(1);
    s1.welcome(45, PANELS);
    await s1.waitFor("hello");
    await tick();
    expect(s1.of("openPanel")).toHaveLength(0);
  });
});

describe("PanelStore", () => {
  const storeTarget = {
    plugin: "node-annotator",
    slot: "detailTab",
    templateId: "info",
    context: "k0123456789",
    object: {gvr: "core.v1.nodes", name: "worker-a"},
  };

  it("follows the panel from loading to live, stale and error, with the model as data", async () => {
    const {server, client} = setup();
    const s = await server.session(0);
    s.welcome(45, PANELS);
    await tick();
    const store = new PanelStore(client);
    store.open({...storeTarget, missing: ["graph"]});
    await s.waitFor("openPanel");
    const sent = s.of("openPanel")[0];
    expect(sent?.caps).toMatchObject({model: PANEL_MODEL_VERSION, missing: ["graph"]});
    expect(sent?.target).toMatchObject({gvr: "core.v1.nodes", namespace: "", name: "worker-a"});
    expect(store.status.phase).toBe("connecting");
    const id = sent?.panelId ?? 0;

    s.send({case: "panelState", value: {panelId: id, revision: 1n, status: PanelStatus.LOADING}});
    await tick();
    expect(store.status.phase).toBe("loading");
    expect(store.model).toBeUndefined();

    s.send({
      case: "panelState",
      value: {panelId: id, revision: 2n, status: PanelStatus.LIVE, modelJson: model("<img src=x onerror=alert(1)>")},
    });
    await tick();
    expect(store.status.phase).toBe("live");
    expect(store.model?.blocks?.[0]).toEqual({t: "text", k: "b0", text: "<img src=x onerror=alert(1)>"});

    s.send({
      case: "panelState",
      value: {panelId: id, revision: 3n, status: PanelStatus.STALE, message: "plugin output is 3 s old", modelJson: model("hi")},
    });
    await tick();
    expect(store.status).toEqual({phase: "stale", message: "plugin output is 3 s old"});

    s.send({case: "panelState", value: {panelId: id, revision: 4n, status: PanelStatus.ERROR, message: "budget", modelJson: model("hi")}});
    await tick();
    expect(store.status).toEqual({phase: "error", message: "budget"});
    expect(store.model).toBeDefined();
  });

  it("keeps the model through a reconnect and fails on a refusal", async () => {
    const {server, client, scheduler} = setup();
    const s0 = await server.session(0);
    s0.welcome(45, PANELS);
    const store = new PanelStore(client);
    store.open(storeTarget);
    await s0.waitFor("openPanel");
    const id = s0.of("openPanel")[0]?.panelId ?? 0;
    s0.send({case: "panelState", value: {panelId: id, revision: 2n, status: PanelStatus.LIVE, modelJson: model("hi")}});
    await tick();
    s0.end();
    await tick();
    expect(store.status.phase).toBe("reconnecting");
    expect(store.model).toBeDefined();

    await scheduler.advance(1000);
    const s1 = await server.session(1);
    s1.welcome(45, PANELS);
    await s1.waitFor("openPanel");
    s1.send({case: "subError", value: {kind: SubKind.PANEL, id, code: ErrorCode.UNAVAILABLE, message: "cluster prod was disconnected"}});
    await tick();
    expect(store.status).toEqual({phase: "failed", message: "cluster prod was disconnected"});
  });

  it("says why an older server shows nothing", async () => {
    const {server, client} = setup();
    const s = await server.session(0);
    s.welcome(45, []);
    await tick();
    const store = new PanelStore(client);
    store.open(storeTarget);
    await tick();
    expect(store.status.phase).toBe("unavailable");
    expect(s.of("openPanel")).toHaveLength(0);
  });

  it("refuses a model it cannot read instead of drawing it", async () => {
    const {server, client} = setup();
    const s = await server.session(0);
    s.welcome(45, PANELS);
    const store = new PanelStore(client);
    store.open(storeTarget);
    await s.waitFor("openPanel");
    const id = s.of("openPanel")[0]?.panelId ?? 0;
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    s.send({case: "panelState", value: {panelId: id, revision: 1n, status: PanelStatus.LIVE, modelJson: new TextEncoder().encode("[1]")}});
    await tick();
    expect(store.model).toBeUndefined();
    expect(store.status.phase).toBe("error");
    expect(store.status.message).toContain("not an object");
    store.close();
    await s.waitFor("closePanel");
  });

  it("has the forms sent again to a new panel of the same object, and never to that of another", async () => {
    const {server, client} = setup();
    const s = await server.session(0);
    s.welcome(45, PANELS);
    await tick();
    const store = new PanelStore(client);
    const again = vi.fn();
    store.onReopened(again);
    store.open(storeTarget);
    expect(again).not.toHaveBeenCalled();
    store.close();
    store.open({...storeTarget});
    expect(again).toHaveBeenCalledTimes(1);
    store.open({...storeTarget, object: {...storeTarget.object, gvr: "core.v1.nodes", name: "worker-b"}});
    store.open({...storeTarget, params: {n: 1}});
    expect(again).toHaveBeenCalledTimes(1);
    store.close();
  });

  it("parses only models that name their version, slot and template", () => {
    const enc = (v: unknown) => new TextEncoder().encode(JSON.stringify(v));
    expect(() => parsePanelModel(enc({slot: "a", template: "b"}))).toThrow("model version");
    expect(() => parsePanelModel(enc({model: "model/x", slot: "a", template: "b"}))).toThrow("model version");
    expect(() => parsePanelModel(enc({model: "model/1.0", slot: "a"}))).toThrow("slot or template");
    // JSON.parse makes "__proto__" an own key, never the prototype.
    const parsed = parsePanelModel(new TextEncoder().encode('{"model":"model/1.2","slot":"a","template":"b","__proto__":{"polluted":1}}'));
    expect(parsed.slot).toBe("a");
    expect(Object.getPrototypeOf(parsed)).toBe(Object.prototype);
    expect(({} as Record<string, unknown>).polluted).toBeUndefined();
  });
});
