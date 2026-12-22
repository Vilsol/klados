import {cleanup, fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";

const RunAction = vi.hoisted(() => vi.fn());
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({RunAction, newInvocation: () => "invocation-1"}));

import {FakeScheduler, FakeServer, tick} from "$lib/realtime/__tests__/fake";
import {RealtimeClient} from "$lib/realtime/client";
import {PanelStore} from "$lib/realtime/panel-store.svelte";
import {PanelStatus} from "../../../../../gen/klados/v1/realtime_pb";
import StorePanel from "./StorePanel.svelte";

const target = {plugin: "velero", slot: "detailTab", templateId: "edit", context: "k1", object: {gvr: "core.v1.pods", name: "web"}};
const FEATURES = ["panels", "panel_input", "model/1.0", "ui/1.0"];

type Inputs = Record<string, Record<string, unknown> | undefined>;
const NAME = {type: "text", label: "Name"};

const cleanups: (() => void)[] = [];

/** A window showing a panel with one form, and the server at the other end of its Session. */
async function setup(first: Inputs, features = FEATURES) {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, label: "test", scheduler, random: () => 1});
  client.start();
  const store = new PanelStore(client);
  store.open(target);
  cleanups.push(() => client.close());
  let revision = 0n;
  let n = 0;
  let s = await server.session(0);
  s.welcome(45, features);
  await s.waitFor("openPanel");
  const panelId = s.of("openPanel")[0]?.panelId ?? 0;
  const say = async (inputRev: number, inputs: Inputs, more: Record<string, unknown> = {}) => {
    const model = {
      model: "model/1.0",
      slot: "detailTab",
      template: "edit",
      blocks: [
        {
          t: "form",
          k: "0",
          id: "f",
          inputRev,
          inputs: Object.entries(inputs).flatMap(([id, i]) => (i ? [{t: "input", k: `0:${id}`, id, ...i}] : [])),
          submit: {t: "action", k: "0:submit:go", id: "go", label: "Go", kind: "patch", mutates: true},
          ...more,
        },
      ],
    };
    s.send({
      case: "panelState",
      value: {
        panelId,
        revision: ++revision,
        status: PanelStatus.LIVE,
        targetUid: "u1",
        modelJson: new TextEncoder().encode(JSON.stringify(model)),
      },
    });
    await tick();
  };
  await say(0, first);
  const view = render(StorePanel, {store, at: target});
  return {
    store,
    say,
    view,
    /** What the Session was sent of the forms, whole. */
    sent: () => {
      const out: {form: string; rev: number; values: unknown; parts: number}[] = [];
      let bytes: number[] = [];
      let parts = 0;
      for (const m of s.of("updatePanelInput")) {
        parts++;
        bytes = m.valuesJson.length > 5000 || bytes.length > 5000 ? bytes.concat([...m.valuesJson]) : [...bytes, ...m.valuesJson];
        if (!m.more) {
          out.push({
            form: m.form,
            rev: m.inputRev,
            values: bytes.length ? JSON.parse(new TextDecoder().decode(new Uint8Array(bytes))) : undefined,
            parts,
          });
          bytes = [];
          parts = 0;
        }
      }
      return out;
    },
    loading: async () => {
      s.send({case: "panelState", value: {panelId, revision: ++revision, status: PanelStatus.LOADING}});
      await tick();
    },
    reconnect: async () => {
      s.end();
      await tick();
      await scheduler.advance(1000);
      s = await server.session(++n);
      s.welcome(45, features);
      await s.waitFor("openPanel");
    },
  };
}

const box = (id: string) => document.querySelector(`[data-field="${id}"] :is(input, textarea, button)`) as HTMLInputElement;
const type = (name: string, value: string) => fireEvent.input(box(name), {target: {value}});
const pause = () => vi.advanceTimersByTimeAsync(300);

beforeEach(() => {
  RunAction.mockReset();
  vi.useFakeTimers({toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true});
});
afterEach(() => {
  cleanup();
  for (const fn of cleanups.splice(0)) {
    fn();
  }
  vi.useRealTimers();
});

describe("panelForms", () => {
  it("sends a pause in typing as one update, of what changed alone", async () => {
    const w = await setup({name: {...NAME, value: "a"}, on: {type: "toggle", label: "On"}});
    await type("name", "ab");
    await type("name", "abc");
    expect(w.sent()).toEqual([]);
    await pause();
    expect(w.sent()).toEqual([{form: "f", rev: 1, values: {name: "abc", on: false}, parts: 1}]);
    await fireEvent.click(box("on"));
    await tick();
    expect(w.sent()[1]).toEqual({form: "f", rev: 2, values: {on: true}, parts: 1});
  });

  it("never lets a late answer touch what was typed since", async () => {
    const w = await setup({name: NAME, size: {type: "text", label: "Size"}});
    await type("name", "a");
    await pause();
    await type("name", "ab");
    // The answer to "a" comes while the user types on, and after they paused.
    await w.say(1, {name: {...NAME, value: "a", error: "too short"}, size: {type: "text", label: "Size"}});
    expect(box("name").value).toBe("ab");
    await pause();
    await w.say(1, {name: {...NAME, value: "a", error: "too short"}, size: undefined});
    expect(box("name").value).toBe("ab");
    expect(box("size")).toBeTruthy();
    expect(screen.queryByText("too short")).toBeNull();
    // The one to "ab" is taken: its fields, and its error once the user left.
    await w.say(2, {name: {...NAME, value: "ab", error: "taken"}, size: undefined});
    expect(box("name").value).toBe("ab");
    expect(box("size")).toBeNull();
    await fireEvent.blur(box("name"));
    await fireEvent.focusOut(box("name"));
    expect(screen.getByText("taken")).toBeTruthy();
  });

  it("sends everything again after a reconnect, and draws no model of before", async () => {
    const w = await setup({name: NAME, pw: {type: "text", label: "Password", sensitive: true}});
    await type("name", "mine");
    await type("pw", "hunter2");
    await pause();
    await w.reconnect();
    await w.loading();
    expect(w.sent()).toEqual([{form: "f", rev: 2, values: {name: "mine", pw: "hunter2"}, parts: 1}]);
    await w.say(0, {name: {...NAME, value: "default"}, pw: undefined});
    expect(box("name").value).toBe("mine");
    expect(box("pw").value).toBe("hunter2");
    await w.say(2, {name: {...NAME, value: "mine"}, pw: {type: "text", label: "Password", sensitive: true}});
    expect(box("pw").value).toBe("hunter2");
  });

  it("keeps what was typed while the plugin is loaded anew", async () => {
    const w = await setup({name: NAME, old: {type: "text", label: "Old"}});
    await type("name", "mine");
    await pause();
    await w.loading();
    expect(box("name").value).toBe("mine");
    await w.say(1, {name: {...NAME, label: "Title", value: "mine"}});
    expect(screen.getByText("Title")).toBeTruthy();
    expect(box("name").value).toBe("mine");
    expect(box("old")).toBeNull();
    expect(w.sent()).toHaveLength(1);
  });

  it("cuts a value that no message holds, and says so when a panel cannot hold it", async () => {
    const w = await setup({name: NAME, note: {type: "textarea", label: "Note", maxLength: 1e9}});
    await type("note", "é".repeat(800_000));
    await pause();
    const [first] = w.sent();
    expect(first?.parts).toBe(2);
    expect((first?.values as {note: string}).note).toHaveLength(800_000);
    await type("name", "a");
    await pause();
    expect(w.sent()[1]).toEqual({form: "f", rev: 2, values: {name: "a"}, parts: 1});
    // Too much is not sent, and the form goes on without the host's answers.
    await type("note", "x".repeat(8_000_000));
    await pause();
    expect(w.sent()).toHaveLength(2);
    expect(box("note").value).toHaveLength(8_000_000);
    await type("note", "short");
    await pause();
    expect(w.sent()[2]).toEqual({form: "f", rev: 3, values: {note: "short"}, parts: 1});
  });

  it("tells the server when the form is gone, and starts from the server's values when it is drawn anew", async () => {
    const w = await setup({name: NAME, pw: {type: "text", label: "Password", sensitive: true}});
    await type("name", "mine");
    await type("pw", "hunter2");
    await pause();
    await w.say(1, {name: {...NAME, value: "mine"}}, {state: "pending", inputs: undefined});
    await w.view.unmount();
    await tick();
    expect(w.sent().at(-1)).toEqual({form: "f", rev: 2, values: undefined, parts: 1});
    await w.say(2, {name: {...NAME, value: "mine"}, pw: {type: "text", label: "Password", sensitive: true}});
    render(StorePanel, {store: w.store, at: target});
    expect([box("name").value, box("pw").value]).toEqual(["mine", ""]);
    // Its values are not edited, but the server has to know them again.
    await w.reconnect();
    await tick();
    expect(w.sent()).toEqual([{form: "f", rev: 3, values: {name: "mine", pw: ""}, parts: 1}]);
  });

  it("shows the default of a field that the host disabled, which is what counts", async () => {
    const count = {type: "number", label: "Count"};
    const w = await setup({count: {...count, value: 3}});
    await type("count", "9");
    await pause();
    await w.say(1, {count: {...count, value: 3, disabled: true, disabledReason: "Set by the autoscaler"}});
    expect(box("count").value).toBe("3");
    await w.say(1, {count: {...count, value: 9}});
    expect(box("count").value).toBe("9");
    // On a read-only cluster nothing is sent, and what was typed stays in view.
    await w.say(1, {count: {...count, value: 9, disabled: true}}, {readOnly: {cluster: "prod", reason: "Read-only mode is on for prod"}});
    expect(box("count").value).toBe("9");
  });

  it("does without an older server's answers", async () => {
    const w = await setup({name: {...NAME, required: true}}, ["panels", "model/1.0", "ui/1.0"]);
    await type("name", "a");
    await pause();
    expect(w.sent()).toEqual([]);
    expect(box("name").value).toBe("a");
  });

  it("says so when there is nobody to submit to, and keeps what was typed", async () => {
    const w = await setup({name: NAME});
    await type("name", "mine");
    w.store.state = undefined;
    await fireEvent.click(screen.getByRole("button", {name: "Go"}));
    await waitFor(() => expect(screen.getAllByText("There is no connection to klados now. Nothing was sent.")).not.toHaveLength(0));
    expect(RunAction).not.toHaveBeenCalled();
    expect(box("name").value).toBe("mine");
  });

  it("submits through the panel's actions, and puts the host's errors at their fields", async () => {
    vi.useRealTimers();
    await setup({name: {...NAME, value: "web"}});
    RunAction.mockResolvedValue({status: "refused", refusal: "input", message: "", fieldErrors: {name: "taken"}, confirmation: null});
    await fireEvent.click(screen.getByRole("button", {name: "Go"}));
    await waitFor(() => expect(screen.getByText("taken")).toBeTruthy());
    expect(RunAction).toHaveBeenCalledWith(
      expect.objectContaining({
        invocation: "invocation-1",
        action: "0:submit:go",
        input: {name: "web"},
        panel: expect.objectContaining({revision: 1n}),
      }),
    );
  });
});
