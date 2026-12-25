import {fireEvent, screen, waitFor, within} from "@testing-library/svelte";
import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {FakeScheduler, type FakeSession, FakeServer, tick} from "$lib/realtime/__tests__/fake";
import {RealtimeClient} from "$lib/realtime/client";
import {notificationStore} from "$lib/stores/notification.svelte";
import {ErrorCode, PanelStatus, SubKind} from "../../../../gen/klados/v1/realtime_pb";
import type {TemplateEntry} from "../../template-entry";
import type {Dialog, Input, PanelModel} from "../../ui/model";

const {RunAction} = vi.hoisted(() => ({RunAction: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", async (original) => ({
  ...(await original<Record<string, unknown>>()),
  RunAction,
  ListPlugins: vi.fn().mockResolvedValue([]),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  GetResource: vi.fn(),
  ListResources: vi.fn(),
  GetResourceRaw: vi.fn(),
}));

import {openDialog} from "../open-dialog";

const entry: TemplateEntry = {key: "template:p/objectAction/scale", plugin: "p", slot: "objectAction", id: "scale", gvr: "core.v1.nodes", label: "Scale", order: 100, depends: false};
const answer = (over: object) => ({status: "ok", refusal: "", message: "", confirmation: null, perform: null, success: null, undoSeconds: 0, fieldErrors: {}, ...over});
const text = (id: string, over: object = {}) => ({t: "input", k: `i:${id}`, id, type: "text", label: id, value: "", ...over}) as unknown as Input;
const submit = {t: "action", k: "dialog:d:submit:go", id: "go", label: "Go", kind: "patch", mutates: true} as const;
const simple = (over: Partial<Dialog> = {}): Dialog => ({t: "dialog", k: "dialog:d", title: "Scale n1", inputs: [text("name")], inputRev: 0, submit, submitLabel: "Scale", cancelLabel: "Cancel", ...over});
const flow = (values: Record<string, object> = {}, over: Partial<Dialog> = {}): Dialog =>
  simple({
    inputs: undefined,
    steps: [
      {id: "a", title: "First", inputs: [text("name", {required: true, ...values.name})]},
      {id: "b", title: "Second", inputs: [text("zone", values.zone)]},
      {id: "c", title: "Summary", inputs: [], blocks: [{t: "text", k: "c.0", text: "All is ready"}]},
    ],
    ...over,
  });

// Loaded here, where no test or hook has to be done in time.
await import("../PluginDialog.svelte");

let client: RealtimeClient;
let session: FakeSession;
let revision = 0n;

beforeEach(async () => {
  const server = new FakeServer();
  client = new RealtimeClient({transport: server.transport, scheduler: new FakeScheduler(), random: () => 1});
  client.start();
  session = await server.session(0);
  session.welcome(45, ["panels", "panel_input", "model/1.0"]);
  await tick();
  RunAction.mockReset();
  notificationStore.notifications = [];
});

afterEach(async () => {
  // One dialog is open at a time, also across tests.
  await waitFor(async () => {
    const discard = screen.queryByRole("button", {name: "Discard"});
    if (discard) {
      await user.click(discard);
    } else if (dialog()) {
      await fireEvent.keyDown(document.body, {key: "Escape"});
    }
    expect(dialog()).toBeNull();
  });
  client.close();
});

const dialog = () => document.querySelector<HTMLElement>("[data-plugin-dialog]");
const opened = () => session.of("openPanel").at(-1);
const inputs = () => session.of("updatePanelInput").map((m) => JSON.parse(new TextDecoder().decode(m.valuesJson)));

async function open(over: object = {}): Promise<void> {
  const before = session.of("openPanel").length;
  await openDialog({entry, id: "d", params: {n: 1}, at: {context: "k1", gvr: "core.v1.nodes", namespace: "", name: "n1"}, uid: "u1", client, label: "Scale…", ...over});
  await waitFor(() => expect(session.of("openPanel").length).toBe(before + 1));
}

async function say(model: Dialog | null, {uid = "u1", status = PanelStatus.LIVE, message = ""} = {}): Promise<void> {
  const body: PanelModel = {model: "model/1.0", slot: "objectAction", template: "scale#d", dialog: model ?? undefined};
  revision++;
  session.send({
    case: "panelState",
    value: {panelId: opened()?.panelId ?? 0, revision, status, message, targetUid: uid, modelJson: model ? new TextEncoder().encode(JSON.stringify(body)) : new Uint8Array()},
  });
  await tick();
}

// What userEvent would do, which the app does not depend on.
const user = {
  type: async (el: HTMLElement, typed: string) => {
    const keys = typed.replace("{Enter}", "");
    el.focus();
    if (keys) {
      await fireEvent.input(el, {target: {value: (el as HTMLInputElement).value + keys}});
    }
    if (typed.endsWith("{Enter}")) {
      await user.press("Enter");
    }
  },
  press: async (key: string, init: KeyboardEventInit = {}) => {
    const el = document.activeElement as HTMLElement;
    if ((await fireEvent.keyDown(el, {key, ...init})) && key === "Enter") {
      if (el instanceof HTMLInputElement) {
        el.form?.requestSubmit();
      } else {
        await fireEvent.click(el);
      }
    }
    await tick();
  },
  click: async (el: HTMLElement) => {
    await fireEvent.click(el);
    await tick();
  },
};

const button = (name: string) => within(dialog() as HTMLElement).getByRole("button", {name});
/** The name field has that description. */
const described = (description: RegExp) => within(dialog() as HTMLElement).getByRole("textbox", {name: /name/, description});
const valueOf = (el: HTMLElement) => (el as HTMLInputElement).value;
const box = (name: string) => within(dialog() as HTMLElement).getByRole("textbox", {name: new RegExp(name)});

describe("a template's dialog", () => {
  it("is a panel of its own with its params, says that it loads, and takes the focus to its first input", async () => {
    await open();
    expect(opened()).toMatchObject({plugin: "p", slot: "objectAction", templateId: "scale#d", target: {name: "n1"}});
    expect(JSON.parse(new TextDecoder().decode(opened()?.paramsJson))).toEqual({n: 1});
    expect(screen.getByRole("dialog", {name: "Scale…"}).contains(screen.getByRole("status", {name: "Loading"}))).toBe(true);
    await say(simple());
    expect(screen.getByRole("dialog", {name: "Scale n1"})).toBeTruthy();
    await waitFor(() => expect(document.activeElement).toBe(box("name")));
    await user.press("Escape");
    await waitFor(() => expect(dialog()).toBeNull());
    expect(session.of("closePanel").map((m) => m.panelId)).toContain(opened()?.panelId);
  });

  it("asks before what was typed is lost, and only then", async () => {
    await open();
    await say(simple());
    await user.type(box("name"), "x");
    await user.press("Escape");
    const question = await screen.findByRole("alertdialog", {name: "Discard changes?"});
    await waitFor(() => expect(document.activeElement).toBe(within(question).getByRole("button", {name: "Keep editing"})));
    await user.press("Escape");
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(valueOf(box("name"))).toBe("x");
    await user.click(button("Cancel"));
    await user.click(await screen.findByRole("button", {name: "Discard"}));
    await waitFor(() => expect(dialog()).toBeNull());
  });

  it("that breaks has what was typed, to copy it and when it is opened again", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", {...navigator, clipboard: {writeText}});
    vi.stubGlobal("failsOnPurpose", true);
    const ask = vi.spyOn(window, "confirm");
    await open();
    await say(simple());
    await user.type(box("name"), "x");
    await say(simple({inputs: 5 as unknown as Input[]}));
    await user.click(await screen.findByRole("button", {name: "Copy what you typed"}));
    expect(writeText).toHaveBeenCalledWith("name: x");
    await say(simple());
    await user.click(button("Open it again"));
    await waitFor(() => expect((box("name") as HTMLInputElement).value).toBe("x"));
    expect(ask).not.toHaveBeenCalled();
    vi.unstubAllGlobals();
  });

  it("is the only one: another takes its place, unless the user keeps it", async () => {
    await open();
    await say(simple());
    await user.type(box("name"), "x");
    void openDialog({entry, id: "e", at: {context: "k1", gvr: "core.v1.nodes", namespace: "", name: "n1"}, client, label: "Other"});
    await user.click(await screen.findByRole("button", {name: "Keep editing"}));
    expect(dialog()?.dataset.pluginDialog).toMatch(/#d$/);
    void openDialog({entry, id: "e", at: {context: "k1", gvr: "core.v1.nodes", namespace: "", name: "n1"}, client, label: "Other"});
    await user.click(await screen.findByRole("button", {name: "Discard"}));
    await waitFor(() => expect(dialog()?.dataset.pluginDialog).toMatch(/#e$/));
    expect(document.querySelectorAll("[data-plugin-dialog]")).toHaveLength(1);
  });

  it("submits what was typed for the object it was opened for, and closes when it is done", async () => {
    RunAction.mockResolvedValue(answer({success: {toast: "Changed n1 (nodes)"}}));
    await open();
    await say(simple());
    await user.type(box("name"), "x{Enter}");
    await waitFor(() => expect(dialog()).toBeNull());
    expect(RunAction).toHaveBeenCalledTimes(1);
    expect(RunAction.mock.calls[0][0]).toMatchObject({action: submit.k, input: {name: "x"}, panel: {templateId: "scale#d", targetUid: "u1", revision}});
    expect(notificationStore.notifications.map((n) => n.message)).toEqual(["Changed n1 (nodes)"]);
  });

  it("stays when the template says so, shows the result, and has nothing to lose then", async () => {
    RunAction.mockResolvedValue(answer({success: {toast: "Changed n1 (nodes)", stay: true}}));
    await open();
    await say(simple());
    await user.type(box("name"), "x{Enter}");
    expect((await within(dialog() as HTMLElement).findByRole("status")).textContent).toContain("Changed n1 (nodes)");
    await waitFor(() => expect(document.activeElement).toBe(button("Close")));
    await user.type(box("name"), "y");
    expect(button("Cancel")).toBeTruthy();
    await user.press("Escape");
    expect(await screen.findByRole("alertdialog")).toBeTruthy();
  });

  it("shows a refusal at its fields, and says when nobody knows how it ended", async () => {
    RunAction.mockResolvedValueOnce(answer({status: "refused", refusal: "input", message: "Some fields are not in order.", fieldErrors: {name: "Taken."}}));
    await open();
    await say(simple());
    await user.type(box("name"), "x{Enter}");
    await waitFor(() => described(/Taken\./));
    expect(document.activeElement).toBe(box("name"));
    RunAction.mockResolvedValueOnce(answer({status: "uncertain", message: "The answer was lost."}));
    await user.type(box("name"), "y{Enter}");
    expect(await within(dialog() as HTMLElement).findByText(/may have taken effect.*The answer was lost\./)).toBeTruthy();
    expect(valueOf(box("name"))).toBe("xy");
  });

  it("closed while its submit runs, it tells the end in a toast", async () => {
    let end: (a: object) => void = () => undefined;
    RunAction.mockImplementation(() => new Promise((ok) => (end = ok)));
    await open();
    await say(simple());
    await user.type(box("name"), "x{Enter}");
    await waitFor(() => expect(RunAction).toHaveBeenCalled());
    await user.click(button("Cancel"));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(session.of("closePanel")).toHaveLength(0);
    end(answer({status: "refused", refusal: "changed", message: "It changed."}));
    await waitFor(() => expect(dialog()).toBeNull());
    expect(notificationStore.notifications.map((n) => n.message)).toEqual(["Scale…: It changed."]);
  });
});

describe("a flow", () => {
  const rev = () => inputs().length;
  const at = () => dialog()?.querySelector("[aria-current=step]")?.textContent;

  it("goes on when the host has nothing against a step, back without losing anything, and submits all of it", async () => {
    RunAction.mockResolvedValue(answer({}));
    await open();
    await say(flow());
    expect(at()).toContain("First");
    await user.press("Enter");
    await waitFor(() => described(/required/i));
    expect(at()).toContain("First");

    await user.type(box("name"), "x{Enter}");
    expect(button("Checking…").getAttribute("aria-disabled")).toBe("true");
    expect(inputs().at(-1)).toMatchObject({name: "x"});
    await say(flow({name: {value: "x", error: "Taken."}}, {inputRev: rev()}));
    await waitFor(() => described(/Taken\./));
    expect(at()).toContain("First");

    await user.type(box("name"), "y{Enter}");
    await say(flow({name: {value: "xy"}}, {inputRev: rev()}));
    await waitFor(() => expect(document.activeElement).toBe(box("zone")));
    expect(screen.getByRole("group", {name: "Step 2 of 3: Second"}).contains(box("zone"))).toBe(true);
    await user.type(box("zone"), "z");
    await user.click(button("Back"));
    await waitFor(() => expect(document.activeElement).toBe(box("name")));
    expect(valueOf(box("name"))).toBe("xy");
    await user.press("Enter");
    await say(flow({name: {value: "xy"}, zone: {value: "z"}}, {inputRev: rev()}));
    await waitFor(() => expect(valueOf(box("zone"))).toBe("z"));
    await user.press("Enter");
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("group", {name: "Step 3 of 3: Summary"})));
    expect(screen.getByText("All is ready")).toBeTruthy();
    await user.press("Enter", {ctrlKey: true});
    await waitFor(() => expect(dialog()).toBeNull());
    expect(RunAction.mock.calls[0][0].input).toEqual({name: "xy", zone: "z"});
  });

  it("returns to the step that a refusal is about, and to the step's own errors", async () => {
    RunAction.mockResolvedValueOnce(answer({status: "refused", refusal: "input", message: "No.", fieldErrors: {name: "Taken."}}));
    await open();
    await say(flow({name: {value: "x"}}));
    for (const next of ["Second", "Summary"]) {
      await user.click(button("Next"));
      await waitFor(() => expect(at()).toContain(next));
    }
    await user.click(button("Scale"));
    await waitFor(() => expect(at()).toContain("First"));
    described(/Taken\./);

    const wrong = flow({name: {value: "x"}});
    (wrong.steps ?? [])[0].errors = ["x and nothing else?"];
    await say(wrong);
    await user.click(button("Next"));
    expect(await within(dialog() as HTMLElement).findByText("x and nothing else?")).toBeTruthy();
    expect(at()).toContain("First");
  });

  it("has only the steps that the host shows", async () => {
    await open();
    await say(flow({name: {value: "x"}}));
    await user.click(button("Next"));
    await waitFor(() => expect(at()).toContain("Second"));
    const short = flow({name: {value: "x"}});
    await say({...short, steps: short.steps?.filter((s) => s.id !== "b")});
    await waitFor(() => expect(at()).toContain("Summary"));
    expect(within(dialog() as HTMLElement).getAllByRole("listitem")).toHaveLength(2);
    await user.click(button("Back"));
    await waitFor(() => expect(at()).toContain("First"));
  });
});

describe("an open dialog keeps what was typed", () => {
  const typed = async () => {
    await open();
    await say(simple());
    await user.type(box("name"), "mine");
  };
  const cannotSend = async () => {
    expect(valueOf(box("name"))).toBe("mine");
    await user.click(button("Scale"));
    expect(RunAction).not.toHaveBeenCalled();
  };

  it("when its object is replaced, and sends nothing to the other one", async () => {
    await typed();
    await say(simple({title: "Scale the other", inputRev: 1}), {uid: "u2"});
    expect(await screen.findByText(/n1 was deleted, and another object has its name/)).toBeTruthy();
    expect(screen.getByRole("dialog", {name: "Scale n1"})).toBeTruthy();
    await cannotSend();
  });

  it("when its object is deleted", async () => {
    await typed();
    await say(simple({inputRev: 1}), {uid: "", status: PanelStatus.ERROR, message: "n1 does not exist any more"});
    expect(await screen.findByText("n1 does not exist any more")).toBeTruthy();
    await cannotSend();
  });

  it("when the cluster turns read-only, and may be sent when it is writable again", async () => {
    await typed();
    await say(simple({inputRev: 1, readOnly: {reason: "prod is read-only"}}));
    expect(await screen.findByRole("note")).toBeTruthy();
    await cannotSend();
    await say(simple({inputRev: 1}));
    RunAction.mockResolvedValue(answer({}));
    await user.click(button("Scale"));
    expect(RunAction).toHaveBeenCalledTimes(1);
  });

  it("while the cluster is down, whose refusal it shows", async () => {
    await typed();
    await say(simple({inputRev: 1}), {status: PanelStatus.STALE, message: "prod does not answer"});
    expect(await screen.findByText("prod does not answer")).toBeTruthy();
    RunAction.mockResolvedValue(answer({status: "refused", refusal: "unavailable", message: "prod is not reachable"}));
    await user.click(button("Scale"));
    expect(await within(dialog() as HTMLElement).findByText("prod is not reachable", {selector: "li"})).toBeTruthy();
    expect(valueOf(box("name"))).toBe("mine");
  });

  it("when its plugin is loaded anew, or removed", async () => {
    await typed();
    await say(null, {status: PanelStatus.LOADING});
    expect(valueOf(box("name"))).toBe("mine");
    await say(simple({title: "Scale n1 anew", inputRev: 1}));
    expect(await screen.findByRole("dialog", {name: "Scale n1 anew"})).toBeTruthy();
    expect(valueOf(box("name"))).toBe("mine");
    session.send({case: "subError", value: {kind: SubKind.PANEL, id: opened()?.panelId ?? 0, code: ErrorCode.NOT_FOUND, message: 'plugin "p" is not installed'}});
    expect(await screen.findByText('plugin "p" is not installed')).toBeTruthy();
    await cannotSend();
    const before = opened();
    await user.click(button("Try again"));
    await waitFor(() => expect(opened()).not.toBe(before));
    await say(simple());
    await waitFor(() => expect(inputs().at(-1)).toEqual({name: "mine"}));
    expect(valueOf(box("name"))).toBe("mine");
  });

  it("and has the panel that is opened again know it, though the one before had it already", async () => {
    await typed();
    await waitFor(() => expect(inputs().at(-1)).toEqual({name: "mine"}));
    const before = opened();
    session.send({case: "subError", value: {kind: SubKind.PANEL, id: before?.panelId ?? 0, code: ErrorCode.NOT_FOUND, message: 'plugin "p" is not installed'}});
    await user.click(await screen.findByRole("button", {name: "Try again"}));
    await waitFor(() => expect(opened()).not.toBe(before));
    await say(simple());
    await waitFor(() => expect(session.of("updatePanelInput").at(-1)?.panelId).toBe(opened()?.panelId));
    expect(inputs().at(-1)).toEqual({name: "mine"});
  });

  it("when its template does not apply any more, and shows nothing that the user may not see", async () => {
    await typed();
    await say(null);
    expect(await screen.findByText(/does not offer this for n1/)).toBeTruthy();
    await cannotSend();
    await say(null, {status: PanelStatus.ERROR, message: "You may not read n1"});
    expect(await screen.findByText("You may not read n1")).toBeTruthy();
    expect(within(dialog() as HTMLElement).queryByRole("textbox")).toBeNull();
    await say(simple({inputRev: 1}));
    expect(valueOf(box("name"))).toBe("mine");
  });

  it("when the page goes away, which closes one that nothing was typed into", async () => {
    await typed();
    window.dispatchEvent(new HashChangeEvent("hashchange"));
    expect(valueOf(box("name"))).toBe("mine");
  });
});
