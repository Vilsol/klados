import {fireEvent, render, screen, within} from "@testing-library/svelte";
import {describe, expect, it, vi} from "vitest";
import {Panel} from "../../index";
import type {BlockTable, PanelModel, TableRow} from "../../model";

const row = (i: number): TableRow => ({k: `r${i}`, cells: [{t: "text", text: `Row ${i}`, sort: `Row ${i}`}, {t: "icon", icon: "check", label: "Fine"}]});
const model = (from: number, count: number, found: number, over: Partial<BlockTable> = {}): PanelModel => ({
  model: "model/1.0",
  slot: "detailTab",
  template: "t",
  blocks: [
    {
      t: "table",
      k: "0",
      source: "paged",
      title: "Inventory",
      search: true,
      total: 5000,
      window: {offset: from, count, found},
      columns: [
        {id: "name", label: "Name", sortable: true},
        {id: "state", label: "State", sortable: false},
      ],
      rows: Array.from({length: count}, (_, i) => row(from + i)),
      ...over,
    } as BlockTable,
  ],
});
const page = (over: object = {}) => ({offset: 0, count: 100, sort: "", search: "", again: 0, ...over});
const press = (name: string) => fireEvent.click(screen.getByRole("button", {name}));

describe("a paged table", () => {
  it("shows the host's rows as they came, says which they are, and asks for others", async () => {
    const onpage = vi.fn();
    const {rerender} = render(Panel, {model: model(0, 100, 5000), onpage});
    expect(onpage).not.toHaveBeenCalled();
    const grid = screen.getByRole("grid", {name: "Inventory"});
    expect(grid.getAttribute("aria-rowcount")).toBe("5001");
    expect(within(grid).getAllByRole("row")[1].getAttribute("aria-rowindex")).toBe("2");
    expect(screen.getByText("Rows 1 to 100 of 5,000")).toBeTruthy();
    expect(screen.queryByText(/not shown|Show .* more/)).toBeNull();
    await press("Previous rows");
    expect(onpage).not.toHaveBeenCalled();

    await press("Next rows");
    expect(onpage).toHaveBeenLastCalledWith("0", page({offset: 100}));
    // The host moved the page on with its rows.
    await rerender({model: model(103, 100, 5003), onpage});
    expect(screen.getByText("Rows 104 to 203 of 5,003")).toBeTruthy();
    await press("Next rows");
    expect(onpage).toHaveBeenLastCalledWith("0", page({offset: 203}));
    await press("Previous rows");
    expect(onpage).toHaveBeenLastCalledWith("0", page({offset: 3}));
    await rerender({model: model(0, 3, 5003), onpage});
    await press("Next rows");
    expect(onpage).toHaveBeenLastCalledWith("0", page({offset: 3, again: 1}));
    await press("Last rows");
    expect(onpage).toHaveBeenLastCalledWith("0", page({offset: 5000, again: 1}));
    await rerender({model: model(5000, 3, 5003), onpage});
    await press("Last rows");
    expect(onpage).toHaveBeenCalledTimes(5);
    await press("First rows");
    expect(onpage).toHaveBeenLastCalledWith("0", page({again: 1}));
  });

  it("leaves order and search to the host, from the first row on", async () => {
    const onpage = vi.fn();
    const {rerender} = render(Panel, {model: model(0, 100, 5000), onpage});
    await press("Next rows");
    expect(screen.queryByRole("button", {name: "State"})).toBeNull();
    await press("Name");
    expect(onpage).toHaveBeenLastCalledWith("0", page({sort: "name"}));
    await press("Name");
    expect(onpage).toHaveBeenLastCalledWith("0", page({sort: "-name"}));
    expect([...document.querySelectorAll<HTMLElement>("[data-row]")].slice(0, 2).map((r) => r.dataset.row)).toEqual(["r0", "r1"]);

    const box = screen.getByRole("searchbox", {name: "Search Inventory"});
    await fireEvent.input(box, {target: {value: "nothing"}});
    expect(onpage).toHaveBeenLastCalledWith("0", page({sort: "-name", search: "nothing"}));
    await rerender({model: model(0, 0, 0), onpage});
    expect(screen.getByText("No row matches the search")).toBeTruthy();
    expect(screen.getByText("0 of 5,000")).toBeTruthy();
    expect(screen.getByRole("searchbox")).toBe(box);
    await fireEvent.keyDown(box, {key: "Escape"});
    expect(onpage).toHaveBeenLastCalledWith("0", page({sort: "-name"}));
  });

  it("offers nothing that the host would not hear", () => {
    render(Panel, {model: model(0, 100, 5000)});
    expect(screen.getByText("Rows 1 to 100 of 5,000")).toBeTruthy();
    for (const name of ["Next rows", "Name"]) {
      expect(screen.queryByRole("button", {name})).toBeNull();
    }
    expect(screen.queryByRole("searchbox")).toBeNull();
  });

  it("is empty when the list is", () => {
    render(Panel, {model: model(0, 0, 0, {total: 0, empty: "No objects"}), onpage: vi.fn()});
    expect(screen.getByText("No objects")).toBeTruthy();
    expect(screen.queryByRole("searchbox")).toBeNull();
  });
});
