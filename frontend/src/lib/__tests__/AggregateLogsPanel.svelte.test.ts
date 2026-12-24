import {afterEach, beforeEach, describe, it, expect, vi} from "vitest";
import {render, screen, waitFor} from "@testing-library/svelte";

const {mockList, mockStart} = vi.hoisted(() => ({mockList: vi.fn().mockResolvedValue([]), mockStart: vi.fn()}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({ListResources: mockList}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/logservice.js", () => ({
  StartLogStream: mockStart,
  StopLogStream: vi.fn(),
}));
vi.mock("$lib/stores/streaming.svelte", () => ({
  streamingStore: {config: {port: 9999, token: "t"}, logStreamUrl: (id: string) => `ws://x/${id}`},
}));

import {clusterStore} from "$lib/stores/cluster.svelte";
import AggregateLogsPanel from "$lib/components/panels/AggregateLogsPanel.svelte";
import {AggregateLogStore} from "$lib/stores/aggregate-logs.svelte";
import {podSelector} from "$lib/utils/pod-selector";

const deployment = {spec: {selector: {matchLabels: {app: "api"}}}};

describe("AggregateLogsPanel", () => {
  it("lists the pods of the workload", async () => {
    mockList.mockClear();
    render(AggregateLogsPanel, {props: {obj: deployment, ctxName: "ctx", namespace: "default", name: "api"}});
    await waitFor(() => expect(mockList).toHaveBeenCalledWith("ctx", "core.v1.pods", "default"));
  });

  it("looks for the pods again when the cluster is back", async () => {
    clusterStore.connectionStatus = {ctx: "error"};
    mockList.mockClear().mockRejectedValueOnce(new Error('cluster "prod" is unreachable'));
    render(AggregateLogsPanel, {props: {obj: deployment, ctxName: "ctx", namespace: "default", name: "api"}});
    await screen.findByText(/is unreachable/);
    clusterStore.connectionStatus = {ctx: "connected"};
    await screen.findByText("No matching pods found");
    expect(mockList).toHaveBeenCalledTimes(2);
    clusterStore.connectionStatus = {};
  });

  it("starts nothing on a context no longer listed, and says so", async () => {
    mockList.mockClear();
    render(AggregateLogsPanel, {props: {obj: deployment, ctxName: "ctx", namespace: "default", name: "api", clusterGone: true}});
    await new Promise((r) => setTimeout(r, 10));
    expect(mockList).not.toHaveBeenCalled();
    expect(screen.getByText(/This cluster is no longer in your kubeconfig files/)).toBeTruthy();
  });
});

class FakeSocket {
  static all: FakeSocket[] = [];
  binaryType = "";
  onmessage: ((e: {data: unknown}) => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: (() => void) | null = null;
  constructor(readonly url: string) {
    FakeSocket.all.push(this);
  }
  close() {}
}

const pod = (name: string, labels: Record<string, string>, more: object = {}) => ({
  metadata: {name, uid: `uid-${name}`, labels, ...more},
  status: {phase: "Running"},
});

describe("AggregateLogsPanel's pods", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal("WebSocket", FakeSocket);
    FakeSocket.all = [];
    mockList.mockReset();
    mockStart.mockReset().mockImplementation(async (_ctx, _ns, name) => `stream-${name}`);
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });
  const started = () => mockStart.mock.calls.map((c) => c[2]);
  const panel = (obj: object) => ({props: {obj, ctxName: "ctx", namespace: "default", name: "api"}});
  const settle = () => vi.advanceTimersByTimeAsync(2500);

  it("are none, and not all of the namespace, for a workload that selects none", async () => {
    mockList.mockResolvedValue([pod("other", {app: "other"})]);
    render(AggregateLogsPanel, panel({spec: {}}));
    await settle();
    expect(started()).toEqual([]);
    expect(screen.getByText("No matching pods found")).toBeTruthy();
  });

  it("are those of its Jobs for a CronJob", async () => {
    const owned = (uid: string) => ({ownerReferences: [{uid}]});
    mockList.mockImplementation(async (_ctx, gvr) =>
      gvr === "batch.v1.jobs"
        ? [{metadata: {name: "nightly-1", uid: "job-1", ...owned("cron")}}, {metadata: {name: "other", uid: "job-2"}}]
        : [pod("nightly-1-a", {}, owned("job-1")), pod("other-a", {}, owned("job-2")), pod("web", {})],
    );
    render(AggregateLogsPanel, panel({metadata: {uid: "cron"}, spec: {jobTemplate: {}}}));
    await settle();
    expect(started()).toEqual(["nightly-1-a"]);
  });

  it("come with a rollout, each once, and one that ends is said to end once", async () => {
    const waiting = {...pod("new", {app: "api"}), status: {phase: "Pending"}};
    mockList.mockResolvedValue([pod("old", {app: "api"}), waiting]);
    const {rerender} = render(AggregateLogsPanel, panel({...deployment, status: {readyReplicas: 1}}));
    await vi.advanceTimersByTimeAsync(0);
    expect(started()).toEqual(["old"]);

    mockList.mockResolvedValue([pod("new", {app: "api"})]);
    await rerender({obj: {...deployment, status: {readyReplicas: 2}}});
    FakeSocket.all[0].onmessage?.({data: '{"type":"eof"}'});
    FakeSocket.all[0].onclose?.();
    await settle();
    expect(started()).toEqual(["old", "new"]);
    expect(screen.getByText(/1\s+pod/)).toBeTruthy();
  });
});

describe("AggregateLogStore", () => {
  it("says once that a stream is over, and not of the pod's next one", () => {
    const store = new AggregateLogStore();
    store.addStream("a", "1", {} as WebSocket);
    expect([store.markEnded("a", "1"), store.markEnded("a", "1")]).toEqual([true, false]);
    store.addStream("a", "2", {} as WebSocket);
    expect(store.markEnded("a", "1")).toBe(false);
    expect(store.lines.map((l) => l.text)).toEqual(["[stream ended]"]);
  });
});

it("podSelector reads every operator", () => {
  const labels = {app: "api", tier: "web"};
  const says = (...matchExpressions: {key: string; operator: string; values?: string[]}[]) => podSelector({matchExpressions})?.(labels);
  expect(podSelector({})).toBeNull();
  expect(podSelector({matchLabels: {app: "api"}})?.(labels)).toBe(true);
  expect(podSelector({matchLabels: {app: "x"}})?.(labels)).toBe(false);
  expect(says({key: "tier", operator: "In", values: ["web"]}, {key: "app", operator: "Exists"})).toBe(true);
  expect(says({key: "tier", operator: "NotIn", values: ["web"]})).toBe(false);
  expect(says({key: "zone", operator: "NotIn", values: ["a"]}, {key: "zone", operator: "DoesNotExist"})).toBe(true);
});
