import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, cleanup} from "@testing-library/svelte";
import {tick} from "svelte";

vi.unmock("@xterm/xterm");
vi.unmock("@xterm/addon-clipboard");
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
  input: string[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((e: {data: unknown}) => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: (() => void) | null = null;

  constructor(public url: string) {
    FakeWebSocket.instances.push(this);
  }

  send(data: Uint8Array | string) {
    if (typeof data !== "string") {
      this.input.push(new TextDecoder().decode(data));
    }
  }

  close() {
    this.readyState = 3;
  }
}

// Once its cluster is no longer listed, a terminal drops keystrokes instead
// of sending them to the shell (mutant N12).
describe("Terminal input", () => {
  let typed: ((data: string) => void) | undefined;

  beforeEach(() => {
    FakeWebSocket.instances = [];
    vi.stubGlobal("WebSocket", FakeWebSocket);
    typed = undefined;
    // The keystroke listener the terminal registers, called as xterm would.
    vi.spyOn(XTerm.prototype as unknown as {onData: object}, "onData", "get").mockReturnValue(((listener: (data: string) => void) => {
      typed = listener;
      return {dispose() {}};
    }) as never);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("sends keystrokes, and drops them while input is blocked", async () => {
    const {rerender} = render(Terminal, {props: {sessionID: "s1", streamingConfig: {port: 1, token: "", origin: "http://klados.test"}}});
    await tick();
    const type = (data: string) => typed?.(data);
    const ws = FakeWebSocket.instances[0];

    type("ls\r");
    expect(ws.input).toEqual(["ls\r"]);

    await rerender({inputBlocked: true});
    type("rm -rf /\r");
    expect(ws.input).toEqual(["ls\r"]);
  });
});
