// The old PodDiagnosisBanner cases on LivePodDiagnosisBanner, plus its
// warnings, which come from a field-selected events view.

import {render, screen} from "@testing-library/svelte";
import {afterEach, describe, expect, it, vi} from "vitest";
import {RealtimeClient} from "../client";
import LivePodDiagnosisBanner from "../components/detail/LivePodDiagnosisBanner.svelte";
import {FakeScheduler, FakeServer, tick} from "./fake";
import {FetchResponder, type Obj} from "./scripted-objects";
import {ScriptedView} from "./scripted-view";

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
});

function pod(status: Record<string, unknown>) {
  return {metadata: {uid: "u1", name: "web", namespace: "default"}, status};
}

async function mount(obj: ReturnType<typeof pod>, setActivePanel: (panel: string) => void = () => {}) {
  const server = new FakeServer();
  const client = new RealtimeClient({transport: server.transport, scheduler: new FakeScheduler(), random: () => 0.5});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome();
  await tick();
  const r = render(LivePodDiagnosisBanner, {props: {obj, ctxName: "c", namespace: "default", uid: "u1", setActivePanel, client}});
  await tick();
  return {session, ...r};
}

const crashing = () =>
  pod({
    phase: "Running",
    containerStatuses: [
      {name: "app", ready: false, state: {waiting: {reason: "CrashLoopBackOff"}}},
      {name: "side", ready: true, state: {running: {}}},
    ],
  });

describe("LivePodDiagnosisBanner", () => {
  it("renders nothing for a healthy pod, and opens no events view", async () => {
    const {container, session} = await mount(pod({phase: "Running", containerStatuses: [{name: "app", ready: true, state: {running: {}}}]}));
    expect(container.textContent?.trim()).toBe("");
    expect(session.of("openView")).toEqual([]);
  });

  it("shows the eviction reason and message", async () => {
    await mount(pod({phase: "Failed", reason: "Evicted", message: "The node was low on resource: memory."}));
    expect(screen.getByText("Evicted")).toBeTruthy();
    expect(screen.getByText(/low on resource: memory/)).toBeTruthy();
  });

  it("shows the unhealthy container summary with a jump link", async () => {
    const setActivePanel = vi.fn();
    await mount(crashing(), setActivePanel);
    const link = screen.getByText(/1 of 2 containers unhealthy/);
    link.click();
    expect(setActivePanel).toHaveBeenCalledWith("overview");
  });

  it("lists the pod's warnings from its events view, with a link to all events", async () => {
    const setActivePanel = vi.fn();
    const {session} = await mount(crashing(), setActivePanel);
    await session.waitFor("openView");
    const open = session.of("openView")[0];
    expect(open?.query).toMatchObject({gvr: "core.v1.events", namespaces: ["default"], fieldSelector: "involvedObject.uid=u1"});
    const ev = (uid: string, type: string, reason: string): Obj => ({
      type,
      reason,
      message: `${reason} message`,
      lastTimestamp: new Date().toISOString(),
      metadata: {uid, name: `web.${uid}`, namespace: "default"},
    });
    const events = [ev("e1", "Warning", "BackOff"), ev("e2", "Normal", "Pulled")];
    const view = new ScriptedView(session, open?.viewId ?? 0, events.map((e) => ({uid: e.metadata.uid, name: e.metadata.name, namespace: "default", version: 1n})));
    const fetches = new FetchResponder(session, view);
    view.push();
    await session.waitFor("fetchObjects");
    fetches.answer(new Map(events.map((e) => [e.metadata.uid, {obj: e, version: 1n}])));
    await tick();
    await tick();

    expect(screen.getByText("BackOff")).toBeTruthy();
    expect(screen.queryByText("Pulled")).toBeNull();
    screen.getByText("View all events").click();
    expect(setActivePanel).toHaveBeenCalledWith("events");
  });
});
