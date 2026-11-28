import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, screen, waitFor, cleanup} from "@testing-library/svelte";
import {LogViewer, MAX_LOG_LINES} from "@klados/ui";

class FakeWebSocket {
  static OPEN = 1;
  static instances: FakeWebSocket[] = [];
  readyState = 1;
  sent: string[] = [];
  onmessage: ((e: {data: unknown}) => void) | null = null;
  onerror: (() => void) | null = null;

  constructor(public url: string) {
    FakeWebSocket.instances.push(this);
  }

  send(data: string) {
    this.sent.push(data);
  }

  close() {
    this.readyState = 3;
  }

  receive(text: string) {
    this.onmessage?.({data: text});
  }
}

function numbered(from: number, to: number): string {
  let out = "";
  for (let i = from; i < to; i++) {
    out += `line ${i}\n`;
  }
  return out;
}

describe("LogViewer line limit", () => {
  beforeEach(() => {
    FakeWebSocket.instances = [];
    vi.stubGlobal("WebSocket", FakeWebSocket);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it("has a default cap", () => {
    expect(MAX_LOG_LINES).toBe(50_000);
  });

  it("drops the oldest lines past the cap and says so", async () => {
    const {component} = render(LogViewer, {props: {streamID: "s1", streamingConfig: {port: 1, token: "t", origin: "http://klados.test"}, maxLines: 100}});
    const ws = FakeWebSocket.instances[0];

    ws.receive(numbered(0, 150));

    await waitFor(() => expect(screen.getByText(/older lines dropped/)).toBeTruthy());
    const footer = screen.getByText(/lines \(live\)/).textContent ?? "";
    const kept = Number(footer.match(/^([\d,]+) lines/)?.[1].replace(/,/g, ""));
    expect(kept).toBeLessThanOrEqual(100);
    expect(screen.getByText(/older lines dropped/).textContent).toContain(String(150 - kept));

    ws.receive(numbered(150, 250));
    await waitFor(() => {
      const text = screen.getByText(/lines \(live\)/).textContent ?? "";
      expect(Number(text.match(/^([\d,]+) lines/)?.[1].replace(/,/g, ""))).toBeLessThanOrEqual(100);
    });

    (component as unknown as {loadHistory: () => void}).loadHistory();
    expect(ws.sent.some((m) => m.includes("load_history"))).toBe(false);
  });
});
