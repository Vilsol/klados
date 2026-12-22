import {beforeEach, describe, expect, it, vi} from "vitest";
import {notificationStore} from "$lib/stores/notification.svelte";
import type {Action} from "../../model";
import type {ActionHost, ActionResult, ActionRun} from "../host";
import {ActionRunner} from "../runner.svelte";

const patch = (over: Partial<Action> = {}): Action => ({t: "action", k: "0:sync", id: "sync", label: "Sync", kind: "patch", mutates: true, ...over});

/** A host whose answers the test gives one by one. */
function setup(actions: Action[] = [patch()]) {
  const runs: ActionRun[] = [];
  const answers: ((r: ActionResult) => void)[] = [];
  const host: ActionHost = {
    run: (run) => {
      runs.push(run);
      return new Promise((ok) => answers.push(ok));
    },
    reload: vi.fn(),
  };
  const on = {onaction: vi.fn(), oncopy: vi.fn(), actionHost: host};
  const model = {actions};
  const runner = new ActionRunner({on, model: () => model});
  const answer = async (r: ActionResult) => {
    await vi.waitFor(() => expect(answers.length).toBeGreaterThan(0));
    answers.shift()?.(r);
    await settle();
  };
  return {runs, on, host, model, runner, answer};
}
const settle = async () => {
  for (let i = 0; i < 10; i++) {
    await Promise.resolve();
  }
};
const toasts = () => notificationStore.notifications.map((n) => [n.type, n.message]);

beforeEach(() => {
  notificationStore.notifications = [];
});

describe("ActionRunner", () => {
  it("runs once while running, and again after the answer", async () => {
    const {runner, runs, answer} = setup();
    runner.run(patch());
    runner.run(patch());
    expect(runs).toHaveLength(1);
    expect(runner.running(patch())).toBe(true);
    await answer({status: "ok"});
    expect(runner.running(patch())).toBe(false);
    expect(toasts()).toEqual([["success", "Sync: done"]]);
    runner.run(patch());
    expect(runs).toHaveLength(2);
    expect(runs[0].invocation).not.toBe(runs[1].invocation);
  });

  it("runs the same action of two rows side by side", () => {
    const {runner, runs} = setup();
    const row = (uid: string) => ({object: {gvr: "core.v1.nodes", namespace: "", name: uid, uid}});
    runner.run(patch(), row("a"));
    runner.run(patch(), row("b"));
    runner.run(patch(), row("a"));
    expect(runs.map((r) => r.row?.object?.uid)).toEqual(["a", "b"]);
    expect(runner.running(patch(), row("b"))).toBe(true);
    expect(runner.running(patch(), row("c"))).toBe(false);
  });

  it("runs nothing that is disabled or an unsafe link", () => {
    const {runner, runs, on} = setup();
    runner.run(patch({disabled: true}));
    runner.run(patch({kind: "external", url: "javascript:alert(1)"}));
    expect(runs).toHaveLength(0);
    expect(on.onaction).not.toHaveBeenCalled();
  });

  it("gives the kinds that need no server to onaction, and copies", async () => {
    const {runner, runs, on} = setup();
    const open = patch({kind: "open", ref: {name: "web"}, mutates: false});
    await runner.run(open);
    expect(on.onaction).toHaveBeenCalledWith(open);
    await runner.run(patch({kind: "copy", text: "abc"}));
    expect(on.oncopy).toHaveBeenCalledWith("abc");
    expect(toasts()).toEqual([["success", "Copied"]]);
    expect(runs).toHaveLength(0);
  });

  it("asks before it runs, with what the newest model says", async () => {
    const asks = patch({confirm: {title: "Sync 3 apps?"}});
    const {runner, runs, model} = setup([asks]);
    runner.run(asks);
    expect(runs).toHaveLength(0);
    expect(runner.asking?.confirm.title).toBe("Sync 3 apps?");
    model.actions = [patch({confirm: {title: "Sync 4 apps?"}})];
    runner.answer(true);
    await settle();
    expect(runs[0]).toMatchObject({confirmed: true, action: {confirm: {title: "Sync 4 apps?"}}});
  });

  it("does nothing when the user says no", async () => {
    const asks = patch({confirm: {title: "Sync?"}});
    const {runner, runs} = setup([asks]);
    runner.run(asks);
    runner.answer(false);
    await settle();
    expect(runs).toHaveLength(0);
    expect(runner.asking).toBeUndefined();
    expect(toasts()).toEqual([]);
  });

  it("asks what the host asks, then runs the same click again as confirmed", async () => {
    const {runner, runs, answer} = setup();
    runner.run(patch());
    expect(runs[0].confirmed).toBe(false);
    await answer({status: "confirm", confirm: {title: "Drain worker-1?"}});
    expect(runner.asking?.confirm.title).toBe("Drain worker-1?");
    runner.answer(true);
    await settle();
    expect(runs[1]).toMatchObject({confirmed: true, invocation: runs[0].invocation});
  });

  it("says why it did not work", async () => {
    const {runner, answer, host} = setup();
    for (const r of [
      {status: "refused", message: "Read-only mode is on for prod"},
      {status: "error", message: "field is immutable"},
      {status: "conflict"},
    ] as ActionResult[]) {
      runner.run(patch());
      await answer(r);
    }
    expect(toasts()).toEqual([
      ["warning", "Read-only mode is on for prod"],
      ["error", "Sync: field is immutable"],
      ["warning", "The object changed since you looked at it"],
    ]);
    notificationStore.notifications[2].actions?.[0].onClick();
    expect(host.reload).toHaveBeenCalled();
  });

  it("does not claim that nothing happened when no answer came", async () => {
    const {runner, host} = setup();
    host.run = () => Promise.reject(new Error("connection lost"));
    await runner.run(patch());
    expect(toasts()).toEqual([["error", "Sync: no answer (connection lost). It may have taken effect."]]);
    expect(runner.running(patch())).toBe(false);
  });

  it("offers undo once", async () => {
    const {runner, runs, answer} = setup();
    runner.run(patch());
    await answer({status: "ok", undo: "token"});
    const undo = notificationStore.notifications[0].actions?.[0];
    expect(undo?.label).toBe("Undo");
    undo?.onClick();
    undo?.onClick();
    expect(runs).toHaveLength(2);
    expect(runs[1]).toMatchObject({undo: "token", confirmed: true});
    await answer({status: "ok"});
    expect(toasts()).toEqual([["success", "Sync: undone"]]);
  });

  it("says after 15 seconds that it still runs", () => {
    vi.useFakeTimers();
    try {
      const {runner, runs} = setup();
      runner.run(patch());
      vi.advanceTimersByTime(14_999);
      expect(toasts()).toEqual([]);
      vi.advanceTimersByTime(1);
      expect(toasts()).toEqual([["info", `Sync is still running (${runs[0].invocation})`]]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("runs a bulk action row after row, past failures, and stops when asked", async () => {
    const {runner, runs, answer} = setup();
    const rows = ["a", "b", "c", "d"].map((name) => ({object: {gvr: "core.v1.nodes", namespace: "", name, uid: name}}));
    runner.runAll(patch(), rows);
    expect(runs[0]).toMatchObject({total: 4, confirmed: false, row: rows[0]});
    await answer({status: "confirm", confirm: {title: "Sync 4 nodes?"}});
    runner.answer(true);
    await answer({status: "ok"});
    expect(runner.progress(patch())).toMatchObject({done: 1, total: 4});
    await answer({status: "refused", message: "Not permitted"});
    runner.stop(patch());
    await answer({status: "ok"});
    expect(runs.map((r) => r.row?.object?.name)).toEqual(["a", "a", "b", "c"]);
    expect(notificationStore.notifications[0]).toMatchObject({type: "warning", message: "Sync: 2 of 4 done, 1 failed, 1 not run", details: "b: Not permitted"});
    expect(runner.progress(patch())).toBeUndefined();
  });
});
