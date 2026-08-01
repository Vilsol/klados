import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, waitFor} from "@testing-library/svelte";

const {mockStartLogStream, mockStopLogStream} = vi.hoisted(() => ({
  mockStartLogStream: vi.fn().mockResolvedValue("stream-id-123"),
  mockStopLogStream: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/logservice.js", () => ({
  StartLogStream: mockStartLogStream,
  StopLogStream: mockStopLogStream,
}));

vi.mock("$api/github.com/Vilsol/klados/internal/logs/models.js", () => ({
  LogOptions: class LogOptions {
    constructor(opts: unknown) {
      Object.assign(this, opts);
    }
  },
  Streamer: class Streamer {
    static createFrom(source: unknown) {
      return source;
    }
  },
}));

vi.mock("$lib/stores/streaming.svelte", () => ({
  streamingStore: {config: {port: 9999, token: "test-token"}},
}));

// Capture the props object Svelte hands the Combobox. `bind:value` installs a
// real setter on it, so assigning through the capture simulates the user
// picking an option without rendering the actual widget.
const {comboboxProps} = vi.hoisted(() => ({comboboxProps: {current: null as Record<string, unknown> | null}}));

vi.mock("@klados/ui", () => ({
  LogViewer: vi.fn(),
  Combobox: vi.fn((_anchor: unknown, props: Record<string, unknown>) => {
    comboboxProps.current = props;
  }),
}));

import LogsPanel from "$lib/components/panels/LogsPanel.svelte";

// A running pod: LogsPanel gates log streaming on container readiness
// (state.running / terminated in status), so the fixture must report status
// for the auto-start path to fire.
const podObj = {
  spec: {
    containers: [{name: "app"}, {name: "sidecar"}],
    initContainers: [{name: "init-setup"}],
  },
  status: {
    containerStatuses: [
      {name: "app", state: {running: {startedAt: "2026-01-01T00:00:00Z"}}},
      {name: "sidecar", state: {running: {startedAt: "2026-01-01T00:00:00Z"}}},
    ],
    initContainerStatuses: [
      {name: "init-setup", state: {terminated: {exitCode: 0}}},
    ],
  },
};

// A pod with a `kubectl debug` ephemeral container. Kubelet reports its status
// under ephemeralContainerStatuses, not containerStatuses.
const podWithEphemeral = {
  spec: {
    containers: [{name: "app"}],
    ephemeralContainers: [{name: "debugger"}],
  },
  status: {
    containerStatuses: [
      {name: "app", state: {running: {startedAt: "2026-01-01T00:00:00Z"}}},
    ],
    ephemeralContainerStatuses: [
      {name: "debugger", state: {running: {startedAt: "2026-01-01T00:00:00Z"}}},
    ],
  },
};

describe("LogsPanel", () => {
  beforeEach(() => {
    mockStartLogStream.mockClear();
    mockStopLogStream.mockClear();
    mockStartLogStream.mockResolvedValue("stream-id-123");
  });

  it("renders container selector with all containers", async () => {
    const {Combobox} = await import("@klados/ui");
    render(LogsPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    // Combobox receives container options including init containers
    expect(Combobox).toHaveBeenCalled();
  });

  it("renders options: timestamps, previous", () => {
    render(LogsPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    expect(screen.getByText("Timestamps")).toBeTruthy();
    expect(screen.getByText("Previous")).toBeTruthy();
  });

  it("auto-starts log stream on mount", async () => {
    render(LogsPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledOnce());
    expect(mockStartLogStream).toHaveBeenCalledWith("ctx", "default", "mypod", expect.any(Object));
  });

  it("shows Connecting when stream is starting", () => {
    render(LogsPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    // "Connecting…" is shown while the stream is starting
    expect(screen.getByText("Connecting…")).toBeTruthy();
  });

  it("defaults to the pod's first container", async () => {
    render(LogsPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledOnce());
    expect(mockStartLogStream.mock.calls[0][3]).toMatchObject({container: "app"});
  });

  it("honours initialContainer over the default", async () => {
    render(LogsPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod", initialContainer: "sidecar"},
    });
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledOnce());
    expect(mockStartLogStream.mock.calls[0][3]).toMatchObject({container: "sidecar"});
  });

  it('streams every container when "All" is selected', async () => {
    render(LogsPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledOnce());
    mockStartLogStream.mockClear();

    // "All" is the empty container name — the backend fans out over the pod's
    // containers. Previously this was snapped back to the first container, so
    // the option did nothing.
    comboboxProps.current!.value = "";

    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalled());
    const lastCall = mockStartLogStream.mock.calls.at(-1);
    expect(lastCall?.[3]).toMatchObject({container: ""});
  });

  // Clicking an ephemeral container's square passes it as initialContainer. It
  // was absent from the container list, so resolveLogContainer silently fell
  // back to containers[0] and streamed a different container's logs.
  it("streams an ephemeral container rather than falling back to the first", async () => {
    render(LogsPanel, {
      props: {obj: podWithEphemeral, ctxName: "ctx", namespace: "default", name: "mypod", initialContainer: "debugger"},
    });
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledOnce());
    expect(mockStartLogStream.mock.calls[0][3]).toMatchObject({container: "debugger"});
  });

  it("offers ephemeral containers in the selector", () => {
    render(LogsPanel, {
      props: {obj: podWithEphemeral, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    const options = comboboxProps.current?.options as {value: string}[] | undefined;
    expect(options?.map((o) => o.value)).toContain("debugger");
  });

  it("shows error when StartLogStream rejects", async () => {
    mockStartLogStream.mockRejectedValueOnce(new Error("cluster offline"));
    render(LogsPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    // After rejection, "Connecting…" should disappear (starting = false)
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalled());
    // The error is not shown in the UI (silent failure), but starting resets
    await waitFor(() => expect(screen.queryByText("Connecting…")).toBeNull());
  });
});
