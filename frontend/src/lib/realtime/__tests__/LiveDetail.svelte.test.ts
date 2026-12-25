import {fireEvent, render, screen} from "@testing-library/svelte";
import {Events} from "@wailsio/runtime";
import {afterEach, describe, expect, it, vi} from "vitest";
import {PanelStatus, SourceState} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import LiveResourceDetailPage from "../components/detail/LiveResourceDetailPage.svelte";
import LiveRelatedPanel from "../components/detail/LiveRelatedPanel.svelte";
import {FakeScheduler, FakeServer, type FakeSession, tick} from "./fake";
import {FetchResponder, type Obj, sendObject} from "./scripted-objects";
import {ScriptedView} from "./scripted-view";

const old = vi.hoisted(() => ({
  GetResource: vi.fn(),
  ListResources: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => old);
vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {
    connectionStatus: {},
    canMutate: () => true,
    setActiveContext: vi.fn(),
    getSelectedNamespaces: () => [],
    label: (id: string) => ({kind: "kind · b.yaml"})[id] ?? "Unlisted cluster",
    resolveOwnerGVR: (apiVersion: string, kind: string) =>
      new Map([
        ["v1/Pod", "core.v1.pods"],
        ["apps/v1/ReplicaSet", "apps.v1.replicasets"],
      ]).get(`${apiVersion}/${kind}`),
  },
}));

const {descriptorRegistry} = await import("$lib/registry/index");
const {setRegistryLoaded} = await import("$lib/registry/loaded.svelte");
// The chunk that draws templates.
await import("$lib/plugins/panels");

descriptorRegistry.registerVirtual("core.v1.pods", {
  group: "",
  version: "v1",
  resource: "pods",
  kind: "Pod",
  gvr: "core.v1.pods",
  columns: [],
  overviewFields: [],
  detailPanels: ["overview", "events", "related"],
  actions: [{name: "restart", label: "Restart", disabledWhen: "status.phase == 'Running'"}],
});
setRegistryLoaded();

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
  vi.clearAllMocks();
});

function pod(uid: string, extra: Record<string, unknown> = {}): Obj {
  return {apiVersion: "v1", kind: "Pod", metadata: {uid, name: "web-1", namespace: "default"}, status: {phase: "Running"}, ...extra};
}

function event(uid: string, reason: string, count = 1): Obj {
  return {
    kind: "Event",
    metadata: {uid, name: `web-1.${uid}`, namespace: "default"},
    type: "Warning",
    reason,
    message: `${reason} happened`,
    count,
    lastTimestamp: "2026-11-29T10:00:00Z",
    involvedObject: {kind: "Pod", name: "web-1", namespace: "default", uid: "u1"},
  };
}

async function mount() {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5, backoff: {initialMs: 10, maxMs: 10}});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome(45, ["panels", "model/1.0"]);
  await tick();
  const r = render(LiveResourceDetailPage, {params: {ctx: "kind", gvr: "core.v1.pods", ns: "default", name: "web-1"}, client});
  await session.waitFor("watchObject");
  // The breadcrumb names the cluster, never its id.
  expect(r.container.querySelector("[data-breadcrumb-context]")?.textContent).toBe("kind · b.yaml");
  // The watch addresses the route's context.
  expect(session.of("watchObject").at(-1)?.context).toBe("kind");
  return {server, scheduler, client, session, ...r};
}

function watchId(session: FakeSession): number {
  return session.of("watchObject").at(-1)?.watchId ?? 0;
}

const restart = () => screen.getByRole("button", {name: "Restart"});

function expectNoOldPipeline() {
  for (const fn of [old.ListResources]) {
    expect(fn).not.toHaveBeenCalled();
  }
  const topics = vi.mocked(Events.On).mock.calls.map((c) => String(c[0]));
  expect(topics.filter((t) => t.startsWith("watch:"))).toEqual([]);
}

describe("LiveResourceDetailPage", () => {
  it("renders the watched object with server-evaluated actions through add, change and delete", async () => {
    const {session, container} = await mount();
    expect(session.of("watchObject")[0]).toMatchObject({includeObject: true, cellIds: ["action:restart"]});
    expect(screen.getByText("Loading...")).toBeTruthy();

    const id = watchId(session);
    sendObject(session, id, {object: pod("u1"), version: 1n, cells: [{v: {case: "b", value: false}}]});
    await tick();
    expect((restart() as HTMLButtonElement).disabled).toBe(false);

    sendObject(session, id, {object: pod("u1"), version: 2n, cells: [{v: {case: "b", value: true}}]});
    await tick();
    expect((restart() as HTMLButtonElement).disabled).toBe(true);

    sendObject(session, id, {});
    await tick();
    expect(container.textContent).toContain("This object no longer exists in the cluster");
    expect(screen.queryByRole("button", {name: "Restart"})).toBeNull();
    expectNoOldPipeline();
  });

  it("has its tab in the address: the next object of the kind, back and forward come to theirs", async () => {
    const at = (name: string, tab = "") => `#/c/kind/core.v1.pods/default/${name}${tab && `?tab=${tab}`}`;
    const come = (hash: string) => vi.waitFor(() => expect(window.location.hash).toBe(hash));
    window.location.hash = at("web-1");
    await come(at("web-1"));
    const {session, container, rerender} = await mount();
    const tab = () => container.querySelector("button[aria-current]")?.textContent?.trim();
    // The router would give the page what the address says.
    const show = async (name: string, watches: number) => {
      await rerender({params: {ctx: "kind", gvr: "core.v1.pods", ns: "default", name}});
      await session.waitFor("watchObject", watches);
      sendObject(session, watchId(session), {object: {...pod(name), metadata: {uid: name, name, namespace: "default"}}, version: 1n});
      await tick();
    };
    await show("web-1", 1);
    expect(tab()).toBe("Overview");
    const pages = window.history.length;
    await fireEvent.click(screen.getByRole("button", {name: "Events"}));
    await come(at("web-1", "events"));
    await vi.waitFor(() => expect(tab()).toBe("Events"));
    await fireEvent.click(screen.getByRole("button", {name: "Related"}));
    await come(at("web-1", "related"));
    expect(window.history.length, "a tab is no page to go back to").toBe(pages);

    // Another pod, which that tab names: its page opens at the tab, too.
    await vi.waitFor(() => expect(session.of("openPanel").at(-1)?.templateId).toBe("related"));
    const ref = {t: "ref", text: "web-2", ref: {gvr: "core.v1.pods", namespace: "default", name: "web-2", text: "web-2"}};
    const model = {model: "model/1.0", slot: "detailTab", template: "related", blocks: [{t: "fields", k: "0", items: [{label: "Pod", value: ref}]}]};
    const modelJson = new TextEncoder().encode(JSON.stringify(model));
    session.send({case: "panelState", value: {panelId: session.of("openPanel").at(-1)?.panelId ?? 0, revision: 1n, status: PanelStatus.LIVE, targetUid: "web-1", modelJson}});
    await fireEvent.click(await screen.findByRole("link", {name: "web-2"}));
    await come(at("web-2", "related"));
    await show("web-2", 2);
    expect(tab()).toBe("Related");
    await fireEvent.click(screen.getByRole("button", {name: "Events"}));
    await come(at("web-2", "events"));

    window.history.back();
    await come(at("web-1", "related"));
    await show("web-1", 3);
    expect(tab()).toBe("Related");
    window.history.forward();
    await come(at("web-2", "events"));
    await show("web-2", 4);
    expect(tab()).toBe("Events");
    window.location.hash = "";
  });

  it("shows a missing object and a forbidden one", async () => {
    const {session, container} = await mount();
    sendObject(session, watchId(session), {});
    await tick();
    expect(container.querySelector("[data-detail-missing]")).toBeTruthy();
    sendObject(session, watchId(session), {state: SourceState.FORBIDDEN, message: "pods \"web-1\" is forbidden"});
    await tick();
    expect(container.querySelector("[data-detail-error]")?.textContent).toContain("forbidden");
  });

  it("lists the object's events from a field-selected view, live, and replays both after a reconnect", async () => {
    const {server, scheduler, session, container} = await mount();
    sendObject(session, watchId(session), {object: pod("u1"), version: 1n});
    await tick();
    await fireEvent.click(screen.getByRole("button", {name: "Events"}));
    await session.waitFor("openView");
    const open = session.of("openView")[0];
    expect(open?.query).toMatchObject({gvr: "core.v1.events", namespaces: ["default"], fieldSelector: "involvedObject.uid=u1"});

    const objects = new Map([["e1", {obj: event("e1", "BackOff"), version: 1n}]]);
    const view = new ScriptedView(session, open?.viewId ?? 0, [{uid: "e1", name: "web-1.e1", namespace: "default", version: 1n}]);
    const fetches = new FetchResponder(session, view);
    view.push();
    await session.waitFor("fetchObjects");
    fetches.answer(objects);
    await tick();
    expect(container.querySelector("[data-event-uid=e1]")?.textContent).toContain("BackOff");

    objects.set("e1", {obj: event("e1", "BackOff", 7), version: 2n});
    objects.set("e2", {obj: event("e2", "Unhealthy"), version: 1n});
    view.rows = [
      {uid: "e1", name: "web-1.e1", namespace: "default", version: 2n},
      {uid: "e2", name: "web-1.e2", namespace: "default", version: 1n},
    ];
    view.push();
    await session.waitFor("fetchObjects", 2);
    fetches.answer(objects);
    await tick();
    expect(container.querySelector("[data-event-uid=e1]")?.textContent).toContain("7");
    expect(container.querySelector("[data-event-uid=e2]")).toBeTruthy();

    view.rows = [{uid: "e2", name: "web-1.e2", namespace: "default", version: 1n}];
    view.push();
    await tick();
    expect(container.querySelector("[data-event-uid=e1]")).toBeNull();
    expect(container.querySelector("[data-event-uid=e2]")).toBeTruthy();

    session.end();
    await tick();
    await scheduler.advance(20);
    const next = await server.session(1);
    next.welcome();
    await next.waitFor("watchObject");
    await next.waitFor("openView");
    expect(next.of("openView")[0]?.query?.fieldSelector).toBe("involvedObject.uid=u1");
    expect(container.querySelector("[data-event-uid=e2]")).toBeTruthy();
    expectNoOldPipeline();
  });

  it("finds related objects through an owner-UID view of the known child kinds", async () => {
    const server = new FakeServer();
    const scheduler = new FakeScheduler();
    const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
    clients.push(client);
    client.start();
    const session = await server.session(0);
    session.welcome();
    await tick();
    const obj = {apiVersion: "apps/v1", kind: "ReplicaSet", metadata: {uid: "rs1", name: "web-abc", namespace: "default"}};
    const {container} = render(LiveRelatedPanel, {contextName: "kind", obj, client});
    await session.waitFor("openView");
    const open = session.of("openView")[0];
    expect(open?.query).toMatchObject({gvr: "core.v1.pods", namespaces: ["default"], filter: {terms: [{field: 5, value: "rs1"}]}});
    const view = new ScriptedView(session, open?.viewId ?? 0, [{uid: "p1", name: "web-abc-1", namespace: "default"}]);
    view.push();
    await tick();
    expect(container.querySelector("[data-live-related]")?.textContent).toContain("default/web-abc-1");

    view.rows = [];
    view.push();
    await tick();
    expect(container.querySelector("[data-live-related]")?.textContent).toContain("No owned objects found");
    expect(session.of("fetchObjects")).toHaveLength(0);
  });

  it("says nothing of a child kind that the cluster does not serve, and why another one cannot be listed", async () => {
    const server = new FakeServer();
    const client = new RealtimeClient({transport: server.transport, scheduler: new FakeScheduler(), random: () => 0.5});
    clients.push(client);
    client.start();
    const session = await server.session(0);
    session.welcome();
    await tick();
    const obj = {apiVersion: "apps/v1", kind: "StatefulSet", metadata: {uid: "s1", name: "db", namespace: "default"}};
    const {container} = render(LiveRelatedPanel, {contextName: "kind", obj, client, gvr: "apps.v1.statefulsets"});
    await session.waitFor("openView", 2);
    const status = async (kind: string, state: SourceState, message: string) => {
      const viewId = session.of("openView").find((v) => v.query?.gvr === kind)?.viewId ?? 0;
      session.send({case: "viewStatus", value: {viewId, queryRev: 1, state, message}});
      await tick();
    };
    const says = () => container.querySelector("[data-live-related]")?.textContent?.replace(/\s+/g, " ").trim();
    await status("apps.v1.controllerrevisions", SourceState.UNSUPPORTED, "unknown resource apps.v1.controllerrevisions");
    expect(says()).toBe("Looking for owned objects… Klados looks for pods owned by this resource.");
    await status("core.v1.pods", SourceState.FORBIDDEN, "pods is forbidden");
    expect(says()).toBe("No owned objects found. Klados looks for pods owned by this resource. core.v1.pods: pods is forbidden");
    await status("core.v1.pods", SourceState.UNSUPPORTED, "unknown resource core.v1.pods");
    expect(says()).toBe("No owned objects found.");
  });

  it("watches a cluster-scoped object with an empty namespace and lists its events in every namespace", async () => {
    descriptorRegistry.registerVirtual("rbac.authorization.k8s.io.v1.clusterroles", {
      group: "rbac.authorization.k8s.io",
      version: "v1",
      resource: "clusterroles",
      kind: "ClusterRole",
      gvr: "rbac.authorization.k8s.io.v1.clusterroles",
      columns: [],
      overviewFields: [],
      detailPanels: ["overview", "events"],
      actions: [],
    });
    const server = new FakeServer();
    const client = new RealtimeClient({transport: server.transport, scheduler: new FakeScheduler(), random: () => 0.5});
    clients.push(client);
    client.start();
    const session = await server.session(0);
    session.welcome();
    await tick();
    render(LiveResourceDetailPage, {params: {ctx: "kind", gvr: "rbac.authorization.k8s.io.v1.clusterroles", ns: "_", name: "admin"}, client});
    await session.waitFor("watchObject");
    expect(session.of("watchObject")[0]).toMatchObject({context: "kind", gvr: "rbac.authorization.k8s.io.v1.clusterroles", namespace: "", name: "admin"});

    const role = {apiVersion: "rbac.authorization.k8s.io/v1", kind: "ClusterRole", metadata: {uid: "cr1", name: "admin"}};
    sendObject(session, watchId(session), {object: role as Obj, version: 1n});
    await tick();
    await fireEvent.click(screen.getByRole("button", {name: "Events"}));
    await session.waitFor("openView");
    expect(session.of("openView")[0]?.query).toMatchObject({gvr: "core.v1.events", namespaces: [], fieldSelector: "involvedObject.uid=cr1"});
    expectNoOldPipeline();
  });
});
