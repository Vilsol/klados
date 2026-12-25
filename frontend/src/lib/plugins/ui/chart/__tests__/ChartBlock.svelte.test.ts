import {fireEvent, render, screen, within} from "@testing-library/svelte";
import {describe, expect, it, vi} from "vitest";
import Panel from "../../blocks/Panel.svelte";
import type {BlockChart, PanelModel} from "../../model";
import "../index";

const T0 = Date.UTC(2026, 0, 1) / 1000;
const points = (...values: number[]) => values.map((v, i) => ({t: new Date((T0 + i * 60) * 1000).toISOString(), v}));
const chart = (k: string, label: string, more: Partial<BlockChart> = {}): BlockChart => ({
  t: "chart",
  k,
  range: "1h",
  rangeKey: "range:1h",
  series: [{label, points: points(1, 2, 3, 4)}],
  ...more,
});
const model = (...blocks: BlockChart[]) => ({model: "model/1.0", slot: "detailTab", template: "t", blocks}) as PanelModel;
const plot = (name: string) => screen.getByRole("img", {name});
const describes = (el: HTMLElement) => document.getElementById(el.getAttribute("aria-describedby") ?? "")?.textContent ?? "";
const cursors = (el: Element) => el.querySelectorAll("[data-cursor]").length;

describe("a chart block", () => {
  it("shares cursor, zoom and range with the charts of its range", async () => {
    const onselecttab = vi.fn();
    const view = render(Panel, {
      model: model(chart("0", "CPU"), chart("1", "Memory"), chart("2", "Alone", {rangeKey: undefined})),
      onselecttab,
    });
    const cpu = plot("CPU");
    await fireEvent.keyDown(cpu, {key: "ArrowLeft"});
    expect(cursors(cpu)).toBe(1);
    expect(cursors(plot("Memory"))).toBe(1);
    expect(cursors(plot("Alone"))).toBe(0);
    expect(cpu.parentElement?.querySelector("[aria-live]")?.textContent).toMatch(/CPU 4$/);
    await fireEvent.keyDown(cpu, {key: "ArrowLeft"});
    expect(cpu.parentElement?.querySelector("[aria-live]")?.textContent).toMatch(/CPU 3$/);
    expect(screen.getByRole("checkbox", {name: "Memory"}).textContent).toContain("3");

    await fireEvent.keyDown(cpu, {key: "+"});
    expect(describes(cpu)).toContain("lowest 2");
    expect(describes(plot("Memory"))).toContain("lowest 2");
    await fireEvent.click(screen.getByRole("button", {name: "Reset zoom of CPU"}));
    expect(describes(cpu)).toContain("lowest 1");

    // One choice for both, which the host is told; until it answers the button is the user's.
    await fireEvent.click(screen.getByRole("button", {name: "Show the last 6h"}));
    expect(onselecttab.mock.calls).toEqual([["range:1h", "6h"]]);
    expect(screen.getByRole("button", {name: "Show the last 6h"}).getAttribute("aria-pressed")).toBe("true");
    await view.rerender({model: model(chart("0", "CPU", {range: "6h"}), chart("1", "Memory", {range: "6h"})), onselecttab});
    expect(onselecttab).toHaveBeenCalledTimes(1);
  });

  it("stays with the samples from before while another range is read, and says so", async () => {
    const view = render(Panel, {model: model(chart("0", "CPU"))});
    await fireEvent.keyDown(plot("CPU"), {key: "ArrowLeft"});
    const old = {range: "6h" as const, series: [{label: "CPU", state: "pending" as const, points: points(1, 2, 3, 4)}]};
    await view.rerender({model: model(chart("0", "CPU", old))});
    expect(describes(plot("CPU"))).toContain("CPU: 4 at the end");
    expect(screen.getByRole("status").textContent).toBe("As before; reading the last 6h…");
    await view.rerender({model: model(chart("0", "CPU", {range: "6h", series: [{label: "CPU", points: points(5, 6)}]}))});
    expect(describes(plot("CPU"))).toContain("CPU: 6 at the end");
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("goes on with new samples", async () => {
    const waits = chart("0", "CPU", {series: [{label: "CPU", state: "pending"}]});
    const view = render(Panel, {model: model(waits, chart("1", "Memory"))});
    expect(screen.queryByRole("img", {name: "CPU"})).toBeNull();
    for (const last of [5, 6]) {
      await view.rerender({model: model(chart("0", "CPU", {series: [{label: "CPU", points: points(1, last)}]}), chart("1", "Memory"))});
      expect(describes(plot("CPU"))).toContain(`CPU: ${last} at the end`);
      expect(describes(plot("Memory"))).toContain("Memory: 4 at the end");
      expect(screen.getAllByRole("button", {name: "Show the last 1h"}).length).toBe(1);
    }
    await view.rerender({model: model(chart("1", "Memory"))});
    expect(screen.getAllByRole("button", {name: "Show the last 1h"}).length).toBe(1);
  });

  it("zooms to what is dragged over", async () => {
    render(Panel, {model: model(chart("0", "CPU"))});
    const cpu = plot("CPU");
    // 600 wide without a layout: the plot is from 68 to 594.
    const at = (type: string, x: number) => fireEvent(cpu, new MouseEvent(type, {bubbles: true, clientX: x, button: 0}));
    await at("pointerdown", 68 + 526 / 3);
    await at("pointermove", 594);
    expect(cpu.querySelector("rect")).not.toBeNull();
    await at("pointerup", 594);
    expect(describes(cpu)).toContain("lowest 2");
    await fireEvent.dblClick(cpu);
    expect(describes(cpu)).toContain("lowest 1");
  });

  it("is a table too, and hides a series", async () => {
    const two = {
      series: [
        {label: "a", points: points(1, 2)},
        {label: "b", points: points(30, 40)},
      ],
    };
    render(Panel, {model: model(chart("0", "", two))});
    await fireEvent.click(screen.getByRole("checkbox", {name: "b"}));
    expect(describes(plot("a, b"))).not.toContain("b:");
    expect(screen.getByRole("checkbox", {name: "b"}).getAttribute("aria-checked")).toBe("false");
    await fireEvent.click(screen.getByRole("button", {name: "Show a, b as a table"}));
    const rows = within(screen.getByRole("table", {name: "a, b"})).getAllByRole("row");
    expect(rows.map((r) => [...r.children].slice(1).map((c) => c.textContent))).toEqual([["a"], ["2"], ["1"]]);
  });

  it("draws every kind", () => {
    for (const kind of ["line", "area", "stackedArea", "bar"] as const) {
      const {container, unmount} = render(Panel, {
        model: model(chart("0", "CPU", {kind, markers: [{value: 3, label: "limit", tone: "error"}]})),
      });
      expect(container.querySelectorAll("[data-series]").length, kind).toBe(1);
      expect(container.querySelectorAll("polygon").length, kind).toBe(kind === "area" || kind === "stackedArea" ? 1 : 0);
      expect(container.innerHTML).not.toMatch(/NaN|undefined|Infinity/);
      unmount();
    }
  });

  it("asks for the range that was chosen earlier", () => {
    const scope = {kind: "chart-test", object: "a"};
    const first = render(Panel, {model: model(chart("0", "CPU")), scope});
    fireEvent.click(screen.getByRole("button", {name: "Show the last 7d"}));
    first.unmount();
    const onselecttab = vi.fn();
    render(Panel, {model: model(chart("0", "CPU")), scope, onselecttab});
    expect(onselecttab).toHaveBeenCalledWith("range:1h", "7d");
  });
});
