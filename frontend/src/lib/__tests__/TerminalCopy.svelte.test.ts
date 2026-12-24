import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, cleanup, waitFor} from "@testing-library/svelte";

vi.unmock("@xterm/xterm");
vi.unmock("@xterm/addon-clipboard");
// Fitting measures rendered cells, which jsdom cannot lay out.
vi.mock("@xterm/addon-fit", () => ({
  FitAddon: class {
    activate() {}
    dispose() {}
    fit() {}
  },
}));

import {Terminal as XTerm} from "@xterm/xterm";
import {Terminal} from "@klados/ui";
import {notificationStore} from "@klados/ui/notification";

class FakeWebSocket {
  static OPEN = 1;
  static instances: FakeWebSocket[] = [];
  readyState = 1;
  binaryType = "blob";
  sent: string[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((e: {data: unknown}) => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: (() => void) | null = null;

  constructor(public url: string) {
    FakeWebSocket.instances.push(this);
  }

  send(data: Uint8Array | string) {
    if (typeof data !== "string") {
      this.sent.push(new TextDecoder().decode(data));
    }
  }

  close() {
    this.readyState = 3;
  }
}

class SizedResizeObserver {
  constructor(private cb: ResizeObserverCallback) {}
  observe() {
    this.cb([{contentRect: {width: 800, height: 400}} as ResizeObserverEntry], this as unknown as ResizeObserver);
  }
  disconnect() {}
  unobserve() {}
}

// What a browser does for execCommand("copy"): fire a cancelable copy event
// at the focused element and keep whatever a listener put in clipboardData.
function emulateCopyCommand(clipboard: {text: string | null}) {
  return vi.fn((command: string) => {
    if (command !== "copy") {
      return false;
    }
    const data = new Map<string, string>();
    const event = new Event("copy", {bubbles: true, cancelable: true});
    Object.defineProperty(event, "clipboardData", {value: {setData: (type: string, v: string) => data.set(type, v)}});
    (document.activeElement ?? document.body).dispatchEvent(event);
    if (event.defaultPrevented) {
      clipboard.text = data.get("text/plain") ?? null;
    }
    return true;
  });
}

function press(target: Element, init: KeyboardEventInit & {keyCode: number}): KeyboardEvent {
  const event = new KeyboardEvent("keydown", {bubbles: true, cancelable: true, ...init});
  Object.defineProperty(event, "keyCode", {value: init.keyCode});
  target.dispatchEvent(event);
  return event;
}

const ctrlC = {key: "c", code: "KeyC", keyCode: 67, ctrlKey: true};
const ctrlShiftC = {key: "C", code: "KeyC", keyCode: 67, ctrlKey: true, shiftKey: true};
const ctrlV = {key: "v", code: "KeyV", keyCode: 86, ctrlKey: true};
const ctrlShiftV = {key: "V", code: "KeyV", keyCode: 86, ctrlKey: true, shiftKey: true};
const shiftInsert = {key: "Insert", code: "Insert", keyCode: 45, shiftKey: true};

// What a webview does when a paste shortcut is left to it: fire a paste
// event at the focused element carrying the clipboard text.
function nativePaste(target: Element, text: string) {
  const event = new Event("paste", {bubbles: true, cancelable: true});
  Object.defineProperty(event, "clipboardData", {value: {getData: (type: string) => (type === "text/plain" ? text : "")}});
  target.dispatchEvent(event);
}

function nextTask() {
  return new Promise((r) => setTimeout(r, 0));
}

describe("Terminal clipboard", () => {
  let term: XTerm;
  let clipboard: {text: string | null};
  let writeText: ReturnType<typeof vi.fn>;
  let readText: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    FakeWebSocket.instances = [];
    vi.stubGlobal("WebSocket", FakeWebSocket);
    vi.stubGlobal("ResizeObserver", SizedResizeObserver);
    clipboard = {text: null};
    document.execCommand = emulateCopyCommand(clipboard);
    writeText = vi.fn().mockResolvedValue(undefined);
    readText = vi.fn().mockResolvedValue("ls -la\nexit");
    Object.defineProperty(navigator, "clipboard", {value: {writeText, readText}, configurable: true});

    const open = XTerm.prototype.open;
    vi.spyOn(XTerm.prototype, "open").mockImplementation(function (this: XTerm, parent: HTMLElement) {
      term = this;
      open.call(this, parent);
    });
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  async function mount() {
    render(Terminal, {props: {sessionID: "s1", streamingConfig: {port: 1, token: "", origin: "http://klados.test"}}});
    const ws = FakeWebSocket.instances[0];
    await new Promise<void>((resolve) => term.write("$ echo hello\r\nhello\r\n", resolve));
    term.textarea?.focus();
    return ws;
  }

  async function selectAll() {
    term.selectAll();
    await waitFor(() => expect(term.getSelection()).toContain("hello"));
  }

  it("sends an interrupt on Ctrl+C when nothing is selected", async () => {
    const ws = await mount();

    press(term.textarea!, ctrlC);

    expect(ws.sent).toEqual(["\x03"]);
    expect(clipboard.text).toBeNull();
  });

  it("copies the selection on Ctrl+Shift+C without sending anything", async () => {
    const ws = await mount();
    await selectAll();

    const event = press(term.textarea!, ctrlShiftC);

    expect(clipboard.text).toBe(term.getSelection());
    expect(clipboard.text).toContain("$ echo hello\nhello");
    expect(event.defaultPrevented).toBe(true);
    expect(ws.sent).toEqual([]);
    expect(term.hasSelection()).toBe(true);
  });

  it("says when the selection could not be copied", async () => {
    await mount();
    await selectAll();
    notificationStore.notifications = [];
    document.execCommand = () => false;
    writeText.mockRejectedValue(new Error("not allowed"));
    press(term.textarea!, ctrlShiftC);
    await waitFor(() => expect(notificationStore.notifications.map((n) => n.message)).toEqual(["The selection could not be copied"]));
  });

  it("swallows Ctrl+Shift+C with nothing selected so the webview does not act on it", async () => {
    const ws = await mount();

    const event = press(term.textarea!, ctrlShiftC);

    expect(event.defaultPrevented).toBe(true);
    expect(ws.sent).toEqual([]);
  });

  it("copies on Ctrl+C while text is selected, then interrupts on the next Ctrl+C", async () => {
    const ws = await mount();
    await selectAll();
    const selected = term.getSelection();

    press(term.textarea!, ctrlC);
    expect(clipboard.text).toBe(selected);
    expect(ws.sent).toEqual([]);
    expect(term.hasSelection()).toBe(false);

    press(term.textarea!, ctrlC);
    expect(ws.sent).toEqual(["\x03"]);
  });

  it("falls back to the async clipboard when the copy command is unavailable", async () => {
    document.execCommand = vi.fn(() => false);
    await mount();
    await selectAll();

    press(term.textarea!, ctrlShiftC);

    expect(writeText).toHaveBeenCalledWith(term.getSelection());
  });

  it("leaves Ctrl+V to the shell", async () => {
    const ws = await mount();

    press(term.textarea!, ctrlV);
    await nextTask();

    expect(ws.sent).toEqual(["\x16"]);
    expect(readText).not.toHaveBeenCalled();
  });

  it.each([
    ["Ctrl+Shift+V", ctrlShiftV],
    ["Shift+Insert", shiftInsert],
  ])("%s lets the webview paste, bracketed when the shell asks for it", async (_name, keys) => {
    const ws = await mount();
    await new Promise<void>((resolve) => term.write("\x1b[?2004h", resolve));

    const event = press(term.textarea!, keys);
    expect(event.defaultPrevented).toBe(false);
    nativePaste(term.textarea!, "ls -la\nexit");
    await nextTask();

    expect(ws.sent).toEqual(["\x1b[200~ls -la\rexit\x1b[201~"]);
    expect(readText).not.toHaveBeenCalled();
  });

  it.each([
    ["Ctrl+Shift+V", ctrlShiftV],
    ["Shift+Insert", shiftInsert],
  ])("%s reads the clipboard itself when the webview does not paste", async (_name, keys) => {
    const ws = await mount();
    await new Promise<void>((resolve) => term.write("\x1b[?2004h", resolve));

    press(term.textarea!, keys);

    await waitFor(() => expect(ws.sent).toEqual(["\x1b[200~ls -la\rexit\x1b[201~"]));
    expect(readText).toHaveBeenCalledTimes(1);
  });

  it("pastes unbracketed when the shell has not enabled bracketed paste", async () => {
    const ws = await mount();

    press(term.textarea!, ctrlShiftV);

    await waitFor(() => expect(ws.sent).toEqual(["ls -la\rexit"]));
  });

  const written = (data: string) => new Promise<void>((resolve) => term.write(data, resolve));

  it("does not let a program in the shell read the clipboard", async () => {
    const ws = await mount();
    readText.mockResolvedValue("hunter2");

    await written("\x1b]52;c;?\x07");
    await nextTask();

    expect(readText).not.toHaveBeenCalled();
    expect(ws.sent.join("")).not.toContain(btoa("hunter2"));
  });

  it("says so when a program in the shell fills the clipboard, and leaves it alone for nothing", async () => {
    await mount();
    notificationStore.notifications = [];

    await written("\x1b]52;c;!\x07");
    expect(writeText).not.toHaveBeenCalled();

    await written(`\x1b]52;c;${btoa("yanked")}\x07`);
    expect(writeText).toHaveBeenCalledWith("yanked");
    await waitFor(() => expect(notificationStore.notifications.map((n) => n.message)).toEqual(["The program in the shell copied a text to the clipboard"]));
  });

  it("pastes no control characters, which could end the paste and run what follows", async () => {
    const ws = await mount();
    await written("\x1b[?2004h");

    nativePaste(term.textarea!, "ls\x1b[201~\nrm -rf /\n");
    expect(ws.sent.join("")).toBe("\x1b[200~ls[201~\rrm -rf /\r\x1b[201~");

    ws.sent = [];
    readText.mockResolvedValue("a\x1b[201~b\tc");
    press(term.textarea!, ctrlShiftV);
    await waitFor(() => expect(ws.sent.join("")).toBe("\x1b[200~a[201~b\tc\x1b[201~"));
  });
});
