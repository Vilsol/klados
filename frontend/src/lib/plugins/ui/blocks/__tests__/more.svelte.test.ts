import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import {tick} from "svelte";
import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import type {ActionHost} from "../../actions/host";
import {Panel} from "../../index";
import type {Block, BlockCode, PanelModel} from "../../model";

const panel = (...blocks: Block[]): PanelModel => ({model: "model/1.0", slot: "detailTab", template: "t", blocks});

describe("a list with more", () => {
  const list = (n: number, total: number, next?: number): Block => ({
    t: "repeat",
    k: "0",
    total,
    items: Array.from({length: n}, (_, i) => ({k: String(i), blocks: [{t: "text", k: `0[${i}].0`, text: `entry ${i}`}]})),
    ...(total > n ? {more: total - n} : {}),
    ...(next ? {next} : {}),
  });

  it("asks for as many as the model says, once, and keeps the entries and the focus", async () => {
    const onselecttab = vi.fn();
    const {rerender} = render(Panel, {model: panel(list(2, 5, 4)), onselecttab});
    const first = screen.getByText("entry 0");
    const more = screen.getByRole("button", {name: "Show 2 more"});
    more.focus();
    await fireEvent.click(more);
    await fireEvent.click(more);
    expect(onselecttab.mock.calls).toEqual([["0", "4"]]);
    expect(more.getAttribute("aria-busy")).toBe("true");

    await rerender({model: panel(list(4, 5, 5)), onselecttab});
    expect(screen.getByText("entry 0")).toBe(first);
    expect(more.getAttribute("aria-busy")).toBeNull();
    expect(document.activeElement).toBe(more);
    await fireEvent.click(screen.getByRole("button", {name: "Show 1 more"}));

    await rerender({model: panel(list(5, 5)), onselecttab});
    await tick();
    expect(document.activeElement?.textContent).toBe("All 5 are shown");
  });

  it("only says how many there are where nobody can ask, or no more fit", () => {
    render(Panel, {model: panel(list(2, 5, 4))});
    render(Panel, {model: panel(list(2, 5)), onselecttab: vi.fn()});
    expect(screen.getAllByText("3 more not shown")).toHaveLength(2);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("shows more chips and labels", async () => {
    const onselecttab = vi.fn();
    const chips = {t: "chips" as const, k: "0.0", items: [{text: "a"}], more: 4, next: 5};
    render(Panel, {model: panel({t: "fields", k: "0", items: [{label: "Chips", value: chips}]}), onselecttab});
    await fireEvent.click(screen.getByRole("button", {name: "Show 4 more"}));
    expect(onselecttab).toHaveBeenCalledWith("0.0", "5");
  });
});

describe("a long text", () => {
  const long: BlockCode = {t: "code", k: "c", title: "app.log", text: "one\ntwo\n", language: "log", maxLines: 2, truncated: true, size: 1 << 20, lines: 4000, sum: "x1"};
  const host = (text: ActionHost["text"]) => ({shown: () => undefined, run: vi.fn(), text}) as ActionHost;
  let onscreen: (seen: boolean) => void;

  beforeEach(() => {
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        constructor(fn: (entries: {isIntersecting: boolean}[]) => void) {
          onscreen = (isIntersecting) => fn([{isIntersecting}]);
        }
        observe() {}
        disconnect() {}
      },
    );
  });
  afterEach(() => vi.unstubAllGlobals());

  it("shows its beginning, size and language, and all of it when asked", async () => {
    const text = vi.fn(async () => "one\ntwo\nthree\nfour");
    const {container, rerender} = render(Panel, {model: panel(long), actionHost: host(text)});
    expect(screen.getByText("1 MiB")).toBeTruthy();
    expect(screen.getByText("log")).toBeTruthy();
    expect(text).not.toHaveBeenCalled();
    await fireEvent.click(screen.getByRole("button", {name: "Show all 4000 lines"}));
    await waitFor(() => expect(container.querySelector("code")?.textContent).toBe("one\ntwo\nthree\nfour\n"));

    // Another text is read again; until then the last one stays.
    let come: (s: string) => void = () => undefined;
    text.mockImplementation(() => new Promise((ok) => (come = ok)));
    await rerender({model: panel({...long, sum: "x2"}), actionHost: host(text)});
    expect(container.querySelector("code")?.textContent).toContain("four");
    come("one\ntwo\nfive");
    await waitFor(() => expect(container.querySelector("code")?.textContent).toBe("one\ntwo\nfive\n"));
    expect(text).toHaveBeenCalledTimes(2);
    await fireEvent.click(screen.getByRole("button", {name: "Show the first 2 lines"}));
    expect(container.querySelector("code")?.textContent).toBe("one\ntwo\n");
  });

  it("copies all of it, not what is shown", async () => {
    const oncopy = vi.fn(async () => undefined);
    render(Panel, {model: panel(long), actionHost: host(async () => "the whole text"), oncopy});
    await fireEvent.click(screen.getByRole("button", {name: "Copy app.log"}));
    await waitFor(() => expect(oncopy).toHaveBeenCalledWith("the whole text"));
  });

  it("copies nothing when it cannot be read", async () => {
    const oncopy = vi.fn(async () => undefined);
    render(Panel, {model: panel(long), actionHost: host(async () => Promise.reject(new Error("out of date"))), oncopy});
    await fireEvent.click(screen.getByRole("button", {name: "Copy app.log"}));
    expect(await screen.findByText("It could not be copied: out of date")).toBeTruthy();
    expect(oncopy).not.toHaveBeenCalled();
  });

  it("is read when it comes into view, if the model has none of it", async () => {
    const text = vi.fn(async () => "one\ntwo\nthree");
    const {container} = render(Panel, {model: panel({...long, text: undefined}), actionHost: host(text)});
    await tick();
    expect(text).not.toHaveBeenCalled();
    onscreen(true);
    await waitFor(() => expect(container.querySelector("code")?.textContent).toBe("one\ntwo\n"));
  });

  it("is cut in a long line, too", () => {
    const {container} = render(Panel, {model: panel({t: "code", k: "c", text: "x".repeat(100_000)})});
    expect(container.querySelector("code")?.textContent?.length).toBeLessThan(20_000);
    expect(screen.getByRole("button", {name: "Show all 97.7 KiB"})).toBeTruthy();
  });
});
