import {SvelteSet} from "svelte/reactivity";
import {newInvocation} from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
import {notificationStore} from "$lib/stores/notification.svelte";
import type {Action} from "../model";
import type {ValueHandlers} from "../values";
import type {FormRefusal} from "../inputs/host";
import type {ActionAnswer, ActionHost, ActionPerform, ActionPreview, ActionQuestion, ActionRequest} from "./host";
import {askApart} from "./question-apart";
import {openPortForward} from "./port-forward";
import {isForward, needsHost, whyOff} from "./state";

const STILL_RUNNING_MS = 15_000;
const LONG_TOAST_MS = 10_000;
/** The waits before an unanswered click is sent again, which runs nothing twice. */
const RETRY_MS = [1000, 3000];

export type RunnerHandlers = Pick<ValueHandlers, "onaction" | "oncopy"> & {
  actionHost?: ActionHost;
  /** An action that was done wants its dialog closed (onSuccess.close). */
  onclose?: () => void;
};

type Rows = Pick<ActionRequest, "row" | "rows">;
/** What the user can do about an answer. */
interface Ways {
  again: () => void;
  undo: () => void;
}
type Report = (action: Action, answer: ActionAnswer | undefined, ways: Ways) => void;

export interface Asking {
  question: ActionQuestion;
  /** Why the last answer to it was not taken. */
  problem?: string;
  /** Asks what would change, once however often it is called; undefined when there is no telling. */
  preview?: () => Promise<ActionPreview>;
  /** The user has seen that already, with the question before. */
  previewed?: boolean;
}

/** How a submit ended. None of the three: the user said no. */
export interface SubmitEnd {
  done?: NonNullable<ActionAnswer["success"]>;
  refusal?: FormRefusal;
  /** It may have taken effect: what is known of it. */
  uncertain?: string;
}

const runKey = (action: Action, rows?: Rows): string => JSON.stringify([action.k, rows?.row?.uid]);
/** A label among klados' words in a toast: it neither turns them around nor pushes them out. */
const inWords = (label: string) => label.replace(/[\p{C}\p{Zl}\p{Zp}]/gu, "").slice(0, 100);
const pause = (ms: number) => new Promise((ok) => setTimeout(ok, ms));

/**
 * Runs a panel's actions: never one twice at a time, asks what the server
 * asks, and says how it ended (PLUGIN_UI.md 4.10.3, 4.10.5). One per panel.
 * What runs when the panel closes goes on, and its toast still comes.
 */
export class ActionRunner {
  readonly #on: () => RunnerHandlers;
  readonly #running = new SvelteSet<string>();
  /** The questions, the first on screen: two rows' actions may both be asked about. */
  #asked = $state.raw<{asking: Asking; answer: (typed: string | undefined) => void}[]>([]);

  constructor(on: () => RunnerHandlers) {
    this.#on = on;
  }

  /** Whether anything here runs the action; without it the control is not drawn. */
  can(action: Action): boolean {
    const on = this.#on();
    return needsHost(action) ? on.actionHost !== undefined : on.onaction !== undefined;
  }

  running(action: Action, rows?: Rows): boolean {
    return this.#running.has(runKey(action, rows));
  }

  /** The question on screen. */
  get asking(): Asking | undefined {
    return this.#asked[0]?.asking;
  }

  /** The user's yes, with what was typed, or a no. */
  answer(typed: string | undefined): void {
    const [asked, ...rest] = this.#asked;
    this.#asked = rest;
    asked?.answer(typed);
  }

  run(action: Action, rows?: Rows): Promise<void> {
    return this.#run(action, {...rows}, (...ended) => this.#report(...ended));
  }

  /** Submits a form's values. What the server has against them is the form's to show, not a toast's. */
  async submit(action: Action, input: Record<string, unknown>): Promise<SubmitEnd> {
    const why = whyOff(action) ?? (this.#on().actionHost?.shown() ? undefined : "There is no connection to klados now. Nothing was sent.");
    if (why) {
      return {refusal: {message: why}};
    }
    let end: SubmitEnd = {};
    await this.#run(action, {input}, (of, answer, ways) => {
      if (answer?.status === "refused" || answer?.status === "error") {
        end = {
          refusal: {
            message: answer.message || (answer.fieldErrors ? undefined : `${of.label}: not done`),
            fieldErrors: answer.fieldErrors ?? undefined,
          },
        };
        return;
      }
      if (answer?.status === "ok" || answer?.status === "sent") {
        end = {done: answer.success ?? {}};
      } else if (answer?.status === "running") {
        end = {done: {toast: "It goes on. How it goes is at the bottom right."}};
      } else if (answer?.status !== "confirm") {
        end = {uncertain: answer?.message || "No answer came."};
      }
      this.#report(of, answer, ways);
    });
    return end;
  }

  async #run(drawn: Action, rows: Rows & Pick<ActionRequest, "input">, report: Report): Promise<void> {
    const action = {...drawn, label: inWords(drawn.label)};
    const key = runKey(action, rows);
    if (whyOff(action) || this.#running.has(key)) {
      return;
    }
    if (!needsHost(action, rows.row !== undefined)) {
      await this.#perform(action);
      return;
    }
    const host = this.#on().actionHost;
    const panel = host?.shown();
    if (!host || !panel) {
      return;
    }
    this.#running.add(key);
    try {
      await this.#send(action, host, {invocation: newInvocation(), panel, action: action.k, ...rows}, report);
    } finally {
      this.#running.delete(key);
    }
  }

  /** One click to its end: the request, the server's questions, and what came of it. */
  async #send(
    action: Action,
    host: ActionHost,
    first: ActionRequest,
    report: Report,
    ask = (asking: Asking) => this.#ask(asking),
  ): Promise<void> {
    let request = first;
    let question: ActionQuestion | undefined;
    let shown: Promise<ActionPreview> | undefined;
    for (;;) {
      const slow = setTimeout(() => notificationStore.push(`${action.label} is still running (${first.invocation})`), STILL_RUNNING_MS);
      const answer = await this.#answered(host, request).finally(() => clearTimeout(slow));
      const mistyped = answer?.status === "refused" && answer.refusal === "typed";
      if (answer?.status === "confirm" && answer.question) {
        question = answer.question;
        shown = undefined;
      } else if (!(mistyped && question)) {
        const toasts: Report = (...ended) => this.#report(...ended);
        report(action, answer, {
          again: () => this.#send(action, host, request, toasts),
          // Its toast outlives the panel, so its question may not be the panel's.
          undo: () => this.#send({...action, label: `Undo: ${action.label}`}, host, {...first, invocation: newInvocation(), undoes: first.invocation}, toasts, askApart),
        });
        const next = answer?.status === "ok" ? answer.success?.next : undefined;
        if (next) {
          // The user agreed to it with the first; if it asks all the same, it does so beside every panel.
          await this.#send(action, host, {...first, invocation: newInvocation(), action: next, after: first.invocation}, report, askApart);
        }
        return;
      }
      const {id, preview} = question;
      const typed = await ask({
        question,
        problem: mistyped ? answer?.message : undefined,
        preview: preview && host.preview ? () => (shown ??= host.preview?.({...first, agreed: {question: id, typed: ""}}) as Promise<ActionPreview>) : undefined,
        previewed: shown && true,
      });
      if (typed === undefined) {
        return;
      }
      request = {...first, agreed: {question: question.id, typed}};
    }
  }

  /** The answer to a request, sent again while none comes; undefined when none did. */
  async #answered(host: ActionHost, request: ActionRequest): Promise<ActionAnswer | undefined> {
    for (const wait of [...RETRY_MS, undefined]) {
      try {
        return await host.run(request);
      } catch {
        if (wait !== undefined) {
          await pause(wait);
        }
      }
    }
    return undefined;
  }

  #ask(asking: Asking): Promise<string | undefined> {
    return new Promise((answer) => {
      this.#asked = [...this.#asked, {asking, answer}];
    });
  }

  #report(action: Action, answer: ActionAnswer | undefined, {again, undo}: Ways): void {
    const {label} = action;
    switch (answer?.status) {
      case "ok": {
        const {perform, success, undoSeconds} = answer;
        if (perform) {
          this.#perform({...action, ...perform});
        }
        if (success?.toast || !perform) {
          const onClick = () => {
            notificationStore.dismiss(toast);
            undo();
          };
          const toast = notificationStore.push(
            success?.toast ?? `${label}: done`,
            "success",
            undoSeconds ? {duration: undoSeconds * 1000, actions: [{label: "Undo", onClick}]} : undefined,
          );
        }
        if (success?.then) {
          this.#perform({...action, ...success.then});
        }
        if (success?.close) {
          this.#on().onclose?.();
        }
        return;
      }
      case "confirm":
        notificationStore.push(`${label}: the question about it cannot be shown. Nothing was done.`, "warning");
        return;
      case "sent":
        notificationStore.push(answer.success?.toast ?? `${label}: sent. The plugin does not say how it ends.`);
        return;
      case "running":
        return;
      case "refused":
        notificationStore.push(`${label}: ${answer.message || "not allowed"}`, "warning", {duration: LONG_TOAST_MS});
        return;
      case "error":
        notificationStore.error(`${label}: ${answer.message || "failed"}`);
        return;
      default:
        notificationStore.push(`${label} may have taken effect`, "warning", {
          details: answer?.message || "No answer came.",
          duration: LONG_TOAST_MS,
          actions: answer ? undefined : [{label: "Ask again", onClick: again}],
        });
    }
  }

  /** What the window does by itself. */
  async #perform(action: Action | (Action & ActionPerform)): Promise<void> {
    const on = this.#on();
    if (whyOff(action)) {
      return;
    }
    if (isForward(action)) {
      const context = on.actionHost?.shown()?.context;
      if (context) {
        await openPortForward(context, action);
      }
      return;
    }
    if (action.kind !== "copy" || !on.oncopy) {
      on.onaction?.(action);
      return;
    }
    try {
      await on.oncopy(action.text ?? "");
      notificationStore.success("Copied");
    } catch (e) {
      notificationStore.error(`Could not copy: ${e instanceof Error ? e.message : e}`);
    }
  }
}
