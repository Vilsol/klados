import {SvelteMap} from "svelte/reactivity";
import {notificationStore} from "$lib/stores/notification.svelte";
import type {Action, Confirm} from "../model";
import type {ValueHandlers} from "../values";
import type {ActionHost, ActionPreview, ActionResult, ActionRow, ActionRun} from "./host";
import {findAction, needsHost, whyOff} from "./state";

const STILL_RUNNING_MS = 15_000;
const UNDO_MS = 10_000;

/** What the runner needs of its panel. */
export interface RunnerPanel {
  readonly on: Pick<ValueHandlers, "onaction" | "oncopy"> & {actionHost?: ActionHost};
  /** The model on screen. */
  model: () => unknown;
}

export interface Asking {
  /** As the newest model has it; undefined once it is gone from the panel. */
  readonly action: Action | undefined;
  readonly confirm: Confirm;
  /** Loads what the action will change; undefined when the confirmation has no preview. */
  readonly preview: (() => Promise<ActionPreview>) | undefined;
}

export interface Progress {
  done: number;
  total: number;
  /** Stops after the row in progress. */
  stopped: boolean;
}

const rowKey = (row?: ActionRow): string => row?.object?.uid ?? row?.k ?? "";
const runKey = (action: Action, row?: ActionRow): string => JSON.stringify([action.k, rowKey(row)]);
const rowName = (row: ActionRow): string => {
  const o = row.object;
  return o ? (o.namespace ? `${o.namespace}/${o.name}` : o.name) : (row.k ?? "");
};

/**
 * Runs a panel's actions: asks first, never runs one twice at a time, and says
 * how it ended (PLUGIN_UI.md 4.10.3). One per panel. What runs when the panel
 * closes goes on, and its toast still comes.
 */
export class ActionRunner {
  readonly #panel: RunnerPanel;
  readonly #running = new SvelteMap<string, Progress>();
  /** The questions, the first on screen: two rows' actions may both be asked by the host. */
  #asked = $state.raw<{asking: Asking; answer: (yes: boolean) => void}[]>([]);

  constructor(panel: RunnerPanel) {
    this.#panel = panel;
  }

  /** Whether anything here runs actions of this kind; without it the control is not drawn. */
  can(action: Action): boolean {
    const {on} = this.#panel;
    return needsHost(action) ? on.actionHost !== undefined : on.onaction !== undefined;
  }

  running(action: Action, row?: ActionRow): boolean {
    return this.#running.has(runKey(action, row));
  }

  /** How far a bulk action is. */
  progress(action: Action): Progress | undefined {
    return this.#running.get(runKey(action));
  }

  stop(action: Action): void {
    const p = this.progress(action);
    if (p) {
      this.#running.set(runKey(action), {...p, stopped: true});
    }
  }

  /** The question on screen. */
  get asking(): Asking | undefined {
    return this.#asked[0]?.asking;
  }

  answer(yes: boolean): void {
    const [asked, ...rest] = this.#asked;
    this.#asked = rest;
    asked?.answer(yes);
  }

  async run(action: Action, row?: ActionRow): Promise<void> {
    await this.#once(action, row, 1, async (host, call) => {
      const slow = setTimeout(
        () => notificationStore.push(`${action.label} is still running (${call.invocation})`),
        STILL_RUNNING_MS,
      );
      const result = await this.#finish(host, {...call, row}).finally(() => clearTimeout(slow));
      if (result) {
        this.#report(host, {...call, row}, result);
      }
    });
  }

  /** Runs a bulk action once per row, past failures, until stop. */
  async runAll(action: Action, rows: ActionRow[]): Promise<void> {
    await this.#once(action, undefined, rows.length, async (host, first) => {
      let call = {...first, total: rows.length};
      let ok = 0;
      const failed: string[] = [];
      for (const row of rows) {
        const result = await this.#finish(host, {...call, row});
        if (!result) {
          break;
        }
        call = {...call, confirmed: true};
        if (result.status === "ok") {
          ok++;
        } else {
          failed.push(`${rowName(row)}: ${failure(result)}`);
        }
        const p = this.progress(action);
        this.#running.set(runKey(action), {total: rows.length, stopped: p?.stopped === true, done: ok + failed.length});
        if (p?.stopped) {
          break;
        }
      }
      if (ok + failed.length > 0) {
        const left = rows.length - ok - failed.length;
        const parts = [`${ok} of ${rows.length} done`, failed.length > 0 && `${failed.length} failed`, left > 0 && `${left} not run`];
        notificationStore.push(`${action.label}: ${parts.filter(Boolean).join(", ")}`, ok === rows.length ? "success" : "warning", {
          details: failed.join("\n") || undefined,
          duration: failed.length > 0 ? UNDO_MS : undefined,
        });
      }
    });
  }

  async #once(action: Action, row: ActionRow | undefined, total: number, work: (host: ActionHost, call: ActionRun) => Promise<void>): Promise<void> {
    const key = runKey(action, row);
    if (whyOff(action) || this.asking || this.#running.has(key)) {
      return;
    }
    const invocation = crypto.randomUUID();
    let now: Action | undefined = action;
    if (action.confirm) {
      now = await this.#ask(action, action.confirm, () => ({action, row, total, invocation, confirmed: false}));
      if (!now) {
        return;
      }
    }
    const {on} = this.#panel;
    if (!needsHost(now)) {
      await this.#here(now);
      return;
    }
    const host = on.actionHost;
    if (!host) {
      return;
    }
    this.#running.set(key, {done: 0, total, stopped: false});
    try {
      await work(host, {action: now, invocation, confirmed: action.confirm !== undefined});
    } finally {
      this.#running.delete(key);
    }
  }

  async #here(action: Action): Promise<void> {
    const {on} = this.#panel;
    if (action.kind !== "copy" || !on.oncopy) {
      on.onaction?.(action);
      return;
    }
    try {
      await on.oncopy(action.text ?? "");
      notificationStore.success("Copied");
    } catch (e) {
      notificationStore.error(`Could not copy: ${message(e)}`);
    }
  }

  /** One call to its end, asking whatever the host asks on the way; undefined when the user said no. */
  async #finish(host: ActionHost, call: ActionRun): Promise<ActionResult | undefined> {
    for (let run = call; ; run = {...run, confirmed: true}) {
      let result: ActionResult;
      try {
        result = await host.run(run);
      } catch (e) {
        return {status: "error", message: `no answer (${message(e)}). It may have taken effect.`};
      }
      if (result.status !== "confirm") {
        return result;
      }
      const confirm = result.confirm ?? {title: `${call.action.label}?`};
      if (!(await this.#ask(call.action, confirm, () => run, true))) {
        return undefined;
      }
    }
  }

  /** The action to run, as the newest model has it, or undefined when the user said no. */
  #ask(action: Action, confirm: Confirm, call: () => ActionRun, fixed = false): Promise<Action | undefined> {
    const panel = this.#panel;
    const newest = () => findAction(panel.model(), action.k);
    const {actionHost} = panel.on;
    return new Promise((resolve) => {
      const asked = {
        asking: {
          get action() {
            return newest();
          },
          get confirm() {
            return (fixed ? undefined : newest()?.confirm) ?? confirm;
          },
          preview: confirm.preview && actionHost?.preview ? () => actionHost.preview?.(call()) ?? Promise.resolve({}) : undefined,
        },
        answer: (yes: boolean) => resolve(yes ? newest() : undefined),
      };
      this.#asked = [...this.#asked, asked];
    });
  }

  #report(host: ActionHost, call: ActionRun, result: ActionResult): void {
    const {label} = call.action;
    switch (result.status) {
      case "ok": {
        const {undo} = result;
        const id = notificationStore.push(result.message ?? (call.undo ? `${label}: undone` : `${label}: done`), "success", {
          duration: undo ? UNDO_MS : undefined,
          actions: undo ? [{label: "Undo", onClick: () => this.#undo(host, call, undo, id)}] : undefined,
        });
        if (result.next) {
          this.#panel.on.onaction?.(result.next);
        }
        return;
      }
      case "refused":
        notificationStore.push(failure(result), "warning");
        return;
      case "conflict":
        notificationStore.push(failure(result), "warning", {
          duration: UNDO_MS,
          actions: host.reload ? [{label: "Reload", onClick: () => host.reload?.()}] : undefined,
        });
        return;
      default:
        notificationStore.error(`${label}: ${failure(result)}`);
    }
  }

  async #undo(host: ActionHost, call: ActionRun, undo: string, toast: string): Promise<void> {
    if (!notificationStore.notifications.some((n) => n.id === toast)) {
      return;
    }
    notificationStore.dismiss(toast);
    const back = {...call, undo, confirmed: true, invocation: crypto.randomUUID()};
    const result = await this.#finish(host, back);
    if (result) {
      this.#report(host, back, result);
    }
  }
}

const message = (e: unknown): string => (e instanceof Error ? e.message : String(e));

function failure(result: ActionResult): string {
  return result.message || (result.status === "conflict" ? "The object changed since you looked at it" : result.status === "refused" ? "Not allowed" : "failed");
}
