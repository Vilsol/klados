// Every YAML view, edit and copy on the new engine works on the object read
// with GetResourceRaw, never on the cache's copy: the cache blanks Secret values
// and ConfigMap binaryData and drops last-applied-configuration, and a save
// is a full replace (PUT), so an edit of the cached copy would write the
// blanks back to the cluster.

import {Code, ConnectError} from "@connectrpc/connect";
import {EditorView} from "@codemirror/view";
import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import {Events} from "@wailsio/runtime";
import {parse} from "yaml";
import {afterEach, beforeAll, beforeEach, describe, expect, it, vi} from "vitest";
import {ObjectFidelity} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import {FakeServer, type FakeSession, tick} from "./fake";
import {FetchResponder, type Obj, sendObject} from "./scripted-objects";
import {ScriptedView} from "./scripted-view";

const api = vi.hoisted(() => ({
  GetResource: vi.fn(),
  GetResourceRaw: vi.fn(),
  UpdateResource: vi.fn(),
  UpdateResourceRaw: vi.fn(),
  DeleteResource: vi.fn(),
  GetEvents: vi.fn().mockResolvedValue([]),
  StartWatch: vi.fn(),
  StopWatch: vi.fn(),
  ListResources: vi.fn().mockResolvedValue([]),
  ListResourcesWithVersion: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => api);
vi.mock("$api/github.com/Vilsol/klados/internal/services/schemaservice.js", () => ({GetSchema: vi.fn().mockResolvedValue({})}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetColumnPrefs: vi.fn().mockResolvedValue(null),
  GetCompactRows: vi.fn().mockResolvedValue(false),
  SetColumnPrefs: vi.fn(),
  DeleteColumnPrefs: vi.fn(),
  SetCompactRows: vi.fn(),
  GetSavedFilters: vi.fn().mockResolvedValue([]),
  GetResolvedPrefs: vi.fn().mockResolvedValue(null),
  GetConfig: vi.fn().mockResolvedValue({}),
  SetNewListEngine: vi.fn(),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/metricsservice.js", () => ({GetListMetrics: vi.fn().mockResolvedValue({})}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({
  GetCapabilities: vi.fn().mockResolvedValue({}),
  LogFrontend: vi.fn().mockResolvedValue(undefined),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/windowservice.js", () => ({
  OpenPanelWindow: vi.fn().mockResolvedValue(undefined),
  ClosePanelWindow: vi.fn().mockResolvedValue(undefined),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/volumebrowserservice.js", () => ({Stop: vi.fn().mockResolvedValue(undefined)}));
vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {
    canMutate: () => true,
    setActiveContext: vi.fn(),
    setNamespaces: vi.fn(),
    getSelectedNamespaces: () => [],
    resolveOwnerGVR: () => undefined,
  },
}));
vi.mock("$lib/components/panels/LogsPanel.svelte", () => ({default: vi.fn()}));
vi.mock("$lib/components/panels/TerminalPanel.svelte", () => ({default: vi.fn()}));
vi.mock("$lib/components/panels/AggregateLogsPanel.svelte", () => ({default: vi.fn()}));

const {descriptorRegistry} = await import("$lib/registry/index");
const {setRegistryLoaded} = await import("$lib/registry/loaded.svelte");
const {experiments} = await import("$lib/stores/experiments.svelte");
const {bottomPanelStore} = await import("$lib/stores/bottom-panel.svelte");
const {default: ViewListPage} = await import("../components/ViewListPage.svelte");
const {default: LiveResourceDetailPage} = await import("../components/detail/LiveResourceDetailPage.svelte");
const {default: BottomPanel} = await import("$lib/components/BottomPanel.svelte");
const {default: PanelWindow} = await import("$lib/components/PanelWindow.svelte");

const LAST_APPLIED = "kubectl.kubernetes.io/last-applied-configuration";

for (const [resource, kind] of [
  ["secrets", "Secret"],
  ["configmaps", "ConfigMap"],
] as const) {
  descriptorRegistry.registerVirtual(`core.v1.${resource}`, {
    group: "",
    version: "v1",
    resource,
    kind,
    gvr: `core.v1.${resource}`,
    columns: [{name: "Name", expr: "metadata.name", renderType: "text"}],
    overviewFields: [],
    detailPanels: ["overview", "labels", "yaml"],
    actions: [],
  });
}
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
beforeEach(() => {
  experiments.newListEngine = true;
  api.UpdateResource.mockImplementation(async (_c: string, _g: string, _n: string, o: Record<string, unknown>) => o);
  api.UpdateResourceRaw.mockImplementation(async (_c: string, _g: string, _n: string, o: Record<string, unknown>) => o);
});
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
  for (const t of bottomPanelStore.tabs) {
    bottomPanelStore.closeTab(t.id, {skipStop: true});
  }
  vi.clearAllMocks();
  experiments.newListEngine = false;
});

// What the cluster holds.
function realSecret(): Obj {
  return {
    apiVersion: "v1",
    kind: "Secret",
    type: "Opaque",
    metadata: {
      uid: "s1",
      name: "creds",
      namespace: "default",
      resourceVersion: "7",
      labels: {app: "web"},
      annotations: {[LAST_APPLIED]: '{"kind":"Secret"}', team: "a"},
      managedFields: [{manager: "kubectl"}],
    },
    data: {password: btoa("hunter2"), user: btoa("admin")},
  };
}

// What the realtime cache holds for it (internal/realtime/store/record.go strip).
function cachedSecret(): Obj {
  return {
    apiVersion: "v1",
    kind: "Secret",
    type: "Opaque",
    metadata: {uid: "s1", name: "creds", namespace: "default", resourceVersion: "7", labels: {app: "web"}, annotations: {team: "a"}},
    data: {password: "", user: ""},
  };
}

function realConfigMap(): Obj {
  return {
    apiVersion: "v1",
    kind: "ConfigMap",
    metadata: {
      uid: "c1",
      name: "blobs",
      namespace: "default",
      resourceVersion: "3",
      labels: {app: "web"},
      annotations: {[LAST_APPLIED]: '{"kind":"ConfigMap"}'},
    },
    data: {plain: "text"},
    binaryData: {blob: btoa("\u0000\u0001binary")},
  };
}

function cachedConfigMap(): Obj {
  return {
    apiVersion: "v1",
    kind: "ConfigMap",
    metadata: {uid: "c1", name: "blobs", namespace: "default", resourceVersion: "3", labels: {app: "web"}},
    data: {plain: "text"},
    binaryData: {blob: ""},
  };
}

function editorView(root: ParentNode = document): EditorView {
  const el = root.querySelector(".cm-editor");
  const view = el ? EditorView.findFromDOM(el as HTMLElement) : null;
  if (!view) {
    throw new Error("no editor");
  }
  return view;
}

async function settle() {
  for (let i = 0; i < 4; i++) {
    await tick();
    await new Promise((r) => requestAnimationFrame(() => r(undefined)));
  }
}

/** Edits the label app=web to app=web2 in the YAML tab under root and saves; returns what UpdateResourceRaw was sent. */
async function editLabelAndSave(root: HTMLElement): Promise<Record<string, unknown>> {
  await waitFor(() => expect(root.querySelector(".cm-editor")).not.toBeNull());
  await fireEvent.click(within(root, "Edit"));
  await waitFor(() => expect(editorView(root).state.doc.toString()).toContain("app: web"));
  const view = editorView(root);
  const text = view.state.doc.toString();
  const from = text.indexOf("app: web");
  view.dispatch({changes: {from, to: from + "app: web".length, insert: "app: web2"}});
  await fireEvent.click(within(root, "Save"));
  await waitFor(() => expect(api.UpdateResourceRaw).toHaveBeenCalled());
  return api.UpdateResourceRaw.mock.calls.at(-1)?.[3] as Record<string, unknown>;
}

function within(root: HTMLElement, name: string): HTMLElement {
  const b = [...root.querySelectorAll("button")].find((x) => x.textContent?.trim() === name);
  if (!b) {
    throw new Error(`no ${name} button`);
  }
  return b;
}

function expectRealSecret(sent: Record<string, unknown>) {
  const meta = sent.metadata as {labels: Record<string, string>; annotations: Record<string, string>};
  expect(meta.labels).toEqual({app: "web2"});
  expect(sent.data).toEqual(realSecret().data);
  expect(meta.annotations[LAST_APPLIED]).toBe('{"kind":"Secret"}');
}

async function connect() {
  const server = new FakeServer();
  const client = new RealtimeClient({transport: server.transport, random: () => 0.5, backoff: {initialMs: 10, maxMs: 10}});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome();
  await tick();
  return {client, session};
}

function lastWatch(session: FakeSession): number {
  return session.of("watchObject").at(-1)?.watchId ?? 0;
}

async function mountSecretList() {
  const {client, session} = await connect();
  const r = render(ViewListPage, {params: {ctx: "kind", gvr: "core.v1.secrets"}, client});
  await session.waitFor("openView");
  const view = new ScriptedView(session, session.of("openView")[0]?.viewId ?? 0, [
    {uid: "s1", name: "creds", namespace: "default", cells: {Name: {v: {case: "s", value: "creds"}}}},
  ]);
  view.push();
  await settle();
  view.push();
  await settle();
  return {session, view, ...r};
}

async function openDetailPage(gvr: string, name: string, cached: Obj) {
  const {client, session} = await connect();
  const r = render(LiveResourceDetailPage, {params: {ctx: "kind", gvr, ns: "default", name}, client});
  await session.waitFor("watchObject");
  sendObject(session, lastWatch(session), {object: cached, fidelity: ObjectFidelity.FULL, redactedFields: gvr === "core.v1.secrets" ? ["data", "stringData"] : []});
  await settle();
  await fireEvent.click(screen.getByRole("button", {name: "YAML"}));
  await settle();
  return {session, ...r};
}

async function rightClickMenu(container: HTMLElement, uid: string, item: string) {
  const row = container.querySelector<HTMLElement>(`[data-uid="${uid}"]`);
  if (!row) {
    throw new Error(`row ${uid} not rendered`);
  }
  await fireEvent.contextMenu(row);
  await fireEvent.click(screen.getByRole("menuitem", {name: item}));
}

describe("YAML on the new engine edits the object read from the API server", () => {
  it("drawer: editing a label of a Secret keeps its values and last-applied", async () => {
    api.GetResourceRaw.mockResolvedValue(realSecret());
    const {session, container} = await mountSecretList();
    const row = container.querySelector<HTMLElement>('[data-uid="s1"]');
    if (!row) {
      throw new Error("row not rendered");
    }
    await fireEvent.click(row);
    await session.waitFor("watchObject");
    sendObject(session, lastWatch(session), {object: cachedSecret(), fidelity: ObjectFidelity.FULL, redactedFields: ["data", "stringData"]});
    await settle();
    await fireEvent.click(screen.getByRole("button", {name: "YAML"}));
    await settle();

    const drawer = document.querySelector<HTMLElement>('[role="dialog"][aria-label^="Resource detail"]');
    if (!drawer) {
      throw new Error("no drawer");
    }
    expectRealSecret(await editLabelAndSave(drawer));
    expect(api.GetResourceRaw).toHaveBeenCalledWith("kind", "core.v1.secrets", "default", "creds");
  });

  it("detail page: editing a label of a Secret keeps its values and last-applied", async () => {
    api.GetResourceRaw.mockResolvedValue(realSecret());
    const {container} = await openDetailPage("core.v1.secrets", "creds", cachedSecret());
    expectRealSecret(await editLabelAndSave(container));
  });

  it("detail page: a ConfigMap keeps its binaryData and last-applied", async () => {
    api.GetResourceRaw.mockResolvedValue(realConfigMap());
    const {container} = await openDetailPage("core.v1.configmaps", "blobs", cachedConfigMap());
    const sent = await editLabelAndSave(container);
    expect(sent.binaryData).toEqual(realConfigMap().binaryData);
    expect((sent.metadata as {annotations: Record<string, string>}).annotations[LAST_APPLIED]).toBe('{"kind":"ConfigMap"}');
  });

  it("View YAML from a row: the bottom panel tab edits the real Secret", async () => {
    api.GetResourceRaw.mockResolvedValue(realSecret());
    const {session, view, container} = await mountSecretList();
    const fetches = new FetchResponder(session, view);
    await rightClickMenu(container, "s1", "View YAML");
    await settle();
    await session.waitFor("fetchObjects").catch(() => undefined);
    fetches.answer(new Map([["s1", {obj: cachedSecret(), version: 1n, fidelity: ObjectFidelity.FULL}]]));
    await waitFor(() => expect(bottomPanelStore.tabs.some((t) => t.kind === "yaml")).toBe(true));

    const panel = render(BottomPanel);
    await settle();
    expectRealSecret(await editLabelAndSave(panel.container));
  });

  it("pop-out YAML tab: edits the real Secret, whatever object the tab carried", async () => {
    api.GetResourceRaw.mockResolvedValue(realSecret());
    const {container} = render(PanelWindow, {panelId: "p1"});
    await tick();
    const call = vi.mocked(Events.On).mock.calls.find((c) => c[0] === "panel:init:p1");
    if (!call) {
      throw new Error("no panel:init subscription");
    }
    const handler = call[1] as (e: {data: unknown}) => void;
    handler({data: {kind: "yaml", resourceKind: "Secret", resourceName: "creds", ctxName: "kind", gvr: "core.v1.secrets", namespace: "default", name: "creds", obj: cachedSecret()}});
    await settle();
    expectRealSecret(await editLabelAndSave(container));
  });

  it("Copy YAML from a row copies the real Secret", async () => {
    api.GetResourceRaw.mockResolvedValue(realSecret());
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {value: {writeText}, configurable: true});
    const {session, view, container} = await mountSecretList();
    const fetches = new FetchResponder(session, view);
    await rightClickMenu(container, "s1", "Copy YAML");
    await settle();
    await session.waitFor("fetchObjects").catch(() => undefined);
    fetches.answer(new Map([["s1", {obj: cachedSecret(), version: 1n, fidelity: ObjectFidelity.FULL}]]));
    await waitFor(() => expect(writeText).toHaveBeenCalled());
    const copied = parse(String(writeText.mock.calls[0]?.[0])) as Record<string, unknown>;
    expect(copied.data).toEqual(realSecret().data);
    expect((copied.metadata as {annotations: Record<string, string>}).annotations[LAST_APPLIED]).toBe('{"kind":"Secret"}');
  });

  it("drawer overview: editing labels keeps a Secret's values and last-applied", async () => {
    api.GetResourceRaw.mockResolvedValue(realSecret());
    const {session, container} = await mountSecretList();
    const row = container.querySelector<HTMLElement>('[data-uid="s1"]');
    if (!row) {
      throw new Error("row not rendered");
    }
    await fireEvent.click(row);
    await session.waitFor("watchObject");
    sendObject(session, lastWatch(session), {object: cachedSecret(), fidelity: ObjectFidelity.FULL, redactedFields: ["data", "stringData"]});
    await settle();

    const drawer = document.querySelector<HTMLElement>('[role="dialog"][aria-label^="Resource detail"]');
    if (!drawer) {
      throw new Error("no drawer");
    }
    await fireEvent.click(within(drawer, "Edit"));
    const value = [...drawer.querySelectorAll<HTMLInputElement>("input")].find((i) => i.value === "web");
    if (!value) {
      throw new Error("no label value input");
    }
    await fireEvent.input(value, {target: {value: "web2"}});
    await fireEvent.click(within(drawer, "Save"));
    await waitFor(() => expect(api.UpdateResource).toHaveBeenCalled());
    expectRealSecret(api.UpdateResource.mock.calls.at(-1)?.[3] as Record<string, unknown>);
  });
});

function secretAt(base: Obj, rv: string, app: string): Obj {
  return {...base, metadata: {...base.metadata, resourceVersion: rv, labels: {app}}};
}

describe("the YAML tab's read", () => {
  it("shows a loading state, then the error with Retry, and never the cached copy", async () => {
    let fail: (e: Error) => void = () => undefined;
    api.GetResourceRaw.mockImplementationOnce(
      () =>
        new Promise((_, reject) => {
          fail = reject;
        }),
    );
    const {container} = await openDetailPage("core.v1.secrets", "creds", cachedSecret());
    expect(container.querySelector("[data-yaml-loading]")).not.toBeNull();
    expect(container.querySelector(".cm-editor")).toBeNull();

    fail(new Error('secrets "creds" is forbidden'));
    await settle();
    expect(container.querySelector("[data-yaml-error]")?.textContent).toContain("forbidden");
    expect(container.querySelector(".cm-editor")).toBeNull();

    api.GetResourceRaw.mockResolvedValue(realSecret());
    await fireEvent.click(within(container, "Retry"));
    await settle();
    expectRealSecret(await editLabelAndSave(container));
  });

  it("follows newer versions while not editing, and keeps the user's text and base while editing", async () => {
    api.GetResourceRaw.mockResolvedValue(realSecret());
    const {session, container} = await openDetailPage("core.v1.secrets", "creds", cachedSecret());
    await waitFor(() => expect(editorView(container).state.doc.toString()).toContain("app: web"));
    const watch = lastWatch(session);

    api.GetResourceRaw.mockResolvedValue(secretAt(realSecret(), "8", "v8"));
    sendObject(session, watch, {object: secretAt(cachedSecret(), "8", "v8"), version: 2n, fidelity: ObjectFidelity.FULL, redactedFields: ["data", "stringData"]});
    await settle();
    await waitFor(() => expect(editorView(container).state.doc.toString()).toContain("app: v8"));
    expect(editorView(container).state.doc.toString()).toContain(btoa("hunter2"));
    expect(api.GetResourceRaw).toHaveBeenCalledTimes(2);

    await fireEvent.click(within(container, "Edit"));
    const view = editorView(container);
    const from = view.state.doc.toString().indexOf("app: v8");
    view.dispatch({changes: {from, to: from + "app: v8".length, insert: "app: mine"}});
    api.GetResourceRaw.mockResolvedValue(secretAt(realSecret(), "9", "v9"));
    sendObject(session, watch, {object: secretAt(cachedSecret(), "9", "v9"), version: 3n, fidelity: ObjectFidelity.FULL, redactedFields: ["data", "stringData"]});
    await settle();
    expect(editorView(container).state.doc.toString()).toContain("app: mine");

    // The text keeps the version it was edited from: the API server answers 409 and the editor's conflict handling takes over.
    await fireEvent.click(within(container, "Save"));
    await waitFor(() => expect(api.UpdateResourceRaw).toHaveBeenCalled());
    const sent = api.UpdateResourceRaw.mock.calls.at(-1)?.[3] as {metadata: {resourceVersion: string; labels: Record<string, string>}; data: unknown};
    expect(sent.metadata.resourceVersion).toBe("8");
    expect(sent.metadata.labels).toEqual({app: "mine"});
    expect(sent.data).toEqual(realSecret().data);
  });
});

const CONFLICT =
  'updating core.v1.secrets/creds: Operation cannot be fulfilled on secrets "creds": the object has been modified; please apply your changes to the latest version and try again';

describe("the YAML tab works on the stored object only", () => {
  // What GetResource answers: klados' enrichers add fields the API server never stored.
  function enriched(o: Obj): Obj {
    return {...o, status: {dataKeysCount: 1, readyDisplay: "1/1"}};
  }

  it("shows and saves no enricher or plugin field", async () => {
    api.GetResource.mockResolvedValue(enriched(realConfigMap()));
    api.GetResourceRaw.mockResolvedValue(realConfigMap());
    const {container} = await openDetailPage("core.v1.configmaps", "blobs", cachedConfigMap());
    await waitFor(() => expect(editorView(container).state.doc.toString()).toContain("binaryData"));
    expect(editorView(container).state.doc.toString()).not.toContain("status");

    const sent = await editLabelAndSave(container);
    expect(sent).toEqual({...realConfigMap(), metadata: {...realConfigMap().metadata, labels: {app: "web2"}}});
    expect(api.UpdateResource).not.toHaveBeenCalled();
    await waitFor(() => expect(within(container, "Edit")).toBeTruthy());
    expect(editorView(container).state.doc.toString()).not.toContain("status");
  });

  it("Copy YAML from a row copies no enricher or plugin field", async () => {
    api.GetResource.mockResolvedValue(enriched(realSecret()));
    api.GetResourceRaw.mockResolvedValue(realSecret());
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {value: {writeText}, configurable: true});
    const {session, view, container} = await mountSecretList();
    const fetches = new FetchResponder(session, view);
    await rightClickMenu(container, "s1", "Copy YAML");
    await settle();
    await session.waitFor("fetchObjects").catch(() => undefined);
    fetches.answer(new Map([["s1", {obj: cachedSecret(), version: 1n, fidelity: ObjectFidelity.FULL}]]));
    await waitFor(() => expect(writeText).toHaveBeenCalled());
    // Copy leaves managedFields out (lib/utils/yamlClipboard.ts) and adds nothing.
    const {managedFields: _, ...metadata} = realSecret().metadata as Record<string, unknown>;
    expect(parse(String(writeText.mock.calls[0]?.[0]))).toEqual({...realSecret(), metadata});
  });

  it("Copy YAML of an object gone at the source toasts the server's message", async () => {
    const {notificationStore} = await import("$lib/stores/notification.svelte");
    const gone = 'getting core.v1.secrets/creds: secrets "creds" not found';
    api.GetResourceRaw.mockRejectedValue(new ConnectError(gone, Code.NotFound));
    const {container} = await mountSecretList();
    await rightClickMenu(container, "s1", "Copy YAML");
    await waitFor(() => expect(notificationStore.notifications.map((n) => n.message)).toContain(`Failed to load creds: ${gone}`));
    notificationStore.notifications = [];
  });
});

describe("a conflict on the new engine", () => {
  it("says what changed, keeps the user's text, and saves again against the new resourceVersion", async () => {
    api.GetResourceRaw.mockResolvedValue(realSecret());
    const {session, container} = await openDetailPage("core.v1.secrets", "creds", cachedSecret());
    await waitFor(() => expect(editorView(container).state.doc.toString()).toContain("app: web"));

    await fireEvent.click(within(container, "Edit"));
    const view = editorView(container);
    const from = view.state.doc.toString().indexOf("app: web");
    view.dispatch({changes: {from, to: from + "app: web".length, insert: "app: mine"}});

    // Someone else's write arrives while editing; the text stays on version 7.
    const v8 = secretAt(realSecret(), "8", "theirs");
    api.GetResourceRaw.mockResolvedValue(v8);
    sendObject(session, lastWatch(session), {object: secretAt(cachedSecret(), "8", "theirs"), version: 2n, fidelity: ObjectFidelity.FULL, redactedFields: ["data", "stringData"]});
    await settle();

    api.UpdateResourceRaw.mockRejectedValueOnce(new ConnectError(CONFLICT, Code.Aborted));
    await fireEvent.click(within(container, "Save"));
    await waitFor(() => expect(within(container, "Refresh")).toBeTruthy());
    expect(container.textContent).toContain("resourceVersion 7 → 8. Changed: metadata.");
    expect(editorView(container).state.doc.toString()).toContain("app: mine");

    await fireEvent.click(within(container, "Refresh"));
    await waitFor(() => expect((parse(editorView(container).state.doc.toString()) as Obj).metadata?.resourceVersion).toBe("8"));
    expect(editorView(container).state.doc.toString()).toContain("app: mine");

    await fireEvent.click(await screen.findByText("Apply"));
    await waitFor(() => expect(api.UpdateResourceRaw).toHaveBeenCalledTimes(2));
    const [, , , sent, base] = api.UpdateResourceRaw.mock.calls[1] as [string, string, string, Obj, Obj];
    expect(sent.metadata?.resourceVersion).toBe("8");
    expect(sent.metadata?.labels).toEqual({app: "mine"});
    expect(sent.data).toEqual(realSecret().data);
    expect(base).toEqual(v8);
    await waitFor(() => expect(within(container, "Edit")).toBeTruthy());
  });
});
