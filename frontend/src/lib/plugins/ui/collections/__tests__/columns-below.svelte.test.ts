import {fireEvent, render, screen, within} from "@testing-library/svelte";
import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {Panel} from "../../index";
import type {Block, PanelModel, TableColumn, TableRow, Value} from "../../model";
import {roomFor} from "../columns-below";

const model = (...blocks: Block[]): PanelModel => ({model: "model/1.0", slot: "detailTab", template: "t", blocks});
const text = (t: string, over: object = {}): Value => ({t: "text", text: t, sort: t, ...over});
const DRAWER = 431;
const conditions: Block = {
  t: "conditions",
  k: "0",
  rows: [
    {type: "MemoryPressure", status: "False", reason: "KubeletHasSufficientMemory", message: "kubelet has sufficient memory available, and says so in a sentence that is long", tone: "ok"},
    {type: "Ready", status: "True", tone: "ok"},
  ],
};
const cells = (type: string) => [...(document.querySelector(`[data-row="${type}"]`) as HTMLElement).querySelectorAll<HTMLElement>(":scope > [role=gridcell]")];

let width = 0;
beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(() => width);
});
afterEach(() => vi.restoreAllMocks());

describe("a rows table that has no room for its columns", () => {
  it("shows the widest of them below each row, with their names", () => {
    width = DRAWER;
    render(Panel, {model: model(conditions)});
    expect(cells("MemoryPressure").map((c) => c.innerText ?? c.textContent)).toEqual([
      "MemoryPressure",
      "False",
      "—",
      "Reason KubeletHasSufficientMemory",
      "Message kubelet has sufficient memory available, and says so in a sentence that is long",
    ]);
    // What has nothing to say has no line.
    expect(cells("Ready").map((c) => c.textContent)).toEqual(["Ready", "True", "—"]);
  });

  it("keeps every column's order button and the keys", async () => {
    width = DRAWER;
    render(Panel, {model: model(conditions)});
    const grid = screen.getByRole("grid", {name: "Conditions"});
    expect(within(grid).getAllByRole("columnheader").map((h) => h.textContent)).toEqual(["Type", "Status", "Last transition", "Reason", "Message"]);
    await fireEvent.click(screen.getByRole("button", {name: "Message"}));
    expect(screen.getByRole("columnheader", {name: "Message"}).getAttribute("aria-sort")).toBe("ascending");
    const [first] = cells("MemoryPressure");
    first.focus();
    await fireEvent.keyDown(first, {key: "End"});
    expect(document.activeElement?.textContent).toContain("says so in a sentence");
    // The row below has fewer cells: the focus stays in it.
    await fireEvent.keyDown(document.activeElement as Element, {key: "ArrowDown"});
    expect(document.activeElement).toBe(cells("Ready").at(-1));
    expect(document.querySelectorAll("[data-row] > [tabindex='0']").length).toBe(1);
  });

  it("is an ordinary table where there is room, and where the width is not known", () => {
    for (const w of [0, 1100]) {
      width = w;
      const {unmount} = render(Panel, {model: model(conditions)});
      expect(cells("Ready").map((c) => c.textContent)).toEqual(["Ready", "True", "—", "—", "—"]);
      unmount();
    }
  });
});

describe("roomFor", () => {
  const column = (id: string, over: Partial<TableColumn> = {}) => ({id, label: id, ...over});
  const row = (...values: Value[]): TableRow => ({k: "0", cells: values});
  const room = (rows: TableRow[], columns: TableColumn[], box: number, actions = false) =>
    roomFor(
      columns.map((c, index) => ({column: c, index})),
      rows,
      box,
      0,
      actions,
    );

  it("puts long rules of a webhook below, so that its scope is seen", () => {
    const rules = row(
      {t: "chips", items: [{text: "CREATE"}, {text: "CONNECT"}]},
      text("networking.k8s.io, gateway.networking.k8s.io, apps", {maxLines: 0}),
      text("ingresses, httproutes, deployments/scale, statefulsets, customresourcedefinitions", {maxLines: 0}),
      text("Namespaced"),
    );
    const columns = ["Operations", "API Groups", "Resources", "Scope"].map((c) => column(c));
    expect(room([rules], columns, 405)).toMatchObject({beside: ["Operations", "API Groups", "Scope"], below: ["Resources"]});
    expect(room([row({t: "chips", items: [{text: "*"}]}, text("*"), text("pods"), text("*"))], columns, 405).below).toEqual([]);
  });

  it("lets short texts wrap before it moves them", () => {
    const rule = row(text("apps", {maxLines: 0}), text("URLs: /metrics, /healthz/*", {maxLines: 0}), text("get, list, watch", {maxLines: 0}), text("web-tls, web", {maxLines: 0}));
    expect(room([rule], ["API Groups", "Resources", "Verbs", "Resource Names"].map((c) => column(c)), 431).below).toEqual([]);
  });

  it("has a bar beside its numbers in the drawer", () => {
    const usage = row(text("persistentvolumeclaims", {mono: true, maxLines: 0}), text("3800m", {mono: true}), text("4", {mono: true}), {t: "meter", value: 3.8, max: 4, fraction: 0.95, label: "95%"} as Value);
    expect(room([usage], ["Resource", "Used", "Hard", "Usage"].map((c) => column(c)), 431).below).toEqual([]);
  });

  it("never moves the first column, and moves actions like a column", () => {
    const wide = text("x".repeat(80));
    const at = room([{...row(wide, text("b")), actions: [{t: "action", k: "a", id: "a", label: "Forward the port", kind: "copy", mutates: false}]}], [column("a"), column("b")], 300, true);
    expect(at).toMatchObject({beside: ["a"], below: ["b", ""]});
  });

  it("goes by a column's own width where it has one", () => {
    expect(room([row(text("a"), text("x".repeat(80)))], [column("a"), column("b", {width: "s"})], 200).below).toEqual([]);
  });
});
