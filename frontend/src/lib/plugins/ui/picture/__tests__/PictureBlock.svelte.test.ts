import {fireEvent, render, screen} from "@testing-library/svelte";
import {describe, expect, it, vi} from "vitest";
import {setTheme} from "$lib/theme.svelte";
import Panel from "../../blocks/Panel.svelte";
import type {Action, PanelModel, Picture} from "../../model";
import "../index";
import {narrowest, source, widest} from "../picture";

const SVG = '<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100" viewBox="0 0 200 100"><path d="M0 0L9 9Z" fill="currentColor"/></svg>';
const region = (k: string, x: number, action: Partial<Action>) => ({k, label: `Region ${k}`, x, y: 10, w: 50, h: 25, action: {t: "action", k: `0[${k}]:do`, id: "do", label: `Do ${k}`, ...action} as Action});
const model = (regions: ReturnType<typeof region>[]): PanelModel =>
  ({model: "model/1.0", slot: "detailTab", template: "t", blocks: [{t: "picture", k: "0", picture: {svg: SVG, width: 200, height: 100, alt: "Two nodes", size: "l", regions}}]}) as PanelModel;
const opens = (name: string) => ({kind: "open", ref: {gvr: "core.v1.pods", namespace: "shop", name}}) as Partial<Action>;
const press = (key: string) => fireEvent.keyDown(document.activeElement as HTMLElement, {key});

describe("picture block", () => {
  it("draws the SVG as an image and never as markup", () => {
    const {container} = render(Panel, {model: model([])});
    const img = screen.getByRole("img", {name: "Two nodes"}) as HTMLImageElement;
    expect(img.src).toMatch(/^data:image\/svg\+xml,%3Csvg%20color%3D%22/);
    expect(container.querySelector("svg, path")).toBeNull();
    expect(screen.queryByRole("group")).toBeNull();
  });

  it("puts the colour of the text of the theme in", async () => {
    render(Panel, {model: model([])});
    const img = screen.getByRole("img") as HTMLImageElement;
    const root = img.parentElement as HTMLElement;
    root.style.color = "rgb(1, 2, 3)";
    setTheme("dark");
    await vi.waitFor(() => expect(decodeURIComponent(img.src)).toContain('<svg color="rgb(1, 2, 3)" xmlns'));
    setTheme("system");
  });

  it("has a named stop for each region, at its place, and one for Tab", async () => {
    const onaction = vi.fn();
    render(Panel, {model: model([region("a", 0, opens("a")), region("b", 100, {kind: "copy", text: "b", disabled: true, disabledReason: "Not now"}), region("c", 150, {kind: "copy", text: "c"})]), onaction});
    const a = screen.getByRole("link", {name: "Region a"});
    const b = screen.getByRole("button", {name: "Region b"});
    expect([a, b].map((e) => e.getAttribute("aria-description"))).toEqual(["Do a", "Not now"]);
    expect(b.title).toBe("Region b: Not now");
    expect([b.style.left, b.style.top, b.style.width, b.style.height]).toEqual(["50%", "10%", "25%", "25%"]);
    expect([...document.querySelectorAll("[data-region]")].map((e) => (e as HTMLElement).tabIndex)).toEqual([0, -1, -1]);
    a.focus();
    await fireEvent.click(a);
    expect(onaction).toHaveBeenCalledOnce();
    await press("ArrowRight");
    expect(document.activeElement).toBe(b);
    expect(b.tabIndex).toBe(0);
    await fireEvent.click(b);
    expect(onaction).toHaveBeenCalledOnce();
    await press("End");
    expect(document.activeElement).toBe(screen.getByRole("button", {name: "Region c"}));
    await press("ArrowDown");
    await press("Home");
    expect(document.activeElement).toBe(a);
  });

  it("leaves the regions out that nobody can run", () => {
    render(Panel, {model: model([region("a", 0, opens("a"))])});
    expect(screen.queryByRole("link")).toBeNull();
  });
});

describe("sizes", () => {
  const p = (size: Picture["size"], width: number, height: number) => ({size, width, height}) as Picture;
  it("are its own, no higher than the size says, and no smaller than can be read", () => {
    expect([p("m", 300, 200), p("m", 300, 480), p("l", 300, 480), p("l", 900, 960), p("full", 90, 45), p("full", 90, 360)].map((x) => [widest(x), narrowest(x)])).toEqual([
      [300, 200],
      [150, 150],
      [300, 200],
      [450, 450],
      [4000, 60],
      [500, 60],
    ]);
  });
  it("takes a colour as it is", () => {
    expect(decodeURIComponent(source("<svg x>", "$&"))).toBe('data:image/svg+xml,<svg color="$&" x>');
  });
});
