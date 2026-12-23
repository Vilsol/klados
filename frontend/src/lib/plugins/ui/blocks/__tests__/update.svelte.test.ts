import {fireEvent, render, screen, within} from "@testing-library/svelte";
import {flushSync, tick} from "svelte";
import {beforeEach, describe, expect, it, vi} from "vitest";
import {Panel} from "../../index";
import type {Action, Block, PanelModel} from "../../model";
import {registerBlocks} from "../registry";
import Probe, {work} from "./Probe.svelte";
import Thrower from "./Thrower.svelte";

vi.mock("$lib/logger", () => ({getLogger: () => ({warn: vi.fn(), error: vi.fn()})}));

// A panel is live: a new model arrives with every change of the object. What
// the reader is doing in it must not notice.

const panel = (...blocks: Block[]): PanelModel => JSON.parse(JSON.stringify({model: "model/1.0", slot: "detailTab", template: "t", blocks}));
const text = (k: string, s: string): Block => ({t: "text", k, text: s});
const probe = (k: string, limit = 1): Block => ({t: "events", k, limit});

registerBlocks({events: Probe as never, tree: Thrower});

beforeEach(() => {
  for (const k of Object.keys(work)) {
    delete work[k];
  }
});

function mutations(root: Node): () => MutationRecord[] {
  const seen: MutationRecord[] = [];
  const observer = new MutationObserver((m) => seen.push(...m));
  observer.observe(root, {subtree: true, childList: true, attributes: true, characterData: true});
  return () => [...seen, ...observer.takeRecords()];
}

describe("a new model for the same panel", () => {
  it("touches nothing when nothing changed", async () => {
    const model = panel(
      text("0", "one"),
      {t: "section", k: "1", title: "S", blocks: [probe("1.0"), {t: "fields", k: "1.1", items: [{label: "A", value: {t: "badge", text: "x", tone: "ok"}}]}]},
      {t: "tabs", k: "2", tabs: [{id: "a", label: "A", blocks: [probe("2/a.0")]}]},
      {t: "code", k: "3", language: "yaml", text: "a: 1\nb: 2"},
      {t: "diff", k: "4", left: "a", right: "b"},
      {t: "repeat", k: "5", items: [{k: "x", blocks: [{t: "card", k: "5[x].0", title: "Card"}]}]},
    );
    const {container, rerender} = render(Panel, {model});
    const seen = mutations(container);
    await rerender({model: structuredClone(model)});
    await tick();
    expect(seen()).toEqual([]);
    expect(work).toEqual({"1.0": 1, "2/a.0": 1});
  });

  it("does work only in the block that changed", async () => {
    const at = (n: number, s: string) => panel({t: "section", k: "0", title: "S", blocks: [probe("0.0"), probe("0.1", n), text("0.2", s)]}, probe("1"));
    const {container, rerender} = render(Panel, {model: at(1, "before")});
    const paragraph = container.querySelector("p");
    const seen = mutations(container);
    await rerender({model: at(2, "after")});
    expect(work).toEqual({"0.0": 1, "0.1": 2, "1": 1});
    expect(container.querySelector("p")).toBe(paragraph);
    expect(paragraph?.textContent).toBe("after");
    // (Svelte sets dir="auto" again after its text, for browsers that miss it.)
    const probed = container.querySelector('[data-probe="0.1"]');
    expect(seen().filter((m) => m.type === "childList" || !(paragraph?.contains(m.target) || probed?.contains(m.target)))).toEqual([]);
  });

  it("keeps blocks, focus and selection when others come, go and move", async () => {
    const link: Block = {t: "fields", k: "f", items: [{label: "Node", value: {t: "ref", text: "worker-a", ref: {gvr: "core.v1.nodes", name: "worker-a"}}}]};
    const {rerender} = render(Panel, {model: panel(text("a", "alpha"), link, text("z", "omega")), onopen: () => undefined});
    const button = screen.getByRole("link", {name: "worker-a"});
    button.focus();
    const alpha = screen.getByText("alpha").firstChild as Text;
    getSelection()?.setBaseAndExtent(alpha, 1, alpha, 4);

    await rerender({model: panel(text("new", "new"), text("a", "alpha"), link)});
    expect(document.activeElement).toBe(button);
    expect(getSelection()?.toString()).toBe("lph");

    await rerender({model: panel(link, text("a", "alpha"), text("new", "new"))});
    await tick();
    expect(screen.getByRole("link", {name: "worker-a"})).toBe(button);
    expect(document.activeElement).toBe(button);
  });

  it("keeps a field's element when a field before it goes", async () => {
    const fields = (...labels: string[]) => panel({t: "fields", k: "f", items: labels.map((label) => ({label, value: {t: "text", text: `v-${label}`}}))});
    const {rerender} = render(Panel, {model: fields("A", "B", "B")});
    const [b1, b2] = screen.getAllByText("v-B");
    await rerender({model: fields("B", "B")});
    expect(screen.getAllByText("v-B")).toEqual([b1, b2]);
  });

  it("does not steal focus that left the panel", async () => {
    const {rerender} = render(Panel, {model: panel(text("a", "one"))});
    const other = document.body.appendChild(document.createElement("button"));
    other.focus();
    await rerender({model: panel(text("b", "two"))});
    await tick();
    expect(document.activeElement).toBe(other);
    other.remove();
  });
});

describe("what the user chose", () => {
  const section = (collapsed: boolean, body: string): Block => ({t: "section", k: "s", title: "Raw", collapsible: true, collapsed, blocks: [text("s.0", body)]});
  const toggle = () => screen.getByRole("button", {name: "Raw"});

  it("a section opens once by the template, then by the user", async () => {
    const {rerender} = render(Panel, {model: panel(section(true, "one"))});
    expect(toggle().getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByText("one")).toBeNull();
    await rerender({model: panel(section(false, "one"))});
    expect(toggle().getAttribute("aria-expanded")).toBe("false");
    await fireEvent.click(toggle());
    expect(screen.getByText("one")).toBeTruthy();
    await rerender({model: panel(section(true, "two"))});
    expect(screen.getByText("two")).toBeTruthy();
  });

  it("a card folds to its header, and stays so for its object", async () => {
    const scope = {kind: "p/cards core.v1.pods", object: "c/ns/one"};
    const card = (body: string): Block => ({t: "card", k: "0[web].0", title: "web", badge: {t: "badge", text: "Fail"}, collapsible: true, blocks: [text("0[web].0.0", body)]});
    const first = render(Panel, {model: panel(card("one")), scope});
    expect(within(screen.getByRole("heading", {name: "web"})).getByRole("button", {name: "web", expanded: true})).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", {name: "web"}));
    expect([screen.queryByText("one"), screen.queryByText("Fail") !== null]).toEqual([null, true]);
    await first.rerender({model: panel(card("two"))});
    expect(screen.queryByText("two")).toBeNull();
    first.unmount();
    const again = render(Panel, {model: panel(card("one")), scope});
    expect(screen.queryByText("one")).toBeNull();
    again.unmount();
    render(Panel, {model: panel(card("one")), scope: {...scope, object: "c/ns/two"}});
    expect(screen.getByText("one")).toBeTruthy();
  });

  it("a card whose title is a link folds by the arrow beside it", async () => {
    const onaction = vi.fn();
    const open: Action = {t: "action", k: "0:onClick:open", id: "open", label: "Open", kind: "open", mutates: false, ref: {name: "a"}};
    render(Panel, {model: panel({t: "card", k: "0", title: "web", collapsible: true, collapsed: true, onClick: open, blocks: [text("0.0", "inside")]}), onaction});
    await fireEvent.click(screen.getByRole("link", {name: "web"}));
    expect([onaction.mock.calls.length, screen.queryByText("inside")]).toEqual([1, null]);
    await fireEvent.click(screen.getByRole("button", {name: "Details of web", expanded: false}));
    expect(screen.getByText("inside")).toBeTruthy();
  });

  it("outlives a time in which the block could not be drawn", async () => {
    const {rerender} = render(Panel, {model: panel(section(true, "one"))});
    await fireEvent.click(toggle());
    await rerender({model: panel({t: "section", k: "s", state: "error", error: "boom"})});
    await rerender({model: panel(section(true, "two"))});
    expect(screen.getByText("two")).toBeTruthy();
  });

  it("is kept for the session: sections per kind, tabs per object", async () => {
    const tabs: Block = {
      t: "tabs",
      k: "t",
      tabs: [
        {id: "a", label: "A", blocks: [text("t/a.0", "in A")]},
        {id: "b", label: "B", blocks: [text("t/b.0", "in B")]},
      ],
    };
    const model = panel(section(true, "raw"), tabs);
    const open = (object: string) => render(Panel, {model, scope: {kind: "p/t/pods", object}});
    const first = open("one");
    await fireEvent.click(toggle());
    await fireEvent.click(screen.getByRole("tab", {name: "B"}));
    first.unmount();

    const again = open("one");
    expect(screen.getByText("raw")).toBeTruthy();
    expect(screen.getByText("in B")).toBeTruthy();
    again.unmount();

    open("two");
    expect(screen.getByText("raw")).toBeTruthy();
    expect(screen.getByText("in A")).toBeTruthy();
  });
});

describe("code that changes under the reader", () => {
  it("keeps the lines around a change, their selection and the scroll", async () => {
    const code = (s: string) => panel({t: "code", k: "c", language: "yaml", text: s});
    const {container, rerender} = render(Panel, {model: code("a: 1\nb: 2\nc: 3")});
    const scroller = screen.getByRole("group", {name: "Code (yaml)"});
    scroller.scrollTop = 7;
    const lines = () => [...container.querySelectorAll("code > span")];
    const [a, , c] = lines();
    await rerender({model: code("a: 1\nb: 20\nb2: x\nc: 3")});
    expect(lines()).toHaveLength(4);
    expect(lines()[0]).toBe(a);
    expect(lines()[3]).toBe(c);
    expect(screen.getByRole("group", {name: "Code (yaml)"})).toBe(scroller);
    expect(scroller.scrollTop).toBe(7);
  });
});

it("a block whose component throws says so and draws again with its next model", async () => {
  const at = (expandDepth: number) => panel(text("a", "still here"), {t: "tree", k: "x", expandDepth});
  const {rerender} = render(Panel, {model: at(13), plugin: "demo"});
  expect(screen.getByText("still here")).toBeTruthy();
  expect(screen.getByRole("note", {name: "This part could not be shown", description: "thirteen"})).toBeTruthy();
  await rerender({model: at(2)});
  flushSync();
  await tick();
  expect(screen.getByText("depth 2")).toBeTruthy();
});
