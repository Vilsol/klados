import {beforeEach, describe, expect, it, vi} from "vitest";
import {notificationStore} from "$lib/stores/notification.svelte";
import type {Action} from "../../model";
import type {ActionAnswer, ActionRequest} from "../host";
import {openPortForward} from "../port-forward";
import {ActionRunner} from "../runner.svelte";

vi.mock("../port-forward", () => ({openPortForward: vi.fn(async () => undefined)}));

const patch = (over: Partial<Action> = {}): Action => ({t: "action", k: "0:sync", id: "sync", label: "Sync", kind: "patch", mutates: true, ...over});
const question = {id: "q1", facts: {plugin: "flux-ui", cluster: "prod", effect: "Changes the object."}, label: "Sync", title: "Sync apps?"};

/** A host whose answers the test gives one by one. */
function setup() {
  const requests: ActionRequest[] = [];
  const answers: {ok: (a: ActionAnswer) => void; fail: (e: Error) => void}[] = [];
  let revision = 5n;
  const on = {
    onaction: vi.fn(),
    oncopy: vi.fn(),
    actionHost: {
      shown: () => ({pluginName: "flux-ui", slot: "detailTab", templateId: "t", context: "k1", revision, targetUid: "u1"}),
      run: (r: ActionRequest) => {
        requests.push(r);
        return new Promise<ActionAnswer>((ok, fail) => answers.push({ok, fail}));
      },
    },
  };
  return {
    requests,
    on,
    runner: new ActionRunner(() => on),
    update: () => {
      revision++;
    },
    answer: async (a: ActionAnswer | Error) => {
      const next = answers.shift();
      if (a instanceof Error) {
        next?.fail(a);
      } else {
        next?.ok(a);
      }
      await settle();
    },
  };
}
const settle = async () => {
  for (let i = 0; i < 20; i++) {
    await Promise.resolve();
  }
};
const toasts = () => notificationStore.notifications.map((n) => [n.type, n.message]);

beforeEach(() => {
  notificationStore.notifications = [];
  vi.useFakeTimers();
  return () => vi.useRealTimers();
});

describe("ActionRunner", () => {
  it("opens a port-forward for what the server says, not the model", async () => {
    const {runner, requests, answer, on} = setup();
    runner.run(patch({kind: "openPanel", mutates: false, panel: "portForward", port: 80}));
    await settle();
    expect(openPortForward).not.toHaveBeenCalled();
    expect(requests).toHaveLength(1);
    const target = {gvr: "core.v1.services", namespace: "shop", name: "web"};
    await answer({status: "ok", perform: {kind: "openPanel", panel: "portForward", port: 8080, target}});
    expect(openPortForward).toHaveBeenCalledExactlyOnceWith("k1", expect.objectContaining({port: 8080, target}));
    expect(on.onaction).not.toHaveBeenCalled();
    expect(toasts()).toEqual([]);
  });

  it("sends what was clicked in which state, once while it runs", async () => {
    const {runner, requests, answer, update} = setup();
    runner.run(patch());
    runner.run(patch());
    expect(requests).toHaveLength(1);
    expect(requests[0]).toMatchObject({action: "0:sync", panel: {revision: 5n, targetUid: "u1"}});
    expect(requests[0].agreed).toBeUndefined();
    expect(runner.running(patch())).toBe(true);
    await answer({status: "ok"});
    expect(runner.running(patch())).toBe(false);
    expect(toasts()).toEqual([["success", "Sync: done"]]);
    update();
    runner.run(patch());
    expect(requests[1].panel.revision).toBe(6n);
    expect(requests[1].invocation).not.toBe(requests[0].invocation);
  });

  it("goes on with what follows, and tells of each", async () => {
    const {runner, requests, answer} = setup();
    runner.run(patch());
    await answer({status: "ok", success: {toast: "Changed infra", next: "0:sync:then:own"}, undoSeconds: 10});
    expect(requests[1]).toMatchObject({action: "0:sync:then:own", after: requests[0].invocation, panel: {revision: 5n}});
    expect(requests[1].invocation).not.toBe(requests[0].invocation);
    expect(runner.running(patch())).toBe(true);
    await answer({status: "refused", message: "Changed infra. What was to follow was not done: no"});
    expect(runner.running(patch())).toBe(false);
    expect(toasts()).toEqual([
      ["success", "Changed infra"],
      ["warning", "Sync: Changed infra. What was to follow was not done: no"],
    ]);
    notificationStore.notifications[0].actions?.[0].onClick();
    expect(requests[2].undoes).toBe(requests[0].invocation);
  });

  it("gives a form what became of the last", async () => {
    const {runner, answer} = setup();
    const end = runner.submit(patch(), {n: 1});
    await answer({status: "ok", success: {next: "0:sync:then:own"}});
    await answer({status: "refused", message: "Changed infra. What was to follow was not done: no"});
    expect(await end).toEqual({refusal: {message: "Changed infra. What was to follow was not done: no", fieldErrors: undefined}});
  });

  it("runs the same action of two rows side by side", () => {
    const {runner, requests} = setup();
    const row = (uid: string) => ({row: {name: uid, uid, version: 1n}});
    runner.run(patch(), row("a"));
    runner.run(patch(), row("b"));
    runner.run(patch(), row("a"));
    expect(requests.map((r) => r.row?.uid)).toEqual(["a", "b"]);
    expect(runner.running(patch(), row("b"))).toBe(true);
    expect(runner.running(patch(), row("c"))).toBe(false);
  });

  it("runs nothing that is off, unsafe or without a state on screen", async () => {
    const {runner, requests, on} = setup();
    await runner.run(patch({disabled: true}));
    await runner.run(patch({kind: "external", url: "javascript:alert(1)"}));
    on.actionHost.shown = () => undefined as never;
    await runner.run(patch());
    expect(requests).toHaveLength(0);
    expect(on.onaction).not.toHaveBeenCalled();
    expect(runner.running(patch())).toBe(false);
  });

  it("opens and copies what the model holds without the server", async () => {
    const {runner, requests, on} = setup();
    const open = patch({kind: "open", ref: {name: "web"}, mutates: false});
    await runner.run(open);
    expect(on.onaction).toHaveBeenCalledWith(open);
    await runner.run(patch({kind: "copy", text: "abc"}));
    expect(on.oncopy).toHaveBeenCalledWith("abc");
    expect(toasts()).toEqual([["success", "Copied"]]);
    expect(requests).toHaveLength(0);
  });

  it("does what the server says when the model does not hold it", async () => {
    const {runner, requests, answer, on} = setup();
    runner.run(patch({kind: "navigate"}), {row: {name: "a", uid: "a", version: 1n}});
    expect(requests).toHaveLength(1);
    await answer({status: "ok", perform: {kind: "navigate", navigate: {to: "events"}}});
    expect(on.onaction.mock.calls[0][0]).toMatchObject({kind: "navigate", navigate: {to: "events"}});
    expect(toasts()).toEqual([]);
  });

  it("does not follow the server to an unsafe address", async () => {
    const {runner, answer, on} = setup();
    runner.run(patch({kind: "external"}));
    await answer({status: "ok", perform: {kind: "external", url: "file:///etc/passwd"}});
    expect(on.onaction).not.toHaveBeenCalled();
  });

  it("asks what the server asks, not what the model says, and sends the same click again", async () => {
    const {runner, requests, answer, update} = setup();
    runner.run(patch({confirm: {title: "From the model"}}));
    expect(runner.asking).toBeUndefined();
    await answer({status: "confirm", question});
    expect(runner.asking?.question.title).toBe("Sync apps?");
    update();
    runner.answer("");
    await settle();
    expect(requests).toEqual([requests[0], {...requests[0], agreed: {question: "q1", typed: ""}}]);
    expect(runner.asking).toBeUndefined();
    await answer({status: "ok", success: {toast: "Synced"}});
    expect(toasts()).toEqual([["success", "Synced"]]);
  });

  it("keeps a label from turning klados' words around", async () => {
    const {runner, answer} = setup();
    void runner.run(patch({label: `${String.fromCharCode(0x202e)}Sync\n${"x".repeat(5000)}`}));
    await settle();
    await answer({status: "refused", refusal: "readOnly", message: "Read-only mode is on for prod"});
    expect(toasts()).toEqual([["warning", `Sync${"x".repeat(96)}: Read-only mode is on for prod`]]);
  });

  it("does nothing when the user says no", async () => {
    const {runner, requests, answer} = setup();
    runner.run(patch());
    await answer({status: "confirm", question});
    runner.answer(undefined);
    await settle();
    expect(requests).toHaveLength(1);
    expect(runner.running(patch())).toBe(false);
    expect(toasts()).toEqual([]);
  });

  it("asks again when what was typed did not match, and never answers a new question with an old yes", async () => {
    const {runner, requests, answer} = setup();
    runner.run(patch());
    await answer({status: "confirm", question});
    runner.answer("ap");
    await settle();
    await answer({status: "refused", refusal: "typed", message: "That is not its name"});
    expect(runner.asking).toEqual({question, problem: "That is not its name"});
    runner.answer("apps");
    await settle();
    await answer({status: "confirm", question: {...question, id: "q2", title: "Sync 4 apps?"}});
    expect(runner.asking).toEqual({question: {...question, id: "q2", title: "Sync 4 apps?"}, problem: undefined});
    expect(requests).toHaveLength(3);
    runner.answer("apps");
    await settle();
    expect(requests.map((r) => r.agreed)).toEqual([undefined, {question: "q1", typed: "ap"}, {question: "q1", typed: "apps"}, {question: "q2", typed: "apps"}]);
  });

  it("does not take a question without content for a yes", async () => {
    const {runner, requests, answer} = setup();
    runner.run(patch());
    await answer({status: "confirm"});
    expect(requests).toHaveLength(1);
    expect(toasts()).toEqual([["warning", "Sync: the question about it cannot be shown. Nothing was done."]]);
  });

  it("asks one question at a time", async () => {
    const {runner, answer} = setup();
    runner.run(patch(), {row: {name: "a", uid: "a", version: 1n}});
    runner.run(patch(), {row: {name: "b", uid: "b", version: 1n}});
    await answer({status: "confirm", question: {...question, title: "a?"}});
    await answer({status: "confirm", question: {...question, title: "b?"}});
    expect(runner.asking?.question.title).toBe("a?");
    runner.answer(undefined);
    expect(runner.asking?.question.title).toBe("b?");
  });

  it("leaves an operation to those who show it", async () => {
    const {runner, answer} = setup();
    runner.run(patch());
    await answer({status: "running"});
    expect(toasts()).toEqual([]);
    expect(runner.running(patch())).toBe(false);
    const end = runner.submit(patch(), {});
    await answer({status: "running"});
    expect((await end).done?.toast).toContain("goes on");
  });

  it("says how it ended", async () => {
    const {runner, answer} = setup();
    for (const a of [
      {status: "refused", refusal: "readOnly", message: "Read-only mode is on for prod"},
      {status: "error", message: "field is immutable"},
      {status: "sent"},
      {status: "sent", success: {toast: "Deleted db (pods). The plugin does not say how it went"}},
      {status: "uncertain", message: "the patch was interrupted"},
    ] as ActionAnswer[]) {
      runner.run(patch());
      await answer(a);
    }
    expect(toasts()).toEqual([
      ["warning", "Sync: Read-only mode is on for prod"],
      ["error", "Sync: field is immutable"],
      ["info", "Sync: sent. The plugin does not say how it ends."],
      ["info", "Deleted db (pods). The plugin does not say how it went"],
      ["warning", "Sync may have taken effect"],
    ]);
  });

  it("sends an unanswered click again, then says that it may have taken effect", async () => {
    const {runner, requests, answer} = setup();
    runner.run(patch());
    for (const wait of [1000, 3000, 0]) {
      await answer(new Error("connection lost"));
      await vi.advanceTimersByTimeAsync(wait);
    }
    expect(requests).toEqual([requests[0], requests[0], requests[0]]);
    expect(toasts()).toEqual([["warning", "Sync may have taken effect"]]);
    notificationStore.notifications[0].actions?.[0].onClick();
    expect(requests[3]).toEqual(requests[0]);
    await answer({status: "ok"});
    expect(toasts().at(-1)).toEqual(["success", "Sync: done"]);
  });

  it("says after 15 seconds that it still runs, but not while the user is asked", async () => {
    const {runner, requests, answer} = setup();
    runner.run(patch());
    await answer({status: "confirm", question});
    vi.advanceTimersByTime(60_000);
    expect(toasts()).toEqual([]);
    runner.answer("");
    await settle();
    vi.advanceTimersByTime(15_000);
    expect(toasts()).toEqual([["info", `Sync is still running (${requests[0].invocation})`]]);
  });

  it("offers an undo while it lasts, which is a click of its own and may be asked about apart from the panel", async () => {
    const {runner, requests, answer} = setup();
    runner.run(patch());
    await answer({status: "ok", success: {toast: "Changed apps (kustomizations)"}, undoSeconds: 10});
    const [toast] = notificationStore.notifications;
    expect(toast.actions?.map((a) => a.label)).toEqual(["Undo"]);
    toast.actions?.[0].onClick();
    await settle();
    expect(notificationStore.notifications).toEqual([]);
    expect(requests[1]).toMatchObject({undoes: requests[0].invocation});
    expect(requests[1].invocation).not.toBe(requests[0].invocation);

    vi.useRealTimers();
    await answer({status: "confirm", question: {...question, id: "q9", facts: {...question.facts, kind: "patch", target: {gvr: "x", kind: "Kustomization", name: "apps"}}}});
    expect(runner.asking).toBeUndefined();
    const yes = await vi.waitFor(
      () => {
        const button = [...document.querySelectorAll<HTMLButtonElement>("[role=alertdialog] button")].find((b) => b.textContent === "Change" && !b.ariaDisabled);
        expect(button).toBeDefined();
        return button;
      },
      {timeout: 20_000},
    );
    yes?.click();
    await settle();
    expect(requests[2]).toMatchObject({undoes: requests[0].invocation, invocation: requests[1].invocation, agreed: {question: "q9"}});
    await answer({status: "ok", success: {toast: "Changed apps (kustomizations) back"}});
    expect(toasts()).toEqual([["success", "Changed apps (kustomizations) back"]]);
  }, 30_000);

  it("tells the form how its submit ended", async () => {
    const {runner, answer, requests} = setup();
    const ends = async (...answers: ActionAnswer[]) => {
      const end = runner.submit(patch(), {a: 1});
      await settle();
      for (const a of answers) {
        await answer(a);
        if (a.status === "confirm") {
          runner.answer(undefined);
          await settle();
        }
      }
      return end;
    };
    expect(await ends({status: "ok", success: {toast: "Done", stay: true}})).toEqual({done: {toast: "Done", stay: true}});
    expect(requests[0].input).toEqual({a: 1});
    expect(await ends({status: "refused", message: "No.", fieldErrors: {a: "Taken."}})).toEqual({refusal: {message: "No.", fieldErrors: {a: "Taken."}}});
    expect(await ends({status: "confirm", question})).toEqual({});
    expect(await ends({status: "uncertain", message: "The answer was lost."})).toEqual({uncertain: "The answer was lost."});
    expect(toasts()).toEqual([
      ["success", "Done"],
      ["warning", "Sync may have taken effect"],
    ]);
  });

  it("asks the server for the params of a dialog that a view table's row opens", async () => {
    const {runner, on, answer} = setup();
    const dialog = patch({kind: "dialog", dialog: "d", mutates: false});
    runner.run({...dialog, params: {of: "web"}});
    expect(on.onaction).toHaveBeenLastCalledWith(expect.objectContaining({dialog: "d", params: {of: "web"}}));
    runner.run(dialog, {row: {name: "db", uid: "u2", version: 3n}});
    expect(on.onaction).toHaveBeenCalledTimes(1);
    await answer({status: "ok", perform: {kind: "dialog", dialog: "d", params: {of: "db"}}});
    expect(on.onaction).toHaveBeenLastCalledWith(expect.objectContaining({kind: "dialog", dialog: "d", params: {of: "db"}}));
    expect(toasts()).toEqual([]);
  });

  it("opens the app's panel for the row of a view table, which only the server can name", async () => {
    const {runner, on, answer} = setup();
    const logs = patch({kind: "openPanel", panel: "logs", mutates: false});
    runner.run(logs, {row: {name: "db", uid: "u2", version: 3n}});
    expect(on.onaction).not.toHaveBeenCalled();
    const target = {gvr: "core.v1.pods", namespace: "shop", name: "db"};
    await answer({status: "ok", perform: {kind: "openPanel", panel: "logs", target}});
    expect(on.onaction).toHaveBeenLastCalledWith(expect.objectContaining({panel: "logs", target}));
    runner.run({...logs, target});
    expect(on.onaction).toHaveBeenCalledTimes(2);
  });
});
