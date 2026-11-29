import {render} from "@testing-library/svelte";
import {afterEach, describe, expect, it, vi} from "vitest";
import {RealtimeClient} from "../client";
import LivePodPanel from "../components/detail/LivePodPanel.svelte";
import {FakeScheduler, FakeServer, tick} from "./fake";
import {type Obj, sendObject} from "./scripted-objects";

const rpc = vi.hoisted(() => ({GetResource: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => rpc);
vi.mock("$api/github.com/Vilsol/klados/internal/services/execservice.js", () => ({
  OpenExecSession: vi.fn().mockResolvedValue("exec-1"),
  CloseExecSession: vi.fn().mockResolvedValue(undefined),
}));

const {bottomPanelStore} = await import("$lib/stores/bottom-panel.svelte");

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
  vi.restoreAllMocks();
});

function pod(phase: string, ready: boolean, waiting?: string): Obj {
  return {
    apiVersion: "v1",
    kind: "Pod",
    metadata: {uid: "p1", name: "browse-1", namespace: "default"},
    spec: {containers: [{name: "shell"}]},
    status: {phase, containerStatuses: [{name: "shell", ready, state: waiting ? {waiting: {reason: waiting}} : {running: {}}}]},
  };
}

describe("LivePodPanel", () => {
  it("follows a pending terminal's pod through the watch, without polling, until it is ready", async () => {
    const server = new FakeServer();
    const scheduler = new FakeScheduler();
    const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
    clients.push(client);
    client.start();
    const session = await server.session(0);
    session.welcome();
    await tick();
    const setKind = vi.spyOn(bottomPanelStore, "setKind").mockImplementation(() => {});
    const setObj = vi.spyOn(bottomPanelStore, "setObj").mockImplementation(() => {});
    const {container} = render(LivePodPanel, {
      panel: "terminal",
      tabId: "t1",
      tabKind: "terminal-pending",
      obj: pod("Pending", false, "ContainerCreating"),
      ctxName: "kind",
      namespace: "default",
      name: "browse-1",
      client,
    });
    await session.waitFor("watchObject");
    expect(session.of("watchObject")[0]).toMatchObject({gvr: "core.v1.pods", namespace: "default", name: "browse-1", includeObject: true});
    const id = session.of("watchObject")[0]?.watchId ?? 0;

    sendObject(session, id, {object: pod("Pending", false, "ErrImagePull"), version: 1n});
    await tick();
    expect(container.textContent).toContain("ErrImagePull");
    expect(setObj).toHaveBeenCalled();
    expect(setKind).not.toHaveBeenCalled();

    sendObject(session, id, {object: pod("Running", true), version: 2n});
    await tick();
    expect(setKind).toHaveBeenCalledWith("t1", "terminal");
    expect(rpc.GetResource).not.toHaveBeenCalled();
  });
});
