// The list's drawer opens on the click with what the row
// knew, swaps to the live detail when the object watch delivers the object,
// and never shows an object that is not the current selection.

import {create} from "@bufbuild/protobuf";
import {EditorView} from "@codemirror/view";
import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import {afterAll, afterEach, beforeAll, describe, expect, it, vi} from "vitest";
import {CellSchema, ObjectFidelity, SourceState} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import {FakeServer, type FakeSession, tick} from "./fake";
import {type Obj, sendObject} from "./scripted-objects";
import {ScriptedView, type ScriptRow, rows} from "./scripted-view";

const api = vi.hoisted(() => ({
  GetResource: vi.fn(),
  GetResourceRaw: vi.fn(),
  DeleteResource: vi.fn(),
  UpdateResource: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  GetResource: api.GetResource,
  GetResourceRaw: api.GetResourceRaw,
  DeleteResource: api.DeleteResource,
  UpdateResource: api.UpdateResource,
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/schemaservice.js", () => ({GetSchema: vi.fn().mockResolvedValue({})}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetColumnPrefs: vi.fn().mockResolvedValue(null),
  GetCompactRows: vi.fn().mockResolvedValue(false),
  SetColumnPrefs: vi.fn(),
  DeleteColumnPrefs: vi.fn(),
  SetCompactRows: vi.fn(),
  GetSavedFilters: vi.fn().mockResolvedValue([]),
  GetResolvedPrefs: vi.fn().mockResolvedValue(null),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/metricsservice.js", () => ({GetListMetrics: vi.fn().mockResolvedValue({})}));
vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {
    canMutate: () => true,
    setActiveContext: vi.fn(),
    setNamespaces: vi.fn(),
    getSelectedNamespaces: () => [],
    resolveOwnerGVR: () => undefined,
    // The list's context ("kind") has a same-named twin listed first.
    contexts: [{id: "kfirst", name: "kind", displayName: "kind · a.yaml"}, {id: "kind", name: "kind", displayName: "kind · b.yaml"}],
    label: (id: string) => ({kfirst: "kind · a.yaml", kind: "kind · b.yaml"})[id] ?? "Unlisted cluster",
  },
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({
  GetCapabilities: vi.fn().mockResolvedValue({}),
  LogFrontend: vi.fn().mockResolvedValue(undefined),
}));

const {descriptorRegistry} = await import("$lib/registry/index");
const {setRegistryLoaded} = await import("$lib/registry/loaded.svelte");
const {notificationStore} = await import("$lib/stores/notification.svelte");
const {default: ViewListPage} = await import("../components/ViewListPage.svelte");
const {default: LiveResourceDetailPage} = await import("../components/detail/LiveResourceDetailPage.svelte");
const {handOffPreview, previewKey, takePreview} = await import("../row-preview");
const {log} = await import("$lib/logger");

const columns = [
  {name: "Name", expr: "metadata.name", renderType: "text" as const},
  {name: "Status", expr: "status.phase", renderType: "badge" as const},
];
descriptorRegistry.registerVirtual("core.v1.pods", {
  group: "",
  version: "v1",
  resource: "pods",
  kind: "Pod",
  gvr: "core.v1.pods",
  columns,
  overviewFields: [],
  detailPanels: ["overview"],
  actions: [],
});
descriptorRegistry.registerVirtual("core.v1.secrets", {
  group: "",
  version: "v1",
  resource: "secrets",
  kind: "Secret",
  gvr: "core.v1.secrets",
  columns: [columns[0]],
  overviewFields: [],
  detailPanels: ["overview", "secret"],
  actions: [],
});
descriptorRegistry.registerVirtual("core.v1.configmaps", {
  group: "",
  version: "v1",
  resource: "configmaps",
  kind: "ConfigMap",
  gvr: "core.v1.configmaps",
  columns: [columns[0]],
  overviewFields: [],
  detailPanels: ["overview", "yaml"],
  actions: [],
});
setRegistryLoaded();

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, "clientHeight", {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute("role") === "grid" ? 360 : 0;
    },
  });
});

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
  vi.clearAllMocks();
});

async function settle() {
  for (let i = 0; i < 4; i++) {
    await tick();
    await new Promise((r) => requestAnimationFrame(() => r(undefined)));
  }
}

async function connect(features: string[] = []) {
  const server = new FakeServer();
  const client = new RealtimeClient({transport: server.transport, random: () => 0.5, backoff: {initialMs: 10, maxMs: 10}});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.send({
    case: "welcome",
    value: {sessionId: "s", protocolVersion: 1, creditBytes: 1n << 20n, heartbeatTimeout: {seconds: 45n}, limits: {maxClientMessageBytes: 1 << 20}, features},
  });
  await tick();
  return {client, session};
}

function podRows(n: number): ScriptRow[] {
  return rows(n).map((r) => ({...r, cells: {...r.cells, Status: {v: {case: "s", value: `Running-${r.name}`}}}}));
}

async function mountList(gvr = "core.v1.pods", list = podRows(3), features: string[] = []) {
  const {client, session} = await connect(features);
  const r = render(ViewListPage, {params: {ctx: "kind", gvr}, client});
  await session.waitFor("openView");
  const view = new ScriptedView(session, session.of("openView")[0]?.viewId ?? 0, list);
  view.push();
  await settle();
  view.push();
  await settle();
  return {client, session, ...r};
}

function clickRow(container: HTMLElement, uid: string) {
  const row = container.querySelector<HTMLElement>(`[data-uid="${uid}"]`);
  if (!row) {
    throw new Error(`row ${uid} not rendered`);
  }
  return fireEvent.click(row);
}

function drawer(): HTMLElement | null {
  return document.querySelector<HTMLElement>('[role="dialog"][aria-label^="Resource detail"]');
}

function lastWatch(session: FakeSession): number {
  return session.of("watchObject").at(-1)?.watchId ?? 0;
}

function pod(i: number, extra: Record<string, unknown> = {}): Obj {
  const name = `pod-${String(i).padStart(7, "0")}`;
  return {apiVersion: "v1", kind: "Pod", metadata: {uid: `uid-${String(i).padStart(7, "0")}`, name, namespace: "default"}, status: {phase: "Running"}, ...extra};
}

describe("ViewListPage header", () => {
  it("marks its root for checks with a data attribute and shows no engine badge", async () => {
    const {container} = await mountList();
    expect(container.querySelector('[data-list-engine="realtime"]')).not.toBeNull();
    expect(container.textContent).not.toContain("new list engine");
  });
});

describe("ViewListPage drawer", () => {
  it("opens on the click with the row's content, then swaps to the live detail in the same drawer", async () => {
    const {session, container} = await mountList();
    await clickRow(container, "uid-0000001");

    const el = drawer();
    expect(el).not.toBeNull();
    expect(el?.getAttribute("aria-label")).toBe("Resource detail: pod-0000001");
    expect(el?.textContent).toContain("default");
    const preview = el?.querySelector("[data-detail-preview]");
    expect(preview?.textContent).toContain("Running-pod-0000001");
    expect(preview?.textContent).toContain("Pod");
    expect(preview?.querySelector('[role="status"]')?.textContent).toContain("Loading details");
    expect(el?.querySelector("[data-live-detail]")).toBeNull();

    await session.waitFor("watchObject");
    expect(session.of("watchObject").at(-1)).toMatchObject({gvr: "core.v1.pods", namespace: "default", name: "pod-0000001"});
    sendObject(session, lastWatch(session), {object: pod(1)});
    await settle();

    expect(drawer()).toBe(el);
    expect(el?.querySelector("[data-live-detail]")).not.toBeNull();
    expect(el?.querySelector("[data-detail-preview]")).toBeNull();
    expect(el?.getAttribute("aria-label")).toBe("Resource detail: pod-0000001");
  });

  it("shows only the last selection when an earlier row's object arrives late", async () => {
    const {session, container} = await mountList();
    await clickRow(container, "uid-0000001");
    await session.waitFor("watchObject");
    const first = lastWatch(session);
    await clickRow(container, "uid-0000002");
    await session.waitFor("watchObject", 2);
    const second = lastWatch(session);
    expect(second).not.toBe(first);
    const el = drawer();
    expect(el?.getAttribute("aria-label")).toBe("Resource detail: pod-0000002");

    sendObject(session, first, {object: pod(1)});
    await settle();
    expect(drawer()?.getAttribute("aria-label")).toBe("Resource detail: pod-0000002");
    expect(drawer()?.querySelector("[data-detail-preview]")).not.toBeNull();
    expect(drawer()?.textContent).not.toContain("pod-0000001");

    sendObject(session, second, {object: pod(2)});
    await settle();
    expect(drawer()).toBe(el);
    expect(el?.querySelector("[data-live-detail]")).not.toBeNull();
    expect(el?.textContent).not.toContain("pod-0000001");
  });

  it("shows nothing when the object arrives after the drawer was closed", async () => {
    const {session, container} = await mountList();
    await clickRow(container, "uid-0000001");
    await session.waitFor("watchObject");
    const id = lastWatch(session);
    await fireEvent.click(screen.getByRole("button", {name: "Close"}));
    expect(drawer()).toBeNull();
    await session.waitFor("unwatch");

    sendObject(session, id, {object: pod(1)});
    await settle();
    expect(drawer()).toBeNull();
    expect(document.querySelector("[data-live-detail]")).toBeNull();
  });

  it("closes the preview drawer with a notice when the object does not exist", async () => {
    const {session, container} = await mountList();
    await clickRow(container, "uid-0000001");
    await session.waitFor("watchObject");
    expect(drawer()?.querySelector("[data-detail-preview]")).not.toBeNull();

    sendObject(session, lastWatch(session), {});
    await settle();
    expect(drawer()).toBeNull();
    expect(notificationStore.notifications.some((n) => n.message === "Resource not found")).toBe(true);
  });

  it("renders an object from a list still on its first load as live", async () => {
    const {session, container} = await mountList();
    await clickRow(container, "uid-0000001");
    await session.waitFor("watchObject");
    sendObject(session, lastWatch(session), {object: pod(1), state: SourceState.SYNCING, message: "loading 300 of 1159"});
    await settle();

    const live = drawer()?.querySelector<HTMLElement>("[data-live-detail]");
    expect(live).not.toBeNull();
    expect(live?.textContent).not.toContain("loading 300 of 1159");
    expect(live?.querySelector(".opacity-70")).toBeNull();
  });

  it("lists a Secret's keys from the cache and reads its values only on reveal", async () => {
    api.GetResource.mockResolvedValue({kind: "Secret", metadata: {name: "creds", namespace: "default"}, data: {password: btoa("hunter2"), user: btoa("admin")}});
    const {session, container} = await mountList("core.v1.secrets", [{uid: "s1", name: "creds", namespace: "default", cells: {Name: {v: {case: "s", value: "creds"}}}}]);
    await clickRow(container, "s1");
    await session.waitFor("watchObject");
    // The cache never holds values; a value here would be shown only if the panel read the watched object.
    const cached = {apiVersion: "v1", kind: "Secret", type: "Opaque", metadata: {uid: "s1", name: "creds", namespace: "default", resourceVersion: "7"}, data: {password: btoa("from-cache"), user: ""}};
    sendObject(session, lastWatch(session), {object: cached, fidelity: ObjectFidelity.FULL, redactedFields: ["data", "stringData"]});
    await settle();

    await fireEvent.click(screen.getByRole("button", {name: "Data"}));
    const panel = document.querySelector<HTMLElement>("[data-live-secret]");
    expect(panel?.textContent).toContain("password");
    expect(panel?.textContent).toContain("user");
    expect(panel?.textContent).not.toContain("from-cache");
    expect(api.GetResource).not.toHaveBeenCalled();

    await fireEvent.click(screen.getByRole("button", {name: "Reveal value for password"}));
    await settle();
    expect(api.GetResource).toHaveBeenCalledTimes(1);
    expect(api.GetResource).toHaveBeenCalledWith("kind", "core.v1.secrets", "default", "creds");
    expect(panel?.textContent).toContain("hunter2");

    await fireEvent.click(screen.getByRole("button", {name: "Reveal value for user"}));
    await settle();
    expect(api.GetResource).toHaveBeenCalledTimes(1);
    expect(panel?.textContent).toContain("admin");
    expect(panel?.textContent).not.toContain("from-cache");
  });

  it("shows a small error when reading the Secret fails", async () => {
    api.GetResource.mockRejectedValue(new Error("forbidden"));
    const {session, container} = await mountList("core.v1.secrets", [{uid: "s1", name: "creds", namespace: "default", cells: {Name: {v: {case: "s", value: "creds"}}}}]);
    await clickRow(container, "s1");
    await session.waitFor("watchObject");
    sendObject(session, lastWatch(session), {object: {kind: "Secret", metadata: {uid: "s1", name: "creds", namespace: "default"}, data: {password: ""}}, redactedFields: ["data"]});
    await settle();
    await fireEvent.click(screen.getByRole("button", {name: "Data"}));
    await fireEvent.click(screen.getByRole("button", {name: "Reveal value for password"}));
    await settle();
    expect(document.querySelector('[data-live-secret] [role="alert"]')?.textContent).toContain("forbidden");
  });

  it("logs when the drawer and its object were first shown, and how the selection ended", async () => {
    const {session, container} = await mountList("core.v1.pods", podRows(3), ["debug_log"]);
    const debug = vi.spyOn(log, "debug");
    const lines = () => debug.mock.calls.filter((c) => String(c[0]).startsWith("rt.fe.detail."));
    const ids = {session: "s", context: "kind", gvr: "core.v1.pods", namespace: "default", from: "row"};

    await clickRow(container, "uid-0000001");
    await settle();
    expect(lines()).toEqual([["rt.fe.detail.shown", {...ids, name: "pod-0000001", preview: true, shown_ms: expect.any(Number)}]]);

    await session.waitFor("watchObject");
    sendObject(session, lastWatch(session), {object: pod(1), fidelity: ObjectFidelity.FULL});
    await settle();
    expect(lines()[1]).toEqual(["rt.fe.detail.complete", {...ids, name: "pod-0000001", complete_ms: expect.any(Number), fidelity: "full", redacted: "", phase: "live"}]);

    await clickRow(container, "uid-0000002");
    await settle();
    expect(lines()[2]).toEqual([
      "rt.fe.detail.end",
      {...ids, name: "pod-0000001", reason: "replaced", open_ms: expect.any(Number), completed: true, complete_ms: expect.any(Number)},
    ]);
    expect(lines()[3]?.[0]).toBe("rt.fe.detail.shown");

    await fireEvent.click(screen.getByRole("button", {name: "Close"}));
    await settle();
    expect(lines()[4]).toEqual(["rt.fe.detail.end", {...ids, name: "pod-0000002", reason: "closed", open_ms: expect.any(Number), completed: false, complete_ms: -1}]);
  });
});

describe("ViewListPage drawer with unsaved YAML edits", () => {
  const configMap = (i: number): Obj => ({apiVersion: "v1", kind: "ConfigMap", metadata: {uid: `cm-${i}`, name: `cm-${i}`, namespace: "default", resourceVersion: "1"}, data: {key: `value-${i}`}});
  const cmRows: ScriptRow[] = [0, 1].map((i) => ({uid: `cm-${i}`, name: `cm-${i}`, namespace: "default", cells: {Name: {v: {case: "s", value: `cm-${i}`}}}}));

  async function editInDrawer() {
    api.GetResourceRaw.mockImplementation(async (_c: string, _g: string, _ns: string, name: string) => configMap(Number(name.slice(3))));
    const {session, container} = await mountList("core.v1.configmaps", cmRows);
    await clickRow(container, "cm-0");
    await session.waitFor("watchObject");
    sendObject(session, lastWatch(session), {object: configMap(0)});
    await settle();
    await fireEvent.click(screen.getByRole("button", {name: "YAML"}));
    await waitFor(() => expect(drawer()?.querySelector(".cm-editor")).not.toBeNull());
    await fireEvent.click(screen.getByRole("button", {name: "Edit"}));
    const view = EditorView.findFromDOM(drawer()?.querySelector(".cm-editor") as HTMLElement);
    if (!view) {
      throw new Error("no editor");
    }
    view.dispatch({changes: {from: view.state.doc.length, insert: "# unsaved\n"}});
    return {session, container, view};
  }

  const confirmSpy = vi.fn();
  beforeAll(() => {
    vi.stubGlobal("confirm", confirmSpy);
  });
  afterAll(() => {
    vi.unstubAllGlobals();
  });

  it("asks before another row replaces them, and keeps the drawer and the text when the user says no", async () => {
    confirmSpy.mockReturnValue(false);
    const {session, container, view} = await editInDrawer();
    const watches = session.of("watchObject").length;

    await clickRow(container, "cm-1");
    await settle();

    expect(confirmSpy).toHaveBeenCalledTimes(1);
    expect(drawer()?.getAttribute("aria-label")).toBe("Resource detail: cm-0");
    expect(view.state.doc.toString()).toContain("# unsaved");
    expect(session.of("watchObject")).toHaveLength(watches);
  });

  it("switches to the other row when the user agrees to discard them", async () => {
    confirmSpy.mockReturnValue(true);
    const {container} = await editInDrawer();

    await clickRow(container, "cm-1");
    await settle();

    expect(confirmSpy).toHaveBeenCalledTimes(1);
    expect(drawer()?.getAttribute("aria-label")).toBe("Resource detail: cm-1");
  });
});

describe("LiveResourceDetailPage preview", () => {
  it("shows the preview handed over by a row until the object arrives", async () => {
    const {client, session} = await connect();
    handOffPreview(previewKey("kind", "core.v1.pods", "default", "web-1"), {
      uid: "u1",
      namespace: "default",
      name: "web-1",
      cells: [{column: {id: "Status", name: "Status", renderType: "badge", align: "left"}, cell: create(CellSchema, {v: {case: "s", value: "Pending"}})}],
    });
    const {container} = render(LiveResourceDetailPage, {params: {ctx: "kind", gvr: "core.v1.pods", ns: "default", name: "web-1"}, client});
    await session.waitFor("watchObject");
    const preview = container.querySelector("[data-detail-preview]");
    expect(preview?.textContent).toContain("Pending");
    expect(preview?.textContent).toContain("Loading details");
    expect(screen.queryByText("Loading...")).toBeNull();

    sendObject(session, lastWatch(session), {object: {kind: "Pod", metadata: {uid: "u1", name: "web-1", namespace: "default"}}});
    await settle();
    expect(container.querySelector("[data-detail-preview]")).toBeNull();
    expect(container.querySelector("[data-live-detail]")).not.toBeNull();
  });

  it("keeps the loading text when opened without a handoff", async () => {
    const {client, session} = await connect();
    const {container} = render(LiveResourceDetailPage, {params: {ctx: "kind", gvr: "core.v1.pods", ns: "default", name: "web-1"}, client});
    await session.waitFor("watchObject");
    expect(screen.getByText("Loading...")).toBeTruthy();
    expect(container.querySelector("[data-detail-preview]")).toBeNull();
  });
});

describe("row preview handoff", () => {
  it("is taken once, and only for its key", () => {
    const p = {uid: "u", namespace: "ns", name: "a", cells: []};
    handOffPreview(previewKey("c", "g", "ns", "a"), p);
    expect(takePreview(previewKey("c", "g", "ns", "a"))?.preview).toBe(p);
    expect(takePreview(previewKey("c", "g", "ns", "a"))).toBeUndefined();
    handOffPreview(previewKey("c", "g", "ns", "a"), p);
    expect(takePreview(previewKey("c", "g", "ns", "b"))).toBeUndefined();
    expect(takePreview(previewKey("c", "g", "ns", "a"))).toBeUndefined();
  });
});
