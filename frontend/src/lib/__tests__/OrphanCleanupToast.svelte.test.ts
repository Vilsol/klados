import {describe, it, expect, beforeEach, vi} from "vitest";
import {render} from "@testing-library/svelte";
import {tick} from "svelte";

const triggerMock = vi.fn();
const cleanupMock = vi.fn();
const pushMock = vi.fn();
const dismissMock = vi.fn();

vi.mock("$api/github.com/Vilsol/klados/internal/services/volumebrowserservice.js", () => ({
  TriggerOrphanScan: (...args: unknown[]) => triggerMock(...args),
  CleanupOrphans: (...args: unknown[]) => cleanupMock(...args),
}));

const prefsMock = vi.fn();
vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetResolvedPrefs: (...args: unknown[]) => prefsMock(...args),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/cluster/models.js", async (importOriginal) => {
  const actual = (await importOriginal()) as Record<string, unknown>;
  return {
    ...actual,
    ConnectionStatus: {
      StatusDisconnected: 0,
      StatusConnecting: 1,
      StatusConnected: 2,
      StatusError: 3,
    },
  };
});

// Avoid loading the real cluster store (it pulls codemirror-json-schema via
// transitive imports from other components). vi.mock is hoisted, so use a
// top-level-safe shared object.
vi.mock("$lib/stores/cluster.svelte", () => {
  const state: {contexts: Array<Record<string, unknown>>; label: (id: string) => string} = {
    contexts: [],
    label: (id: string) => `${id.replace(/^k-/, "")} (label)`,
  };
  return {
    clusterStore: state,
    // Expose the underlying state for tests to mutate.
    __fake: state,
  };
});

vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {
    push: (...args: unknown[]) => {
      pushMock(...args);
      return "toast-id";
    },
    dismiss: (...args: unknown[]) => dismissMock(...args),
    error: vi.fn(),
  },
}));

import OrphanCleanupToast from "$lib/components/OrphanCleanupToast.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";
import {CONTEXT_GONE_MESSAGE} from "$lib/utils/errors";
import {Code, ConnectError} from "@connectrpc/connect";

const fakeCluster = clusterStore as unknown as {contexts: Array<Record<string, unknown>>};

// Contexts are addressed by id; the name only labels them.
function connectedCtx(id: string) {
  return {id, name: `name of ${id}`, cluster: "", user: "", namespace: "", status: 2};
}

describe("OrphanCleanupToast", () => {
  beforeEach(() => {
    triggerMock.mockReset();
    cleanupMock.mockReset();
    pushMock.mockReset();
    dismissMock.mockReset();
    prefsMock.mockReset();
    prefsMock.mockResolvedValue({readOnly: false});
    fakeCluster.contexts = [];
  });

  it("offers no clean-up on a read-only cluster, which would refuse it", async () => {
    triggerMock.mockResolvedValue([
      {contextName: "ctx-ro", namespace: "ns", podName: "p-ro-1", pvcName: "pvc-1", createdAt: "", sessionUuid: "s"},
    ]);
    prefsMock.mockResolvedValue({readOnly: true});
    fakeCluster.contexts = [connectedCtx("ctx-ro")];

    render(OrphanCleanupToast);
    await tick();
    await new Promise((r) => setTimeout(r, 10));

    expect(prefsMock).toHaveBeenCalledWith("ctx-ro");
    const actions = (pushMock.mock.calls[0][2] as {actions: Array<{label: string}>}).actions;
    expect(actions.map((a) => a.label)).toEqual(["Dismiss"]);
    expect(pushMock.mock.calls[0][2].details).toMatch(/read-only/);
  });

  it("calls TriggerOrphanScan on mount for each connected context", async () => {
    triggerMock.mockResolvedValue([]);
    fakeCluster.contexts = [connectedCtx("ctx-a"), connectedCtx("ctx-b")];

    render(OrphanCleanupToast);
    await tick();
    await new Promise((r) => setTimeout(r, 10));

    expect(triggerMock).toHaveBeenCalledTimes(2);
    expect(triggerMock).toHaveBeenCalledWith("ctx-a");
    expect(triggerMock).toHaveBeenCalledWith("ctx-b");
  });

  it("shows a toast when TriggerOrphanScan returns orphans", async () => {
    triggerMock.mockResolvedValue([
      {contextName: "ctx-a", namespace: "ns", podName: "p-unique-1", pvcName: "pvc-1", createdAt: "", sessionUuid: "s"},
    ]);
    fakeCluster.contexts = [connectedCtx("ctx-a")];

    render(OrphanCleanupToast);
    await tick();
    await new Promise((r) => setTimeout(r, 10));

    expect(pushMock).toHaveBeenCalledTimes(1);
    expect(pushMock.mock.calls[0][0]).toMatch(/leftover volume browser/);
    expect(pushMock.mock.calls[0][0]).toMatch(/on ctx-a \(label\)$/);
  });

  it("asks about pods that another klados may use by themselves, and names them when they are to go", async () => {
    const pod = {contextName: "ctx-u", namespace: "ns", pvcName: "pvc-1", createdAt: "", sessionUuid: "s"};
    triggerMock.mockResolvedValue([
      {...pod, podName: "p-sure", unsure: false},
      {...pod, podName: "p-maybe", unsure: true},
    ]);
    cleanupMock.mockResolvedValue(undefined);
    fakeCluster.contexts = [connectedCtx("ctx-u")];

    render(OrphanCleanupToast);
    await tick();
    await new Promise((r) => setTimeout(r, 10));

    type Shown = [string, string, {details: string; actions: Array<{label: string; onClick: () => void}>}];
    const [sure, unsure] = pushMock.mock.calls as Shown[];
    expect(pushMock).toHaveBeenCalledTimes(2);
    expect(sure[0]).toBe("Found 1 leftover volume browser pod on ctx-u (label)");
    expect(sure[2].details).not.toMatch(/p-maybe/);
    sure[2].actions[0].onClick();
    expect(cleanupMock).toHaveBeenLastCalledWith("ctx-u", []);

    expect(unsure[0]).toBe("1 volume browser pod on ctx-u (label) may be left over");
    expect(unsure[2].details).toContain("p-maybe");
    expect(unsure[2].details).toContain("only if no klados uses them");
    unsure[2].actions[0].onClick();
    expect(cleanupMock).toHaveBeenLastCalledWith("ctx-u", ["ns/p-maybe"]);
  });

  it("never shows a context id when the clean-up fails", async () => {
    triggerMock.mockResolvedValue([
      {contextName: "k-gone", namespace: "ns", podName: "p-gone-1", pvcName: "pvc-1", createdAt: "", sessionUuid: "s"},
    ]);
    cleanupMock.mockRejectedValue(new ConnectError('context "k-gone" is not loaded', Code.NotFound));
    fakeCluster.contexts = [connectedCtx("k-gone")];

    render(OrphanCleanupToast);
    await tick();
    await new Promise((r) => setTimeout(r, 10));
    const actions = (pushMock.mock.calls[0][2] as {actions: Array<{label: string; onClick: () => void}>}).actions;
    actions.find((a) => a.label === "Clean up")?.onClick();
    await new Promise((r) => setTimeout(r, 10));

    expect(notificationStore.error).toHaveBeenCalledWith("Failed to clean up orphans on gone (label)", CONTEXT_GONE_MESSAGE);
  });

  it("skips contexts that are not connected, or only for their port-forwards", async () => {
    triggerMock.mockResolvedValue([]);
    fakeCluster.contexts = [
      {id: "ctx-disc", name: "ctx-disc", cluster: "", user: "", namespace: "", status: 0},
      {...connectedCtx("ctx-forwards"), forForwards: true},
      connectedCtx("ctx-ok"),
    ];

    render(OrphanCleanupToast);
    await tick();
    await new Promise((r) => setTimeout(r, 10));

    expect(triggerMock).toHaveBeenCalledTimes(1);
    expect(triggerMock).toHaveBeenCalledWith("ctx-ok");
  });

  it("de-dupes a push event that fires after the on-mount pull for the same orphan set", async () => {
    const orphans = [
      {contextName: "ctx-z", namespace: "ns", podName: "p-dedup-1", pvcName: "pvc-1", createdAt: "", sessionUuid: "s"},
    ];
    triggerMock.mockResolvedValue(orphans);
    fakeCluster.contexts = [connectedCtx("ctx-z")];

    // Capture the Events.On handler so we can fire it manually.
    const {Events} = await import("@wailsio/runtime");
    const handlers = new Map<string, (e: {data?: unknown}) => void>();
    (Events.On as unknown as ReturnType<typeof vi.fn>).mockImplementation(
      (name: string, cb: (e: {data?: unknown}) => void) => {
        handlers.set(name, cb);
        return () => handlers.delete(name);
      },
    );

    render(OrphanCleanupToast);
    await tick();
    await new Promise((r) => setTimeout(r, 10));
    expect(pushMock).toHaveBeenCalledTimes(1);

    // Backend emits the same orphan set shortly after — should be suppressed.
    const handler = handlers.get("volumebrowser:orphans:ctx-z");
    expect(handler).toBeTruthy();
    handler?.({data: orphans});
    await tick();
    expect(pushMock).toHaveBeenCalledTimes(1);
  });
});
