import {fireEvent, render} from "@testing-library/svelte";
import {Code, ConnectError} from "@connectrpc/connect";
import {afterEach, beforeAll, describe, expect, it, vi} from "vitest";
import {CellState, FacetRequest_Kind, FilterTerm_Field, ObjectFidelity, SourceState} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import ViewList from "../components/ViewList.svelte";
import {SETTLE_MS} from "../view-store.svelte";
import {OVERSCAN_ROWS} from "../scroll-map";
import {FakeScheduler, FakeServer, type FakeSession, tick} from "./fake";
import {notificationStore} from "$lib/stores/notification.svelte";
import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
import {descriptorRegistry} from "$lib/registry/index";
import {FetchResponder} from "./scripted-objects";
import {ScriptedView, rows} from "./scripted-view";

vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetColumnPrefs: vi.fn().mockResolvedValue(null),
  GetCompactRows: vi.fn().mockResolvedValue(false),
  SetColumnPrefs: vi.fn(),
  DeleteColumnPrefs: vi.fn(),
  SetCompactRows: vi.fn(),
  SetSavedFilters: vi.fn(),
  SetClusterSavedFilters: vi.fn(),
  GetSavedFilters: vi.fn().mockResolvedValue([]),
  GetClusterPrefs: vi.fn().mockResolvedValue(null),
  GetResolvedPrefs: vi.fn().mockResolvedValue(null),
}));

const GetResource = vi.fn();
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  DeleteResource: vi.fn(),
  GetResource: (...args: unknown[]) => GetResource(...args),
}));

vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {
    canMutate: () => true,
    connectionStatus: {},
    getSelectedNamespaces: () => [],
    setNamespaces: vi.fn(),
    resolveOwnerGVR: () => undefined,
    // The list's context ("kind") has a same-named twin listed first.
    contexts: [{id: "kfirst", name: "kind", displayName: "kind · a.yaml"}, {id: "kind", name: "kind", displayName: "kind · b.yaml"}],
    label: (id: string) => ({kfirst: "kind · a.yaml", kind: "kind · b.yaml"})[id] ?? "Unlisted cluster",
  },
}));

const VIEWPORT = 360;
const ROW = 36;

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, "clientHeight", {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute("role") === "grid" ? VIEWPORT : 0;
    },
  });
});

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
});

interface Env {
  server: FakeServer;
  session: FakeSession;
  scheduler: FakeScheduler;
  view: ScriptedView;
  grid: HTMLElement;
  container: HTMLElement;
  onselect: ReturnType<typeof vi.fn>;
}

async function flush(scheduler: FakeScheduler) {
  for (let i = 0; i < 3; i++) {
    await tick();
    scheduler.runFrames();
  }
  await tick();
}

async function mount(total: number, props: Record<string, unknown> = {}, features: string[] = []): Promise<Env> {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome(45, features);
  await tick();
  const onselect = vi.fn();
  const {container} = render(ViewList, {contextName: "kind", gvr: "core.v1.pods", client, scheduler, searchDebounceMs: 0, onselect, ...props});
  await session.waitFor("openView");
  // The view addresses the list's own context, never a same-named twin.
  expect(session.of("openView")[0]?.query?.context).toBe("kind");
  const view = new ScriptedView(session, session.of("openView")[0]?.viewId ?? 0, rows(total));
  view.push();
  await flush(scheduler);
  view.push();
  await flush(scheduler);
  const grid = container.querySelector<HTMLElement>("[role=grid]");
  if (!grid) {
    throw new Error("no grid");
  }
  return {server, session, scheduler, view, grid, container, onselect};
}

function rowEl(env: Env, uid: string): HTMLElement | null {
  return env.container.querySelector<HTMLElement>(`[data-uid="${uid}"]`);
}

function top(el: HTMLElement): number {
  return Number(/^(-?[\d.]+)px$/.exec(el.style.top)?.[1]);
}

/** Where a row is drawn relative to the top of the viewport. */
function screenY(env: Env, uid: string): number {
  const el = rowEl(env, uid);
  if (!el) {
    throw new Error(`${uid} not rendered`);
  }
  return top(el) - env.grid.scrollTop;
}

async function scroll(env: Env, px: number) {
  env.grid.scrollTop = px;
  await fireEvent.scroll(env.grid);
  await flush(env.scheduler);
}

describe("ViewList", () => {
  it("shows skeletons for rows that have not arrived, then the rows, and announces the count", async () => {
    const env = await mount(100_000);
    expect(env.grid.getAttribute("aria-rowcount")).toBe("100001");
    expect(env.container.querySelector("[data-total]")?.textContent).toBe(`${(100_000).toLocaleString()} items`);
    expect(env.container.querySelector("[role=status]")?.textContent).toContain(`${(100_000).toLocaleString()} items`);
    expect(rowEl(env, "uid-0000000")).not.toBeNull();

    await scroll(env, 50_000 * ROW);
    expect(env.container.querySelector('[data-skeleton="50000"]')).not.toBeNull();
    expect(rowEl(env, "uid-0050000")).toBeNull();

    env.view.push();
    await flush(env.scheduler);
    expect(env.container.querySelector('[data-skeleton="50000"]')).toBeNull();
    expect(screenY(env, "uid-0050000")).toBe(0);
    expect(rowEl(env, "uid-0050000")?.getAttribute("aria-rowindex")).toBe("50002");
  });

  it("keeps the rows being read in place while rows are inserted and removed above", async () => {
    const env = await mount(2_000);
    await scroll(env, 500 * ROW + 10);
    env.view.push();
    await flush(env.scheduler);
    env.view.push();
    await flush(env.scheduler);
    // Row 500 is cut off by 10px; 501 is the first row fully visible.
    const anchored = env.session.of("setWindow").at(-1)?.window;
    expect(anchored?.anchorUid).toBe("uid-0000501");
    const before = screenY(env, "uid-0000503");

    env.view.rows = [...rows(7, "new"), ...env.view.rows];
    env.view.push();
    await flush(env.scheduler);
    expect(env.grid.scrollTop).toBe(507 * ROW + 10);
    expect(screenY(env, "uid-0000503")).toBe(before);
    expect(env.container.querySelector("[data-total]")?.textContent).toBe(`${(2_007).toLocaleString()} items`);

    env.view.rows = env.view.rows.filter((r) => !["new-0000001", "new-0000002", "uid-0000100"].includes(r.uid));
    env.view.push();
    await flush(env.scheduler);
    expect(screenY(env, "uid-0000503")).toBe(before);

    // The anchor row itself goes: its neighbour keeps its own place.
    env.view.rows = env.view.rows.filter((r) => r.uid !== "uid-0000501");
    env.view.push();
    await flush(env.scheduler);
    expect(screenY(env, "uid-0000503")).toBe(before);
  });

  it("lets new rows appear at the top of the list", async () => {
    const env = await mount(50);
    env.view.rows = [...rows(2, "new"), ...env.view.rows];
    env.view.push();
    await flush(env.scheduler);
    expect(env.grid.scrollTop).toBe(0);
    expect(screenY(env, "new-0000000")).toBe(0);
  });

  it("drops a window in flight when the sort changes, dims meanwhile and returns to the top", async () => {
    const env = await mount(5_000);
    await scroll(env, 1_000 * ROW);
    const inFlight = env.view.state();

    const header = [...env.container.querySelectorAll("[role=columnheader] [role=button]")].find((el) => el.textContent?.trim() === "Name");
    if (!(header instanceof HTMLElement)) {
      throw new Error("no Name header");
    }
    await fireEvent.click(header);
    await flush(env.scheduler);
    const update = env.session.of("updateView").at(-1);
    expect(update?.query?.sort).toMatchObject({columnId: "Name", descending: false});
    expect(env.container.querySelector("[data-dimmed=true]")).not.toBeNull();
    expect(env.grid.scrollTop).toBe(0);
    expect(header.closest("[role=columnheader]")?.getAttribute("aria-sort")).toBe("ascending");

    env.session.send({case: "windowState", value: inFlight});
    await flush(env.scheduler);
    expect(rowEl(env, "uid-0001000")).toBeNull();

    env.view.rows = [...env.view.rows].reverse();
    env.view.push();
    await flush(env.scheduler);
    expect(env.container.querySelector("[data-dimmed=true]")).toBeNull();
    expect(screenY(env, "uid-0004999")).toBe(0);
  });

  it("stays on the same rows, dimmed, through a reconnect in the middle of a scroll", async () => {
    const env = await mount(3_000);
    await scroll(env, 1_200 * ROW);
    env.view.push();
    await flush(env.scheduler);
    env.view.push();
    await flush(env.scheduler);
    const before = screenY(env, "uid-0001202");

    env.session.end(new ConnectError("dropped", Code.Unavailable));
    await flush(env.scheduler);
    await env.scheduler.advance(SETTLE_MS);
    expect(env.container.querySelector("[data-phase]")?.getAttribute("data-phase")).toBe("reconnecting");
    expect(env.container.querySelector("[data-dimmed=true]")).not.toBeNull();
    expect(screenY(env, "uid-0001202")).toBe(before);

    await env.scheduler.advance(1_000);
    const next = await env.server.session(1);
    next.welcome();
    await next.waitFor("openView");
    const view = new ScriptedView(next, next.of("openView")[0]?.viewId ?? 0, [...rows(4, "away"), ...rows(3_000)]);
    view.push();
    next.send({case: "viewStatus", value: {viewId: view.viewId, queryRev: 1, state: SourceState.LIVE}});
    await flush(env.scheduler);
    expect(screenY(env, "uid-0001202")).toBe(before);
    expect(env.container.querySelector("[data-dimmed=true]")).toBeNull();
  });

  it("says why it shows nothing, and that what it shows is stale", async () => {
    const env = await mount(0);
    const status = async (state: SourceState, message = "") => {
      env.session.send({case: "viewStatus", value: {viewId: env.view.viewId, queryRev: 1, state, message}});
      await flush(env.scheduler);
      await env.scheduler.advance(SETTLE_MS);
    };
    const phase = () => env.container.querySelector("[data-phase]")?.getAttribute("data-phase");
    const panel = () => env.container.querySelector("[data-status-message]")?.textContent ?? "";

    await status(SourceState.FORBIDDEN);
    expect(phase()).toBe("forbidden");
    expect(panel()).toMatch(/not allowed/);
    await status(SourceState.TOO_LARGE, "Too large to cache; narrow the namespace selection");
    expect(panel()).toMatch(/narrow the namespace/);
    await status(SourceState.INVALID_QUERY, "undeclared reference to 'x'");
    expect(panel()).toMatch(/undeclared reference/);
    await status(SourceState.SYNCING, "computing 12 rows");
    expect(phase()).toBe("computing");
    expect(env.container.querySelector("[data-phase]")?.textContent).toMatch(/Computing 12 rows/);
    await status(SourceState.LIVE);
    expect(env.container.textContent).toMatch(/No resources found/);

    env.view.rows = rows(20);
    env.view.push();
    await flush(env.scheduler);
    await status(SourceState.DISCONNECTED);
    expect(phase()).toBe("disconnected");
    expect(env.container.querySelector("[data-dimmed=true]")).not.toBeNull();
    expect(rowEl(env, "uid-0000000")).not.toBeNull();
  });

  it("selects every matching row, loaded or not, then exclusions, then a query change clears it", async () => {
    const env = await mount(100_000);
    const selectAll = env.container.querySelector<HTMLElement>("[data-select-all]");
    if (!selectAll) {
      throw new Error("no select-all");
    }
    await fireEvent.click(selectAll);
    expect(selectAll.getAttribute("aria-checked")).toBe("true");
    expect(env.container.querySelector("[data-select-all-banner]")?.textContent).toMatch(/All 100,000 matching rows selected/);

    await scroll(env, 70_000 * ROW);
    env.view.push();
    await flush(env.scheduler);
    const deep = rowEl(env, "uid-0070001")?.querySelector<HTMLElement>("[role=checkbox]");
    expect(deep?.getAttribute("aria-checked")).toBe("true");
    if (!deep) {
      throw new Error("no row checkbox");
    }
    await fireEvent.click(deep);
    expect(deep.getAttribute("aria-checked")).toBe("false");
    expect(selectAll.getAttribute("aria-checked")).toBe("mixed");
    expect(env.container.querySelector("[data-select-all-banner]")?.textContent).toMatch(/All 99,999 matching rows selected/);

    const input = env.container.querySelector<HTMLInputElement>("input");
    if (!input) {
      throw new Error("no search input");
    }
    input.value = "web ";
    await fireEvent.input(input);
    await flush(env.scheduler);
    const update = env.session.of("updateView").at(-1);
    expect(update?.query?.filter?.terms).toEqual([expect.objectContaining({field: FilterTerm_Field.NAME, value: "web", negated: false})]);
    expect(env.container.querySelector("[data-select-all-banner]")).toBeNull();
    expect(selectAll.getAttribute("aria-checked")).toBe("false");
  });

  it("suggests from server facets", async () => {
    const env = await mount(10);
    const input = env.container.querySelector<HTMLInputElement>("input");
    if (!input) {
      throw new Error("no search input");
    }
    input.focus();
    input.value = "ns:kube";
    await fireEvent.input(input);
    await env.session.waitFor("getFacets");
    const req = env.session.of("getFacets")[0];
    expect(req?.facets[0]).toMatchObject({kind: FacetRequest_Kind.NAMESPACE, prefix: "kube"});

    // Keystrokes while a request runs: only the latest goes out, after it.
    for (const v of ["ns:kube-", "ns:kube-s"]) {
      input.value = v;
      await fireEvent.input(input);
    }
    await flush(env.scheduler);
    expect(env.session.of("getFacets")).toHaveLength(1);
    env.session.send({case: "facets", value: {requestId: req?.requestId ?? 0, last: true, results: [{kind: FacetRequest_Kind.NAMESPACE}]}});
    await env.session.waitFor("getFacets", 2);
    await flush(env.scheduler);
    expect(env.session.of("getFacets")).toHaveLength(2);
    const latest = env.session.of("getFacets")[1];
    expect(latest?.facets[0]?.prefix).toBe("kube-s");

    env.session.send({
      case: "facets",
      value: {requestId: latest?.requestId ?? 0, last: true, results: [{kind: FacetRequest_Kind.NAMESPACE, values: [{value: "kube-system", count: 41}]}]},
    });
    await flush(env.scheduler);
    expect(env.container.textContent).toContain("kube-system");
    expect(env.container.textContent).toContain("41");
  });

  it("filters by the values of a column, chosen from their counts", async () => {
    const env = await mount(10);
    const input = env.container.querySelector<HTMLInputElement>("input") as HTMLInputElement;
    input.focus();
    input.value = "column:namespace=";
    await fireEvent.input(input);
    await env.session.waitFor("getFacets");
    const req = env.session.of("getFacets")[0];
    expect(req?.facets[0]).toMatchObject({kind: FacetRequest_Kind.CELL, key: "Namespace", prefix: ""});
    env.session.send({
      case: "facets",
      value: {
        requestId: req?.requestId ?? 0,
        last: true,
        results: [{kind: FacetRequest_Kind.CELL, key: "Namespace", rows: 12, values: [{value: "Not Ready", count: 7}, {value: "Running", count: 3}], rest: {pending: 2}}],
      },
    });
    await flush(env.scheduler);
    expect(env.container.textContent).toContain("2 rows not loaded yet");
    expect([...env.container.querySelectorAll("[role=option]")].map((o) => o.textContent?.replace(/\s+/g, " ").trim())).toEqual(["Not Ready 7", "Running 3"]);

    // Up from the first is the last value, not the note below it.
    await fireEvent.keyDown(input, {key: "ArrowUp"});
    await fireEvent.keyDown(input, {key: "Enter"});
    input.value = 'column:"namespace=Not Ready" ';
    await fireEvent.input(input);
    await flush(env.scheduler);
    expect(env.session.of("updateView").at(-1)?.query?.filter?.terms).toEqual([
      expect.objectContaining({field: FilterTerm_Field.CELL, key: "Namespace", values: ["Running", "Not Ready"], negated: false}),
    ]);
    // Taking one of the words away leaves the other whole.
    await fireEvent.click(env.container.querySelector("span.inline-flex button") as HTMLElement);
    await flush(env.scheduler);
    expect(env.session.of("updateView").at(-1)?.query?.filter?.terms).toEqual([expect.objectContaining({key: "Namespace", values: ["Not Ready"]})]);
  });

  it("scrolls a million rows inside the browser's height limit", async () => {
    const env = await mount(1_000_000);
    const content = env.container.querySelector<HTMLElement>("[data-dimmed]");
    expect(content?.style.height).toBe("8000000px");

    await scroll(env, 8_000_000 - VIEWPORT);
    env.view.push();
    await flush(env.scheduler);
    const last = rowEl(env, "uid-0999999");
    expect(last?.getAttribute("aria-rowindex")).toBe("1000001");
    expect(screenY(env, "uid-0999999")).toBe(VIEWPORT - ROW);

    await scroll(env, 4_000_000);
    env.view.push();
    await flush(env.scheduler);
    // The rows on screen, without the overscan rendered above them (this scroll went up).
    const rendered = [...env.container.querySelectorAll<HTMLElement>("[data-row-index]")].filter((el) => top(el) - env.grid.scrollTop > -ROW);
    const indices = rendered.map((el) => Number(el.dataset.rowIndex));
    expect(Math.abs((indices[0] ?? 0) - 500_000)).toBeLessThan(100);
    const gaps = rendered.slice(1).map((el, i) => top(el) - top(rendered[i] as HTMLElement));
    expect(new Set(gaps)).toEqual(new Set([ROW]));

    // A wheel step moves the rows by its own distance, not by the compression factor.
    const wheeled = rendered[5]?.dataset.uid ?? "";
    const atRest = screenY(env, wheeled);
    const wheel = new WheelEvent("wheel", {deltaY: 100, cancelable: true});
    env.grid.dispatchEvent(wheel);
    await flush(env.scheduler);
    expect(wheel.defaultPrevented).toBe(true);
    expect(screenY(env, wheeled)).toBeCloseTo(atRest - 100, 5);
    const line = new WheelEvent("wheel", {deltaY: -3, deltaMode: WheelEvent.DOM_DELTA_LINE, cancelable: true});
    env.grid.dispatchEvent(line);
    await flush(env.scheduler);
    expect(screenY(env, wheeled)).toBeCloseTo(atRest - 100 + 3 * ROW, 5);

    // Rows inserted above, compressed: the row being read still does not move.
    const reading = rendered[2]?.dataset.uid ?? "";
    env.view.push();
    await flush(env.scheduler);
    const before = screenY(env, reading);
    env.view.rows = [...rows(3, "new"), ...env.view.rows];
    env.view.push();
    await flush(env.scheduler);
    expect(Math.abs(screenY(env, reading) - before)).toBeLessThan(1);
  });

  it("moves the active row with the keyboard and opens it with Enter", async () => {
    const env = await mount(100);
    env.grid.focus();
    for (const key of ["ArrowDown", "ArrowDown", "ArrowDown"]) {
      await fireEvent.keyDown(env.grid, {key});
    }
    await flush(env.scheduler);
    const active = env.grid.getAttribute("aria-activedescendant") ?? "";
    expect(document.getElementById(active)?.dataset.uid).toBe("uid-0000003");
    await fireEvent.keyDown(env.grid, {key: "Enter"});
    expect(env.onselect).toHaveBeenCalledWith(expect.objectContaining({uid: "uid-0000003"}), expect.any(Function), expect.objectContaining({uid: "uid-0000003", name: "pod-0000003"}));

    await fireEvent.keyDown(env.grid, {key: "End"});
    await flush(env.scheduler);
    expect(env.grid.scrollTop).toBe(100 * ROW - VIEWPORT);
    env.view.push();
    await flush(env.scheduler);
    await fireEvent.keyDown(env.grid, {key: " "});
    await flush(env.scheduler);
    expect(rowEl(env, "uid-0000099")?.querySelector("[role=checkbox]")?.getAttribute("aria-checked")).toBe("true");
  });

  it("forwards a port of a pod from its menu, where ports can be forwarded", async () => {
    const {capabilitiesStore} = await import("$lib/stores/capabilities.svelte");
    const {portForwardDialogStore} = await import("$lib/stores/portForwardDialog.svelte");
    const env = await mount(3);
    const row = rowEl(env, "uid-0000001");
    if (!row) {
      throw new Error("row 1 not rendered");
    }
    const item = async () => {
      await fireEvent.contextMenu(row, {clientX: 10, clientY: 10});
      await flush(env.scheduler);
      return [...document.querySelectorAll<HTMLElement>("[role=menuitem]")].find((e) => e.textContent === "Forward a port…");
    };
    capabilitiesStore.portForwarding = false;
    expect(await item()).toBeUndefined();
    capabilitiesStore.portForwarding = true;
    await fireEvent.click((await item()) as HTMLElement);
    expect(portForwardDialogStore.target).toEqual({context: "kind", gvr: "core.v1.pods", namespace: "default", name: "pod-0000001", port: 0});
    portForwardDialogStore.target = null;
    capabilitiesStore.portForwarding = false;
  });

  it("says that the cluster is unreachable, as the bar above it does", async () => {
    const {clusterStore} = await import("$lib/stores/cluster.svelte");
    clusterStore.connectionStatus.kind = "error";
    await mount(3);
    expect(document.querySelector("[data-phase]")?.textContent).toContain("Cluster unreachable");
    clusterStore.connectionStatus = {};
  });

  it("keeps the row menu inside the viewport when opened near its bottom-right corner", async () => {
    const env = await mount(3);
    const size = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      return this.getAttribute("role") === "menu" ? new DOMRect(0, 0, 150, 200) : new DOMRect(0, 0, 0, 0);
    });
    vi.stubGlobal("innerWidth", 800);
    vi.stubGlobal("innerHeight", 600);
    try {
      const row = rowEl(env, "uid-0000001");
      if (!row) {
        throw new Error("row 1 not rendered");
      }
      const menuAt = async (x: number, y: number) => {
        await fireEvent.contextMenu(row, {clientX: x, clientY: y});
        await flush(env.scheduler);
        const menu = document.querySelector<HTMLElement>("[role=menu]");
        return {left: menu?.style.left, top: menu?.style.top};
      };
      expect(await menuAt(790, 590)).toEqual({left: `${800 - 150 - 8}px`, top: `${600 - 200 - 8}px`});
      expect(await menuAt(100, 120)).toEqual({left: "100px", top: "120px"});
    } finally {
      size.mockRestore();
      vi.unstubAllGlobals();
    }
  });

  it("opens a container's logs from its square without opening the row", async () => {
    const gvr = "test.v1.containerpods";
    descriptorRegistry.registerVirtual(gvr, {
      group: "test",
      version: "v1",
      resource: "containerpods",
      kind: "Pod",
      gvr,
      columns: [
        {name: "Name", expr: "metadata.name", renderType: "text"},
        {name: "Containers", expr: "status.containerStatuses", renderType: "containers"},
      ],
      overviewFields: [],
      detailPanels: [],
      actions: [],
    });
    const env = await mount(0, {gvr});
    const fetch = new FetchResponder(env.session, env.view);
    const squares = new TextEncoder().encode(JSON.stringify({containers: [{name: "app", state: "healthy"}, {name: "sidecar", state: "healthy"}]}));
    env.view.rows = rows(1).map((r) => ({...r, cells: {...r.cells, Containers: {v: {case: "json", value: squares}}}}));
    env.view.push();
    await flush(env.scheduler);
    const addTab = vi.spyOn(bottomPanelStore, "addTab").mockReturnValue("tab");
    try {
      const square = rowEl(env, "uid-0000000")?.querySelector<HTMLElement>('[data-col="Containers"] button[data-container="sidecar"]');
      if (!square) {
        throw new Error("no container square");
      }
      await fireEvent.click(square);
      await env.session.waitFor("fetchObjects");
      fetch.answer(new Map([["uid-0000000", {obj: {kind: "Pod", metadata: {uid: "uid-0000000", name: "pod-0000000", namespace: "default"}}, version: 1n}]]));
      await flush(env.scheduler);
      expect(addTab).toHaveBeenCalledOnce();
      expect(addTab.mock.calls[0]?.[0]).toMatchObject({kind: "logs", container: "sidecar", name: "pod-0000000", gvr});
      expect(env.onselect).not.toHaveBeenCalled();

      // The row itself still opens, so the assertion above is about the square and not a dead handler.
      const name = rowEl(env, "uid-0000000")?.querySelector<HTMLElement>('[data-col="Name"]');
      if (!name) {
        throw new Error("no Name cell");
      }
      await fireEvent.click(name);
      expect(env.onselect).toHaveBeenCalledOnce();
    } finally {
      addTab.mockRestore();
    }
  });

  it("aligns each cell by its render type and titles text cells with their value", async () => {
    const gvr = "test.v1.alignedpods";
    descriptorRegistry.registerVirtual(gvr, {
      group: "test",
      version: "v1",
      resource: "alignedpods",
      kind: "Pod",
      gvr,
      columns: [
        {name: "Name", expr: "metadata.name", renderType: "text"},
        {name: "Restarts", expr: "status.restarts", renderType: "text", align: "center"},
        {name: "Age", expr: "metadata.creationTimestamp", renderType: "age"},
      ],
      overviewFields: [],
      detailPanels: [],
      actions: [],
    });
    const env = await mount(0, {gvr});
    env.view.rows = rows(1).map((r) => ({...r, cells: {...r.cells, Restarts: {v: {case: "s", value: "3"}}}}));
    env.view.push();
    await flush(env.scheduler);
    const cellEl = (id: string) => rowEl(env, "uid-0000000")?.querySelector<HTMLElement>(`[data-col="${id}"]`);

    expect(cellEl("Name")?.className).toContain("text-left");
    expect(cellEl("Restarts")?.className).toContain("text-center");
    expect(cellEl("Age")?.className).toContain("text-right");
    expect(cellEl("Name")?.querySelector("[title]")?.getAttribute("title")).toBe("pod-0000000");
  });

  // The server side of these is the View's provisional order and the
  // Session's status ordering (internal/realtime); here the scripted view
  // plays it: rows in arrival order with provisional_order set, statuses
  // after their rows, the sort applied in one state at the end.
  describe("a slow load", () => {
    const status = (env: Env, state: SourceState, extra: {loaded?: number; expected?: number; message?: string} = {}) =>
      env.session.send({case: "viewStatus", value: {viewId: env.view.viewId, queryRev: 1, state, message: extra.message ?? "", loaded: extra.loaded ?? 0, expected: extra.expected ?? 0}});

    function hover(env: Env, index: number) {
      env.grid.dispatchEvent(new MouseEvent("pointermove", {bubbles: true, clientY: index * ROW + ROW / 2}));
    }

    /** Screen positions of every rendered row. */
    function positions(env: Env): Map<string, number> {
      const out = new Map<string, number>();
      for (const el of env.container.querySelectorAll<HTMLElement>("[data-uid]")) {
        out.set(el.dataset.uid ?? "", top(el) - env.grid.scrollTop);
      }
      return out;
    }

    function noAlarm(env: Env) {
      expect(env.container.textContent).not.toMatch(/No resources found|Unsupported/);
      expect(env.container.querySelector("[data-status-message]")).toBeNull();
      expect(env.container.querySelector("[data-phase]")?.getAttribute("data-phase")).toBe("syncing");
    }

    it("never shows the empty message or a passing status while it syncs", async () => {
      const env = await mount(0);
      status(env, SourceState.UNSUPPORTED, {message: "unknown resource core.v1.pods"});
      await flush(env.scheduler);
      noAlarm(env);
      await env.scheduler.advance(SETTLE_MS / 2);
      status(env, SourceState.SYNCING);
      for (let i = 0; i < 20; i++) {
        env.view.push();
        await flush(env.scheduler);
        await env.scheduler.advance(500);
        noAlarm(env);
        expect(env.container.querySelector("[data-skeleton]")).not.toBeNull();
      }
      env.view.rows = rows(3);
      env.view.push();
      status(env, SourceState.SYNCING, {loaded: 3, expected: 10});
      await flush(env.scheduler);
      noAlarm(env);
      expect(env.container.querySelector("[data-phase]")?.textContent).toMatch(/Syncing 3 of 10/);
      expect(rowEl(env, "uid-0000000")).not.toBeNull();
    });

    it("only appends below the rows shown, opens the row clicked, then sorts once keeping the hovered row in place", async () => {
      const env = await mount(0);
      env.view.provisional = true;
      status(env, SourceState.SYNCING);
      hover(env, 6);
      for (let batch = 1; batch <= 6; batch++) {
        const before = positions(env);
        env.view.rows = rows(batch * 10);
        env.view.push();
        status(env, SourceState.SYNCING, {loaded: batch * 10, expected: 60});
        await flush(env.scheduler);
        for (const [uid, y] of before) {
          expect(positions(env).get(uid)).toBe(y);
        }
        noAlarm(env);
        expect(env.container.querySelector("[data-provisional]")).not.toBeNull();
        if (batch === 2) {
          const target = rowEl(env, "uid-0000004");
          if (!target) {
            throw new Error("row 4 not rendered");
          }
          await fireEvent.click(target);
          expect(env.onselect).toHaveBeenLastCalledWith(expect.objectContaining({uid: "uid-0000004"}), expect.any(Function), expect.objectContaining({uid: "uid-0000004"}));
        }
      }
      expect(env.session.of("setWindow").at(-1)?.window).toMatchObject({anchorUid: "uid-0000006", anchorIndex: 6});
      expect(screenY(env, "uid-0000006")).toBe(6 * ROW);

      // The load completes: the requested sort (newest first here) in one state, then LIVE.
      env.view.rows = [...env.view.rows].reverse();
      env.view.provisional = false;
      env.view.push();
      status(env, SourceState.LIVE);
      await flush(env.scheduler);
      expect(screenY(env, "uid-0000006")).toBe(6 * ROW);
      expect(rowEl(env, "uid-0000006")?.getAttribute("aria-rowindex")).toBe(String(53 + 2));
      expect(env.container.querySelector("[data-provisional]")).toBeNull();
      expect(env.container.querySelector("[data-sort-applied]")).not.toBeNull();
      expect(env.container.querySelector("[data-phase]")?.getAttribute("data-phase")).toBe("live");
    });

    /** 30 rows in load order, scrolled to px without pointing at the list, 30 more, then the sort (the reverse here). */
    async function scrolledLoad(px: number) {
      const env = await mount(0);
      env.view.provisional = true;
      status(env, SourceState.SYNCING);
      env.view.rows = rows(30);
      env.view.push();
      await flush(env.scheduler);
      await scroll(env, px);
      env.view.rows = rows(60);
      env.view.push();
      await flush(env.scheduler);
      const before = positions(env);
      env.view.rows = [...env.view.rows].reverse();
      env.view.provisional = false;
      env.view.push();
      status(env, SourceState.LIVE);
      await flush(env.scheduler);
      expect(env.container.querySelector("[data-sort-applied]")).not.toBeNull();
      return {env, before};
    }

    it("keeps the first fully visible row in place when the sort applies and no row is hovered", async () => {
      // Row 12 is cut off by 10px at the top: 13 is the first row the user sees whole.
      const {env, before} = await scrolledLoad(12 * ROW + 10);
      expect(before.get("uid-0000013")).toBe(ROW - 10);
      expect(env.session.of("setWindow").at(-1)?.window).toMatchObject({anchorUid: "uid-0000013"});
      expect(screenY(env, "uid-0000013")).toBe(ROW - 10);
      expect(rowEl(env, "uid-0000013")?.getAttribute("aria-rowindex")).toBe(String(46 + 2));
    });

    it("shows the first rows of the sorted list when the sort applies at the top", async () => {
      const {env} = await scrolledLoad(0);
      expect(env.grid.scrollTop).toBe(0);
      expect(screenY(env, "uid-0000059")).toBe(0);
    });

    it("keeps the focused row in place for keyboard users, also at the top", async () => {
      const env = await mount(50);
      env.grid.focus();
      for (let i = 0; i < 4; i++) {
        await fireEvent.keyDown(env.grid, {key: "ArrowDown"});
      }
      await flush(env.scheduler);
      env.view.push();
      await flush(env.scheduler);
      expect(env.session.of("setWindow").at(-1)?.window).toMatchObject({anchorUid: "uid-0000004", anchorIndex: 4});
      env.view.rows = [...rows(3, "new"), ...env.view.rows];
      env.view.push();
      await flush(env.scheduler);
      expect(screenY(env, "uid-0000004")).toBe(4 * ROW);
      const active = env.grid.getAttribute("aria-activedescendant") ?? "";
      expect(document.getElementById(active)?.dataset.uid).toBe("uid-0000004");
    });

    it("does not hold the list off its top for a row that was only clicked", async () => {
      const env = await mount(50);
      const row = rowEl(env, "uid-0000004");
      if (!row) {
        throw new Error("row 4 not rendered");
      }
      await fireEvent.pointerDown(row);
      await fireEvent.click(row);
      await flush(env.scheduler);
      env.view.rows = [...rows(3, "new"), ...env.view.rows];
      env.view.push();
      await flush(env.scheduler);
      expect(env.grid.scrollTop).toBe(0);
      expect(screenY(env, "new-0000000")).toBe(0);
    });
  });

  // A metadata-first load (section 22.9): the server sends PENDING cells for
  // columns that need the whole object, and details progress in ViewStatus.
  describe("details of a metadata-first load", () => {
    const pendingAge = (n: number, fidelity = ObjectFidelity.METADATA) =>
      rows(n).map((r) => ({...r, fidelity, cells: {...r.cells, Age: {v: {case: "state" as const, value: CellState.PENDING}}}}));
    const status = (env: Env, extra: {state?: SourceState; detailsPending?: number; detailsLoaded?: number; detailsOnDemand?: boolean; detailsState?: SourceState; detailsMessage?: string}) =>
      env.session.send({case: "viewStatus", value: {viewId: env.view.viewId, queryRev: 1, state: SourceState.LIVE, ...extra}});
    // How each Age cell reads: a shimmer, "not loaded", or the neutral pending marker.
    const looks = (env: Env) =>
      [...env.container.querySelectorAll('[data-col="Age"] [data-cell-state]')].map((el) =>
        el.textContent === "…" && el.getAttribute("aria-label") === "Computing…"
          ? "neutral"
          : el.getAttribute("aria-label") === "Loading details…" && el.className.includes("animate-pulse") && el.textContent === ""
            ? "shimmer"
            : el.textContent === "–" && el.getAttribute("title") === "Details not loaded"
              ? "quiet"
              : "other",
      );
    const chip = (env: Env) => env.container.querySelector<HTMLElement>("[data-phase]");
    const cellHooks = (env: Env) => [...env.container.querySelectorAll('[data-col="Age"] [data-cell-state]')].map((el) => el.getAttribute("data-cell-state"));
    const button = (env: Env) => [...env.container.querySelectorAll("button")].find((b) => b.textContent?.trim() === "Load details");

    it("shows the details progress while the full sweep runs, metadata rows' pending cells shimmering", async () => {
      const env = await mount(0, {}, ["load_details"]);
      // The last row is full: its pending cell waits for something else (a plugin enricher, a backfill).
      env.view.rows = [...pendingAge(4), ...pendingAge(1, ObjectFidelity.UNSPECIFIED).map((r) => ({...r, uid: "full-0", name: "full-0"}))];
      env.view.push();
      status(env, {detailsPending: 3, detailsLoaded: 2});
      await flush(env.scheduler);
      expect(chip(env)?.textContent?.trim()).toBe("Loading details 2 of 5");
      expect(chip(env)?.getAttribute("data-details-status")).toBe("loading");
      expect(chip(env)?.querySelector("[data-progress]")?.getAttribute("data-progress")).toBe("0.4");
      expect(cellHooks(env)).toEqual(["pending", "pending", "pending", "pending", "pending"]);
      expect(looks(env)).toEqual(["shimmer", "shimmer", "shimmer", "shimmer", "neutral"]);
      expect(button(env)).toBeUndefined();

      env.view.rows = rows(5);
      env.view.rows.forEach((r, i) => {
        r.version = 2n;
        r.cells = {...r.cells, Age: {v: {case: "s", value: `${i}`}}};
      });
      env.view.push();
      status(env, {});
      await flush(env.scheduler);
      expect(chip(env)?.textContent?.trim()).toBe("Live");
      expect(chip(env)?.hasAttribute("data-details-status")).toBe(false);
      expect(cellHooks(env)).toEqual([]);
    });

    it("offers Load details while details wait for demand, and sends it", async () => {
      const env = await mount(0, {}, ["load_details"]);
      env.view.rows = pendingAge(3);
      env.view.push();
      status(env, {detailsPending: 3, detailsOnDemand: true});
      await flush(env.scheduler);
      expect(chip(env)?.textContent?.trim()).toBe("Details not loaded");
      expect(chip(env)?.getAttribute("data-details-status")).toBe("on-demand");
      expect(cellHooks(env)).toEqual(["not-loaded", "not-loaded", "not-loaded"]);
      expect(looks(env)).toEqual(["quiet", "quiet", "quiet"]);
      const b = button(env);
      if (!b) {
        throw new Error("no Load details button");
      }
      await fireEvent.click(b);
      await env.session.waitFor("loadDetails");
      expect(env.session.of("loadDetails")).toEqual([expect.objectContaining({viewId: env.view.viewId})]);
      expect(b.disabled).toBe(true);

      status(env, {detailsPending: 3});
      await flush(env.scheduler);
      expect(button(env)).toBeUndefined();
      expect(cellHooks(env)).toEqual(["pending", "pending", "pending"]);
      expect(looks(env)).toEqual(["shimmer", "shimmer", "shimmer"]);
    });

    it("says why details do not arrive", async () => {
      const env = await mount(0, {}, ["load_details"]);
      env.view.rows = pendingAge(2);
      env.view.push();
      status(env, {detailsPending: 2, detailsState: SourceState.ERROR, detailsMessage: "etcd timeout"});
      await flush(env.scheduler);
      expect(chip(env)?.textContent?.trim()).toBe("Details failing");
      expect(chip(env)?.getAttribute("data-details-status")).toBe("trouble");
      expect(chip(env)?.getAttribute("title")).toContain("etcd timeout");
      expect(cellHooks(env)).toEqual(["not-loaded", "not-loaded"]);
    });

    it("keeps pending cells neutral when the server does not say which rows are metadata only", async () => {
      const env = await mount(0, {}, ["load_details"]);
      env.view.rows = pendingAge(3, ObjectFidelity.UNSPECIFIED);
      env.view.push();
      status(env, {detailsPending: 3});
      await flush(env.scheduler);
      expect(chip(env)?.getAttribute("data-details-status")).toBe("loading");
      expect(cellHooks(env)).toEqual(["pending", "pending", "pending"]);
      expect(looks(env)).toEqual(["neutral", "neutral", "neutral"]);
      status(env, {detailsPending: 3, detailsOnDemand: true});
      await flush(env.scheduler);
      expect(looks(env)).toEqual(["neutral", "neutral", "neutral"]);
    });

    it("offers Load details whenever details wait for demand, also while a metadata step reports trouble", async () => {
      const env = await mount(0, {}, ["load_details"]);
      env.view.rows = pendingAge(2);
      env.view.push();
      status(env, {detailsPending: 2, detailsOnDemand: true, detailsState: SourceState.ERROR, detailsMessage: "etcd timeout"});
      await flush(env.scheduler);
      expect(chip(env)?.getAttribute("data-details-status")).toBe("trouble");
      const b = button(env);
      if (!b) {
        throw new Error("no Load details button");
      }
      await fireEvent.click(b);
      await env.session.waitFor("loadDetails");
    });

    it("keeps the partial tone of the chip next to the details state", async () => {
      const env = await mount(0, {}, ["load_details"]);
      env.view.rows = pendingAge(2);
      env.view.push();
      status(env, {state: SourceState.PARTIAL, detailsPending: 1, detailsLoaded: 1});
      await flush(env.scheduler);
      expect(chip(env)?.getAttribute("data-phase")).toBe("partial");
      expect(chip(env)?.getAttribute("data-details-status")).toBe("loading");
      expect(chip(env)?.className).toContain("text-amber-500");
    });

    it("reads a row holding only metadata from the API instead of handing it on as the whole object", async () => {
      const env = await mount(3, {}, ["load_details"]);
      const fetch = new FetchResponder(env.session, env.view);
      const meta = {kind: "Pod", metadata: {uid: "uid-0000001", name: "pod-0000001", namespace: "default"}};
      const whole = {...meta, spec: {nodeName: "n1"}};
      GetResource.mockResolvedValue(whole);
      const target = rowEl(env, "uid-0000001");
      if (!target) {
        throw new Error("row 1 not rendered");
      }
      await fireEvent.click(target);
      const fetchObject = env.onselect.mock.calls.at(-1)?.[1] as () => Promise<unknown>;
      const got = fetchObject();
      await env.session.waitFor("fetchObjects");
      fetch.answer(new Map([["uid-0000001", {obj: meta, version: 1n, fidelity: ObjectFidelity.METADATA}]]));
      expect(await got).toEqual(whole);
      expect(GetResource).toHaveBeenCalledWith("kind", "core.v1.pods", "default", "pod-0000001");

      GetResource.mockClear();
      const full = fetchObject();
      await env.session.waitFor("fetchObjects", 2);
      fetch.answer(new Map([["uid-0000001", {obj: whole, version: 1n, fidelity: ObjectFidelity.FULL}]]));
      expect(await full).toEqual(whole);
      expect(GetResource).not.toHaveBeenCalled();

      // Gone from the cluster between the row and the read: say so instead of doing nothing.
      const push = vi.spyOn(notificationStore, "push");
      GetResource.mockResolvedValue(null);
      const gone = fetchObject();
      await env.session.waitFor("fetchObjects", 3);
      fetch.answer(new Map([["uid-0000001", {obj: meta, version: 1n, fidelity: ObjectFidelity.METADATA}]]));
      expect(await gone).toBeUndefined();
      expect(push).toHaveBeenCalledWith("pod-0000001 is no longer available", "error");
    });

    it("ignores details fields from a server without load plans", async () => {
      const env = await mount(0);
      env.view.rows = pendingAge(2);
      env.view.push();
      status(env, {detailsPending: 2, detailsOnDemand: true});
      await flush(env.scheduler);
      expect(chip(env)?.textContent?.trim()).toBe("Live");
      expect(button(env)).toBeUndefined();
      expect(cellHooks(env)).toEqual(["pending", "pending"]);
      expect(env.container.querySelector('[data-col="Age"] [data-cell-state]')?.textContent).toBe("…");
    });
  });
});

describe("ViewList rendering cost", () => {
  function rendered(env: Env): HTMLElement[] {
    return [...env.container.querySelectorAll<HTMLElement>("[data-row-index]")];
  }

  it("renders a few rows past the edge it scrolls towards without asking the server for more", async () => {
    const env = await mount(2_000);
    const indices = () => rendered(env).map((el) => Number(el.dataset.rowIndex));
    await scroll(env, 500 * ROW);
    env.view.push();
    await flush(env.scheduler);
    expect(Math.min(...indices())).toBe(500);
    expect(Math.max(...indices())).toBe(500 + VIEWPORT / ROW + OVERSCAN_ROWS);
    expect(env.container.querySelector("[data-skeleton]")).toBeNull();
    // The window is still sized from the visible rows: 10 rows plus two viewports either side.
    expect(env.session.of("setWindow").at(-1)?.window).toMatchObject({offset: 480, limit: 50, anchorUid: "uid-0000500"});

    await scroll(env, 495 * ROW);
    env.view.push();
    await flush(env.scheduler);
    expect(Math.min(...indices())).toBe(495 - OVERSCAN_ROWS);
    expect(Math.max(...indices())).toBe(495 + VIEWPORT / ROW);
    expect(env.container.querySelector("[data-skeleton]")).toBeNull();
    expect(env.session.of("setWindow").at(-1)?.window).toMatchObject({offset: 475, limit: 50, anchorUid: "uid-0000495"});
  });

  it("reuses row elements as the list scrolls, and a row keeps its element when rows move above it", async () => {
    const env = await mount(2_000);
    await scroll(env, 500 * ROW);
    env.view.push();
    await flush(env.scheduler);
    const before = new Set(rendered(env));
    await scroll(env, 503 * ROW);
    env.view.push();
    await flush(env.scheduler);
    const after = rendered(env);
    expect(after.length).toBe(before.size);
    expect(after.filter((el) => !before.has(el))).toEqual([]);
    for (const el of after) {
      expect(el.dataset.uid).toBe(`uid-${String(Number(el.dataset.rowIndex)).padStart(7, "0")}`);
    }

    const reading = rowEl(env, "uid-0000505");
    const y = screenY(env, "uid-0000505");
    env.view.rows = [...rows(2, "new"), ...env.view.rows];
    env.view.push();
    await flush(env.scheduler);
    expect(rowEl(env, "uid-0000505")).toBe(reading);
    expect(reading?.dataset.rowIndex).toBe("507");
    expect(screenY(env, "uid-0000505")).toBe(y);
  });

  it("listens to wheel events only while the scroll range is compressed", async () => {
    const add = vi.spyOn(HTMLElement.prototype, "addEventListener");
    const wheelListeners = (grid: HTMLElement) => add.mock.calls.filter(([type], i) => type === "wheel" && add.mock.contexts[i] === grid);
    try {
      const small = await mount(100_000);
      expect(wheelListeners(small.grid)).toEqual([]);
      const wheel = new WheelEvent("wheel", {deltaY: 100, cancelable: true});
      small.grid.dispatchEvent(wheel);
      expect(wheel.defaultPrevented).toBe(false);

      const big = await mount(1_000_000);
      expect(wheelListeners(big.grid)).toEqual([["wheel", expect.any(Function), {passive: false}]]);
    } finally {
      add.mockRestore();
    }
  });

  it("makes the pinned columns sticky only while the grid is wider than its viewport", async () => {
    const observers: (() => void)[] = [];
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(cb: () => void) {
          observers.push(cb);
        }
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    let width = 0;
    const scrollWidth = vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(function (this: HTMLElement) {
      return this.getAttribute("role") === "grid" ? width : 0;
    });
    try {
      const env = await mount(100);
      const pinned = () => rendered(env).map((el) => (el.firstElementChild as HTMLElement).classList.contains("sticky"));
      expect(new Set(pinned())).toEqual(new Set([false]));

      width = 5000;
      for (const cb of observers) {
        cb();
      }
      await flush(env.scheduler);
      expect(new Set(pinned())).toEqual(new Set([true]));
    } finally {
      scrollWidth.mockRestore();
      vi.unstubAllGlobals();
    }
  });

  it("counts one item as one", async () => {
    const env = await mount(1);
    expect(env.container.querySelector("[data-total]")?.textContent).toBe("1 item");
  });

  it("leaves room for the other columns beside the name in a narrow window", async () => {
    const wide = vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(460);
    try {
      const env = await mount(3);
      const pinned = env.container.querySelector('[data-row-index] [style*="grid-template-columns"]') as HTMLElement;
      expect(pinned.style.gridTemplateColumns).toMatch(/200px$/);
    } finally {
      wide.mockRestore();
    }
  });

  it("has no column change its place while an edge is dragged", async () => {
    const {SetColumnPrefs} = await import("$api/github.com/Vilsol/klados/internal/services/configservice.js");
    const saved = vi.mocked(SetColumnPrefs).mockClear();
    const wide = vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(900);
    const size = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({width: 100, height: 36, left: 0, top: 0, right: 100, bottom: 36} as DOMRect);
    const gvr = "dragged.klados.io.v1.things";
    const columns = ["Name", "Namespace", "Ready", "Status"].map((name) => ({name, expr: name.toLowerCase(), renderType: "text" as const}));
    const kind = {group: "dragged.klados.io", version: "v1", resource: "things", gvr, kind: "Thing", columns};
    descriptorRegistry.registerVirtual(gvr, {...kind, overviewFields: [], detailPanels: [], actions: []});
    try {
      const env = await mount(3, {gvr});
      const ids = () => [...env.container.querySelectorAll<HTMLElement>("[data-header-col]")].map((h) => h.dataset.headerCol);
      const before = ids();
      expect(before.slice(0, 4)).toEqual(["Name", "Namespace", "Ready", "Status"]);
      await fireEvent.mouseDown(env.container.querySelector('[data-header-col="Namespace"] [role="presentation"]') as HTMLElement, {clientX: 100});
      await fireEvent.mouseMove(window, {clientX: 900});
      expect(ids()).toEqual(before);
      await fireEvent.mouseUp(window);
      expect(ids().slice(0, 2)).toEqual(["Name", "Status"]);
      await vi.waitFor(() => expect(saved).toHaveBeenCalled());
    } finally {
      wide.mockRestore();
      size.mockRestore();
    }
  });

  it("keeps no order and no width that only the narrow window gave the columns", async () => {
    const {SetColumnPrefs} = await import("$api/github.com/Vilsol/klados/internal/services/configservice.js");
    const saved = vi.mocked(SetColumnPrefs);
    const wide = vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(460);
    const size = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({width: 120, height: 36, left: 0, top: 0, right: 120, bottom: 36} as DOMRect);
    const gvr = "narrow.klados.io.v1.things";
    const columns = ["Name", "Namespace", "Ready", "Containers", "Status", "Restarts"].map((name) => ({name, expr: name.toLowerCase(), renderType: "text" as const}));
    descriptorRegistry.registerVirtual(gvr, {
      group: "narrow.klados.io",
      version: "v1",
      resource: "things",
      gvr,
      kind: "Thing",
      columns,
      overviewFields: [],
      detailPanels: [],
      actions: [],
    });
    try {
      const env = await mount(3, {gvr});
      const heads = [...env.container.querySelectorAll<HTMLElement>("[data-header-col]")];
      const ids = heads.map((h) => h.dataset.headerCol ?? "");
      expect(ids.slice(0, 2)).toEqual(["Name", "Status"]);
      saved.mockClear();

      // Picked up, and put down where it was.
      const zone = heads[1].parentElement as HTMLElement;
      const drop = (order: string[]) =>
        zone.dispatchEvent(new CustomEvent("finalize", {detail: {items: order.map((id) => ({id, name: id, renderType: "text", align: "left"})), info: {}}}));
      drop(ids.slice(1));
      expect(saved).not.toHaveBeenCalled();
      drop(["Ready", "Status", ...ids.slice(3)]);
      expect(saved).toHaveBeenCalledTimes(1);

      const handle = env.container.querySelector('[data-header-col="Restarts"] [role="presentation"]') as HTMLElement;
      await fireEvent.mouseDown(handle, {clientX: 100});
      await fireEvent.mouseMove(window, {clientX: 130});
      await fireEvent.mouseUp(window);
      await vi.waitFor(() => expect(saved).toHaveBeenCalledTimes(2));
      const {columns} = saved.mock.calls[1][1] as unknown as {columns: Record<string, {width: number}>};
      expect(columns.Restarts.width).toBe(150);
      expect(columns.Name).toBeUndefined();
    } finally {
      wide.mockRestore();
      size.mockRestore();
    }
  });
});
