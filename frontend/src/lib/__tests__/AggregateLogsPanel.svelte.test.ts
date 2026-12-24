import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import AggregateLogsPanel from "$lib/components/panels/AggregateLogsPanel.svelte";
import {LogsSocket} from "$lib/logs/__tests__/socket";

const props = {ctxName: "ctx", gvr: "apps.v1.deployments", namespace: "default", name: "web"};

beforeEach(() => {
  vi.stubGlobal("WebSocket", LogsSocket);
  LogsSocket.all = [];
});
afterEach(() => vi.unstubAllGlobals());

describe("AggregateLogsPanel", () => {
  it("shows the logs of a workload, each line with its pod and container", async () => {
    render(AggregateLogsPanel, {props});
    await waitFor(() => expect(LogsSocket.last?.sent).toHaveLength(1));
    expect(LogsSocket.last.sent[0]).toMatchObject({context: "ctx", gvr: "apps.v1.deployments", namespace: "default", name: "web", container: ""});
    LogsSocket.last.say({
      sources: [{from: 1, held: {pod: "web-1", container: "app"}}, {from: 2, held: {pod: "web-2", container: "app"}}],
      puts: [{at: "time", lines: [{f: 1, t: "1", x: "one"}]}, {at: "end", lines: [{x: "── Gone pod: web-1 ──"}]}, {at: "time", lines: [{f: 2, t: "2", x: "two"}]}],
      state: {pods: "1 pod, 1 gone"},
    });
    await screen.findByText("1 pod, 1 gone");
    expect(await screen.findByText("3 lines (live)")).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", {name: "Pod prefix"}));
    expect(LogsSocket.all).toHaveLength(1);
  });

  it("asks for the pods that labels select, as a block of a template does", async () => {
    render(AggregateLogsPanel, {props: {ctxName: "ctx", namespace: "shop", labels: {app: "web"}, container: "app", follow: false, previous: true, tail: 20}});
    await waitFor(() => expect(LogsSocket.last?.sent).toHaveLength(1));
    expect(LogsSocket.last.sent[0]).toMatchObject({name: "", labels: {app: "web"}, container: "app", once: true, previous: true, lines: 20});
  });

  it("starts nothing on a context no longer listed, and says so", async () => {
    const {rerender} = render(AggregateLogsPanel, {props});
    await waitFor(() => expect(LogsSocket.all).toHaveLength(1));
    await rerender({...props, clusterGone: true});
    expect(LogsSocket.last.readyState).toBe(3);
    expect(screen.getByText(/This cluster is no longer in your kubeconfig files/)).toBeTruthy();
    expect(LogsSocket.all).toHaveLength(1);
  });
});
