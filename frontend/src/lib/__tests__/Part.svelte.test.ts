import {hasUnsavedEdits} from "@klados/ui";
import {cleanup, fireEvent, render, screen} from "@testing-library/svelte";
import {tick} from "svelte";
import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";

const LogFrontend = vi.hoisted(() => vi.fn().mockResolvedValue(undefined));
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({LogFrontend}));
vi.mock("stacktrace-js", () => ({default: {fromError: () => Promise.reject(new Error("no source maps"))}}));

import Form from "$lib/plugins/ui/inputs/Form.svelte";
import {on, type Way} from "./stubs/Breaks.svelte";
import PartPage from "./stubs/PartPage.svelte";
import {got} from "./stubs/TypedStub.svelte";

const button = (name: string) => screen.getByRole("button", {name});
const broken = () => screen.queryByText("Klados failed to show the list");
const settle = async () => {
  await tick();
  await new Promise((r) => setTimeout(r));
};
const errors: string[] = [];
const onError = (e: ErrorEvent) => {
  errors.push(e.message);
  e.preventDefault();
};

beforeEach(() => {
  vi.stubGlobal("failsOnPurpose", true);
  Object.assign(on, {way: "", made: 0});
  LogFrontend.mockClear();
  got.length = errors.length = 0;
  window.addEventListener("error", onError);
});
afterEach(async () => {
  on.way = "";
  cleanup();
  await settle(); // what was typed there is forgotten a moment later
  window.removeEventListener("error", onError);
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("a part of the page that breaks", () => {
  it.each<Way>(["render", "mount", "effect", "derived", "update", "effect again"])("in its %s costs that part, until it is opened again", async (way) => {
    on.way = way;
    const page = render(PartPage);
    await settle();
    await page.rerender({n: 1});
    await settle();
    expect(broken()).toBeTruthy();
    expect(screen.queryByTestId("breaks")).toBeNull();
    expect(screen.getByRole("alert").textContent).toContain("That is a mistake in klados itself, and its log says where. The rest goes on.");
    await page.rerender({n: 2});
    expect([screen.getByTestId("before").textContent, screen.getByTestId("after").textContent]).toEqual(["2", "2"]);

    // Failing at once again it is tried once for each click.
    const {made} = on;
    if (way === "render") {
      await fireEvent.click(button("Open it again"));
      await settle();
      expect(broken()).toBeTruthy();
      expect(on.made).toBe(made);
    }
    on.way = "";
    await fireEvent.click(button("Open it again"));
    await settle();
    expect(broken()).toBeNull();
    expect(screen.getByTestId("breaks").textContent).toBe("breaks 2");
    expect(errors).toEqual([]);
  });

  it.each<Way>(["cleanup", "end"])("in its %s costs nothing but that", async (way) => {
    on.way = way;
    const page = render(PartPage);
    await settle();
    for (const n of [1, 2]) {
      await page.rerender({n});
      expect([screen.getByTestId("before").textContent, screen.getByTestId("breaks").textContent, screen.getByTestId("after").textContent]).toEqual([`${n}`, `breaks ${n}`, `${n}`]);
    }
    await page.rerender({shown: false, n: 3});
    expect(screen.queryByTestId("breaks")).toBeNull();
    expect(screen.getByTestId("after").textContent).toBe("3");
    expect(new Set(errors)).toEqual(new Set(["TypeError: on purpose"]));
    expect(broken()).toBeNull();
  });

  it("is tried again with what else it is to show", async () => {
    on.way = "render";
    const page = render(PartPage, {of: "pods"});
    await settle();
    expect(broken()).toBeTruthy();
    on.way = "";
    await page.rerender({of: "nodes"});
    await settle();
    expect(broken()).toBeNull();
  });

  it("has the keyboard on its button if that was in it, and nowhere else otherwise", async () => {
    const page = render(PartPage);
    screen.getByLabelText("beside").focus();
    on.way = "update";
    await page.rerender({n: 1});
    await settle();
    expect(document.activeElement).toBe(screen.getByLabelText("beside"));
    on.way = "";
    button("Open it again").focus();
    await fireEvent.click(button("Open it again"));
    await settle();
    expect(document.activeElement).toBe(screen.getByTestId("breaks"));
    on.way = "update";
    await page.rerender({n: 2});
    await settle();
    expect(document.activeElement).toBe(button("Open it again"));
  });

  it("is told once: what becomes of its buttons is not in the message", async () => {
    vi.stubGlobal("navigator", {...navigator, clipboard: {writeText: vi.fn().mockResolvedValue(undefined)}});
    const page = render(PartPage, {typed: [{of: "a", name: "YAML of a", text: "a: mine"}]});
    on.way = "update";
    await page.rerender({n: 1});
    await settle();
    const said = screen.getByRole("alert");
    const text = said.textContent;
    await fireEvent.click(button("Copy what you typed"));
    await screen.findByRole("button", {name: "Copied"});
    expect(screen.getAllByRole("alert")).toEqual([said]);
    expect(said.textContent).toBe(text);
    expect(said.querySelector("button")).toBeNull();
  });

  it("of a dialog can be closed", async () => {
    const onclose = vi.fn();
    const page = render(PartPage, {dialog: true, onclose});
    screen.getByLabelText("beside").focus();
    on.way = "update";
    await page.rerender({n: 1});
    await settle();
    const dialog = screen.getByRole("alertdialog", {name: "Klados failed to show the list"});
    expect(document.getElementById(dialog.getAttribute("aria-describedby") ?? "")?.textContent).toContain("That is a mistake in klados itself");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(document.activeElement).toBe(button("Open it again"));
    await fireEvent.click(button("Close"));
    expect(onclose).toHaveBeenCalledOnce();
    expect(screen.queryByRole("alertdialog")).toBeNull();
    await settle();
    expect(document.activeElement).toBe(screen.getByLabelText("beside"));
  });
});

describe("what was typed in a part that breaks", () => {
  const yaml = {of: "a", name: "YAML of a", text: "a: mine"};
  const copied = () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", {...navigator, clipboard: {writeText}});
    return writeText;
  };

  it("can be copied, is asked about, and is in the part that is opened again", async () => {
    const writeText = copied();
    const page = render(PartPage, {typed: [yaml]});
    on.way = "update";
    await page.rerender({n: 1});
    await settle();
    expect(hasUnsavedEdits(document.body)).toBe(true);
    await fireEvent.click(button("Copy what you typed"));
    expect(writeText).toHaveBeenCalledWith("a: mine");
    await screen.findByRole("button", {name: "Copied"});

    // It breaks before the editor has it back.
    on.way = "render";
    await fireEvent.click(button("Open it again"));
    await settle();
    expect(button("Copy what you typed")).toBeTruthy();
    expect(got).toEqual([""]);
    on.way = "";
    await fireEvent.click(button("Open it again"));
    await settle();
    expect(got).toEqual(["", "a: mine"]);

    // And with it: then only without, once the user agrees.
    on.way = "update";
    await page.rerender({n: 2});
    await settle();
    const ask = vi.spyOn(window, "confirm").mockReturnValue(false);
    on.way = "";
    await fireEvent.click(button("Open it again"));
    await settle();
    expect(broken()).toBeTruthy();
    ask.mockReturnValue(true);
    await fireEvent.click(button("Open it again"));
    await settle();
    expect(got.at(-1)).toBe("");
    expect(ask).toHaveBeenCalledTimes(2);
  });

  it("can be copied from a form of a plugin, about which nobody is asked while it is there", async () => {
    const writeText = copied();
    const input = (id: string, more = {}) => ({t: "input", k: id, id, type: "text", label: id, value: "", ...more});
    const block = {t: "form", k: "0", id: "f", inputs: [input("Name"), input("Token", {sensitive: true}), input("Other")], submit: {t: "action", k: "go", id: "go", label: "Go", kind: "patch", mutates: true}};
    const page = render(PartPage, {inside: Form, given: {block}});
    const type = (name: string, value: string) => fireEvent.input(screen.getByLabelText(name, {selector: "input"}), {target: {value}});
    await type("Name", "web");
    await type("Token", "hidden");
    expect(hasUnsavedEdits(document.body)).toBe(false);
    on.way = "update";
    await page.rerender({n: 1});
    await settle();
    expect(hasUnsavedEdits(document.body)).toBe(true);
    await fireEvent.click(button("Copy what you typed"));
    expect(writeText).toHaveBeenCalledWith("Name: web\nToken: (not copied)");
    on.way = "";
    const ask = vi.spyOn(window, "confirm").mockReturnValue(true);
    await fireEvent.click(button("Open it again"));
    await settle();
    const box = (name: string) => (screen.getByLabelText(name, {selector: "input"}) as HTMLInputElement).value;
    expect([box("Name"), box("Token")]).toEqual(["web", "hidden"]);
    expect(ask).not.toHaveBeenCalled();
  });

  it("has a name where there are several", async () => {
    const page = render(PartPage, {typed: [yaml, {of: "m", name: "manifest", text: "kind: Pod"}]});
    on.way = "update";
    await page.rerender({n: 1});
    await settle();
    expect(button("Copy your YAML of a")).toBeTruthy();
    expect(button("Copy your manifest")).toBeTruthy();
  });

  it("goes with a part around it, but not with what the user closed before", async () => {
    const page = render(PartPage, {typed: [yaml]});
    await page.rerender({typed: []});
    await settle();
    on.way = "update";
    await page.rerender({n: 1});
    await settle();
    expect(broken()).toBeTruthy();
    expect(screen.queryByRole("button", {name: "Copy what you typed"})).toBeNull();
    expect(hasUnsavedEdits(document.body)).toBe(false);
  });
});
