import {fireEvent, render, screen, waitFor, within} from "@testing-library/svelte";
import {afterEach, beforeAll, describe, expect, it, vi} from "vitest";
import {FilterTerm_Field} from "../../../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "$lib/realtime/client";
import {FakeScheduler, FakeServer, tick} from "$lib/realtime/__tests__/fake";
import {ScriptedView, type ScriptRow} from "$lib/realtime/__tests__/scripted-view";
import type {Action, BlockTable, PanelModel} from "../../model";
import WithClient from "./WithClient.svelte";

const nodes: ScriptRow[] = [
  {uid: "u1", name: "worker-1", namespace: "", cells: {"cel:name": {v: {case: "s", value: "worker-1"}}, "cel:taints": {v: {case: "i", value: 2n}}, "cel:tone": {v: {case: "s", value: "error"}}}},
  {uid: "u2", name: "worker-2", namespace: "", cells: {"cel:name": {v: {case: "s", value: "worker-2"}}, "cel:taints": {v: {case: "i", value: 0n}}}},
];
const act = (id: string, over: Partial<Action> = {}): Action => ({t: "action", k: `0:row:${id}`, id, label: id, kind: "patch", mutates: true, ...over});
const table = (over: Partial<BlockTable> = {}): PanelModel => ({
  model: "model/1.0",
  slot: "detailTab",
  template: "t",
  blocks: [
    {
      t: "table",
      k: "0",
      source: "view",
      title: "Nodes",
      columns: [
        {id: "name", label: "Name", cell: {t: "text", main: "text", parts: {text: "cel:name"}, options: {empty: "—", maxLines: 1}}, sort: "cel:name", sortable: true},
        {id: "taints", label: "Taints", align: "end", cell: {t: "number", main: "number", parts: {number: "cel:taints", tone: "cel:tone"}, options: {empty: "—"}}, sort: "cel:taints"},
        {id: "icon", label: "Icon", cell: {t: "icon", parts: {}, options: {empty: "—", icon: "box"}}},
      ],
      view: {query: {context: "k1", gvr: "core.v1.nodes", columnIds: ["cel:name", "cel:taints", "cel:tone"], filter: {terms: [{field: "FIELD_LABEL", value: "role=worker"}], cel: "true"}}},
      defaultSort: {column: "name"},
      search: true,
      onRowClick: {t: "action", k: "0:onRowClick", id: "open", label: "Open", kind: "open", mutates: false},
      ...over,
    },
  ],
});

const clients: RealtimeClient[] = [];
beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, "clientHeight", {configurable: true, value: 400});
});
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
});

async function mount(model: PanelModel, props: object = {}) {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome(45);
  await tick();
  const result = render(WithClient, {client, model, ...props});
  await session.waitFor("openView");
  const view = new ScriptedView(session, session.of("openView")[0]?.viewId ?? 0, nodes);
  const settle = async () => {
    for (let i = 0; i < 6; i++) {
      await tick();
      scheduler.runFrames();
    }
    view.push();
  };
  await settle();
  await settle();
  await waitFor(() => expect(document.querySelectorAll("[data-uid]")).toHaveLength(2));
  return {...result, session, settle};
}

describe("a view table", () => {
  it("opens the model's query, sorted as the template says, and draws the cells", async () => {
    const {session} = await mount(table());
    const query = session.of("openView")[0]?.query;
    expect(query).toMatchObject({context: "k1", gvr: "core.v1.nodes", columnIds: ["cel:name", "cel:taints", "cel:tone"], sort: {columnId: "cel:name", descending: false}});
    expect(query?.filter).toMatchObject({cel: "true", terms: [{field: FilterTerm_Field.LABEL, value: "role=worker"}]});
    const grid = screen.getByRole("grid", {name: "Nodes"});
    const [, first, second] = within(grid).getAllByRole("row");
    expect(within(first).getAllByRole("gridcell").map((c) => c.textContent?.trim())).toEqual(["worker-1", "2", ""]);
    expect(within(first).getByText("2").className).toContain("text-destructive");
    expect(within(second).getByText("0").className).not.toContain("text-destructive");
  });

  it("leaves sorting and searching to the server", async () => {
    const {session, settle} = await mount(table());
    await fireEvent.click(screen.getByRole("button", {name: "Taints"}));
    await settle();
    expect(session.of("updateView").at(-1)?.query?.sort).toMatchObject({columnId: "cel:taints", descending: false});
    expect(screen.queryByRole("button", {name: "Icon"})).toBeNull();
    await fireEvent.input(screen.getByRole("searchbox"), {target: {value: "worker-2"}});
    await session.waitFor("updateView", 2);
    expect(session.of("updateView").at(-1)?.query?.filter?.terms.map((t) => t.value)).toEqual(["role=worker", "worker-2"]);
    expect(session.of("openView")).toHaveLength(1);
  });

  it("does not open the view again when a new model has the same query", async () => {
    const {session, rerender, settle} = await mount(table());
    await rerender({model: structuredClone(table({title: "Nodes (2)"}))});
    await settle();
    expect(session.of("updateView")).toHaveLength(0);
    expect(document.querySelectorAll("[data-uid]")).toHaveLength(2);
  });

  it("opens the row's object, and runs a row action for it", async () => {
    const onaction = vi.fn();
    const run = vi.fn(async () => ({status: "ok" as const}));
    const shown = () => ({pluginName: "p", slot: "s", templateId: "t", context: "k1", revision: 1n});
    await mount(table({rowActions: [act("Cordon")]}), {onaction, actionHost: {shown, run}});
    await fireEvent.click(screen.getByText("worker-1"));
    expect(onaction.mock.calls[0][0]).toMatchObject({kind: "open", ref: {gvr: "core.v1.nodes", name: "worker-1"}});
    const row = document.querySelector<HTMLElement>('[data-uid="u2"]') as HTMLElement;
    await fireEvent.click(within(row).getByRole("button", {name: "Cordon"}));
    expect(run).toHaveBeenCalledWith(expect.objectContaining({action: "0:row:Cordon", row: {namespace: "", name: "worker-2", uid: "u2", version: expect.any(BigInt)}}));
    expect(onaction).toHaveBeenCalledTimes(1);
  });

  it("asks the server where a click leads that reads the row", async () => {
    const onaction = vi.fn();
    const perform = {kind: "navigate" as const, navigate: {to: "events" as const}};
    const run = vi.fn(async () => ({status: "ok" as const, perform}));
    const shown = () => ({pluginName: "p", slot: "s", templateId: "t", context: "k1", revision: 1n});
    await mount(table({onRowClick: act("go", {kind: "navigate", mutates: false})}), {onaction, actionHost: {shown, run}});
    await fireEvent.click(screen.getByText("worker-1"));
    await waitFor(() => expect(onaction).toHaveBeenCalledWith(expect.objectContaining(perform)));
  });

  it("selects rows for a bulk action", async () => {
    const run = vi.fn(async () => ({status: "ok" as const}));
    const shown = () => ({pluginName: "p", slot: "s", templateId: "t", context: "k1", revision: 1n});
    await mount(table({select: "multi", bulkActions: [act("Cordon")]}), {actionHost: {shown, run}});
    await fireEvent.click(screen.getByRole("checkbox", {name: "Select worker-2"}));
    expect(screen.getByText("1 selected")).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", {name: "Cordon"}));
    await waitFor(() => expect(run).toHaveBeenCalledWith(expect.objectContaining({rows: [{namespace: "", name: "worker-2", uid: "u2"}]})));
  });
});
