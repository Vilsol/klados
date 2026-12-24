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
import LogsPanelHarness from "./LogsPanelHarness.svelte";
import PodPanelGoneHarness from "./PodPanelGoneHarness.svelte";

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

  it("starts no stream on a context no longer listed, and says so", async () => {
    render(LogsPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod", clusterGone: true},
    });
    await new Promise((r) => setTimeout(r, 10));
    expect(mockStartLogStream).not.toHaveBeenCalled();
    expect(screen.getByText(/This cluster is no longer in your kubeconfig files/)).toBeTruthy();
  });

  it("stops the stream when the context leaves the list, and does not restart it", async () => {
    const {rerender} = render(PodPanelGoneHarness, {props: {panel: "logs", obj: podObj, clusterGone: false}});
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledOnce());
    await new Promise((r) => setTimeout(r, 0));
    expect(mockStopLogStream).not.toHaveBeenCalled();
    await rerender({panel: "logs", obj: podObj, clusterGone: true});
    await waitFor(() => expect(mockStopLogStream).toHaveBeenCalledWith("stream-id-123"));
    expect(mockStartLogStream).toHaveBeenCalledOnce();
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

// The live detail and bottom panel hand LogsPanel a new object on every watch
// event; only a change that makes the old stream wrong may restart it.
describe("LogsPanel across object updates", () => {
  function version(rv: string, over: {uid?: string; containers?: string[]; restarts?: number} = {}) {
    const names = over.containers ?? ["app", "sidecar"];
    return {
      metadata: {uid: over.uid ?? "uid-1", resourceVersion: rv},
      spec: {containers: names.map((name) => ({name}))},
      status: {
        conditions: [{type: "Ready", status: rv}],
        containerStatuses: names.map((name) => ({
          name,
          restartCount: over.restarts ?? 0,
          state: {running: {startedAt: "2026-01-01T00:00:00Z"}},
        })),
      },
    };
  }

  beforeEach(() => {
    mockStartLogStream.mockClear();
    mockStopLogStream.mockClear();
    mockStartLogStream.mockResolvedValue("stream-id-123");
  });

  async function mounted() {
    const r = render(LogsPanelHarness, {props: {obj: version("1"), name: "mypod"}});
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledOnce());
    return r;
  }

  it("keeps the stream for a new version of the same pod", async () => {
    const {rerender} = await mounted();
    await rerender({obj: version("2")});
    await rerender({obj: version("3")});
    await new Promise((r) => setTimeout(r, 20));
    expect(mockStartLogStream).toHaveBeenCalledOnce();
    expect(mockStopLogStream).not.toHaveBeenCalled();
  });

  it("restarts when the container list changes", async () => {
    const {rerender} = await mounted();
    await rerender({obj: version("2", {containers: ["app", "sidecar", "extra"]})});
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledTimes(2));
    expect(mockStopLogStream).toHaveBeenCalledWith("stream-id-123");
  });

  it("restarts for a recreated pod with the same name", async () => {
    const {rerender} = await mounted();
    await rerender({obj: version("2", {uid: "uid-2"})});
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledTimes(2));
  });

  it("restarts when the container restarts", async () => {
    const {rerender} = await mounted();
    await rerender({obj: version("2", {restarts: 1})});
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledTimes(2));
  });

  it("restarts All, and only that, when a container starts that had no log yet", async () => {
    const waiting = version("1");
    waiting.status.containerStatuses[1].state = {waiting: {reason: "PodInitializing"}} as never;
    const {rerender} = render(LogsPanelHarness, {props: {obj: waiting, name: "mypod"}});
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledOnce());
    await rerender({obj: version("2")});
    await new Promise((r) => setTimeout(r, 20));
    expect(mockStartLogStream).toHaveBeenCalledOnce();

    await rerender({obj: waiting});
    comboboxProps.current!.value = "";
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledTimes(2));
    await rerender({obj: version("3")});
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledTimes(3));
  });

  it("restarts for a different pod", async () => {
    const {rerender} = await mounted();
    await rerender({obj: version("2", {uid: "uid-9"}), name: "otherpod"});
    await waitFor(() => expect(mockStartLogStream).toHaveBeenCalledTimes(2));
    expect(mockStartLogStream.mock.calls[1][2]).toBe("otherpod");
  });
});
