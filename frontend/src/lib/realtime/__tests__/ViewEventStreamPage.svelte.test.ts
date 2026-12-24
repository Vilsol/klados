import {fireEvent, render, screen} from "@testing-library/svelte";
import {afterEach, describe, expect, it, vi} from "vitest";
import {setRegistryLoaded} from "$lib/registry/loaded.svelte";
import {columnStore} from "$lib/stores/columns.svelte";
import {RealtimeClient} from "../client";
import ViewEventStreamPage from "../components/ViewEventStreamPage.svelte";
import {FakeScheduler, FakeServer, tick} from "./fake";
import {FetchResponder, type Obj} from "./scripted-objects";
import {ScriptedView} from "./scripted-view";

const old = vi.hoisted(() => ({
  GetResource: vi.fn(),
  ListResources: vi.fn(),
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
    label: () => "kind",
    setActiveContext: vi.fn(),
    getSelectedNamespaces: () => ["default"],
    resolveOwnerGVR: () => undefined,
  },
}));

// jsdom has no layout, so the virtualizer renders every row, following count
// changes.
vi.mock("@tanstack/svelte-virtual", () => ({
  createVirtualizer: ({count: initialCount}: {count: number}) => {
    let count = initialCount;
    let emit: ((v: unknown) => void) | null = null;
    const value = () => ({
      getTotalSize: () => count * 36,
      getVirtualItems: () => Array.from({length: count}, (_, i) => ({index: i, start: i * 36, size: 36})),
      setOptions: (opts: {count?: number}) => {
        if (opts.count !== undefined && opts.count !== count) {
          count = opts.count;
          emit?.(value());
        }
      },
    });
    return {
      subscribe: (fn: (v: unknown) => void) => {
        emit = fn;
        fn(value());
        return () => {
          emit = null;
        };
      },
    };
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
  it("takes its columns once the descriptors are there", async () => {
    const load = vi.spyOn(columnStore, "loadForGVR").mockResolvedValue(undefined);
    const client = new RealtimeClient({transport: new FakeServer().transport, scheduler: new FakeScheduler(), random: () => 0.5});
    clients.push(client);
    render(ViewEventStreamPage, {params: {ctx: "kind"}, client});
    expect(load).not.toHaveBeenCalled();
    setRegistryLoaded();
    await tick();
    expect(load).toHaveBeenCalledWith("core.v1.events");
    load.mockRestore();
  });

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
    expect(container.textContent).not.toContain("new list engine");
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
    expect(old.ListResources).not.toHaveBeenCalled();
  });

  it("groups identical reason and object rows when Group is on", async () => {
    const server = new FakeServer();
    const client = new RealtimeClient({transport: server.transport, scheduler: new FakeScheduler(), random: () => 0.5});
    clients.push(client);
    client.start();
    const session = await server.session(0);
    session.welcome();
    await tick();
    const {descriptorRegistry} = await import("$lib/registry/index");
    descriptorRegistry.registerVirtual("core.v1.events", {
      group: "",
      version: "v1",
      resource: "events",
      kind: "Event",
      gvr: "core.v1.events",
      columns: ["Type", "Reason", "Object", "Message", "Count", "Last seen"].map((name) => ({name, expr: "", renderType: "text"})),
      overviewFields: [],
      detailPanels: [],
      actions: [],
    });
    render(ViewEventStreamPage, {params: {ctx: "kind"}, client});
    await session.waitFor("openView");
    const objects = new Map([
      ["e1", {obj: {...ev("e1", "Normal", "Pulled"), message: "image pulled"}, version: 1n}],
      ["e2", {obj: {...ev("e2", "Normal", "Pulled", 2), message: "image pulled"}, version: 1n}],
    ]);
    const view = new ScriptedView(session, session.of("openView")[0]?.viewId ?? 0, [
      {uid: "e1", name: "web.e1", version: 1n},
      {uid: "e2", name: "web.e2", version: 1n},
    ]);
    const fetches = new FetchResponder(session, view);
    view.push();
    await session.waitFor("fetchObjects");
    fetches.answer(objects);
    await tick();
    expect(screen.getAllByText("Pulled")).toHaveLength(2);

    await fireEvent.click(screen.getByTestId("grouped-toggle"));
    await tick();
    expect(screen.getAllByText("Pulled")).toHaveLength(1);
  });
});
