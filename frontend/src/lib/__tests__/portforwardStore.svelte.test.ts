import {describe, it, expect, vi, beforeEach} from "vitest";
import {Events} from "@wailsio/runtime";
import {Code, ConnectError} from "@connectrpc/connect";
import type {ForwardSpec} from "$lib/utils/portforward";

const {mockListForwards, notifyError} = vi.hoisted(() => ({
  mockListForwards: vi.fn(),
  notifyError: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/portforwardservice.js", () => ({
  ListForwards: mockListForwards,
}));

vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {error: notifyError, push: vi.fn()},
}));

vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {label: (id: string) => (id === "ctx" ? "prod · a.yaml" : "Unlisted cluster")},
}));

import {portForwardStore} from "$lib/stores/portforward.svelte";

function fwd(status: ForwardSpec["status"], extra: Partial<ForwardSpec> = {}): ForwardSpec {
  return {
    id: "f1",
    contextName: "ctx",
    namespace: "default",
    targetKind: "pod",
    targetName: "api-7f9c-x2",
    localPort: 8080,
    remotePort: 80,
    enabled: true,
    status,
    ...extra,
  };
}

describe("portForwardStore", () => {
  let handler: ((ev: {data?: unknown}) => void) | undefined;

  beforeEach(() => {
    vi.clearAllMocks();
    handler = undefined;
    vi.mocked(Events.On).mockImplementation(((name: string, cb: (ev: {data?: unknown}) => void) => {
      if (name.startsWith("portforward:")) {
        handler = cb;
      }
      return vi.fn();
    }) as unknown as typeof Events.On);
  });

  it("applies the snapshot carried by the updated event without re-listing", async () => {
    mockListForwards.mockResolvedValue([fwd("connecting")]);
    const release = await portForwardStore.subscribe("ctx");
    expect(portForwardStore.byContext.ctx[0].status).toBe("connecting");

    handler?.({data: [fwd("active", {podName: "api-7f9c-x2"})]});

    expect(portForwardStore.byContext.ctx[0].status).toBe("active");
    expect(mockListForwards).toHaveBeenCalledTimes(1);
    release();
  });

  it("keeps the newest state when an older list comes after it", async () => {
    let answer: (list: ForwardSpec[]) => void = () => {};
    mockListForwards.mockReturnValue(new Promise((r) => (answer = r)));
    const subscribed = portForwardStore.subscribe("ctx");
    handler?.({data: [fwd("active")]});
    answer([fwd("connecting")]);
    const release = await subscribed;
    expect(portForwardStore.byContext.ctx[0].status).toBe("active");
    release();
  });

  it("notifies once when a forward's target goes away", async () => {
    mockListForwards.mockResolvedValue([fwd("active")]);
    const release = await portForwardStore.subscribe("ctx");

    const gone = fwd("target-gone", {error: "pod api-7f9c-x2 no longer exists"});
    handler?.({data: [gone]});
    handler?.({data: [gone]});

    expect(notifyError).toHaveBeenCalledTimes(1);
    expect(notifyError.mock.calls[0][0]).toBe("Port forward pods/api-7f9c-x2 on prod · a.yaml stopped: its target is gone");
    expect(notifyError.mock.calls[0][1]).toBe("pod api-7f9c-x2 no longer exists");
    release();
  });

  it("notifies for a new forward that is already terminal in its first snapshot", async () => {
    mockListForwards.mockResolvedValue([]);
    const release = await portForwardStore.subscribe("ctx");

    handler?.({data: [fwd("target-gone", {error: "pod api-7f9c-x2 no longer exists"})]});
    release();

    expect(notifyError).toHaveBeenCalledTimes(1);
  });

  it("does not notify for a state that was already terminal when first loaded", async () => {
    mockListForwards.mockResolvedValue([fwd("failed", {error: "service ext has no pod selector"})]);
    const release = await portForwardStore.subscribe("ctx");
    expect(notifyError).not.toHaveBeenCalled();
    release();
    expect(portForwardStore.byContext.ctx).toBeUndefined();
  });

  it("keeps an empty list when the context is no longer loaded", async () => {
    mockListForwards.mockRejectedValue(new ConnectError('context "kgone" is not loaded', Code.NotFound));
    const release = await portForwardStore.subscribe("kgone");
    expect(portForwardStore.byContext.kgone).toBeUndefined();

    handler?.({});
    await portForwardStore.reload("kgone");

    expect(mockListForwards).toHaveBeenCalledTimes(3);
    expect(portForwardStore.byContext.kgone).toBeUndefined();
    expect(notifyError).not.toHaveBeenCalled();
    release();
  });

  it("re-lists when the event carries no snapshot", async () => {
    mockListForwards.mockResolvedValue([]);
    const release = await portForwardStore.subscribe("ctx");
    handler?.({});
    expect(mockListForwards).toHaveBeenCalledTimes(2);
    release();
  });
});
