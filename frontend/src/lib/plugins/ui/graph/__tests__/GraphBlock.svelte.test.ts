import {fireEvent, render, screen} from "@testing-library/svelte";
import {describe, expect, it, vi} from "vitest";
import Panel from "../../blocks/Panel.svelte";
import type {GraphNode, PanelModel} from "../../model";
import "../index";

const node = (k: string, x: number, y: number, more: object = {}): GraphNode => ({k, label: k, x, y, ...more});
const model = (nodes: GraphNode[], more: object = {}): PanelModel =>
  ({
    model: "model/1.0",
    slot: "detailTab",
    template: "t",
    blocks: [
      {
        t: "graph",
        k: "0",
        graph: {
          layout: "layered-lr",
          width: 500,
          height: 200,
          boxWidth: 184,
          boxHeight: 48,
          nodes,
          edges: nodes.slice(1).map((_, i) => ({from: 0, to: i + 1, label: i ? "https" : undefined, at: i ? [220, 60] : undefined, path: [200, 40, 220, 40, 220, 80, 240, 80]})),
        },
        ...more,
      },
    ],
  }) as PanelModel;
const ref = (name: string) => ({gvr: "core.v1.services", namespace: "shop", name});
const nodes = [
  node("gw", 16, 16, {group: "Gateway", ref: ref("gw"), badge: {t: "badge", text: "Programmed", tone: "ok"}}),
  node("api", 256, 16, {group: "Service", ref: ref("api"), detail: "Not permitted: get on core.v1.services", tone: "warn"}),
  node("plain", 256, 84),
];
const press = (key: string) => fireEvent.keyDown(document.activeElement as HTMLElement, {key});

describe("graph block", () => {
  it("has a box for each node at its place, and one stop for Tab", async () => {
    const onopen = vi.fn();
    const {container} = render(Panel, {model: model(nodes), onopen});
    const gw = screen.getByRole("link", {name: "Gateway gw Programmed"});
    expect(gw.style.left).toBe("16px");
    expect(screen.getByRole("link", {name: "Service api", description: "Not permitted: get on core.v1.services"})).toBeTruthy();
    expect(container.querySelectorAll("path")).toHaveLength(2);
    expect(container.querySelectorAll("[data-node][tabindex='0']")).toHaveLength(1);
    gw.focus();
    await press("ArrowRight");
    expect(document.activeElement).toBe(screen.getByRole("link", {name: "Service api"}));
    await press("Enter");
    expect(onopen.mock.calls[0][0]).toEqual(ref("api"));
    await press("ArrowDown");
    expect(document.activeElement).toBe(screen.getByRole("img", {name: "plain"}));
    await press("Enter");
    expect(onopen).toHaveBeenCalledTimes(1);
  });

  it("keeps the keyboard's node when another graph comes", async () => {
    const {rerender} = render(Panel, {model: model(nodes)});
    screen.getByRole("img", {name: "plain"}).focus();
    await rerender({model: model([nodes[0], nodes[2]])});
    expect(document.activeElement).toBe(screen.getByRole("img", {name: "plain"}));
    await rerender({model: model([nodes[0]])});
    expect(document.activeElement).toBe(screen.getByRole("img", {name: "Gateway gw Programmed"}));
  });

  it("is a list of the nodes with their lines on request, until the panel closes", async () => {
    const onopen = vi.fn();
    const {rerender} = render(Panel, {model: model(nodes), onopen});
    await fireEvent.click(screen.getByRole("button", {name: "As a list"}));
    expect(screen.getAllByRole("listitem").map((l) => l.textContent?.replace(/\s+/g, " ").trim())).toEqual([
      "Gateway gw Programmed → Service api→ plain: https",
      "→ Service api",
      "→ plain: https",
      "Service api Not permitted: get on core.v1.services",
      "plain",
    ]);
    await fireEvent.click(screen.getByRole("link", {name: "api"}));
    expect(onopen.mock.calls[0][0]).toEqual(ref("api"));
    await rerender({model: model([nodes[0]])});
    expect(screen.getByRole("button", {name: "As a list"}).getAttribute("aria-pressed")).toBe("true");
  });

  it("says that there is nothing", () => {
    render(Panel, {model: model([], {empty: "No routes"})});
    expect(screen.getByText("No routes")).toBeTruthy();
    expect(screen.queryByRole("button")).toBeNull();
  });
});
