// Nothing that moved to the realtime Session may reach the old pipeline's
// last traces: no watch:* topics, no unary list RPC. Every consumer is
// rendered (or, for UI plugin watches, called) the way the app reaches it
// (pages through the route table), against a scripted Session. The old
// pipeline's modules, names and facade exports stay deleted.

import {fireEvent, render, screen} from "@testing-library/svelte";
import type {Transport} from "@connectrpc/connect";
import type {Component} from "svelte";
import {Events} from "@wailsio/runtime";
import {beforeAll, describe, expect, it, vi} from "vitest";
import type {PluginManifest} from "$lib/plugins/types/manifest.js";
import {FakeServer, type FakeSession, tick} from "./fake";
import {sendObject} from "./scripted-objects";
import {ScriptedView, rows} from "./scripted-view";

const holder = vi.hoisted(() => ({transport: undefined as Transport | undefined}));
vi.mock("../transport", () => ({
  createRealtimeTransport: () => {
    if (!holder.transport) throw new Error("no scripted transport");
    return holder.transport;
  },
}));

const old = vi.hoisted(() => ({
  ListResources: vi.fn().mockResolvedValue([]),
  ListNamespaces: vi.fn().mockResolvedValue([]),
  GetResource: vi.fn().mockResolvedValue(null),
  DeleteResource: vi.fn(),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => old);
vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice.js", () => ({
  Activate: vi.fn().mockResolvedValue(undefined),
  Deactivate: vi.fn().mockResolvedValue(undefined),
  ListNamespaces: old.ListNamespaces,
  GetActiveNamespace: vi.fn().mockResolvedValue(""),
  ListContexts: vi.fn().mockResolvedValue([]),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({
  SetLastActiveContext: vi.fn().mockResolvedValue(undefined),
  SetReadOnly: vi.fn().mockResolvedValue(undefined),
  GetCapabilities: vi.fn().mockResolvedValue({}),
  LogFrontend: vi.fn().mockResolvedValue(undefined),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetConfig: vi.fn().mockResolvedValue({}),
  GetColumnPrefs: vi.fn().mockResolvedValue(null),
  GetCompactRows: vi.fn().mockResolvedValue(false),
  SetColumnPrefs: vi.fn(),
  DeleteColumnPrefs: vi.fn(),
  SetCompactRows: vi.fn(),
  GetSavedFilters: vi.fn().mockResolvedValue([]),
  GetResolvedPrefs: vi.fn().mockResolvedValue(null),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/metricsservice.js", () => ({GetListMetrics: vi.fn().mockResolvedValue({})}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/execservice.js", () => ({
  OpenExecSession: vi.fn().mockResolvedValue("exec-1"),
  CloseExecSession: vi.fn().mockResolvedValue(undefined),
}));

const server = new FakeServer();
holder.transport = server.transport;

const {clusterStore} = await import("$lib/stores/cluster.svelte");
const {bottomPanelStore} = await import("$lib/stores/bottom-panel.svelte");
const {descriptorRegistry} = await import("$lib/registry/index");
const {setRegistryLoaded} = await import("$lib/registry/loaded.svelte");
const {routes} = await import("../../../routes/routes");
const {routePatterns} = await import("$lib/paths");
// A context page's route is wrapped (svelte-spa-router wrap()): render what the router renders.
async function routePage(route: unknown) {
  const w = route as {component: () => Promise<Component<Record<string, unknown>>>; props: Record<string, unknown>};
  const Page = await w.component();
  return (params: Record<string, string>) => render(Page, {props: {...w.props, params}});
}
const renderList = await routePage(routes[routePatterns.list]);
const renderDetail = await routePage(routes[routePatterns.detail]);
const renderEvents = await routePage(routes[routePatterns.events]);
const {default: BottomPanel} = await import("$lib/components/BottomPanel.svelte");

for (const [gvr, kind, resource, group] of [
  ["core.v1.pods", "Pod", "pods", ""],
  ["apps.v1.deployments", "Deployment", "deployments", "apps"],
] as const) {
  descriptorRegistry.registerVirtual(gvr, {
    group,
    version: "v1",
    resource,
    kind,
    gvr,
    columns: [{name: "Name", expr: "metadata.name", renderType: "text"}],
    overviewFields: [],
    detailPanels: ["overview", "events", "related"],
    actions: [],
  });
}
setRegistryLoaded();

let session: FakeSession;

beforeAll(async () => {
  Object.defineProperty(HTMLElement.prototype, "clientHeight", {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute("role") === "grid" ? 360 : 0;
    },
  });
  const {realtimeClient} = await import("../index");
  realtimeClient();
  session = await server.session(0);
  session.welcome(45, ["object_stream"]);
  await tick();
});

async function settle() {
  for (let i = 0; i < 5; i++) {
    await tick();
    await new Promise((r) => requestAnimationFrame(() => r(undefined)));
  }
}

function expectNoOldPipeline() {
  for (const [name, fn] of Object.entries(old)) {
    if (name !== "GetResource" && name !== "DeleteResource") {
      expect(fn, name).not.toHaveBeenCalled();
    }
  }
  const watchTopics = vi
    .mocked(Events.On)
    .mock.calls.map((c) => String(c[0]))
    .filter((t) => t.startsWith("watch:"));
  expect(watchTopics).toEqual([]);
}

describe("no consumer reaches the old pipeline", () => {
  it("header namespaces", async () => {
    await clusterStore.setActiveContext("kind");
    await settle();
    expect(session.of("openView").some((o) => o.query?.gvr === "core.v1.namespaces")).toBe(true);
    expectNoOldPipeline();
  });

  it("list page and its drawer", async () => {
    const before = session.of("openView").length;
    const {container, unmount} = renderList({ctx: "kind", gvr: "core.v1.pods"});
    await session.waitFor("openView", before + 1);
    const open = session.of("openView").at(-1);
    expect(open?.query?.gvr).toBe("core.v1.pods");
    const view = new ScriptedView(session, open?.viewId ?? 0, rows(3));
    view.push();
    await settle();
    view.push();
    await settle();
    const row = container.querySelector<HTMLElement>('[data-uid="uid-0000001"]');
    if (!row) throw new Error("row not rendered");
    await fireEvent.click(row);
    await session.waitFor("watchObject");
    expect(session.of("watchObject").at(-1)).toMatchObject({gvr: "core.v1.pods", name: "pod-0000001"});
    unmount();
    expectNoOldPipeline();
  });

  it("detail page with its events and related tabs", async () => {
    const watches = session.of("watchObject").length;
    const views = session.of("openView").length;
    const {unmount} = renderDetail({ctx: "kind", gvr: "apps.v1.deployments", ns: "default", name: "web"});
    await session.waitFor("watchObject", watches + 1);
    const id = session.of("watchObject").at(-1)?.watchId ?? 0;
    sendObject(session, id, {object: {apiVersion: "apps/v1", kind: "Deployment", metadata: {uid: "d1", name: "web", namespace: "default"}}});
    await settle();
    await fireEvent.click(screen.getByRole("button", {name: "Events"}));
    await session.waitFor("openView", views + 1);
    await fireEvent.click(screen.getByRole("button", {name: "Related"}));
    await settle();
    const queries = session.of("openView").slice(views).map((o) => o.query);
    expect(queries.some((q) => q?.fieldSelector === "involvedObject.uid=d1")).toBe(true);
    unmount();
    expectNoOldPipeline();
  });

  it("event stream page", async () => {
    const opened: string[] = [];
    vi.stubGlobal("WebSocket", class {
      constructor(url: string) {
        opened.push(url);
      }
      close() {
        opened.pop();
      }
    });
    const {unmount} = renderEvents({ctx: "kind"});
    await vi.waitFor(() => expect(opened).toEqual([expect.stringContaining("/ws/events")]));
    unmount();
    expect(opened).toEqual([]);
    vi.unstubAllGlobals();
    expectNoOldPipeline();
  });

  it("bottom panel terminal and logs tabs", async () => {
    const watches = session.of("watchObject").length;
    const pod = {kind: "Pod", metadata: {name: "p", namespace: "default", uid: "p1"}, spec: {containers: [{name: "c"}]}};
    bottomPanelStore.addTab({kind: "terminal-pending", resourceKind: "Pod", resourceName: "p", ctxName: "kind", gvr: "core.v1.pods", namespace: "default", name: "p", obj: pod});
    const {unmount} = render(BottomPanel);
    await session.waitFor("watchObject", watches + 1);
    expect(session.of("watchObject").at(-1)).toMatchObject({gvr: "core.v1.pods", name: "p"});
    unmount();
    expectNoOldPipeline();
  });

  it("UI plugin ctx.k8s.watch", async () => {
    const {createPluginContext} = await import("$lib/plugins/context");
    const manifest = {
      schemaVersion: 1,
      name: "p",
      version: "",
      displayName: "",
      minHostVersion: "",
      permissions: {resources: [{group: "", version: "v1", resource: "pods", verbs: ["watch"]}]},
    } as unknown as PluginManifest;
    const ctx = createPluginContext(manifest, {contextId: "kind", clusterVersion: "", namespace: "", listResources: vi.fn(), getResource: vi.fn()});
    const streams = session.of("watchObjects").length;
    const stop = ctx.k8s?.watch("core.v1.pods", "default", vi.fn());
    await session.waitFor("watchObjects", streams + 1);
    expect(session.of("watchObjects").at(-1)).toMatchObject({context: "kind", gvr: "core.v1.pods", namespace: "default", plugin: "p"});
    stop?.();
    await settle();
    expectNoOldPipeline();
  });
});

describe("the old list pipeline stays deleted", () => {
  const deleted = [
    "routes/ResourceListPage.svelte",
    "routes/ResourceListRoute.svelte",
    "routes/EventStreamPage.svelte",
    "routes/EventStreamRoute.svelte",
    "routes/ResourceDetailPage.svelte",
    "routes/ResourceDetailRoute.svelte",
    "lib/components/ResourceList.svelte",
    "lib/stores/columns.svelte.ts",
    "lib/event/event-grouping.ts",
    "lib/components/HealthBadge.svelte",
    "lib/components/ContainerSquares.svelte",
    "lib/components/BulkActionBar.svelte",
    "lib/components/BulkDeleteDialog.svelte",
    "lib/components/BulkMetadataDialog.svelte",
    "lib/components/BulkScaleDialog.svelte",
    "lib/stores/resource.svelte.ts",
    "lib/stores/selection.svelte.ts",
    "lib/utils/export.ts",
    "lib/components/panels/EventsPanel.svelte",
    "lib/components/panels/PodDiagnosisBanner.svelte",
    "lib/components/panels/RelatedResourcesPanel.svelte",
    "lib/components/panels/SecretPanel.svelte",
    "lib/plugins/LegacyPluginCell.svelte",
    "lib/stores/resourceCache.svelte.ts",
    "lib/stores/experiments.svelte.ts",
  ];
  const sources = import.meta.glob<string>(["/src/**/*.{ts,svelte,js}", "!/src/gen/**", "!**/old-pipeline-guard.svelte.test.ts"], {
    query: "?raw",
    import: "default",
    eager: true,
  });

  it("finds the sources it scans", () => {
    expect(Object.keys(sources)).toContain("/src/routes/routes.ts");
  });

  it.each(deleted)("%s is gone and nothing names it", (path) => {
    expect(Object.keys(sources)).not.toContain(`/src/${path}`);
    // An import or mock specifier ends in the module's name: "…/ResourceList.svelte", "$lib/stores/resource.svelte".
    const name = (path.split("/").at(-1) ?? "").replace(/\.ts$/, "").replaceAll(".", "\\.");
    const specifier = new RegExp(`/${name}(\\.js|\\.ts)?["'?]`);
    const naming = Object.entries(sources)
      .filter(([, src]) => specifier.test(src))
      .map(([file]) => file);
    expect(naming).toEqual([]);
  });

  it.each([
    "evalExpr",
    "legacyWatch",
    "fallbackObjectStream",
    "computeHealth",
    "containerSquares",
    "squareTooltip",
    "newListEngine",
    "contextualAutocomplete",
    "StartWatch",
    "StopWatch",
    "GetEvents",
    "ListResourcesWithVersion",
    "SetNewListEngine",
    "SetContextualAutocomplete",
  ])("nothing names %s", (symbol) => {
    const word = new RegExp(`(^|[^\\w-])${symbol}($|[^\\w-])`);
    const naming = Object.entries(sources)
      .filter(([, src]) => word.test(src))
      .map(([file]) => file);
    expect(naming).toEqual([]);
  });
});
