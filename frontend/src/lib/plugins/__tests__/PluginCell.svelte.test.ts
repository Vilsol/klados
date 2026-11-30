import {create, type MessageInitShape} from "@bufbuild/protobuf";
import {render, waitFor} from "@testing-library/svelte";
import {beforeEach, describe, expect, it, vi} from "vitest";
import {
  type CellSchema,
  CellSchema as Schema,
  CellState,
  FetchedObjectSchema,
  ObjectFidelity,
  type Row,
  RowSchema,
} from "../../../gen/klados/v1/realtime_pb";
import type {ViewColumn} from "$lib/realtime/view-columns.svelte";
import ViewCell from "$lib/realtime/components/ViewCell.svelte";
import {loadPluginComponent} from "$lib/plugins/loader.js";
import type {RegisteredListColumn} from "$lib/plugins/slots.svelte.js";
import {cellValue} from "$lib/plugins/cell-value";
import {ObjectCache} from "$lib/plugins/object-cache";
import LegacyPluginCell from "$lib/plugins/LegacyPluginCell.svelte";
import PluginMenuItems from "$lib/plugins/PluginMenuItems.svelte";
import CellRow from "./CellRow.svelte";

const {pluginCtx, menuItems} = vi.hoisted(() => ({
  pluginCtx: {cluster: {name: "kind", version: ""}, namespace: ""},
  menuItems: [] as {pluginName: string; gvr: string; id: string; label: string; component: string}[],
}));

vi.mock("$lib/plugins/slots.svelte.js", () => ({
  slotRegistry: {
    pluginContext: vi.fn(() => pluginCtx),
    getListColumns: vi.fn(() => []),
    getContextMenuItems: vi.fn(() => menuItems),
  },
}));

vi.mock("$lib/plugins/loader.js", () => ({
  loadPluginComponent: vi.fn(async (_plugin: string, path: string) => {
    switch (path) {
      case "probe.js":
        return (await import("./Probe.svelte")).default;
      case "throw.js":
        return (await import("./Throwing.svelte")).default;
      case "menu.js":
        return (await import("./MenuItem.svelte")).default;
      case "reject.js":
        throw new Error("import failed");
      default:
        return null;
    }
  }),
}));

const cell = (init: MessageInitShape<typeof CellSchema>) => create(Schema, init);
const json = (v: unknown) => cell({v: {case: "json", value: new TextEncoder().encode(JSON.stringify(v))}});
const makeRow = (version = 3n, uid = "u1", rowId = 1) => create(RowSchema, {rowId, uid, name: `web-${uid}`, namespace: "prod", version});

function entry(over: Partial<RegisteredListColumn> = {}): RegisteredListColumn {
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

const pluginColumn = (e: RegisteredListColumn): ViewColumn => ({
  id: e.columnId,
  name: e.label,
  renderType: "plugin",
  align: "left",
  plugin: e,
});
const textColumn: ViewColumn = {id: "Name", name: "Name", renderType: "text", align: "left"};

function fakeStore(cells: Record<string, ReturnType<typeof cell>> = {}) {
  return {
    cell: (_row: Row, id: string) => cells[id],
    fetchObjects: vi.fn(async (ids: number[]) =>
      ids.map((rowId) =>
        create(FetchedObjectSchema, {rowId, objectJson: new TextEncoder().encode(JSON.stringify({metadata: {name: `obj-${rowId}`}}))}),
      ),
    ),
  };
}

function probe(container: HTMLElement, col?: string): Record<string, unknown> {
  const el = container.querySelector(`${col ? `[data-col="${col}"] ` : ""}[data-probe]`);
  if (!el) {
    throw new Error("probe not mounted");
  }
  return JSON.parse(el.getAttribute("data-probe") ?? "{}");
}

const host = (row: Row, store: ReturnType<typeof fakeStore>) => ({row, store, gvr: "core.v1.pods", context: "kind"});

beforeEach(() => {
  vi.mocked(loadPluginComponent).mockClear();
  menuItems.length = 0;
});

describe("cellValue", () => {
  it("decodes every kind", () => {
    expect(cellValue(undefined)).toBeUndefined();
    expect(cellValue(cell({}))).toBeUndefined();
    expect(cellValue(cell({v: {case: "s", value: "x"}}))).toBe("x");
    expect(cellValue(cell({v: {case: "i", value: 42n}}))).toBe(42);
    expect(cellValue(cell({v: {case: "d", value: 0.5}}))).toBe(0.5);
    expect(cellValue(cell({v: {case: "b", value: true}}))).toBe(true);
    expect(cellValue(cell({v: {case: "t", value: {seconds: 1n, nanos: 0}}}))).toBe("1970-01-01T00:00:01.000Z");
    expect(cellValue(json({a: [1]}))).toEqual({a: [1]});
    expect(cellValue(cell({v: {case: "state", value: CellState.PENDING}}))).toBeUndefined();
  });
});

describe("PluginCell", () => {
  it("passes value, inputs, ref and ctx", async () => {
    const e = entry({inputs: {count: "x", when: "y"}});
    const store = fakeStore({
      "p/c:count": cell({v: {case: "i", value: 5n}}),
      "p/c:when": cell({v: {case: "t", value: {seconds: 0n, nanos: 0}}}),
    });
    const {container} = render(ViewCell, {cell: json({ok: true}), column: pluginColumn(e), now: 0, pluginHost: host(makeRow(), store)});
    await waitFor(() => probe(container));
    expect(probe(container)).toEqual({
      value: {ok: true},
      inputs: {count: 5, when: "1970-01-01T00:00:00.000Z"},
      ref: {context: "kind", gvr: "core.v1.pods", namespace: "prod", name: "web-u1", uid: "u1"},
      cluster: "kind",
      hasObject: false,
    });
    expect(store.fetchObjects).not.toHaveBeenCalled();
  });

  it("renders a state cell as its marker without mounting the component", async () => {
    const {container} = render(ViewCell, {
      cell: cell({v: {case: "state", value: CellState.PENDING}}),
      column: pluginColumn(entry()),
      now: 0,
      pluginHost: host(makeRow(), fakeStore()),
    });
    await new Promise((r) => setTimeout(r, 10));
    expect(container.querySelector("[data-cell-state=pending]")).not.toBeNull();
    expect(container.querySelector("[data-probe]")).toBeNull();
    expect(loadPluginComponent).not.toHaveBeenCalled();
  });

  it("confines a throwing or unloadable component to its own cell", async () => {
    const row = makeRow();
    const store = fakeStore();
    const {container} = render(CellRow, {
      cells: [
        {cell: cell({v: {case: "s", value: "web"}}), column: textColumn, now: 0},
        {
          cell: json(1),
          column: pluginColumn(entry({pluginName: "bad", columnId: "bad/c", component: "throw.js"})),
          now: 0,
          pluginHost: host(row, store),
        },
        {
          cell: json(2),
          column: pluginColumn(entry({pluginName: "gone", columnId: "gone/c", component: "reject.js"})),
          now: 0,
          pluginHost: host(row, store),
        },
        {cell: json(3), column: pluginColumn(entry()), now: 0, pluginHost: host(row, store)},
      ],
    });
    await waitFor(() => expect(container.querySelector('[data-plugin-failed="gone"]')).not.toBeNull());
    await waitFor(() => expect(container.querySelector('[data-plugin-failed="bad"]')).not.toBeNull());
    await waitFor(() => probe(container, "p/c"));
    expect(container.querySelector('[data-col="Name"]')?.textContent).toBe("web");
    expect(container.querySelector('[data-col="bad/c"] [data-plugin-failed]')?.getAttribute("title")).toBe('Plugin "bad" failed');
    expect(container.querySelector('[data-col="gone/c"] [data-plugin-failed]')?.textContent).toBe("!");
    expect(probe(container, "p/c").value).toBe(3);
  });

  it("fetches the object once per uid@version for columns that need it", async () => {
    const store = fakeStore();
    const a = entry({needsObject: true});
    const b = entry({needsObject: true, id: "d", columnId: "p/d"});
    const cellsFor = (row: Row) => [
      {cell: json(1), column: pluginColumn(a), now: 0, pluginHost: host(row, store)},
      {cell: json(2), column: pluginColumn(b), now: 0, pluginHost: host(row, store)},
    ];
    const {container, rerender} = render(CellRow, {cells: cellsFor(makeRow(3n))});
    await waitFor(() => probe(container, "p/d"));
    expect(store.fetchObjects).toHaveBeenCalledTimes(1);
    expect(store.fetchObjects).toHaveBeenCalledWith([1]);
    expect(probe(container, "p/c").object).toEqual({metadata: {name: "obj-1"}});

    await rerender({cells: cellsFor(makeRow(3n))});
    await new Promise((r) => setTimeout(r, 10));
    expect(store.fetchObjects).toHaveBeenCalledTimes(1);

    await rerender({cells: cellsFor(makeRow(4n))});
    await waitFor(() => expect(store.fetchObjects).toHaveBeenCalledTimes(2));
  });
});

describe("ObjectCache", () => {
  it("batches rows asked for together, shares in-flight fetches and stays bounded", async () => {
    const store = fakeStore();
    const cache = new ObjectCache(store, 2);
    const [x, y, again] = await Promise.all([
      cache.get(makeRow(1n, "a", 1)),
      cache.get(makeRow(1n, "b", 2)),
      cache.get(makeRow(1n, "a", 1)),
    ]);
    expect(store.fetchObjects).toHaveBeenCalledTimes(1);
    expect(store.fetchObjects).toHaveBeenCalledWith([1, 2]);
    expect(x).toEqual({metadata: {name: "obj-1"}});
    expect(y).toEqual({metadata: {name: "obj-2"}});
    expect(again).toBe(x);

    // "a" was read last, so "b" is the one evicted.
    await cache.get(makeRow(1n, "c", 3));
    await cache.get(makeRow(1n, "a", 1));
    expect(store.fetchObjects).toHaveBeenCalledTimes(2);
    await cache.get(makeRow(1n, "b", 2));
    expect(store.fetchObjects).toHaveBeenCalledTimes(3);
  });

  it("never hands out a metadata-only object as the row's object", async () => {
    const store = fakeStore();
    store.fetchObjects.mockResolvedValueOnce([
      create(FetchedObjectSchema, {rowId: 1, objectJson: new TextEncoder().encode(JSON.stringify({metadata: {name: "obj-1"}})), fidelity: ObjectFidelity.METADATA}),
    ]);
    const cache = new ObjectCache(store);
    expect(await cache.get(makeRow(1n))).toBeUndefined();
    // The full Record has a new version, so it is fetched again.
    expect(await cache.get(makeRow(2n))).toEqual({metadata: {name: "obj-1"}});
  });

  it("does not cache a failed fetch", async () => {
    const store = fakeStore();
    store.fetchObjects.mockRejectedValueOnce(new Error("busy"));
    const cache = new ObjectCache(store);
    expect(await cache.get(makeRow())).toBeUndefined();
    expect(await cache.get(makeRow())).toEqual({metadata: {name: "obj-1"}});
  });
});

describe("LegacyPluginCell", () => {
  it("computes value and inputs from the object", async () => {
    const item = {metadata: {name: "web", namespace: "prod", uid: "u9"}, plugins: {p: {score: 7, note: "hi"}}};
    const {container} = render(LegacyPluginCell, {
      props: {
        entry: entry({expr: "plugins.p.score", inputs: {note: "plugins.p.note", missing: "plugins.p.nothing"}, needsObject: true}),
        item,
        gvr: "core.v1.pods",
        context: "kind",
      },
    });
    await waitFor(() => probe(container));
    expect(probe(container)).toEqual({
      value: 7,
      inputs: {note: "hi", missing: ""},
      ref: {context: "kind", gvr: "core.v1.pods", namespace: "prod", name: "web", uid: "u9"},
      cluster: "kind",
      object: item,
      hasObject: true,
    });
  });
});

describe("PluginMenuItems", () => {
  it("fetches the object once, then mounts each item with ref, ctx, onclose and resource", async () => {
    menuItems.push({pluginName: "p", gvr: "core.v1.pods", id: "m", label: "M", component: "menu.js"});
    menuItems.push({pluginName: "bad", gvr: "core.v1.pods", id: "t", label: "T", component: "throw.js"});
    const fetchObject = vi.fn(async () => ({metadata: {name: "web"}}));
    const ref = {context: "kind", gvr: "core.v1.pods", namespace: "prod", name: "web", uid: "u1"};
    const {container} = render(PluginMenuItems, {gvr: "core.v1.pods", ref, onclose: vi.fn(), fetchObject});
    await waitFor(() => expect(container.querySelector("[data-menu-item]")).not.toBeNull());
    expect(fetchObject).toHaveBeenCalledTimes(1);
    expect(JSON.parse(container.querySelector("[data-menu-item]")?.getAttribute("data-menu-item") ?? "{}")).toEqual({
      ref,
      resource: {metadata: {name: "web"}},
      hasClose: true,
      hasCtx: true,
    });
    await waitFor(() => expect(container.querySelector('[data-plugin-failed="bad"]')).not.toBeNull());
  });
});
