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

// Plays the exec server: delivers output while not paused, honouring the
// flow-control messages the terminal sends.
class FakeWebSocket {
  static OPEN = 1;
  static instances: FakeWebSocket[] = [];
  readyState = 1;
  binaryType = "blob";
  controls: string[] = [];
  paused = false;
  onopen: (() => void) | null = null;
  onmessage: ((e: {data: unknown}) => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: (() => void) | null = null;

  constructor(public url: string) {
    FakeWebSocket.instances.push(this);
  }

  send(data: Uint8Array | string) {
    if (typeof data !== "string") {
      return;
    }
    const {type} = JSON.parse(data);
    if (type === "pause" || type === "resume") {
      this.controls.push(type);
      this.paused = type === "pause";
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

const nextTask = () => new Promise((r) => setTimeout(r, 0));

describe("Terminal flow control", () => {
  let written = 0;
  let parsed = 0;
  let maxUnparsed = 0;
  // A terminal left from an earlier test may still be parsing; its callbacks
  // must not count here.
  let generation = 0;

  beforeEach(() => {
    FakeWebSocket.instances = [];
    written = parsed = maxUnparsed = 0;
    const gen = ++generation;
    vi.stubGlobal("WebSocket", FakeWebSocket);
    vi.stubGlobal("ResizeObserver", SizedResizeObserver);

    const write = XTerm.prototype.write;
    vi.spyOn(XTerm.prototype, "write").mockImplementation(function (this: XTerm, data: string | Uint8Array, cb?: () => void) {
      written += data.length;
      maxUnparsed = Math.max(maxUnparsed, written - parsed);
      write.call(this, data, () => {
        if (gen !== generation) {
          return;
        }
        parsed += data.length;
        cb?.();
      });
    });
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("keeps a 64 MB burst far below xterm's 50 MB discard limit and loses none of it", async () => {
    render(Terminal, {props: {sessionID: "s1", streamingConfig: {port: 1, token: "", origin: "http://klados.test"}}});
    const ws = FakeWebSocket.instances[0];

    const line = new TextEncoder().encode("x".repeat(126) + "\r\n");
    const chunk = new Uint8Array(32 * 1024);
    for (let i = 0; i < chunk.length; i += line.length) {
      chunk.set(line.subarray(0, Math.min(line.length, chunk.length - i)), i);
    }
    const total = 64 * 1024 * 1024;
    let sent = 0;
    while (sent < total) {
      if (ws.paused) {
        await nextTask();
        continue;
      }
      ws.onmessage!({data: chunk.slice().buffer});
      sent += chunk.length;
    }

    await waitFor(() => expect(parsed).toBe(written), {timeout: 120_000});
    expect(sent).toBe(total);
    expect(maxUnparsed).toBeLessThan(1024 * 1024);
    expect(ws.controls.length).toBeGreaterThan(2);
    expect(ws.controls.at(-1)).toBe("resume");
    expect(ws.controls.every((c, i) => c === (i % 2 === 0 ? "pause" : "resume"))).toBe(true);
  }, 180_000);

  it("never pauses for output that xterm keeps up with", async () => {
    render(Terminal, {props: {sessionID: "s1", streamingConfig: {port: 1, token: "", origin: "http://klados.test"}}});
    const ws = FakeWebSocket.instances[0];

    for (let i = 0; i < 64; i++) {
      ws.onmessage!({data: new TextEncoder().encode(`line ${i}\r\n`).buffer});
      await nextTask();
    }
    await waitFor(() => expect(parsed).toBe(written));

    expect(ws.controls).toEqual([]);
  });
});
