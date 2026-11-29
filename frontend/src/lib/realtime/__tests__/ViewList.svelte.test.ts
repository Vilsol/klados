import {fireEvent, render} from "@testing-library/svelte";
import {Code, ConnectError} from "@connectrpc/connect";
import {afterEach, beforeAll, describe, expect, it, vi} from "vitest";
import {FacetRequest_Kind, FilterTerm_Field, SourceState} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import ViewList from "../components/ViewList.svelte";
import {FakeScheduler, FakeServer, type FakeSession, tick} from "./fake";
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

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  DeleteResource: vi.fn(),
}));

vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {
    canMutate: () => true,
    setNamespaces: vi.fn(),
    resolveOwnerGVR: () => undefined,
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

async function mount(total: number, props: Record<string, unknown> = {}): Promise<Env> {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome();
  await tick();
  const onselect = vi.fn();
  const {container} = render(ViewList, {contextName: "kind", gvr: "core.v1.pods", client, scheduler, searchDebounceMs: 0, onselect, ...props});
  await session.waitFor("openView");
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
  return Number(/translateY\((-?[\d.]+)px\)/.exec(el.style.transform)?.[1]);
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
    const anchored = env.session.of("setWindow").at(-1)?.window;
    expect(anchored?.anchorUid).toBe("uid-0000500");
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
    env.view.rows = env.view.rows.filter((r) => r.uid !== "uid-0000500");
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
    expect(env.container.querySelector("[data-phase]")?.getAttribute("data-phase")).toBe("reconnecting");
    expect(env.container.querySelector("[data-dimmed=true]")).not.toBeNull();
    expect(screenY(env, "uid-0001202")).toBe(before);

    await env.scheduler.advance(1_000);
    const next = await env.server.session(1);
    next.welcome();
    await next.waitFor("openView");
    const view = new ScriptedView(next, next.of("openView")[0]?.viewId ?? 0, [...rows(4, "away"), ...rows(3_000)]);
    view.push();
    await flush(env.scheduler);
    expect(screenY(env, "uid-0001202")).toBe(before);
    expect(env.container.querySelector("[data-dimmed=true]")).toBeNull();
  });

  it("says why it shows nothing, and that what it shows is stale", async () => {
    const env = await mount(0);
    const status = async (state: SourceState, message = "") => {
      env.session.send({case: "viewStatus", value: {viewId: env.view.viewId, queryRev: 1, state, message}});
      await flush(env.scheduler);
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
    const rendered = [...env.container.querySelectorAll<HTMLElement>("[data-row-index]")];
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
    expect(env.onselect).toHaveBeenCalledWith(expect.objectContaining({uid: "uid-0000003"}), expect.any(Function));

    await fireEvent.keyDown(env.grid, {key: "End"});
    await flush(env.scheduler);
    expect(env.grid.scrollTop).toBe(100 * ROW - VIEWPORT);
    env.view.push();
    await flush(env.scheduler);
    await fireEvent.keyDown(env.grid, {key: " "});
    await flush(env.scheduler);
    expect(rowEl(env, "uid-0000099")?.querySelector("[role=checkbox]")?.getAttribute("aria-checked")).toBe("true");
  });
});
