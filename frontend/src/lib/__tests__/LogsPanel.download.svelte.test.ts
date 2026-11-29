import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, screen, waitFor, cleanup, fireEvent} from "@testing-library/svelte";

vi.mock("$api/github.com/Vilsol/klados/internal/services/logservice.js", () => ({
  StartLogStream: vi.fn().mockResolvedValue("stream-1"),
  StopLogStream: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/logs/models.js", () => ({
  LogOptions: class LogOptions {
    constructor(opts: unknown) {
      Object.assign(this, opts);
    }
  },
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  GetCapabilities: vi.fn(() => new Promise(() => {})),
}));

import LogsPanel from "$lib/components/panels/LogsPanel.svelte";
import {capabilitiesStore} from "$lib/stores/capabilities.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";

class FakeWebSocket {
  static OPEN = 1;
  static instances: FakeWebSocket[] = [];
  readyState = 1;
  binaryType = "blob";
  onmessage: ((e: {data: unknown}) => void) | null = null;
  onerror: (() => void) | null = null;

  constructor(public url: string) {
    FakeWebSocket.instances.push(this);
  }

  send() {}

  close() {
    this.readyState = 3;
  }
}

const pod = {
  spec: {containers: [{name: "app"}]},
  status: {
    containerStatuses: [
      {name: "app", state: {running: {}}, lastState: {terminated: {exitCode: 1}}},
    ],
  },
};

const fetchMock = vi.fn();

function renderPanel() {
  return render(LogsPanel, {props: {obj: pod, ctxName: "ctx", namespace: "ns", name: "pod"}});
}

async function choose(option: "All" | "Visible") {
  await fireEvent.click(screen.getByText("Download ↓"));
  await fireEvent.click(screen.getByText(option));
}

function lastRequest(): {url: URL; init: RequestInit} {
  const [url, init] = fetchMock.mock.calls.at(-1) ?? [];
  return {url: new URL(url), init};
}

describe("LogsPanel downloads", () => {
  beforeEach(() => {
    FakeWebSocket.instances = [];
    vi.stubGlobal("WebSocket", FakeWebSocket);
    vi.stubGlobal("fetch", fetchMock);
    fetchMock.mockReset();
    notificationStore.notifications = [];
    capabilitiesStore.nativeDialogs = true;
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("saves All through the native dialog with the panel's options", async () => {
    fetchMock.mockResolvedValue(new Response(JSON.stringify({path: "/home/me/pod.log"}), {status: 200}));
    renderPanel();

    await fireEvent.click(screen.getByLabelText("Previous"));
    await choose("All");

    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    const {url, init} = lastRequest();
    expect(init.method).toBe("POST");
    expect(url.pathname).toBe("/save/logs");
    expect(Object.fromEntries(url.searchParams)).toEqual({
      context: "ctx",
      namespace: "ns",
      pod: "pod",
      container: "app",
      previous: "true",
      timestamps: "false",
    });
    await waitFor(() =>
      expect(notificationStore.notifications.some((n) => n.message.includes("/home/me/pod.log"))).toBe(true),
    );
  });

  it("reports a failed save instead of staying silent", async () => {
    fetchMock.mockResolvedValue(new Response("pod not found", {status: 502}));
    renderPanel();

    await choose("All");

    await waitFor(() =>
      expect(notificationStore.notifications.some((n) => n.type === "error" && n.details?.includes("pod not found"))).toBe(true),
    );
  });

  it("says nothing when the dialog is cancelled", async () => {
    fetchMock.mockResolvedValue(new Response(null, {status: 204}));
    renderPanel();

    await choose("All");

    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    await new Promise((r) => setTimeout(r, 10));
    expect(notificationStore.notifications).toEqual([]);
  });

  it("lets the browser download All in server mode", async () => {
    capabilitiesStore.nativeDialogs = false;
    const clicked: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      clicked.push(this.href);
    });
    renderPanel();

    await choose("All");

    expect(fetchMock).not.toHaveBeenCalled();
    expect(clicked).toHaveLength(1);
    const url = new URL(clicked[0]);
    expect(url.pathname).toBe("/download/logs");
    expect(url.searchParams.get("container")).toBe("app");
    expect(url.searchParams.get("pod")).toBe("pod");
  });

  it("saves the visible lines through the native dialog, honoring the timestamp toggle", async () => {
    fetchMock.mockResolvedValue(new Response(JSON.stringify({path: "/home/me/visible.log"}), {status: 200}));
    renderPanel();

    await waitFor(() => expect(FakeWebSocket.instances).toHaveLength(1));
    const data = new TextEncoder().encode("2026-01-01T00:00:00Z first ✓\n2026-01-01T00:00:01Z second\n");
    FakeWebSocket.instances[0].onmessage?.({data: data.buffer});
    await waitFor(() => expect(screen.getByText(/2 lines/)).toBeTruthy());

    await choose("Visible");

    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    const {url, init} = lastRequest();
    expect(url.pathname).toBe("/save/text");
    expect(url.searchParams.get("filename")).toBe("ns-pod-app.log");
    expect(init.body).toBe("first ✓\nsecond");
  });
});
