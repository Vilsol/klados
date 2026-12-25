import {fireEvent, render, screen, waitFor, within} from "@testing-library/svelte";
import {tick} from "svelte";
import {describe, expect, it, vi} from "vitest";
import {Panel} from "../../index";
import type {Action, Block, BlockTable, PanelModel, TableRow, Value} from "../../model";

const model = (...blocks: Block[]): PanelModel => ({model: "model/1.0", slot: "detailTab", template: "t", blocks});
const text = (t: string, over: object = {}): Value => ({t: "text", text: t, sort: t, ...over});
const row = (k: string, name: string, n: number, over: Partial<TableRow> = {}): TableRow => ({k, cells: [text(name), {t: "number", text: String(n), value: n, sort: n}], ...over});
const table = (rows: TableRow[], over: Partial<BlockTable> = {}): BlockTable => ({
  t: "table",
  k: "0",
  source: "rows",
  total: rows.length,
  columns: [
    {id: "name", label: "Name"},
    {id: "count", label: "Count", align: "end"},
  ],
  rows,
  defaultSort: {column: "name"},
  ...over,
});
const act = (id: string, over: Partial<Action> = {}): Action => ({t: "action", k: id, id, label: id, kind: "open", mutates: false, ref: {name: id}, ...over});
const names = () => [...document.querySelectorAll<HTMLElement>("[data-row]")].map((r) => r.dataset.row);
const cell = (r: string, c: number) => document.querySelector<HTMLElement>(`[data-row="${r}"] > :nth-child(${c + 1})`) as HTMLElement;
const three = [row("b", "beta", 10), row("a", "alpha", 9), row("c", "gamma", 100)];

describe("a rows table", () => {
  it("is a grid with sortable headers, first in the template's order", async () => {
    render(Panel, {model: model(table(three, {title: "Things"}))});
    expect(screen.getByRole("grid", {name: "Things"})).toBeTruthy();
    expect(names()).toEqual(["a", "b", "c"]);
    const count = () => screen.getByRole("columnheader", {name: "Count"}).getAttribute("aria-sort");
    expect(count()).toBe("none");
    await fireEvent.click(screen.getByRole("button", {name: "Count"}));
    expect([names(), count()]).toEqual([["a", "b", "c"], "ascending"]);
    await fireEvent.click(screen.getByRole("button", {name: "Count"}));
    expect([names(), count()]).toEqual([["c", "b", "a"], "descending"]);
  });

  it("moves between cells with the arrows and has one tab stop", async () => {
    render(Panel, {model: model(table(three))});
    const stops = () => [...document.querySelectorAll('[role=gridcell][tabindex="0"]')];
    expect(stops()).toEqual([cell("a", 0)]);
    cell("a", 0).focus();
    await fireEvent.keyDown(cell("a", 0), {key: "ArrowDown"});
    expect(document.activeElement).toBe(cell("b", 0));
    await fireEvent.keyDown(cell("b", 0), {key: "ArrowRight"});
    expect(document.activeElement).toBe(cell("b", 1));
    expect(stops()).toEqual([cell("b", 1)]);
    await fireEvent.keyDown(cell("b", 1), {key: "End", ctrlKey: true});
    expect(document.activeElement).toBe(cell("c", 1));
    await fireEvent.keyDown(cell("c", 1), {key: "ArrowDown"});
    expect(document.activeElement).toBe(cell("c", 1));
  });

  it("runs the row's click with Enter and the mouse, but not through a control in it", async () => {
    const onaction = vi.fn();
    const onopen = vi.fn();
    const click = act("open");
    const linked = {k: "a", cells: [{t: "ref", text: "web", ref: {name: "web"}, sort: "web"} as Value, text("x")], onClick: click};
    render(Panel, {model: model(table([linked])), onaction, onopen});
    await fireEvent.keyDown(cell("a", 0), {key: "Enter"});
    await fireEvent.click(cell("a", 1));
    expect(onaction.mock.calls).toEqual([[click], [click]]);
    await fireEvent.click(screen.getByRole("link", {name: "web"}));
    expect(onopen).toHaveBeenCalledTimes(1);
    expect(onaction).toHaveBeenCalledTimes(2);
  });

  it("searches its cells, and says when nothing matches", async () => {
    render(Panel, {model: model(table(three, {search: true}))});
    const box = screen.getByRole("searchbox");
    await fireEvent.input(box, {target: {value: "AMM"}});
    expect(names()).toEqual(["c"]);
    expect(screen.getByRole("status").textContent).toBe("1 of 3");
    await fireEvent.input(box, {target: {value: "nope"}});
    expect(screen.getByText("No row matches the search")).toBeTruthy();
    await fireEvent.keyDown(box, {key: "Escape"});
    expect(names()).toHaveLength(3);
  });

  it("keeps rows, focus and selection when others change, and does nothing for an unchanged row", async () => {
    const block = table(three, {select: "multi"});
    const {rerender} = render(Panel, {model: model(block)});
    await fireEvent.click(screen.getByRole("checkbox", {name: "Select beta"}));
    const kept = cell("b", 1);
    kept.focus();
    await tick();
    const changes: MutationRecord[] = [];
    const watch = new MutationObserver((r) => changes.push(...r));
    watch.observe(kept.parentElement as HTMLElement, {subtree: true, childList: true, characterData: true, attributes: true});
    await rerender({model: model(structuredClone(table([row("d", "aaa", 1), row("b", "beta", 10), row("a", "alpha", 77)], {select: "multi"})))});
    expect(names()).toEqual(["d", "a", "b"]);
    expect(cell("b", 1)).toBe(kept);
    expect(document.activeElement).toBe(kept);
    expect(kept.parentElement?.getAttribute("aria-selected")).toBe("true");
    changes.push(...watch.takeRecords());
    expect(changes.map((c) => c.attributeName ?? c.type)).toEqual([]);
  });

  it("gives the focus to the next row when the focused one goes", async () => {
    const {rerender} = render(Panel, {model: model(table(three))});
    cell("b", 1).focus();
    await rerender({model: model(table([three[1], three[2]]))});
    await waitFor(() => expect(document.activeElement).toBe(cell("c", 1)));
  });

  it("does not select another row in the place of the one that went, when keys are positions", async () => {
    const at = (list: string[]) => list.map((n, i) => row(String(i), n, i));
    const block = (list: string[]) => model(table(at(list), {select: "multi"}));
    const {rerender} = render(Panel, {model: block(["a", "b"])});
    await fireEvent.click(screen.getByRole("checkbox", {name: "Select a"}));
    await rerender({model: block(["b"])});
    expect(document.querySelectorAll('[aria-selected="true"]')).toHaveLength(0);
  });

  it("runs bulk actions for the selected rows on screen", async () => {
    const run = vi.fn(async () => ({status: "ok" as const}));
    const shown = () => ({pluginName: "p", slot: "s", templateId: "t", context: "k", revision: 1n});
    const cordon = act("Cordon", {kind: "patch", mutates: true, ref: undefined});
    render(Panel, {model: model(table(three, {select: "multi", bulkActions: [cordon]})), actionHost: {shown, run}});
    expect(screen.queryByRole("button", {name: "Cordon"})).toBeNull();
    await fireEvent.click(screen.getByRole("checkbox", {name: "Select all rows"}));
    await fireEvent.keyDown(cell("b", 1), {key: " "});
    expect(screen.getByRole("status").textContent).toBe("2 selected");
    await fireEvent.click(screen.getByRole("button", {name: "Cordon"}));
    await waitFor(() => expect(run).toHaveBeenCalledWith(expect.objectContaining({action: "Cordon", rows: [{key: "a"}, {key: "c"}]})));
  });

  it("asks for the blocks of an opened row, and draws them when they come", async () => {
    const onexpandrows = vi.fn();
    const rows = [row("a", "alpha", 1, {expandable: true}), row("b", "beta", 2)];
    const {rerender} = render(Panel, {model: model(table(rows)), onexpandrows});
    expect(onexpandrows).not.toHaveBeenCalled();
    const toggle = screen.getByRole("button", {name: "Details of alpha"});
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    await fireEvent.click(toggle);
    expect(onexpandrows).toHaveBeenLastCalledWith("0", ["a"]);
    expect(screen.getByRole("img", {name: "Loading"})).toBeTruthy();
    await rerender({model: model(table([{...rows[0], expanded: [{t: "text", k: "x", text: "More"}]}, rows[1]])), onexpandrows});
    expect(screen.getByText("More")).toBeTruthy();
    expect(onexpandrows).toHaveBeenCalledTimes(1);
    await fireEvent.click(toggle);
    expect(onexpandrows).toHaveBeenLastCalledWith("0", []);
    expect(screen.queryByText("More")).toBeNull();
  });

  it("puts two row actions in the row and the rest in a menu", () => {
    render(Panel, {model: model(table([row("a", "alpha", 1, {actions: [act("One"), act("Two"), act("Three")]})])), onaction: vi.fn()});
    const last = cell("a", 2);
    expect(within(last).getAllByRole("button").map((b) => b.getAttribute("aria-label") ?? b.textContent?.trim())).toEqual(["One", "Two", "More actions for alpha"]);
  });

  it("says what the host left out, and what an empty table has to say", async () => {
    const {rerender} = render(Panel, {model: model(table(three, {total: 340}))});
    expect(screen.getByText("337 more not shown. Sorting and search see only the 3 rows here.")).toBeTruthy();
    await rerender({model: model(table([], {empty: "Nothing applied yet"}))});
    expect(screen.queryByRole("grid")).toBeNull();
    expect(screen.getByText("Nothing applied yet")).toBeTruthy();
  });

  it("lets the user show a hidden column", async () => {
    const columns = [
      {id: "name", label: "Name"},
      {id: "count", label: "Count", hidden: true},
    ];
    render(Panel, {model: model(table(three, {columns}))});
    expect(screen.queryByRole("columnheader", {name: "Count"})).toBeNull();
    await fireEvent.keyDown(screen.getByRole("button", {name: "Columns"}), {key: "Enter"});
    await fireEvent.click(await screen.findByRole("menuitemcheckbox", {name: "Count"}));
    expect(screen.getByText("Count", {selector: "th *"})).toBeTruthy();
  });
});

describe("the other collections", () => {
  it("draws conditions as a table in their own order, with tones and relative times", () => {
    render(Panel, {
      model: model({t: "conditions", k: "0", rows: [{type: "Ready", status: "False", tone: "error", reason: "Failed", lastTransitionTime: "2026-12-20T11:58:00Z"}, {type: "Healthy", status: "True"}]}),
      now: Date.parse("2026-12-20T12:00:00Z"),
    });
    expect(screen.getByRole("grid", {name: "Conditions"})).toBeTruthy();
    expect(names()).toEqual(["Ready", "Healthy"]);
    expect(cell("Ready", 1).textContent).toBe("False");
    expect(cell("Ready", 4).querySelector("time")?.textContent).toBe("2m");
    expect(cell("Healthy", 2).textContent).toBe("—");
  });

  it("wraps a condition's message, which would be cut in the drawer", () => {
    const message = "part 7 was refused by the admission webhook: the label owner is missing";
    render(Panel, {model: model({t: "conditions", k: "0", rows: [{type: "Synced", status: "False", reason: "ApplyFailed", message}]})});
    expect(screen.getByText(message).className).not.toContain("truncate");
    expect(screen.getByText("ApplyFailed").className).toContain("truncate");
  });

  it("moves through a list with the arrows", async () => {
    const onaction = vi.fn();
    render(Panel, {
      model: model({t: "list", k: "0", more: 3, items: [{k: "a", title: "First", onClick: act("open")}, {k: "b", title: "Plain"}, {k: "c", title: "Web", ref: {name: "web"}}]}),
      onaction,
      onopen: vi.fn(),
    });
    expect(screen.getAllByRole("listitem")).toHaveLength(3);
    const first = screen.getByRole("link", {name: "First"});
    first.focus();
    await fireEvent.keyDown(first, {key: "ArrowDown"});
    expect(document.activeElement).toBe(screen.getByRole("link", {name: "Web"}));
    await fireEvent.keyDown(document.activeElement as Element, {key: "ArrowDown"});
    expect(document.activeElement).toBe(screen.getByRole("link", {name: "Web"}));
    expect(screen.getByText("3 more not shown")).toBeTruthy();
  });

  it("marks where the steps stand, also when that step failed", async () => {
    const steps = (state: "current" | "failed") => model({t: "steps", k: "0", steps: [{label: "One", state: "done"}, {label: "Two", state}, {label: "Three", state: "pending"}]});
    const {rerender} = render(Panel, {model: steps("current")});
    const at = () => document.querySelector('[aria-current="step"]')?.textContent?.trim();
    expect(at()).toBe("Two");
    expect(screen.getByRole("img", {name: "In progress"})).toBeTruthy();
    await rerender({model: steps("failed")});
    expect(at()).toBe("Two");
    expect(screen.getByRole("img", {name: "Failed"})).toBeTruthy();
  });
});
