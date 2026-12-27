import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, waitFor, fireEvent, cleanup} from "@testing-library/svelte";
import {Code, ConnectError} from "@connectrpc/connect";

const {mockOpenExecSession, mockCloseExecSession, mockStop, mockReplace, mockSpawn, mockAttachTab} = vi.hoisted(() => ({
  mockOpenExecSession: vi.fn().mockResolvedValue("session-id-abc"),
  mockCloseExecSession: vi.fn().mockResolvedValue(undefined),
  mockStop: vi.fn().mockResolvedValue(undefined),
  mockReplace: vi.fn(),
  mockSpawn: vi.fn(),
  mockAttachTab: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/execservice.js", () => ({
  OpenExecSession: mockOpenExecSession,
  CloseExecSession: mockCloseExecSession,
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/volumebrowserservice.js", () => ({
  Stop: (...a: unknown[]) => mockStop(...a),
  Replace: (...a: unknown[]) => mockReplace(...a),
  Spawn: (...a: unknown[]) => mockSpawn(...a),
  AttachTab: (...a: unknown[]) => mockAttachTab(...a),
}));

vi.mock("$lib/stores/streaming.svelte", () => ({
  streamingStore: {config: {port: 9999, token: "test-token"}},
}));

vi.mock("@klados/ui", () => ({
  Terminal: vi.fn(),
  Combobox: vi.fn(),
}));

import TerminalPanel from "$lib/components/panels/TerminalPanel.svelte";
import PodPanelGoneHarness from "./PodPanelGoneHarness.svelte";

const podObj = {
  spec: {
    containers: [{name: "app"}, {name: "worker"}],
    initContainers: [],
  },
};

describe("TerminalPanel", () => {
  beforeEach(() => {
    mockOpenExecSession.mockClear();
    mockCloseExecSession.mockClear();
    mockOpenExecSession.mockResolvedValue("session-id-abc");
  });

  it("renders container selector", async () => {
    const {Combobox} = await import("@klados/ui");
    render(TerminalPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    // Combobox receives container options
    expect(Combobox).toHaveBeenCalled();
  });

  it("renders shell selector buttons", () => {
    render(TerminalPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    expect(screen.getAllByRole("button").filter((b) => b.ariaPressed).map((b) => [b.textContent?.trim(), b.ariaPressed])).toEqual([
      ["Automatic", "true"], ["zsh", "false"], ["bash", "false"], ["ash", "false"], ["sh", "false"],
    ]);
  });

  it("renders Connect button", () => {
    render(TerminalPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    expect(screen.getByText("Connect")).toBeTruthy();
  });

  function getConnectBtn() {
    return waitFor(() => {
      const b = screen.getByText("Connect") as HTMLButtonElement;
      expect(b.disabled).toBe(false);
      return b;
    });
  }

  it("opens no shell on a context no longer listed, and says so", async () => {
    render(TerminalPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod", clusterGone: true},
    });
    expect(screen.queryByText("Connect")).toBeNull();
    expect(screen.getByText(/This cluster is no longer in your kubeconfig files/)).toBeTruthy();
    expect(mockOpenExecSession).not.toHaveBeenCalled();
  });

  it("stops sending input to an open shell once its context leaves the list", async () => {
    const {Terminal} = await import("@klados/ui");
    const terminal = Terminal as unknown as ReturnType<typeof vi.fn>;
    terminal.mockClear();
    const {rerender} = render(PodPanelGoneHarness, {props: {panel: "terminal", obj: podObj, clusterGone: false}});
    await fireEvent.click(await getConnectBtn());
    await waitFor(() => expect(terminal).toHaveBeenCalled());
    const props = terminal.mock.calls.at(-1)?.[1] as {inputBlocked?: boolean};
    expect(props.inputBlocked).toBe(false);

    await rerender({panel: "terminal", obj: podObj, clusterGone: true});
    expect(props.inputBlocked).toBe(true);
    expect(screen.getByText(/This cluster is no longer in your kubeconfig files/)).toBeTruthy();
    expect((screen.getByLabelText("New terminal session") as HTMLButtonElement).disabled).toBe(true);
    expect(mockCloseExecSession).not.toHaveBeenCalled();
  });

  it("calls OpenExecSession with correct args on Connect click", async () => {
    render(TerminalPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    await fireEvent.click(await getConnectBtn());
    await waitFor(() => expect(mockOpenExecSession).toHaveBeenCalledOnce());
    expect(mockOpenExecSession).toHaveBeenCalledWith("ctx", "default", "mypod", "app", "auto");
  });

  it("shows error when OpenExecSession rejects", async () => {
    mockOpenExecSession.mockRejectedValueOnce(new Error("pod not found"));
    render(TerminalPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    await fireEvent.click(await getConnectBtn());
    await waitFor(() => expect(screen.getByText("pod not found")).toBeTruthy());
  });

  // The server refuses a shell on a read-only cluster; the panel shows its
  // message as sent, without connect's "[code]" prefix.
  it("shows the server's read-only refusal", async () => {
    mockOpenExecSession.mockRejectedValueOnce(
      new ConnectError('opening a shell refused: cluster "prod · b.yaml" is read-only', Code.PermissionDenied),
    );
    render(TerminalPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    await fireEvent.click(await getConnectBtn());
    await waitFor(() =>
      expect(screen.getByText('opening a shell refused: cluster "prod · b.yaml" is read-only')).toBeTruthy(),
    );
  });

  it("changes shell when clicking different shell button", async () => {
    render(TerminalPanel, {
      props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"},
    });
    await fireEvent.click(screen.getByText("zsh"));
    await fireEvent.click(await getConnectBtn());
    await waitFor(() => expect(mockOpenExecSession).toHaveBeenCalledOnce());
    expect(mockOpenExecSession).toHaveBeenCalledWith("ctx", "default", "mypod", "app", "zsh");
    cleanup();

    // It stays chosen for the next terminal.
    render(TerminalPanel, {props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "other"}});
    await fireEvent.click(await getConnectBtn());
    await waitFor(() => expect(mockOpenExecSession).toHaveBeenLastCalledWith("ctx", "default", "other", "app", "zsh"));
    cleanup();
    render(TerminalPanel, {props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "other"}});
    await fireEvent.click(screen.getByText("Automatic"));
  });
});

// The pod as its live watch hands it over (LivePodPanel).
function pendingPod(name: string, phase: string, status: Record<string, unknown>) {
  return {...podObj, metadata: {namespace: "ns1", name}, status: {phase, containerStatuses: [{name: "browser", ...status}]}};
}

describe("TerminalPanel (terminal-pending lifecycle)", () => {
  it("transitions tab.kind to 'terminal' when pod is Running + Ready", async () => {
    const {bottomPanelStore} = await import("$lib/stores/bottom-panel.svelte");

    // Register a tab so setKind has a target.
    const tabId = bottomPanelStore.addTab({
      kind: "terminal-pending",
      ctxName: "ctx",
      gvr: "core.v1.pods",
      namespace: "ns1",
      name: "pvc-browser-1",
      resourceKind: "Pod",
      resourceName: "pvc-browser-1",
      obj: {},
      managedId: "mgd-1",
    });

    const props = {
      ctxName: "ctx",
      namespace: "ns1",
      name: "pvc-browser-1",
      tabId,
      tabKind: "terminal-pending" as const,
      managedId: "mgd-1",
    };
    const {rerender} = render(TerminalPanel, {
      props: {
        ...props,
        obj: pendingPod("pvc-browser-1", "Pending", {ready: false, state: {waiting: {reason: "ContainerCreating"}}}),
      },
    });

    // Initial: waiting UI visible.
    await waitFor(() => expect(screen.getByTestId("pending-waiting")).toBeTruthy());

    // The watch hands over the pod, now Running + Ready.
    await rerender({...props, obj: pendingPod("pvc-browser-1", "Running", {ready: true, state: {running: {startedAt: "now"}}})});

    await waitFor(() => {
      const tab = bottomPanelStore.tabs.find((t) => t.id === tabId);
      expect(tab?.kind).toBe("terminal");
    });

    bottomPanelStore.closeTab(tabId);
  });

  it.each([
    ["no node takes it", {phase: "Pending", conditions: [{type: "PodScheduled", status: "False", reason: "Unschedulable", message: "0/3 nodes are available"}]}, 65_000, "0/3 nodes are available"],
    ["it crashes", {phase: "Running", containerStatuses: [{name: "browser", ready: false, state: {waiting: {reason: "CrashLoopBackOff", message: "back-off"}}}]}, 65_000, "back-off"],
    ["it failed", {phase: "Failed", reason: "Evicted", message: "The node was low on resource"}, 0, "The node was low on resource"],
  ])("offers a way out when %s", async (_, status, after, message) => {
    vi.useFakeTimers();
    render(TerminalPanel, {
      props: {obj: {...podObj, metadata: {}, status}, ctxName: "ctx", namespace: "ns1", name: "p", tabId: "t", tabKind: "terminal-pending", managedId: "m"},
    });
    await vi.advanceTimersByTimeAsync(after);
    vi.useRealTimers();
    expect(screen.getByTestId("pending-error")).toBeTruthy();
    expect(screen.getByText(message)).toBeTruthy();
    expect(screen.getByText("Delete & Retry")).toBeTruthy();
  });

  it("renders error block with Delete and Delete & Retry after stuck ImagePullBackOff", async () => {
    vi.useFakeTimers();
    const now = Date.UTC(2026, 0, 1, 12, 0, 0);
    vi.setSystemTime(now);

    render(TerminalPanel, {
      props: {
        obj: pendingPod("stuck-pod", "Pending", {ready: false, state: {waiting: {reason: "ImagePullBackOff", message: "Back-off pulling image foo"}}}),
        ctxName: "ctx",
        namespace: "ns1",
        name: "stuck-pod",
        tabId: "tab-stuck",
        tabKind: "terminal-pending",
        managedId: "mgd-stuck",
      },
    });

    // Advance past the 60s stuck timeout. The $effect ticks every second.
    await vi.advanceTimersByTimeAsync(65_000);

    await waitFor(() => expect(screen.getByTestId("pending-error")).toBeTruthy());
    expect(screen.getByText("Delete")).toBeTruthy();
    expect(screen.getByText("Delete & Retry")).toBeTruthy();

    vi.useRealTimers();
  });

  it("Delete click: calls Stop exactly once via closeTab and removes the tab", async () => {
    vi.useFakeTimers();
    vi.setSystemTime(Date.UTC(2026, 0, 2, 12, 0, 0));
    mockStop.mockClear();

    const {bottomPanelStore} = await import("$lib/stores/bottom-panel.svelte");
    const tabId = bottomPanelStore.addTab({
      kind: "terminal-pending",
      ctxName: "ctx",
      gvr: "core.v1.pods",
      namespace: "ns1",
      name: "stuck-del",
      resourceKind: "Pod",
      resourceName: "stuck-del",
      obj: {},
      managedId: "mgd-del",
    });

    render(TerminalPanel, {
      props: {
        obj: pendingPod("stuck-del", "Pending", {ready: false, state: {waiting: {reason: "ImagePullBackOff", message: "no"}}}),
        ctxName: "ctx",
        namespace: "ns1",
        name: "stuck-del",
        tabId,
        tabKind: "terminal-pending",
        managedId: "mgd-del",
      },
    });

    await vi.advanceTimersByTimeAsync(65_000);
    await waitFor(() => expect(screen.getByText("Delete")).toBeTruthy());

    vi.useRealTimers();
    await fireEvent.click(screen.getByText("Delete"));

    await waitFor(() => expect(bottomPanelStore.tabs.find((t) => t.id === tabId)).toBeUndefined());
    expect(mockStop).toHaveBeenCalledTimes(1);
    expect(mockStop).toHaveBeenCalledWith("mgd-del");
  });

  it("Delete & Retry click: calls Replace, removes old tab, adds new terminal-pending tab", async () => {
    vi.useFakeTimers();
    vi.setSystemTime(Date.UTC(2026, 0, 3, 12, 0, 0));
    mockStop.mockClear();
    mockReplace.mockReset();
    mockReplace.mockResolvedValue({id: "new-mgd", namespace: "ns1", podName: "pvc-browser-new"});
    mockAttachTab.mockClear();

    const {bottomPanelStore} = await import("$lib/stores/bottom-panel.svelte");
    const {volumeBrowserStore} = await import("$lib/stores/volumeBrowser.svelte");

    // Seed a known lastRequests entry so retry has the original request.
    volumeBrowserStore.lastRequests.set("mgd-retry", {
      contextName: "ctx",
      namespace: "ns1",
      pvcName: "data-pvc",
    } as unknown as Parameters<typeof volumeBrowserStore.lastRequests.set>[1]);

    const oldTabId = bottomPanelStore.addTab({
      kind: "terminal-pending",
      ctxName: "ctx",
      gvr: "core.v1.pods",
      namespace: "ns1",
      name: "stuck-retry",
      resourceKind: "Pod",
      resourceName: "stuck-retry",
      obj: {},
      managedId: "mgd-retry",
    });

    render(TerminalPanel, {
      props: {
        obj: pendingPod("stuck-retry", "Pending", {ready: false, state: {waiting: {reason: "ImagePullBackOff", message: "no"}}}),
        ctxName: "ctx",
        namespace: "ns1",
        name: "stuck-retry",
        tabId: oldTabId,
        tabKind: "terminal-pending",
        managedId: "mgd-retry",
      },
    });

    await vi.advanceTimersByTimeAsync(65_000);
    await waitFor(() => expect(screen.getByText("Delete & Retry")).toBeTruthy());

    vi.useRealTimers();
    await fireEvent.click(screen.getByText("Delete & Retry"));

    await waitFor(() => expect(mockReplace).toHaveBeenCalledTimes(1));
    expect(mockReplace).toHaveBeenCalledWith("mgd-retry", expect.objectContaining({contextName: "ctx", pvcName: "data-pvc"}));

    await waitFor(() => expect(bottomPanelStore.tabs.find((t) => t.id === oldTabId)).toBeUndefined());
    // A new terminal-pending tab for the new managedId should have been added.
    await waitFor(() => {
      const newTab = bottomPanelStore.tabs.find((t) => t.managedId === "new-mgd");
      expect(newTab).toBeTruthy();
      expect(newTab?.kind).toBe("terminal-pending");
    });
    // Server-side Replace already tore down the old pod — no Stop RPC for old managedId.
    expect(mockStop).not.toHaveBeenCalledWith("mgd-retry");

    // Cleanup
    const newTab = bottomPanelStore.tabs.find((t) => t.managedId === "new-mgd");
    if (newTab) bottomPanelStore.closeTab(newTab.id, {skipStop: true});
  });
});
