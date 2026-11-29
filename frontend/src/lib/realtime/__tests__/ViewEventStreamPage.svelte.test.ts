import {fireEvent, render, screen} from "@testing-library/svelte";
import {afterEach, describe, expect, it, vi} from "vitest";
import {RealtimeClient} from "../client";
import ViewEventStreamPage from "../components/ViewEventStreamPage.svelte";
import {FakeScheduler, FakeServer, tick} from "./fake";
import {FetchResponder, type Obj} from "./scripted-objects";
import {ScriptedView} from "./scripted-view";

const old = vi.hoisted(() => ({
  GetResource: vi.fn(),
  GetEvents: vi.fn(),
  StartWatch: vi.fn(),
  StopWatch: vi.fn(),
  ListResources: vi.fn(),
  ListResourcesWithVersion: vi.fn(),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => old);
vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetColumnPrefs: vi.fn().mockResolvedValue(null),
  GetCompactRows: vi.fn().mockResolvedValue(false),
  SetColumnPrefs: vi.fn(),
  DeleteColumnPrefs: vi.fn(),
  SetCompactRows: vi.fn(),
}));
vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {
    canMutate: () => true,
    setActiveContext: vi.fn(),
    getSelectedNamespaces: () => ["default"],
    resolveOwnerGVR: () => undefined,
  },
}));

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
});

function ev(uid: string, type: string, reason: string, count = 1): Obj {
  return {
    kind: "Event",
    metadata: {uid, name: `web.${uid}`, namespace: "default"},
    type,
    reason,
    message: reason,
    count,
    lastTimestamp: new Date().toISOString(),
    involvedObject: {kind: "Pod", name: "web", namespace: "default", uid: "p1"},
  };
}

describe("ViewEventStreamPage", () => {
  it("shows the newest events of a sorted view, narrows severity on the server and follows changes", async () => {
    const server = new FakeServer();
    const scheduler = new FakeScheduler();
    const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5, backoff: {initialMs: 10, maxMs: 10}});
    clients.push(client);
    client.start();
    const session = await server.session(0);
    session.welcome();
    await tick();
    const {container} = render(ViewEventStreamPage, {params: {ctx: "kind"}, client});
    await session.waitFor("openView");
    const open = session.of("openView")[0];
    expect(open?.query).toMatchObject({gvr: "core.v1.events", namespaces: ["default"], sort: {columnId: "Last seen", descending: true}, filter: {cel: ""}});

    const objects = new Map([
      ["e1", {obj: ev("e1", "Warning", "BackOff"), version: 1n}],
      ["e2", {obj: ev("e2", "Normal", "Pulled"), version: 1n}],
    ]);
    const view = new ScriptedView(session, open?.viewId ?? 0, [
      {uid: "e1", name: "web.e1", version: 1n},
      {uid: "e2", name: "web.e2", version: 1n},
    ]);
    const fetches = new FetchResponder(session, view);
    view.push();
    await session.waitFor("fetchObjects");
    fetches.answer(objects);
    await tick();
    expect(container.textContent).toContain("2 events · 1 warnings");

    view.rows = [{uid: "e1", name: "web.e1", version: 2n}];
    objects.set("e1", {obj: ev("e1", "Warning", "BackOff", 4), version: 2n});
    view.push();
    await session.waitFor("fetchObjects", 2);
    fetches.answer(objects);
    await tick();
    expect(container.textContent).toContain("1 events · 1 warnings");

    await fireEvent.click(screen.getByRole("button", {name: "Normal"}));
    await session.waitFor("updateView");
    expect(session.of("updateView")[0]?.query?.filter?.cel).toBe("type == 'Warning'");
    expect(old.ListResourcesWithVersion).not.toHaveBeenCalled();
    expect(old.StartWatch).not.toHaveBeenCalled();
  });
});
