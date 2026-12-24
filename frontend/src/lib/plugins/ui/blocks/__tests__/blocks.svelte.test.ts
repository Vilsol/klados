import {fireEvent, render, screen} from "@testing-library/svelte";
import {tick} from "svelte";
import {beforeEach, describe, expect, it, vi} from "vitest";
import {Panel} from "../../index";
import type {Action, Block, PanelModel, Value} from "../../model";
import {panelKind, wantTab} from "../memory";

const warn = vi.hoisted(() => vi.fn());
vi.mock("$lib/logger", () => ({getLogger: () => ({warn, error: vi.fn()})}));

beforeEach(() => warn.mockClear());

const panel = (...blocks: Block[]): PanelModel => ({model: "model/1.0", slot: "detailTab", template: "t", blocks});
const text = (k: string, s: string): Block => ({t: "text", k, text: s});
const action = (over: Partial<Action> = {}): Action => ({t: "action", k: "a", id: "a", label: "Do it", kind: "navigate", mutates: false, navigate: {to: "events"}, ...over});

describe("tabs", () => {
  it("open once at the tab that somebody asked for", async () => {
    const tabs: Block = {t: "tabs", k: "0", tabs: [{id: "a", label: "A", blocks: []}, {id: "b", label: "B", blocks: []}]};
    const kind = panelKind("p", "page", "all");
    wantTab(kind, "b");
    render(Panel, {model: panel(tabs), scope: {kind, object: "k1//"}});
    const selected = () => screen.getByRole("tab", {selected: true}).textContent?.trim();
    await tick();
    expect(selected()).toBe("B");
    await fireEvent.click(screen.getByRole("tab", {name: "A"}));
    expect(selected()).toBe("A");
    wantTab(kind, "b");
    await tick();
    expect(selected()).toBe("B");
  });
});

describe("a type this renderer lacks", () => {
  it("draws a placeholder in its place and logs once", async () => {
    const unknown = {t: "hologram", k: "1"} as unknown as Block;
    const {rerender} = render(Panel, {model: panel(text("0", "before"), unknown, text("2", "after"))});
    expect(screen.getByText(/needs a newer version of this klados window \(hologram\)/)).toBeTruthy();
    expect(screen.getByText("after")).toBeTruthy();
    await rerender({model: panel(unknown, {...unknown, k: "3"})});
    render(Panel, {model: panel(unknown)});
    expect(warn).toHaveBeenCalledTimes(1);
  });

  it("does not look one up on Object.prototype", () => {
    render(Panel, {model: panel({t: "constructor", k: "0"} as unknown as Block)});
    expect(screen.getByText(/\(constructor\)/)).toBeTruthy();
  });
});

describe("tabs", () => {
  const model = panel({
    t: "tabs",
    k: "t",
    tabs: [
      {id: "a", label: "A", blocks: [text("t/a.0", "in A")]},
      {id: "b", label: "B", state: "pending"},
      {id: "c", label: "C", state: "pending"},
    ],
  });
  const tab = (name: string) => screen.getByRole("tab", {name});

  it("the keyboard moves between tabs and around the ends", async () => {
    render(Panel, {model});
    tab("A").focus();
    for (const [key, name] of [
      ["ArrowRight", "B"],
      ["ArrowRight", "C"],
      ["ArrowRight", "A"],
      ["ArrowLeft", "C"],
      ["Home", "A"],
      ["End", "C"],
    ] as const) {
      await fireEvent.keyDown(document.activeElement as Element, {key});
      expect(document.activeElement).toBe(tab(name));
      expect(tab(name).getAttribute("aria-selected")).toBe("true");
      expect(screen.getAllByRole("tab").filter((t) => t.tabIndex === 0)).toEqual([tab(name)]);
      expect(screen.getByRole("tabpanel", {name})).toBeTruthy();
    }
  });

  it("arrows follow the direction of reading", async () => {
    render(Panel, {model});
    (document.querySelector("[data-plugin-ui]") as HTMLElement).style.direction = "rtl";
    (screen.getByRole("tablist") as HTMLElement).style.direction = "rtl";
    tab("A").focus();
    await fireEvent.keyDown(tab("A"), {key: "ArrowLeft"});
    expect(document.activeElement).toBe(tab("B"));
  });

  it("asks for a tab that has no blocks, once, and shows it loading", async () => {
    const onselecttab = vi.fn();
    const {rerender} = render(Panel, {model, onselecttab});
    expect(onselecttab).not.toHaveBeenCalled();
    await fireEvent.click(tab("B"));
    expect(onselecttab.mock.calls).toEqual([["t", "b"]]);
    expect(screen.getByRole("img", {name: "Loading"})).toBeTruthy();
    await rerender({model: structuredClone(model)});
    expect(onselecttab).toHaveBeenCalledTimes(1);
  });

  it("falls back to the first tab when the chosen one goes", async () => {
    const {rerender} = render(Panel, {model});
    await fireEvent.click(tab("B"));
    const less = structuredClone(model);
    (less.blocks?.[0] as {tabs: unknown[]}).tabs.splice(1, 1);
    await rerender({model: less});
    expect(screen.getByText("in A")).toBeTruthy();
  });
});

describe("links and onClick", () => {
  it("a card's title and a tile's label report their action; a disabled one gives its reason", async () => {
    const onaction = vi.fn();
    const open = action({id: "open", ref: {name: "web"}});
    const off = action({id: "off", disabled: true, disabledReason: "Nothing to show"});
    const bad = action({id: "bad", kind: "external", url: "javascript:alert(1)", safe: true});
    render(Panel, {
      model: panel(
        {t: "card", k: "c", title: "Card", onClick: open},
        {t: "card", k: "d", title: "Off", onClick: off},
        {t: "card", k: "e", title: "Bad", onClick: bad},
        {t: "stats", k: "s", items: [{label: "Ready", value: {t: "text", text: "2"}, onClick: open}]},
      ),
      onaction,
    });
    await fireEvent.click(screen.getByRole("link", {name: "Card"}));
    await fireEvent.click(screen.getByRole("link", {name: "Ready"}));
    expect(onaction.mock.calls.map(([a]) => a.id)).toEqual(["open", "open"]);
    const disabled = screen.getByRole("link", {name: "Off", description: "Nothing to show"});
    expect(disabled.getAttribute("aria-disabled")).toBe("true");
    await fireEvent.click(disabled);
    await fireEvent.click(screen.getByRole("link", {name: "Bad"}));
    expect(onaction).toHaveBeenCalledTimes(2);
  });

  it("without anyone to run it, the title is text", () => {
    render(Panel, {model: panel({t: "card", k: "c", title: "Card", onClick: action()})});
    expect(screen.queryByRole("link")).toBeNull();
    expect(screen.getByRole("heading", {name: "Card"})).toBeTruthy();
  });
});

describe("a model cannot inject", () => {
  const EVIL = '"><img src=x onerror="alert(1)"><script>alert(2)</script>';
  const urls = ["javascript:alert(1)", " javascript:alert(1)", "data:text/html,x", "vbscript:x", "//evil.example", "http://", "https://["];

  /** Every string of a model, one after another, replaced by the payload. */
  function* poisoned(node: unknown, root: unknown): Generator<unknown> {
    if (typeof node !== "object" || node === null) {
      return;
    }
    const at = node as Record<string, unknown>;
    for (const [key, v] of Object.entries(at)) {
      if (typeof v === "string" && key !== "t" && key !== "kind") {
        at[key] = EVIL;
        yield root;
        at[key] = v;
      } else {
        yield* poisoned(v, root);
      }
    }
  }

  const model = panel(
    {t: "text", k: "0", text: "x", tone: "ok"},
    {t: "callout", k: "1", title: "x", body: "x", tone: "warn", icon: "info"},
    {t: "emptyState", k: "2", title: "x", body: "x", icon: "check"},
    {t: "fields", k: "3", layout: "grid", items: [{label: "x", help: "x", value: {t: "badge", text: "x", tone: "ok", tooltip: "x"}}]},
    {t: "stats", k: "4", items: [{label: "x", sub: "x", tone: "error", value: {t: "text", text: "x"}}]},
    {t: "code", k: "5", text: "a: x", language: "yaml"},
    {t: "diff", k: "6", left: "x", right: "y", leftLabel: "x", mode: "split"},
    {t: "section", k: "7", title: "x", description: "x", collapsible: true},
    {t: "tabs", k: "8", tabs: [{id: "x", label: "x", blocks: []}]},
    {t: "grid", k: "9", minWidth: "s", blocks: [{t: "card", k: "9.0", title: "x", subtitle: "x", icon: "box"}]},
    {t: "repeat", k: "10", items: [], empty: "x"},
    {t: "markdown", k: "11", doc: {blocks: [{kind: "paragraph", inlines: [{kind: "text", text: "x"}, {kind: "code", text: "x"}]}, {kind: "code", text: "x", language: "json"}]}},
    {t: "text", k: "12", state: "error", error: "x"},
    {t: "hologram", k: "13"} as unknown as Block,
  );

  it("any text of any block stays text", () => {
    let n = 0;
    for (const m of poisoned(model, model)) {
      const {container, unmount} = render(Panel, {model: structuredClone(m) as PanelModel, plugin: EVIL});
      expect(container.querySelector("script, img, iframe, [onerror], [style*=url]")).toBeNull();
      unmount();
      n++;
    }
    expect(n).toBeGreaterThan(40);
    // Renders the panel once for every text in it: 1 s alone, 6 s in the gate.
  }, 30_000);

  it("a column's width is a share, whatever the model says", () => {
    const width = "1fr); background: url(https://evil.example)" as unknown as number;
    const {container} = render(Panel, {model: panel({t: "columns", k: "0", columns: [{width, blocks: []}, {width: 99, blocks: []}]})});
    expect(container.querySelector<HTMLElement>("[style]")?.style.getPropertyValue("--shares")).toBe("minmax(0, 1fr) minmax(0, 4fr)");
  });

  it("only http and https are links, and where they lead is in sight", () => {
    const link = (href: string, safe = true): Block => ({t: "markdown", k: href, doc: {blocks: [{kind: "paragraph", inlines: [{kind: "link", href, safe, text: "https://bank.example"}]}]}});
    for (const url of urls) {
      const {container, unmount} = render(Panel, {model: panel(link(url), {t: "fields", k: "f", items: [{label: "U", value: {t: "link", url, text: "x"} as Value}]})});
      expect(container.querySelector("p a")).toBeNull();
      expect([...container.querySelectorAll("a")].every((a) => /^https?:/.test(a.href))).toBe(true);
      expect(container.textContent).toContain(url);
      unmount();
    }
    const {container} = render(Panel, {model: panel(link("https://evil.example/login"))});
    expect(container.textContent).toContain("https://bank.example (evil.example)");
    expect(container.querySelector("a")?.rel).toBe("noopener noreferrer");
  });

  it("a link opens through the host when it offers to", async () => {
    const onexternal = vi.fn();
    render(Panel, {model: panel({t: "markdown", k: "m", doc: {blocks: [{kind: "paragraph", inlines: [{kind: "link", href: "https://a.example/", safe: true, text: "docs"}]}]}}), onexternal});
    const clicked = await fireEvent.click(screen.getByRole("link", {name: "docs"}));
    expect(clicked).toBe(false);
    expect(onexternal).toHaveBeenCalledWith("https://a.example/");
  });
});

describe("large content", () => {
  it("500 labels and 40 fields", () => {
    const items = Array.from({length: 500}, (_, i) => ({key: `example.com/key-${i}`, value: `v${i}`}));
    const {container} = render(Panel, {
      model: panel({t: "fields", k: "f", items: Array.from({length: 40}, (_, i) => ({label: `L${i}`, value: i === 0 ? {t: "labels", items} : {t: "text", text: "x"}}) as {label: string; value: Value})}),
    });
    expect(container.querySelectorAll("li")).toHaveLength(500);
    expect(container.querySelectorAll("dt")).toHaveLength(40);
  });

  it("long code shows 30 lines, then all of them, coloured or not", async () => {
    const lines = Array.from({length: 8000}, (_, i) => `key${i}: ${i}`);
    const {container} = render(Panel, {model: panel({t: "code", k: "c", language: "yaml", text: `${lines.join("\n")}\n`})});
    expect(container.querySelectorAll("code > span")).toHaveLength(30);
    await fireEvent.click(screen.getByRole("button", {name: "Show all 8000 lines"}));
    expect(container.querySelector("code")?.textContent).toBe(lines.join("\n"));
    await fireEvent.click(screen.getByRole("button", {name: "Show the first 30 lines"}));
    expect(container.querySelectorAll("code > span")).toHaveLength(30);
  });
});

describe("the tooltip on keyboard focus", () => {
  it("shows what hover shows, and goes with Escape and the focus", async () => {
    const {container} = render(Panel, {
      model: panel({
        t: "fields",
        k: "f",
        items: [{label: "State", help: "How it is", value: {t: "badge", text: "Ready", tooltip: "Up to date"}}, {label: "Plain", value: {t: "text", text: "no more to say"}}],
      }),
    });
    const tip = () => container.querySelector("[data-focus-tooltip]")?.textContent;
    const stop = container.querySelector("[data-more]") as HTMLElement;
    // jsdom has no :focus-visible.
    vi.spyOn(stop, "matches").mockReturnValue(true);
    expect(container.querySelectorAll("dd [tabindex]")).toHaveLength(1);
    stop.focus();
    await tick();
    expect(tip()).toBe("Up to date");
    await fireEvent.keyDown(stop, {key: "Escape"});
    expect(tip()).toBeUndefined();
    await fireEvent.click(screen.getByRole("button", {name: "Help"}));
    expect(tip()).toBe("How it is");
    await fireEvent.focusOut(stop);
    expect(tip()).toBeUndefined();
  });
});

it("headings follow the nesting and never skip a level", () => {
  render(Panel, {
    level: 2,
    model: panel({
      t: "section",
      k: "0",
      title: "Two",
      blocks: [
        {t: "section", k: "0.0", blocks: [{t: "section", k: "0.0.0", title: "Three", blocks: [{t: "card", k: "c", title: "Four"}]}]},
        {t: "markdown", k: "0.1", doc: {blocks: [{kind: "heading", level: 6, inlines: [{kind: "text", text: "Four too"}]}, {kind: "heading", level: 4, inlines: [{kind: "text", text: "Three too"}]}]}},
      ],
    }),
  });
  expect(screen.getAllByRole("heading").map((h) => `${h.tagName} ${h.textContent?.trim()}`)).toEqual(["H2 Two", "H3 Three", "H4 Four", "H4 Four too", "H3 Three too"]);
});
