// What fails because of a mistake in klados: the log has where, once for each place,
// and the user is told in the words of the native client (internal/native/app/safety.go).
// Part.svelte keeps what fails while it is drawn to a part of the page; what no part can
// keep, such as a handler, a promise or a message, ends here.

import {LogFrontend} from "$api/github.com/Vilsol/klados/internal/services/appservice.js";
import {Code, ConnectError} from "@connectrpc/connect";
import StackTrace from "stacktrace-js";
import {notificationStore, type ToastAction} from "$lib/stores/notification.svelte";
import {serverMessage} from "$lib/utils/errors";

const MISTAKE = "That is a mistake in klados itself, and its log says where. ";
export const OUTDATED = "Klados was updated since this page was loaded, or it does not answer. ";

/** Messages of the browser's own that say what the code did. */
const ENGINE = new Set(["TypeError", "ReferenceError", "RangeError", "Svelte error"]);
/** Those of them that quote a value. */
const QUOTES = /"|'in' operator|^Cannot (create|assign|delete|redefine)/;
const FRAME = /^\s*at |^[^\s]*@\S+:\d+/;
const NETWORK = /^(Failed to fetch$|Load failed|NetworkError)/;
const IMPORT = /dynamically imported module|Importing a module script failed/;
const PLUGIN = /:\/\/[^/]+\/plugins\/([^/\s]+)\//;

/** What an error is. Its message is left out where that may quote the text, or the object, that was the reason. */
export function said(e: unknown): string {
  if (!(e instanceof Error)) {
    return `a thrown ${typeof e}`;
  }
  if (e instanceof ConnectError) {
    return `${e.name} ${Code[e.code]}`;
  }
  return (ENGINE.has(e.name) && !QUOTES.test(e.message)) || e.message.startsWith("https://svelte.dev/e/") ? `${e.name}: ${e.message.split("\n")[0]}` : e.name;
}

/** The lines of its stack, without the message above them. */
export function frames(e: unknown): string[] {
  const stack = e instanceof Error ? (e.stack ?? "").replace(e.message, "") : "";
  return stack.split("\n").filter((line) => FRAME.test(line));
}

const pluginOf = (e: unknown) => PLUGIN.exec(frames(e)[0] ?? "")?.[1];

/** Whose mistake it is, for the user. */
export const mistake = (e: unknown): string => (pluginOf(e) ? `That is a mistake in the plugin ${pluginOf(e)}, and klados' log says where. ` : MISTAKE);

const seen = new Map<string, number>();

/** Logs it: with its stack the first time that one comes from its line, then only how many there were, more and more seldom. */
export async function log(where: string, e: unknown): Promise<void> {
  if (import.meta.env.MODE === "test" && !("failsOnPurpose" in globalThis)) {
    reportError(e); // a mistake that the net hides fails the test that finds it
  }
  const stack = frames(e);
  const at = stack[0]?.trim() ?? said(e);
  const times = (seen.get(at) ?? 0) + 1;
  seen.set(at, times);
  if (times > 1) {
    if (Number.isInteger(Math.log2(times))) {
      write("the page caught an error again", {in: where, error: said(e), at, times});
    }
    return;
  }
  // The places in the sources, which the source maps say.
  const mapped = await StackTrace.fromError(e as Error).then(
    (found) => found.map((f) => `  at ${f.getFunctionName() ?? "<anonymous>"} (${f.getFileName()}:${f.getLineNumber()}:${f.getColumnNumber()})`),
    () => stack,
  );
  write("the page caught an error", {in: where, error: said(e), stack: mapped.join("\n")});
}

function write(message: string, attrs: Record<string, unknown>) {
  LogFrontend("error", message, JSON.stringify(attrs))?.catch(() => {
    /* empty */
  });
}

const told = new Map<string, number>();
/** How long the same is not said again. What the user did not do is said once. */
const SAME = 10_000;
const acted = () => navigator.userActivation?.isActive ?? false;

/** Says once that something failed which is not to be seen. */
export function tell(text: string, details?: string, actions?: ToastAction[]): void {
  const last = told.get(text);
  const now = Date.now();
  if (last !== undefined && !(acted() && now - last > SAME)) {
    return;
  }
  told.set(text, now);
  notificationStore.push(text, "error", {details, actions, duration: SAME});
}

/** Of something in the background, which completes "Klados failed at …" (caught.Panic). */
export function failedAt(where: string, e?: unknown): void {
  if (e !== undefined) {
    void log(where, e);
  }
  tell(`Klados failed at ${where}`, `${MISTAKE}The rest goes on.`);
}

/** Runs fn, whose failure costs the message, or the like, that it is for. */
export function keeping(where: string, fn: () => void): void {
  try {
    fn();
  } catch (e) {
    failedAt(where, e);
  }
}

/** Whether a part of klados' own code did not load: another one has taken its place on the server, or that is gone. */
export const notLoaded = (e: unknown): boolean => e instanceof Error && IMPORT.test(e.message);

/** What nobody caught. */
export function uncaught(e: unknown): void {
  const code = e instanceof ConnectError ? e.code : undefined;
  if (code === Code.Canceled || (e as {name?: unknown} | undefined)?.name === "AbortError") {
    return;
  }
  void log("what nobody caught", e);
  if (notLoaded(e)) {
    tell("Klados did not load a part of itself", OUTDATED, [{label: "Load the page again", onClick: () => location.reload()}]);
  } else if (code !== undefined || (e instanceof Error && NETWORK.test(e.message))) {
    if (acted()) {
      tell(`Klados could not do that: ${code === undefined ? "it does not answer" : serverMessage(e)}`);
    }
  } else {
    const plugin = pluginOf(e);
    const what = acted() ? "something you did" : "something";
    tell(
      plugin ? `The plugin ${plugin} failed at ${what}` : `Klados failed at ${what}`,
      `${mistake(e)}${acted() ? "What you did last may not have happened. " : ""}The rest goes on.`,
    );
  }
}

/** Has what nobody catches in this window end here. */
export function catchAll(): void {
  // As a property: CodeMirror calls it for what fails in its parts, without a line, and logs the error whole if this does not say true.
  window.onerror = (message, _source, line, _column, e) => {
    if (e === undefined || e === null) {
      // Of the browser itself, such as "ResizeObserver loop completed with undelivered notifications."
      return String(message).startsWith("ResizeObserver");
    }
    uncaught(e);
    return line === undefined;
  };
  window.onunhandledrejection = (e) => uncaught(e.reason);
}
