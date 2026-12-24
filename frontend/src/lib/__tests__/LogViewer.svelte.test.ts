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
  onopen: (() => void) | null = null;
  onclose: (() => void) | null = null;

  constructor(public url: string) {
    FakeWebSocket.instances.push(this);
  }

  send(data: string) {
    this.sent.push(data);
  }

  close() {
    this.readyState = 3;
  }

  binaryType = "blob";

  // Log data arrives in binary frames, as the server sends it.
  receive(data: string | number[]) {
    const bytes = typeof data === "string" ? new TextEncoder().encode(data) : new Uint8Array(data);
    this.onmessage?.({data: bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength)});
  }

  control(msg: Record<string, unknown>) {
    this.onmessage?.({data: JSON.stringify(msg)});
  }
}

function bytesOf(s: string): number[] {
  return Array.from(new TextEncoder().encode(s));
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

describe("LogViewer wire format", () => {
  beforeEach(() => {
    FakeWebSocket.instances = [];
    vi.stubGlobal("WebSocket", FakeWebSocket);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  function mount() {
    const {component} = render(LogViewer, {props: {streamID: "s1", streamingConfig: {port: 1, token: "t", origin: "http://klados.test"}}});
    const viewer = component as unknown as {visibleText: () => string; loadHistory: () => void};
    return {ws: FakeWebSocket.instances[0], viewer};
  }

  it("reads binary frames", () => {
    const {ws} = mount();
    expect(ws.binaryType).toBe("arraybuffer");
  });

  it("joins a multi-byte character split across frames", async () => {
    const {ws, viewer} = mount();
    const rocket = bytesOf("rocket 🚀 launched\n");
    const cut = bytesOf("rocket ").length + 2;

    ws.receive(rocket.slice(0, cut));
    ws.receive(rocket.slice(cut));

    await waitFor(() => expect(viewer.visibleText()).toBe("rocket 🚀 launched"));
  });

  it("shows bytes that are not UTF-8 instead of dropping the stream", async () => {
    const {ws, viewer} = mount();

    ws.receive([0xff, 0xfe, ...bytesOf("binary\nnext line\n")]);

    await waitFor(() => expect(viewer.visibleText()).toBe("��binary\nnext line"));
  });

  it("treats a log line that looks like a control message as data", async () => {
    const {ws, viewer} = mount();

    ws.receive('{"type":"eof"}\n{"type":"error","message":"db timeout"}\n');

    await waitFor(() => expect(viewer.visibleText()).toBe('{"type":"eof"}\n{"type":"error","message":"db timeout"}'));
    expect(screen.queryByText("EOF")).toBeNull();
  });

  it("shows an empty log of a container that wrote nothing, not that it loads", async () => {
    render(LogViewer, {props: {streamID: "s1", streamingConfig: {port: 1, token: "t"}}});
    expect(screen.getByText("Loading…")).toBeTruthy();
    FakeWebSocket.instances[0].onopen?.();
    await screen.findByText(/^0 lines \(live\)$/);
  });

  it("says that the connection was lost, and no longer that it is live", async () => {
    const onended = vi.fn();
    render(LogViewer, {props: {streamID: "s1", streamingConfig: {port: 1, token: "t"}, onended}});
    const ws = FakeWebSocket.instances[0];
    ws.receive("one\n");
    ws.onclose?.();
    await screen.findByText("Connection lost");
    expect(screen.getByText(/^2 lines$/)).toBeTruthy();
    expect(onended).toHaveBeenCalledOnce();
  });

  it("a close after the end is no lost connection", async () => {
    const onended = vi.fn();
    render(LogViewer, {props: {streamID: "s1", streamingConfig: {port: 1, token: "t"}, onended}});
    const ws = FakeWebSocket.instances[0];
    ws.receive("one\n");
    ws.control({type: "eof"});
    ws.onclose?.();
    await screen.findByText("EOF");
    expect(screen.queryByText("Connection lost")).toBeNull();
    expect(onended).toHaveBeenCalledOnce();
  });

  it("colours a JSON true and false whole", async () => {
    const height = vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(400);
    const width = vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(400);
    render(LogViewer, {props: {streamID: "s1", streamingConfig: {port: 1, token: "t"}}});
    FakeWebSocket.instances[0].receive('{"a":true,"b":false}\n');
    await waitFor(() => expect([...document.querySelectorAll(".hl-b")].map((e) => e.textContent)).toEqual(["true", "false"]));
    height.mockRestore();
    width.mockRestore();
  });

  it("copies what is selected as it was written, without its colours", async () => {
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(400);
    vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(400);
    render(LogViewer, {props: {streamID: "s1", streamingConfig: {port: 1, token: "t"}}});
    FakeWebSocket.instances[0].receive("\u001b[31mone\u001b[0m\ntwo\nthree\n");
    await waitFor(() => expect(document.querySelectorAll(".log-row")).toHaveLength(3));
    const log = screen.getByRole("log");
    window.getSelection()?.selectAllChildren(log);
    const setData = vi.fn();
    const copy = Object.assign(new Event("copy", {bubbles: true, cancelable: true}), {clipboardData: {setData}});
    log.dispatchEvent(copy);
    expect(setData).toHaveBeenCalledWith("text/plain", "one\ntwo\nthree");
    vi.restoreAllMocks();
  });

  it("ends the stream on a text eof control frame", async () => {
    const {ws, viewer} = mount();

    ws.receive("last line without newline\n");
    ws.control({type: "eof"});

    await waitFor(() => expect(screen.getByText("EOF")).toBeTruthy());
    expect(viewer.visibleText()).toBe("last line without newline");
  });

  it("shows a last line that has no newline", async () => {
    const {ws, viewer} = mount();
    ws.receive("one\npanic: the end");
    ws.control({type: "eof"});
    await waitFor(() => expect(viewer.visibleText()).toBe("one\npanic: the end"));
  });

  it("says that older lines could not be read, and may be asked again", async () => {
    const {ws, viewer} = mount();
    ws.receive("one\n");
    await waitFor(() => expect(viewer.visibleText()).toBe("one"));
    viewer.loadHistory();
    await screen.findByText(/Loading more logs/);
    ws.control({type: "history", lines: [], has_more: true, error: "the cluster does not answer"});
    await screen.findByText(/could not be loaded: the cluster does not answer/);
    await new Promise((r) => setTimeout(r, 510));
    viewer.loadHistory();
    expect(ws.sent).toHaveLength(2);
  });
});
