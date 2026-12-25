import {hasUnsavedEdits} from "@klados/ui";
import {cleanup, fireEvent, render, screen, waitFor, within} from "@testing-library/svelte";
import {tick} from "svelte";
import {afterEach, describe, expect, it, vi} from "vitest";
import {Panel} from "../..";
import type {BlockForm, Input, PanelModel} from "../../model";
import {INPUT_FIXTURES} from "../fixtures";
import Form from "../Form.svelte";
import type {FormHost, FormSubmit, FormUpdate} from "../host";
import {StaticSource} from "../pick-source.svelte";

const input = (id: string, type: string, more: Record<string, unknown> = {}): Input =>
  ({t: "input", k: `f:${id}`, id, type, label: id, ...more}) as Input;
const form = (inputs: Input[], more: Partial<BlockForm> = {}): BlockForm => ({
  t: "form",
  k: "0",
  id: "f",
  inputs,
  submit: {t: "action", k: "0:submit:go", id: "go", label: "Go", kind: "apply", mutates: true},
  ...more,
});
const sources = {
  namespaces: () => ["shop", "web"],
  objects: () =>
    new StaticSource(() => [
      {key: "shop/a", label: "a", description: "shop"},
      {key: "shop/b", label: "b", description: "shop"},
    ]),
};
const field = (id: string) => document.querySelector(`form [data-field="${id}"]`) as HTMLElement;
const control = (id: string) => field(id).querySelector("input, textarea, button[role]") as HTMLInputElement;
const described = (el: Element) =>
  (el.getAttribute("aria-describedby") ?? "")
    .split(" ")
    .map((i) => document.getElementById(i)?.textContent?.trim())
    .filter(Boolean);

afterEach(cleanup);

describe("every input", () => {
  it("draws every fixture with its label tied to a control", () => {
    render(Form, {block: form(INPUT_FIXTURES.map((f) => f.input)), sources});
    for (const f of INPUT_FIXTURES) {
      const el = field(f.id);
      expect(el, f.id).toBeTruthy();
      expect(within(el).getAllByText(f.input.label, {exact: false}).length, f.id).toBeGreaterThan(0);
      const type = f.input.type as string;
      if (f.input.state || type === "slider" || type === "code") {
        continue;
      }
      expect(within(el).getAllByLabelText(new RegExp(f.input.label)).length, f.id).toBeGreaterThan(0);
    }
  });

  it("draws an unknown type as a visible placeholder and submits its value unchanged", async () => {
    const submit = vi.fn(async (_: FormSubmit) => undefined);
    render(Form, {block: form([input("weight", "slider", {value: 40})]), host: {submit}});
    expect(field("weight").textContent).toContain("cannot show this input (“slider”)");
    await fireEvent.click(screen.getByRole("button", {name: "Go"}));
    expect(submit.mock.calls[0]?.[0].values).toEqual({weight: 40});
  });

  it("a disabled input keeps its place in the tab order, says why and takes no change", async () => {
    const send = vi.fn();
    const off = {disabled: true, disabledReason: "Not now."};
    render(Form, {
      block: form([
        input("a", "text", {value: "v", ...off}),
        input("t", "toggle", {value: true, ...off}),
        input("c", "toggle", {style: "checkbox", ...off}),
        input("s", "select", {options: [{value: "x"}], ...off}),
        input("r", "select", {style: "radio", options: [{value: "x"}, {value: "y"}], ...off}),
        input("k", "keyValue", {value: {a: "b"}, ...off}),
      ]),
      host: {send},
    });
    for (const id of ["a", "t", "c", "s", "r", "k"]) {
      const el = control(id);
      expect(el.getAttribute("aria-disabled"), id).toBe("true");
      expect(el.disabled, id).toBe(false);
      expect(field(id).textContent).toContain("Not now.");
      await fireEvent.click(el);
    }
    expect(described(control("a"))).toEqual(["Not now."]);
    expect(control("a").readOnly).toBe(true);
    expect(control("c").checked).toBe(false);
    expect(document.querySelector("[role=listbox]")).toBeNull();
    expect(send).not.toHaveBeenCalled();
  });

  it("shows help, and an error only once the user has left the field", async () => {
    render(Form, {block: form([input("a", "text", {help: "A name.", format: "dns1123Label"})])});
    const a = control("a");
    await fireEvent.input(a, {target: {value: "Bad"}});
    expect(a.getAttribute("aria-invalid")).toBeNull();
    await fireEvent.focusOut(a);
    expect(a.getAttribute("aria-invalid")).toBe("true");
    expect(described(a)).toEqual([expect.stringContaining("lowercase"), "A name."]);
    await fireEvent.input(a, {target: {value: "good"}});
    expect(a.getAttribute("aria-invalid")).toBeNull();
  });
});

describe("the form", () => {
  it("does not touch what the user typed, the caret or the focus when a new model comes", async () => {
    const r = render(Form, {block: form([input("a", "text", {value: "one"}), input("b", "text")])});
    const a = control("a");
    a.focus();
    await fireEvent.input(a, {target: {value: "typed"}});
    a.setSelectionRange(2, 2);
    await r.rerender({
      block: form([input("new", "text"), input("a", "text", {value: "two", label: "A"}), input("b", "text", {value: "x"})]),
    });
    expect(control("a")).toBe(a);
    expect(a.value).toBe("typed");
    expect(a.selectionStart).toBe(2);
    expect(document.activeElement).toBe(a);
    expect(control("b").value).toBe("");
  });

  it("refuses to submit what the browser can tell is wrong: focuses it and says so", async () => {
    const submit = vi.fn(async () => undefined);
    render(Form, {
      block: form([input("a", "text"), input("b", "text", {required: true}), input("n", "number", {required: true})]),
      host: {submit},
    });
    await fireEvent.click(screen.getByRole("button", {name: "Go"}));
    await waitFor(() =>
      expect(screen.getByRole("alert").textContent).toBe("2 fields need attention. b: This field is required. n: This field is required."),
    );
    expect(document.activeElement).toBe(control("b"));
    expect(submit).not.toHaveBeenCalled();
  });

  it("submits the shown values once, and maps a refusal to its field", async () => {
    let answer: (r: {message?: string; fieldErrors?: Record<string, string>} | undefined) => void = () => undefined;
    const submit = vi.fn(
      (_: FormSubmit) => new Promise<{message?: string; fieldErrors?: Record<string, string>} | undefined>((r) => (answer = r)),
    );
    render(Form, {block: form([input("a", "text", {value: "v"})]), host: {submit}});
    const button = screen.getByRole("button", {name: "Go"});
    await fireEvent.click(button);
    await fireEvent.click(button);
    expect(submit).toHaveBeenCalledTimes(1);
    expect(submit.mock.calls[0]?.[0]).toMatchObject({form: "f", action: {id: "go"}, values: {a: "v"}});
    expect(button.textContent?.trim()).toBe("Working…");
    answer({message: "Refused.", fieldErrors: {a: "Taken."}});
    await waitFor(() => expect(field("a").textContent).toContain("Taken."));
    expect(document.querySelector("[data-form-errors]")?.textContent).toBe("Refused.");
    expect(document.activeElement).toBe(control("a"));
    expect(button.textContent?.trim()).toBe("Go");
  });

  it("a read-only form shows the reason once, disables its inputs and does not submit", async () => {
    const submit = vi.fn(async () => undefined);
    render(Form, {
      block: form([input("a", "text"), input("b", "toggle")], {readOnly: {reason: "Read-only mode is on for prod"}}),
      host: {submit},
    });
    expect(screen.getByRole("note").textContent).toBe("Read-only mode is on for prod");
    expect(control("b").getAttribute("aria-disabled")).toBe("true");
    expect(described(control("a"))).toEqual(["Read-only mode is on for prod"]);
    const button = screen.getByRole("button", {name: "Go"});
    expect(button.getAttribute("aria-disabled")).toBe("true");
    await fireEvent.click(button);
    expect(submit).not.toHaveBeenCalled();
  });

  it("a live form has no submit button and sends its values", async () => {
    const sent: FormUpdate[] = [];
    render(Form, {block: form([input("warnings", "toggle")], {live: true, submit: undefined}), host: {send: (u) => sent.push(u)}});
    expect(screen.queryByRole("button", {name: "Go"})).toBeNull();
    await fireEvent.click(control("warnings"));
    expect(sent).toEqual([{form: "f", rev: 1, values: {warnings: true}}]);
  });

  it("sends the values again when the panel was reopened, until it is gone", async () => {
    let resend: (() => void) | undefined;
    const host: FormHost = {
      send: vi.fn(),
      onreopen: (r) => {
        resend = r;
        return () => {
          resend = undefined;
        };
      },
    };
    const r = render(Form, {block: form([input("t", "toggle")]), host});
    await fireEvent.click(control("t"));
    resend?.();
    expect(host.send).toHaveBeenLastCalledWith({form: "f", rev: 2, values: {t: true}});
    r.unmount();
    expect(resend).toBeUndefined();
  });

  it("puts the focus where a hidden field was", async () => {
    const r = render(Form, {block: form([input("a", "text"), input("b", "text"), input("c", "text")])});
    control("b").focus();
    await r.rerender({block: form([input("a", "text"), input("c", "text")])});
    await tick();
    expect(document.activeElement).toBe(field("c"));
  });
});

describe("a sensitive input", () => {
  const secret = "correct horse";

  it("is masked, can be looked at, and hides again", async () => {
    vi.useFakeTimers({toFake: ["setTimeout", "clearTimeout"]});
    render(Form, {block: form([input("token", "text", {sensitive: true})])});
    const el = control("token");
    expect(el.type).toBe("password");
    expect(el.autocomplete).toBe("new-password");
    await fireEvent.input(el, {target: {value: secret}});
    await fireEvent.click(screen.getByRole("button", {name: "Show token"}));
    expect(el.type).toBe("text");
    expect(el.value).toBe(secret);
    vi.advanceTimersByTime(60_000);
    await tick();
    expect(el.type).toBe("password");
    vi.useRealTimers();
  });

  it("masks every type that holds text", () => {
    const types = ["textarea", "number", "quantity", "duration", "keyValue", "stringList"] as const;
    const values = {textarea: "s", number: 1, quantity: "1Gi", duration: "1h", keyValue: {k: "s"}, stringList: ["s"]};
    render(Form, {block: form(types.map((t) => input(t, t, {sensitive: true, value: values[t]})))});
    for (const t of types) {
      const el = t === "keyValue" ? (within(field(t)).getByLabelText("Value 1") as HTMLInputElement) : control(t);
      expect(el.type === "password" || el.className.includes("text-security"), t).toBe(true);
    }
  });

  it("leaves nothing behind: no name for a form submit, no text in the page, no storage, no console, no URL", async () => {
    const logs = (["log", "warn", "error", "debug", "info"] as const).map((m) => vi.spyOn(console, m));
    const submit = vi.fn(async () => {
      throw new Error("Refused.");
    });
    const r = render(Form, {
      block: form([input("token", "text", {sensitive: true, format: "dns1123Label"}), input("ok", "text", {sensitive: true})]),
      host: {submit},
    });
    for (const id of ["token", "ok"]) {
      await fireEvent.input(control(id), {target: {value: secret}});
      expect(control(id).name).toBe("");
    }
    await fireEvent.click(screen.getByRole("button", {name: "Go"}));
    await waitFor(() => expect(field("token").textContent).toContain("Use lowercase"));
    await fireEvent.input(control("token"), {target: {value: "fine"}});
    await fireEvent.click(screen.getByRole("button", {name: "Go"}));
    await waitFor(() => expect(document.querySelector("[data-form-errors]")?.textContent).toBe("Refused."));
    expect(document.body.innerHTML).not.toContain(secret);
    r.unmount();
    expect(document.documentElement.outerHTML).not.toContain(secret);
    expect(location.href).not.toContain("horse");
    expect(JSON.stringify([{...localStorage}, {...sessionStorage}])).not.toContain(secret);
    expect(JSON.stringify(logs.map((l) => l.mock.calls))).not.toContain(secret);
    for (const l of logs) {
      l.mockRestore();
    }
  });
});

describe("the menu", () => {
  const options = Array.from({length: 2000}, (_, i) => ({value: `v${i}`, label: `Option ${i}`}));
  const open = async (id: string) => {
    const button = control(id);
    button.focus();
    await fireEvent.keyDown(button, {key: "ArrowDown"});
    return (await screen.findByRole("combobox", {name: `Search ${id}`})) as HTMLInputElement;
  };
  const active = (search: HTMLInputElement) =>
    document.getElementById(search.getAttribute("aria-activedescendant") ?? "")?.textContent?.trim();

  it("draws only the rows on screen of 2,000, opens on the choice and is keyboard complete", async () => {
    render(Form, {block: form([input("s", "select", {options, value: "v1500"})])});
    const search = await open("s");
    expect(document.querySelectorAll("[role=option]").length).toBeLessThan(30);
    expect(active(search)).toBe("Option 1500");
    await fireEvent.keyDown(search, {key: "ArrowDown"});
    expect(active(search)).toBe("Option 1501");
    await fireEvent.keyDown(search, {key: "Home"});
    expect(active(search)).toBe("Option 0");
    await fireEvent.keyDown(search, {key: "ArrowUp"});
    expect(active(search)).toBe("Option 1999");
    await fireEvent.input(search, {target: {value: "1234"}});
    await waitFor(() => expect(active(search)).toBe("Option 1234"));
    await fireEvent.keyDown(search, {key: "Enter"});
    expect(control("s").textContent?.trim()).toBe("Option 1234");
    await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
    expect(document.activeElement).toBe(control("s"));
  });

  it("stays open, on its row, when new options come; and a disabled one takes no pick", async () => {
    const r = render(Form, {block: form([input("s", "select", {options: options.slice(0, 5)})])});
    const search = await open("s");
    await fireEvent.keyDown(search, {key: "ArrowDown"});
    await r.rerender({block: form([input("s", "select", {options: [{value: "new", label: "New"}, ...options.slice(0, 5)]})])});
    expect(screen.getByRole("listbox")).toBeTruthy();
    expect(document.activeElement).toBe(search);
    expect(active(search)).toBe("Option 1");
    await r.rerender({block: form([input("s", "select", {state: "pending", disabled: true})])});
    expect(screen.getByRole("listbox")).toBeTruthy();
    await fireEvent.keyDown(search, {key: "Enter"});
    expect(control("s").textContent?.trim()).toBe("Choose…");
  });

  it("ticks several without closing; Delete clears", async () => {
    render(Form, {block: form([input("m", "multiSelect", {options: options.slice(0, 5), value: ["v3"]})])});
    const search = await open("m");
    expect(active(search)).toBe("Option 3");
    await fireEvent.keyDown(search, {key: "ArrowDown"});
    await fireEvent.keyDown(search, {key: "Enter"});
    expect(control("m").textContent?.trim()).toBe("Option 3, Option 0");
    expect(screen.getAllByRole("option", {selected: true})).toHaveLength(2);
    await fireEvent.keyDown(control("m"), {key: "Delete"});
    expect(control("m").textContent?.trim()).toBe("Choose…");
  });

  it("takes a typed value only where one is allowed", async () => {
    const r = render(Form, {block: form([input("s", "select", {options: options.slice(0, 2), allowCustom: true})])});
    let search = await open("s");
    await fireEvent.input(search, {target: {value: "mine"}});
    await waitFor(() => expect(active(search)).toBe("Use “mine”"));
    await fireEvent.keyDown(search, {key: "Enter"});
    expect(control("s").textContent?.trim()).toBe("mine");
    expect(field("s").querySelector("[data-input-error]")).toBeNull();
    r.unmount();
    render(Form, {block: form([input("ns", "namespacePicker")]), sources: {namespaces: () => undefined}});
    search = await open("ns");
    await fireEvent.input(search, {target: {value: "secret-ns"}});
    await waitFor(() => expect(active(search)).toBe("Use “secret-ns”"));
  });

  it("picks an object as a ref, and closes its view with the menu", async () => {
    const submit = vi.fn(async (_: FormSubmit) => undefined);
    const close = vi.fn();
    const objects = vi.fn(() => Object.assign(sources.objects(), {close}));
    render(Form, {
      block: form([input("o", "resourcePicker", {gvr: "core.v1.pods", view: {gvr: "core.v1.pods"}})]),
      host: {submit},
      sources: {objects},
    });
    expect(objects).not.toHaveBeenCalled();
    const search = await open("o");
    await fireEvent.keyDown(search, {key: "ArrowDown"});
    await fireEvent.keyDown(search, {key: "Enter"});
    expect(close).toHaveBeenCalled();
    await fireEvent.click(screen.getByRole("button", {name: "Go"}));
    expect(submit.mock.calls[0]?.[0].values).toEqual({o: {gvr: "core.v1.pods", namespace: "shop", name: "b"}});
  });
});

describe("rows", () => {
  it("adds with Enter, keeps the focus near a removed row, and stops at the limit", async () => {
    render(Form, {block: form([input("k", "keyValue", {value: {a: "1", b: "2"}, maxEntries: 3})])});
    const f = within(field("k"));
    await fireEvent.keyDown(f.getByLabelText("Value 2"), {key: "Enter"});
    await waitFor(() => expect(document.activeElement).toBe(f.getByLabelText("Key 3")));
    expect(f.getByRole("button", {name: "Add entry to k"}).getAttribute("aria-disabled")).toBe("true");
    await fireEvent.click(f.getByRole("button", {name: "Remove a"}));
    await waitFor(() => expect(document.activeElement).toBe(f.getByRole("button", {name: "Remove b"})));
  });

  it("splits pasted lines into rows", async () => {
    const submit = vi.fn(async (_: FormSubmit) => undefined);
    render(Form, {block: form([input("k", "keyValue"), input("l", "stringList")]), host: {submit}});
    const paste = (el: Element, text: string) => fireEvent.paste(el, {clipboardData: {getData: () => text}});
    await fireEvent.click(screen.getByRole("button", {name: "Add entry to k"}));
    await paste(screen.getByLabelText("Key 1"), "a=1\napp.kubernetes.io/name: x=y\r\n\n");
    await fireEvent.click(screen.getByRole("button", {name: "Add item to l"}));
    await paste(screen.getByLabelText("l 1"), " one \ntwo\n");
    await fireEvent.click(screen.getByRole("button", {name: "Go"}));
    expect(submit.mock.calls[0]?.[0].values).toEqual({k: {a: "1", "app.kubernetes.io/name": "x=y"}, l: ["one", "two"]});
  });
});

describe("numbers and quantities", () => {
  it("steps with the arrow keys inside the bounds", async () => {
    render(Form, {
      block: form([input("n", "number", {min: 0, max: 1, step: 0.1, integer: false, value: 0.7}), input("e", "number", {min: 2})]),
    });
    const n = control("n");
    for (const v of ["0.8", "0.9", "1", "1"]) {
      await fireEvent.keyDown(n, {key: "ArrowUp"});
      expect(n.value).toBe(v);
    }
    await fireEvent.keyDown(control("e"), {key: "ArrowUp"});
    expect(control("e").value).toBe("2");
  });

  it("moves a typed unit to the select when the user leaves, not before", async () => {
    render(Form, {block: form([input("q", "quantity", {unit: "bytes", value: "1Mi"})])});
    const n = control("q");
    const unit = within(field("q")).getByLabelText("Unit of q") as HTMLSelectElement;
    await fireEvent.input(n, {target: {value: "2Gi"}});
    expect([n.value, unit.value]).toEqual(["2Gi", "Mi"]);
    await fireEvent.blur(n);
    expect([n.value, unit.value]).toEqual(["2", "Gi"]);
  });
});

describe("what was typed into a form of a panel", () => {
  const panel = (block: unknown) => ({model: {v: "ui-model/1", blocks: [block]} as unknown as PanelModel});
  const good = form([input("Name", "text"), input("Count", "number"), input("Zone", "text")]);
  const box = (name: string) => screen.queryByLabelText(name, {selector: "input"}) as HTMLInputElement | null;
  const type = (name: string, value: string) => fireEvent.input(box(name) as HTMLInputElement, {target: {value}});
  const copy = () => screen.queryByRole("button", {name: "Copy what you typed"});
  afterEach(async () => {
    cleanup();
    await new Promise((r) => setTimeout(r)); // what was typed there is forgotten a moment later
  });

  it("stays while the form has a state of its own", async () => {
    const r = render(Panel, panel(good));
    await type("Name", "web");
    for (const state of ["pending", "error", "unavailable"]) {
      await r.rerender(panel({t: "form", k: "0", state, error: "no such field"}));
      expect(box("Name")?.value).toBe("web");
    }
    expect(screen.getByText("no such field")).toBeTruthy();
    await r.rerender(panel({...good}));
    expect(box("Name")?.value).toBe("web");
    expect(screen.queryByText("no such field")).toBeNull();
  });

  it("can be copied while the form is broken, and is in the next one, once", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", {...navigator, clipboard: {writeText}});
    const breaks = () => panel({...good, inputs: 5});
    const r = render(Panel, panel(good));
    await type("Name", "web");
    await type("Count", "3x");
    await r.rerender(breaks());
    expect(box("Name")).toBeNull();
    expect(hasUnsavedEdits(document.body)).toBe(true);
    await fireEvent.click(copy() as HTMLElement);
    expect(writeText).toHaveBeenCalledWith("Name: web\nCount: 3x");
    await screen.findByRole("button", {name: "Copied"});

    await r.rerender(panel({...good}));
    expect([box("Name")?.value, box("Count")?.value, box("Zone")?.value]).toEqual(["web", "3x", ""]);

    // Now it may be what it breaks with: the user says when it goes.
    await r.rerender(breaks());
    expect(copy()).toBeTruthy();
    await r.rerender(panel({...good}));
    expect(box("Name")).toBeNull();
    const ask = vi.spyOn(window, "confirm").mockReturnValue(true);
    await fireEvent.click(screen.getByRole("button", {name: "Open it again"}));
    expect(ask).toHaveBeenCalledOnce();
    expect(box("Name")?.value).toBe("");

    // There is nothing to copy where nothing was typed.
    await r.rerender(breaks());
    expect(copy()).toBeNull();
    await r.rerender(panel({...good}));
    expect(box("Name")).toBeTruthy();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("can still be copied when the next one breaks as well, while it is made", async () => {
    const breaks = () => panel({...good, inputs: 5});
    const r = render(Panel, panel(good));
    await type("Name", "web");
    for (let i = 0; i < 3; i++) {
      await r.rerender(breaks());
      expect(screen.getAllByRole("button", {name: "Copy what you typed"})).toHaveLength(1);
    }
    expect(hasUnsavedEdits(document.body)).toBe(true);
  });
});
