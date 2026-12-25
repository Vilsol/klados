import {fireEvent, render, waitFor} from "@testing-library/svelte";
import {afterEach, beforeAll, describe, expect, it, vi} from "vitest";
import {RealtimeClient} from "$lib/realtime/client";
import ViewList from "$lib/realtime/components/ViewList.svelte";
import {FakeScheduler, FakeServer, tick} from "$lib/realtime/__tests__/fake";
import {ScriptedView, rows, type ScriptRow} from "$lib/realtime/__tests__/scripted-view";
import type {RegisteredListColumn} from "$lib/plugins/slots.svelte.js";

const {columns} = vi.hoisted(() => ({columns: [] as RegisteredListColumn[]}));

vi.mock("$lib/plugins/slots.svelte.js", () => ({
  slotRegistry: {
    getListColumns: vi.fn((gvr: string) => columns.filter((c) => c.gvr === gvr)),
    getContextMenuItems: vi.fn(() => []),
    getTemplates: () => [],
    pluginContext: vi.fn(() => ({cluster: {name: "kind", version: ""}, namespace: ""})),
  },
}));

vi.mock("$lib/plugins/loader.js", () => ({
  loadPluginComponent: vi.fn(async (_plugin: string, path: string) =>
    path === "throw.js" ? (await import("./Throwing.svelte")).default : (await import("./Probe.svelte")).default,
  ),
}));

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

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({DeleteResource: vi.fn()}));

vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {
    connectionStatus: {},
    canMutate: () => false,
    setNamespaces: vi.fn(),
    resolveOwnerGVR: () => undefined,
    // The list's context ("kind") has a same-named twin listed first.
    contexts: [{id: "kfirst", name: "kind", displayName: "kind · a.yaml"}, {id: "kind", name: "kind", displayName: "kind · b.yaml"}],
    label: (id: string) => ({kfirst: "kind · a.yaml", kind: "kind · b.yaml"})[id] ?? "Unlisted cluster",
  },
}));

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
  vi.unstubAllGlobals();
  for (const c of clients.splice(0)) {
    c.close();
  }
  columns.length = 0;
});

function column(over: Partial<RegisteredListColumn>): RegisteredListColumn {
  return {
    pluginName: "p",
    gvr: "core.v1.pods",
    id: "c",
    columnId: "p/c",
    label: "C",
    component: "probe.js",
    expr: "",
    inputs: {},
    needsObject: false,
    ...over,
  };
}

async function flush(scheduler: FakeScheduler) {
  for (let i = 0; i < 3; i++) {
    await tick();
    scheduler.runFrames();
  }
  await tick();
}

async function mount(data: ScriptRow[]) {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome();
  await tick();
  const {container} = render(ViewList, {contextName: "kind", gvr: "core.v1.pods", client, scheduler, searchDebounceMs: 0});
  await session.waitFor("openView");
  const view = new ScriptedView(session, session.of("openView")[0]?.viewId ?? 0, data);
  view.push();
  await flush(scheduler);
  view.push();
  await flush(scheduler);
  return {session, scheduler, view, container};
}

const withPluginCells = (n: number) =>
  rows(n).map((r, i) => ({
    ...r,
    cells: {
      ...r.cells,
      "p/c": {v: {case: "i" as const, value: BigInt(i)}},
      "p/c:extra": {v: {case: "s" as const, value: `x${i}`}},
      "bad/c": {v: {case: "s" as const, value: "y"}},
    },
  }));

describe("ViewList plugin columns", () => {
  it("asks for plugin cells and inputs, and a throwing plugin breaks only its own cells", async () => {
    vi.stubGlobal("failsOnPurpose", true);
    columns.push(column({inputs: {extra: "1"}}), column({pluginName: "bad", columnId: "bad/c", component: "throw.js", label: "Bad"}));
    const env = await mount(withPluginCells(50));
    expect(env.session.of("openView")[0]?.query?.columnIds).toEqual(expect.arrayContaining(["p/c", "p/c:extra", "bad/c"]));

    await waitFor(() => expect(env.container.querySelectorAll("[data-plugin-failed=bad]").length).toBeGreaterThan(1));
    const rendered = [...env.container.querySelectorAll<HTMLElement>("[data-uid]")];
    expect(rendered.length).toBeGreaterThan(1);
    for (const [i, el] of rendered.entries()) {
      expect(el.textContent).toContain(`pod-${String(i).padStart(7, "0")}`);
      expect(el.querySelector("[data-plugin-failed=bad]")).not.toBeNull();
      await waitFor(() => expect(el.querySelector("[data-probe]")).not.toBeNull());
      const probe = JSON.parse(el.querySelector("[data-probe]")?.getAttribute("data-probe") ?? "{}");
      expect(probe).toMatchObject({
        value: i,
        inputs: {extra: `x${i}`},
        ref: {context: "kind", gvr: "core.v1.pods", uid: `uid-${String(i).padStart(7, "0")}`},
      });
    }
  });

  it("fetches full objects only for rendered rows, once per uid@version", async () => {
    columns.push(column({needsObject: true}));
    const env = await mount(withPluginCells(1000));
    await flush(env.scheduler);
    const rendered = env.container.querySelectorAll("[data-uid]").length;
    const requested = () => env.session.of("fetchObjects").flatMap((f) => f.rowIds);
    await waitFor(() => expect(requested()).toHaveLength(rendered));
    expect(new Set(requested()).size).toBe(rendered);
    expect(rendered).toBeGreaterThan(5);
    expect(rendered).toBeLessThan(env.view.window.limit);

    const req = env.session.of("fetchObjects")[0];
    env.session.send({
      case: "objectsPage",
      value: {
        requestId: req?.requestId ?? 0,
        last: true,
        objects: (req?.rowIds ?? []).map((rowId) => ({
          rowId,
          objectJson: new TextEncoder().encode(JSON.stringify({kind: "Pod", id: rowId})),
        })),
      },
    });
    await flush(env.scheduler);
    await waitFor(() => expect(env.container.querySelector("[data-probe]")).not.toBeNull());
    expect(JSON.parse(env.container.querySelector("[data-probe]")?.getAttribute("data-probe") ?? "{}").object).toMatchObject({kind: "Pod"});

    env.view.push();
    await flush(env.scheduler);
    expect(requested()).toHaveLength(rendered);

    const first = env.view.rows[0];
    if (first) {
      first.version = 2n;
    }
    env.view.push();
    await flush(env.scheduler);
    await waitFor(() => expect(requested()).toHaveLength(rendered + 1));

    const grid = env.container.querySelector<HTMLElement>("[role=grid]");
    if (!grid) {
      throw new Error("no grid");
    }
    grid.scrollTop = 500 * 36;
    await fireEvent.scroll(grid);
    await flush(env.scheduler);
    env.view.push();
    await flush(env.scheduler);
    const total = requested().length;
    expect(total).toBeLessThan(rendered * 3 + 1);
  });
});
