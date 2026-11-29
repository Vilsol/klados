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

describe("Terminal copy", () => {
  let term: XTerm;
  let clipboard: {text: string | null};
  let writeText: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    FakeWebSocket.instances = [];
    vi.stubGlobal("WebSocket", FakeWebSocket);
    vi.stubGlobal("ResizeObserver", SizedResizeObserver);
    clipboard = {text: null};
    document.execCommand = emulateCopyCommand(clipboard);
    writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {value: {writeText}, configurable: true});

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
});
