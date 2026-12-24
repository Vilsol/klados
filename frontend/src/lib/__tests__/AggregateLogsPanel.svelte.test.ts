import {describe, it, expect, vi} from "vitest";
import {render, screen, waitFor} from "@testing-library/svelte";

const {mockList} = vi.hoisted(() => ({mockList: vi.fn().mockResolvedValue([])}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({ListResources: mockList}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/logservice.js", () => ({
  StartLogStream: vi.fn(),
  StopLogStream: vi.fn(),
}));
vi.mock("$lib/stores/streaming.svelte", () => ({
  streamingStore: {config: {port: 9999, token: "t"}, logStreamUrl: (id: string) => `ws://x/${id}`},
}));

import {clusterStore} from "$lib/stores/cluster.svelte";
import AggregateLogsPanel from "$lib/components/panels/AggregateLogsPanel.svelte";

const deployment = {spec: {selector: {matchLabels: {app: "api"}}}};

describe("AggregateLogsPanel", () => {
  it("lists the pods of the workload", async () => {
    mockList.mockClear();
    render(AggregateLogsPanel, {props: {obj: deployment, ctxName: "ctx", namespace: "default", name: "api"}});
    await waitFor(() => expect(mockList).toHaveBeenCalledWith("ctx", "core.v1.pods", "default"));
  });

  it("ends a pod's log once, with its last words, and says what failed", async () => {
    const sockets: {onmessage?: (e: {data: unknown}) => void; onclose?: () => void; close(): void}[] = [];
    vi.stubGlobal("WebSocket", class {
      constructor() {
        sockets.push(this as never);
      }
      close() {
        (this as {onclose?: () => void}).onclose?.();
      }
    });
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(600);
    vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(600);
    mockList.mockResolvedValueOnce([
      {metadata: {name: "api-1", labels: {app: "api"}}},
      {metadata: {name: "web-1", labels: {app: "web"}}},
    ]);
    render(AggregateLogsPanel, {props: {obj: deployment, ctxName: "ctx", namespace: "default", name: "api"}});
    await waitFor(() => expect(sockets).toHaveLength(1));
    sockets[0].onmessage?.({data: JSON.stringify({type: "error", message: "sidecar has no log"})});
    sockets[0].onmessage?.({data: new TextEncoder().encode("one\npanic: the end").buffer});
    sockets[0].onmessage?.({data: JSON.stringify({type: "eof"})});
    await screen.findByText(/panic: the end/);
    expect(screen.getByText(/sidecar has no log/)).toBeTruthy();
    expect(screen.getAllByText(/stream ended/)).toHaveLength(1);
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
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
