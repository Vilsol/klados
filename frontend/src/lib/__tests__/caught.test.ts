import {Code, ConnectError} from "@connectrpc/connect";
import {beforeEach, describe, expect, it, vi} from "vitest";

const LogFrontend = vi.hoisted(() => vi.fn().mockResolvedValue(undefined));
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({LogFrontend}));
vi.mock("stacktrace-js", () => ({default: {fromError: () => Promise.reject(new Error("no source maps"))}}));

let caught: typeof import("$lib/caught");
let toasts: typeof import("$lib/stores/notification.svelte")["notificationStore"];
const texts = () => toasts.notifications.map((t) => t.message);
const act = (isActive: boolean) => Object.defineProperty(navigator, "userActivation", {configurable: true, value: {isActive}});
const settle = () => new Promise((r) => setTimeout(r));
const failing = (e: Error, stack: string) => Object.assign(e, {stack: `${e.name}: ${e.message}\n${stack}`});

beforeEach(async () => {
  vi.stubGlobal("failsOnPurpose", true);
  vi.resetModules();
  LogFrontend.mockClear();
  act(false);
  caught = await import("$lib/caught");
  toasts = (await import("$lib/stores/notification.svelte")).notificationStore;
});

describe("the log of what failed", () => {
  it("quotes nothing of what it failed at", () => {
    const secret = "hunter2";
    const parsed = () => {
      try {
        JSON.parse(`${secret}: x`);
      } catch (e) {
        return e;
      }
    };
    expect(caught.said(parsed())).toBe("SyntaxError");
    expect(caught.said(new TypeError("Cannot read properties of undefined (reading 'uid')"))).toBe("TypeError: Cannot read properties of undefined (reading 'uid')");
    expect(caught.said(new TypeError(`Cannot use 'in' operator to search for 'a' in ${secret}`))).toBe("TypeError");
    expect(caught.said(new TypeError(`Cannot create property 'a' on string '${secret}'`))).toBe("TypeError");
    expect(caught.said(new TypeError(`x is not a function. (In 'x()', 'x' is "${secret}")`))).toBe("TypeError");
    expect(caught.said(new Error(secret))).toBe("Error");
    expect(caught.said(new Error("https://svelte.dev/e/each_key_duplicate"))).toBe("Error: https://svelte.dev/e/each_key_duplicate");
    expect(caught.said(secret)).toBe("a thrown string");
    expect(caught.said(new ConnectError(secret, Code.Internal))).toBe("ConnectError Internal");
    expect(caught.frames(failing(new Error(`${secret}\n    at ${secret}`), "    at draw (app.js:1:2)\n    at run (app.js:3:4)"))).toEqual(["    at draw (app.js:1:2)", "    at run (app.js:3:4)"]);
  });

  it("has each place once, and then how often", async () => {
    for (let i = 0; i < 9; i++) {
      void caught.log("the list", failing(new TypeError("x is undefined"), "    at draw (app.js:1:2)"));
    }
    void caught.log("the list", failing(new TypeError("x is undefined"), "    at other (app.js:9:2)"));
    await settle();
    const lines = LogFrontend.mock.calls.map(([level, message, attrs]) => ({level, message, ...JSON.parse(attrs)}));
    expect(lines.filter((l) => l.stack)).toEqual([
      {level: "error", message: "the page caught an error", in: "the list", error: "TypeError: x is undefined", stack: "    at draw (app.js:1:2)"},
      {level: "error", message: "the page caught an error", in: "the list", error: "TypeError: x is undefined", stack: "    at other (app.js:9:2)"},
    ]);
    expect(lines.filter((l) => l.times).map((l) => l.times)).toEqual([2, 4, 8]);
  });
});

describe("what nobody caught", () => {
  it("is told once, and again when the user did something again later", () => {
    vi.useFakeTimers();
    caught.uncaught(new TypeError("x"));
    vi.advanceTimersByTime(60_000);
    caught.uncaught(new TypeError("x"));
    expect(texts()).toEqual([]); // the first one had its time
    act(true);
    caught.uncaught(new TypeError("x"));
    caught.uncaught(new TypeError("x"));
    expect(texts()).toEqual(["Klados failed at something you did"]);
    expect(toasts.notifications[0].details).toBe("That is a mistake in klados itself, and its log says where. What you did last may not have happened. The rest goes on.");
    vi.advanceTimersByTime(11_000);
    caught.uncaught(new TypeError("x"));
    expect(texts()).toEqual(["Klados failed at something you did"]);
    vi.useRealTimers();
  });

  it("is no matter for the user or the log when it is normal", async () => {
    act(true);
    caught.uncaught(new DOMException("The user aborted a request.", "AbortError"));
    caught.uncaught(new ConnectError("gone", Code.Canceled));
    caught.catchAll();
    expect(window.onerror?.("ResizeObserver loop completed with undelivered notifications.", "app.js", 0, 0, undefined)).toBe(true);
    await settle();
    expect(texts()).toEqual([]);
    expect(LogFrontend).not.toHaveBeenCalled();
  });

  it("is what the server said, if the user asked for it", () => {
    caught.uncaught(new ConnectError("prod does not answer", Code.Unavailable));
    expect(texts()).toEqual([]);
    act(true);
    caught.uncaught(new ConnectError("prod does not answer", Code.Unavailable));
    expect(texts()).toEqual(["Klados could not do that: prod does not answer"]);
  });

  it("names a plugin, and code that did not load", () => {
    caught.uncaught(failing(new TypeError("x"), "    at f (http://127.0.0.1:1/plugins/cat/dist/x.js:1:2)"));
    caught.uncaught(new TypeError("Failed to fetch dynamically imported module: http://127.0.0.1:1/assets/a.js"));
    expect(texts()).toEqual(["The plugin cat failed at something", "Klados did not load a part of itself"]);
    expect(toasts.notifications[1].actions?.map((a) => a.label)).toEqual(["Load the page again"]);
  });

  it("in a part of the editor goes to nobody else", () => {
    caught.catchAll();
    expect(window.onerror?.("TypeError: x", "CodeMirror plugin crashed", undefined, undefined, new TypeError("x"))).toBe(true);
    expect(window.onerror?.("TypeError: x", "app.js", 1, 2, new TypeError("x"))).toBe(false);
  });
});
