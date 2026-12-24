import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import {LogsSocket, written} from "$lib/logs/__tests__/socket";

// Capture the props object Svelte hands the Combobox. `bind:value` installs a
// real setter on it, so assigning through the capture simulates the user
// picking an option without rendering the actual widget.
const {comboboxProps} = vi.hoisted(() => ({comboboxProps: {current: null as Record<string, unknown> | null}}));

vi.mock("@klados/ui", async (original) => ({
  ...(await original<Record<string, unknown>>()),
  Combobox: vi.fn((_anchor: unknown, props: Record<string, unknown>) => {
    comboboxProps.current = props;
  }),
}));

import LogsPanel from "$lib/components/panels/LogsPanel.svelte";
import LogsPanelHarness from "./LogsPanelHarness.svelte";
import PodPanelGoneHarness from "./PodPanelGoneHarness.svelte";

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

const props = {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"};
const settle = () => new Promise((r) => setTimeout(r, 10));

beforeEach(() => {
  vi.stubGlobal("WebSocket", LogsSocket);
  LogsSocket.all = [];
});
afterEach(() => vi.unstubAllGlobals());

/** What the panel asked for last, once it has asked so often. */
async function asked(times: number): Promise<Record<string, unknown>> {
  await waitFor(() => expect(LogsSocket.all).toHaveLength(times));
  await waitFor(() => expect(LogsSocket.last.sent).toHaveLength(1));
  return LogsSocket.last.sent[0];
}

describe("LogsPanel", () => {
  it("offers all containers, timestamps and previous", () => {
    render(LogsPanel, {props: {...props, obj: podWithEphemeral}});
    const options = comboboxProps.current?.options as {value: string}[] | undefined;
    expect(options?.map((o) => o.value)).toEqual(["", "app", "debugger"]);
    expect(screen.getByText("Timestamps")).toBeTruthy();
    expect(screen.getByText("Previous")).toBeTruthy();
  });

  it("starts no stream on a context no longer listed, and says so", async () => {
    render(LogsPanel, {props: {...props, clusterGone: true}});
    await settle();
    expect(LogsSocket.all).toHaveLength(0);
    expect(screen.getByText(/This cluster is no longer in your kubeconfig files/)).toBeTruthy();
  });

  it("stops the stream when the context leaves the list, and does not restart it", async () => {
    const {rerender} = render(PodPanelGoneHarness, {props: {panel: "logs", obj: podObj, clusterGone: false}});
    await asked(1);
    expect(LogsSocket.last.readyState).toBe(LogsSocket.OPEN);
    await rerender({panel: "logs", obj: podObj, clusterGone: true});
    await settle();
    expect(LogsSocket.all.map((s) => s.readyState)).toEqual([3]);
  });

  it("begins with the pod's first container, or the one it is given", async () => {
    render(LogsPanel, {props});
    expect(await asked(1)).toMatchObject({context: "ctx", gvr: "core.v1.pods", namespace: "default", name: "mypod", container: "app", previous: false});
    render(LogsPanel, {props: {...props, initialContainer: "sidecar"}});
    expect(await asked(2)).toMatchObject({container: "sidecar"});
    // Also a debug container: not the first one instead of it.
    render(LogsPanel, {props: {...props, obj: podWithEphemeral, initialContainer: "debugger"}});
    expect(await asked(3)).toMatchObject({container: "debugger"});
  });

  it("asks anew for All, whose lines say which container they are of, and for Previous", async () => {
    render(LogsPanel, {props});
    await asked(1);
    comboboxProps.current!.value = "";
    expect(await asked(2)).toMatchObject({container: "", held: []});
    expect(LogsSocket.all[0].readyState).toBe(3);
    LogsSocket.last.say(written("app", "hello"));
    await fireEvent.click(await screen.findByLabelText("Previous"));
    expect(await asked(3)).toMatchObject({container: "", previous: true});
  });

  it("says what is the matter, and has it tried again", async () => {
    render(LogsPanel, {props});
    await asked(1);
    LogsSocket.last.say({state: {text: "You may not read the logs of this pod", tone: "bad", retry: true}});
    expect((await screen.findByRole("status")).textContent).toContain("You may not read the logs");
    await fireEvent.click(screen.getByRole("button", {name: "Retry"}));
    expect(LogsSocket.last.sent.at(-1)).toEqual({type: "retry"});
    LogsSocket.last.say(written("app", "hello"));
    await waitFor(() => expect(screen.queryByRole("status")).toBeNull());
    expect(screen.getByText("1 lines (live)")).toBeTruthy();
  });

  it("keeps its lines while the cluster or klados is away", async () => {
    render(LogsPanel, {props});
    await asked(1);
    LogsSocket.last.say(written("app", "one", "two"));
    LogsSocket.last.say({state: {text: "The cluster does not answer. The log goes on when it is back", tone: "bad"}});
    await screen.findByText(/The cluster does not answer/);
    expect(screen.getByText("2 lines (live)")).toBeTruthy();
    LogsSocket.last.drop();
    expect(await screen.findByText("Connection lost")).toBeTruthy();
    expect(screen.getByText("2 lines")).toBeTruthy();
  });

  it("reads the full history when that is wanted", async () => {
    render(LogsPanel, {props});
    await asked(1);
    LogsSocket.last.say({...written("app", "two"), state: {older: true}});
    await screen.findByText("Scroll up to load more");
    await fireEvent.click(screen.getByText("Full history"));
    expect(LogsSocket.last.sent.at(-1)).toEqual({type: "older", all: true});
    expect(await screen.findByText("Loading more logs…")).toBeTruthy();
    LogsSocket.last.say({puts: [{at: "start", lines: [{f: 1, x: "one"}]}], state: {loads: 1}});
    expect(await screen.findByText("Beginning of log")).toBeTruthy();
    expect(screen.getByText("2 lines (live)")).toBeTruthy();
  });
});

// The live detail and bottom panel hand LogsPanel a new object on every watch
// event. What became of the pod is for the server to go on after.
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

  it("keeps the stream for the same pod, whatever became of it, and restarts it for another", async () => {
    const {rerender} = render(LogsPanelHarness, {props: {obj: version("1"), name: "mypod"}});
    await asked(1);
    await rerender({obj: version("2", {restarts: 1}), name: "mypod"});
    await rerender({obj: version("3", {uid: "uid-2", containers: ["app", "other"]}), name: "mypod"});
    await settle();
    expect(LogsSocket.all).toHaveLength(1);
    await rerender({obj: version("4"), name: "otherpod"});
    expect(await asked(2)).toMatchObject({name: "otherpod", held: []});
  });
});
