import {fireEvent, render, screen} from "@testing-library/svelte";
import {describe, expect, it, vi} from "vitest";
import Panel from "../../blocks/Panel.svelte";
import type {PanelModel, TreeNode} from "../../model";
import "../index";

const model = (nodes: TreeNode[], more: object = {}): PanelModel => ({model: "model/1.0", slot: "detailTab", template: "t", blocks: [{t: "tree", k: "0", expandDepth: 1, nodes, ...more}]}) as PanelModel;
const leaf = (k: string): TreeNode => ({k, label: k.split(".").at(-1) ?? ""});
const items = () => screen.queryAllByRole("treeitem").map((i) => i.getAttribute("aria-label"));
const item = (name: string) => screen.getByRole("treeitem", {name});
const press = (key: string) => fireEvent.keyDown(document.activeElement as HTMLElement, {key});
const at = () => document.activeElement?.getAttribute("aria-label");

describe("tree", () => {
  const nodes: TreeNode[] = [
    {...leaf("spec"), value: {t: "text", text: "object, required"}, detail: "What it is like.", children: [{...leaf("spec.a"), children: [leaf("spec.a.b")]}, leaf("spec.c")]},
    leaf("status"),
  ];

  it("shows the levels that are open at first, and says what a node is", () => {
    render(Panel, {model: model(nodes, {truncated: true})});
    expect(items()).toEqual(["spec", "a", "c", "status"]);
    expect(item("spec").getAttribute("aria-level")).toBe("1");
    expect(item("a").getAttribute("aria-expanded")).toBe("false");
    expect(item("c").hasAttribute("aria-expanded")).toBe(false);
    expect(screen.getByRole("treeitem", {name: "spec", description: "object, required What it is like."})).toBeTruthy();
    expect(screen.getByText("There is more than shown here.")).toBeTruthy();
  });

  it("moves with the arrows as a file tree does, with one stop for Tab", async () => {
    render(Panel, {model: model(nodes)});
    expect(screen.getAllByRole("treeitem").filter((i) => i.tabIndex === 0)).toHaveLength(1);
    item("spec").focus();
    await press("ArrowDown");
    expect(at()).toBe("a");
    await press("ArrowRight");
    expect(items()).toEqual(["spec", "a", "b", "c", "status"]);
    await press("ArrowRight");
    expect(at()).toBe("b");
    await press("ArrowLeft");
    expect(at()).toBe("a");
    await press("Enter");
    expect(items()).toEqual(["spec", "a", "c", "status"]);
    await press("End");
    expect(at()).toBe("status");
    await press("Home");
    await press("ArrowLeft");
    expect(items()).toEqual(["spec", "status"]);
  });

  it("asks for what is below a node that is not in the model, and opens it when it comes", async () => {
    const onselecttab = vi.fn();
    const {rerender} = render(Panel, {model: model([{...leaf("spec"), more: 2}, leaf("status")]), onselecttab});
    await fireEvent.click(item("spec"));
    expect(onselecttab).toHaveBeenCalledWith("0[spec]", "open");
    expect(item("spec").getAttribute("aria-busy")).toBe("true");
    expect(items()).toEqual(["spec", "status"]);
    await rerender({model: model([{...leaf("spec"), children: [leaf("spec.a")]}, leaf("status")])});
    expect(items()).toEqual(["spec", "a", "status"]);
    expect(item("spec").hasAttribute("aria-busy")).toBe(false);
    await fireEvent.click(item("spec"));
    await fireEvent.click(item("spec"));
    expect(onselecttab).toHaveBeenCalledTimes(1);
  });

  it("opens the object of a node, and says when there is nothing", async () => {
    const onopen = vi.fn();
    const {rerender} = render(Panel, {model: model([{...leaf("web"), ref: {gvr: "core.v1.pods", kind: "Pod", name: "web"}}]), onopen});
    item("web").focus();
    await press("Enter");
    expect(onopen).toHaveBeenCalledWith(expect.objectContaining({name: "web"}), expect.anything());
    await rerender({model: model([], {empty: {title: "No field has this in its name"}})});
    expect(screen.getByText("No field has this in its name")).toBeTruthy();
  });
});
