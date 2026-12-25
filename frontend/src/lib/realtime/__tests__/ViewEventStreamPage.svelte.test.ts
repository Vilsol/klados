import {create, toBinary} from "@bufbuild/protobuf";
import {timestampFromDate} from "@bufbuild/protobuf/wkt";
import {fireEvent, render, screen} from "@testing-library/svelte";
import {afterEach, beforeAll, beforeEach, describe, expect, it, vi} from "vitest";
import {setRegistryLoaded} from "$lib/registry/loaded.svelte";
import {descriptorRegistry} from "$lib/registry/index";
import {EventsFrameSchema} from "../../../gen/klados/v1/eventspage_pb";
import {SourceState} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import ViewEventStreamPage from "../components/ViewEventStreamPage.svelte";
import {pageCommands} from "$lib/stores/page-commands.svelte";
import {handSearch} from "../list-search";
import {FakeScheduler, FakeServer} from "./fake";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({GetResource: vi.fn()}));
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

const settle = () => new Promise((r) => setTimeout(r, 40));

/** The server's end of /ws/events. */
class Socket {
  static readonly OPEN = 1;
  static all: Socket[] = [];
  readyState = 0;
  sent: any[] = [];
  onopen?: () => void;
  onmessage?: (e: {data: ArrayBuffer}) => void;
  onclose?: () => void;

  constructor(readonly url: string) {
    Socket.all.push(this);
    queueMicrotask(() => {
      this.readyState = 1;
      this.onopen?.();
    });
  }
  send(data: string) {
    this.sent.push(JSON.parse(data));
  }
  close() {
    this.readyState = 3;
    this.onclose?.();
  }
  /** The last query. */
  get query() {
    return this.sent.filter((m) => m.query).at(-1)?.query;
  }
  /** Answers it with these events, the first ones of so many. */
  async answer(events: [uid: string, type: string, reason: string, count?: number][], answer: {total?: number; all?: number} = {}, offset = 0) {
    const {rev, columns} = this.query as {rev: number; columns: string[]};
    const now = new Date();
    const rows = events.map(([uid, type, reason, count = 1], i) => {
      const cells: Record<string, any> = {
        Type: {case: "s", value: type}, Reason: {case: "s", value: reason}, Object: {case: "s", value: "Pod/web"}, Message: {case: "s", value: `${reason} of ${uid}`},
        Count: {case: "i", value: BigInt(count)}, "First seen": {case: "t", value: timestampFromDate(now)}, "Last seen": {case: "t", value: timestampFromDate(now)},
      };
      return {rowId: i + 1, uid, name: uid, namespace: "default", version: 1n, cells: columns.map((c) => ({v: cells[c]}))};
    });
    const total = answer.total ?? events.length;
    const frame = create(EventsFrameSchema, {
      window: {queryRev: rev, total: Math.max(total, events.length), offset, rowIds: rows.map((r) => r.rowId), rows},
      status: {queryRev: rev, state: SourceState.LIVE},
      answer: {total, all: events.length, warnings: 1, timeline: {from: now.getTime(), step: 1000, bins: [{warnings: 1, normal: 0, all: 1}], most: 1}, since: "Back to 11:52", kinds: [{value: "Pod", count: 2}], reasons: [], ...answer},
    });
    this.onmessage?.({data: toBinary(EventsFrameSchema, frame).slice().buffer});
    await settle();
  }
}

beforeAll(() => {
  vi.stubGlobal("WebSocket", Socket);
  Object.defineProperty(HTMLElement.prototype, "clientHeight", {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute("role") === "grid" ? 360 : 0;
    },
  });
  descriptorRegistry.registerVirtual("core.v1.events", {
    group: "", version: "v1", resource: "events", kind: "Event", gvr: "core.v1.events",
    columns: ["Type", "Reason", "Object", "Message", "Count", "Last seen"].map((name) => ({name, expr: "", renderType: name === "Last seen" ? "age" : "text"})),
    overviewFields: [], detailPanels: [], actions: [],
  });
});

const clients: RealtimeClient[] = [];
beforeEach(() => { Socket.all = []; });
afterEach(() => {
  for (const c of clients.splice(0)) c.close();
});

async function open(ctx: string) {
  const client = new RealtimeClient({transport: new FakeServer().transport, scheduler: new FakeScheduler(), random: () => 0.5});
  clients.push(client);
  const page = render(ViewEventStreamPage, {params: {ctx}, client});
  await settle();
  return {...page, socket: Socket.all.at(-1) as Socket};
}

describe("ViewEventStreamPage", () => {
  it("waits for the columns, which the descriptors bring", async () => {
    await open("early");
    expect(Socket.all).toHaveLength(0);
    setRegistryLoaded();
    await settle();
    expect(Socket.all).toHaveLength(1);
  });

  it("asks for the newest events of the namespaces and shows the rows it is sent", async () => {
    const {container, socket} = await open("a");
    expect(socket.url).toContain("/ws/events");
    expect(socket.query).toMatchObject({context: "a", namespaces: ["default"], sort: "Last seen", descending: true, filter: {hideWarnings: false, text: ""}});
    expect(socket.sent[0]).toMatchObject({shown: true, window: {offset: 0}});
    await socket.answer([["e1", "Warning", "BackOff", 4], ["e2", "Normal", "Pulled"]]);
    expect(socket.sent.at(-1)).toEqual({type: "taken"});
    expect(screen.getAllByRole("row").length).toBeGreaterThan(2);
    expect(container.textContent).toContain("BackOff of e1");
    expect(screen.getByTestId("events-count").textContent).toBe("2 events · 1 warning");
    expect(container.textContent).toContain("Back to 11:52");
  });

  it("has the server filter, and keeps the filter for whoever comes back", async () => {
    const {socket, unmount} = await open("b");
    await socket.answer([["e1", "Warning", "BackOff"], ["e2", "Normal", "Pulled"]]);
    await fireEvent.click(screen.getByRole("button", {name: "Normal"}));
    await fireEvent.click(screen.getByTestId("grouped-toggle"));
    await settle();
    expect(socket.query.filter).toMatchObject({hideNormal: true, grouped: true});
    await socket.answer([["group", "Warning", "BackOff", 7]], {total: 5, all: 9});
    expect(screen.getByTestId("events-count").textContent).toBe("5 of 9 events · 1 warning");
    await fireEvent.click(screen.getByText("BackOff of group"));
    expect(screen.getByText(/Grouped: 7 occurrences/)).toBeTruthy();
    unmount();
    expect(socket.readyState).toBe(3);
    expect((await open("b")).socket.query.filter).toMatchObject({hideNormal: true, grouped: true});
  });

  it("has its commands in the palette", async () => {
    const {socket, container, unmount} = await open("g");
    await socket.answer([["e1", "Warning", "BackOff"], ["e2", "Normal", "Pulled"]]);
    const labels = () => pageCommands().map((c) => c.label);
    const run = async (label: string) => {
      pageCommands().find((c) => c.label === label)?.run();
      await settle();
    };
    expect(labels()).toEqual(["Show only warnings", "Choose the kinds of objects of the events", "Choose a time of the events", "Group the events by reason and object"]);
    await run("Show only warnings");
    await run("Group the events by reason and object");
    expect(socket.query.filter).toMatchObject({hideNormal: true, hideWarnings: false, grouped: true});
    expect(labels()).toEqual(["Show all events", "Choose the kinds of objects of the events", "Choose a time of the events", "Show every event by itself"]);
    await run("Choose a time of the events");
    expect(document.activeElement).toBe(screen.getByRole("slider", {name: "When the events were"}));
    await run("Choose the kinds of objects of the events");
    const kinds = document.activeElement;
    expect([kinds?.getAttribute("aria-label"), kinds?.getAttribute("aria-expanded")]).toEqual(["All kinds", "true"]);
    await run("Show all events");
    expect(socket.query.filter).toMatchObject({hideNormal: false, grouped: true});
    await socket.answer([["e9", "Normal", "Pulled"]], {total: 40}, 20);
    const grid = container.querySelector("[role=grid]") as HTMLElement;
    grid.scrollTop = 600;
    await fireEvent.scroll(grid);
    await settle();
    expect(labels()).toContain("Jump to the latest events");
    unmount();
    expect(labels()).toEqual([]);
  });

  it("shows what a link asks for", async () => {
    handSearch("c", "core.v1.events", "web-1", ["Warning"]);
    expect((await open("c")).socket.query.filter).toMatchObject({hideNormal: true, hideWarnings: false, text: "web-1"});
  });

  it("says when nothing matches, and shows all again", async () => {
    const {socket} = await open("d");
    await socket.answer([]);
    expect(screen.getByText("No events in default")).toBeTruthy();
    await fireEvent.input(screen.getByPlaceholderText(/Search message/), {target: {value: "nothing"}});
    await settle();
    await socket.answer([], {all: 3});
    await fireEvent.click(screen.getByRole("button", {name: "Show all events"}));
    await settle();
    expect(socket.query.filter.text).toBe("");
  });

  it("goes on after the connection broke, with the rows that it had until there are others", async () => {
    vi.useFakeTimers({shouldAdvanceTime: true, advanceTimeDelta: 20});
    const {container, socket} = await open("e");
    await socket.answer([["e1", "Warning", "BackOff"]]);
    socket.close();
    await vi.advanceTimersByTimeAsync(1100);
    vi.useRealTimers();
    await settle();
    const next = Socket.all.at(-1) as Socket;
    expect(next).not.toBe(socket);
    expect(container.textContent).toContain("BackOff of e1");
    expect(next.query).toEqual(socket.query);
    await next.answer([["e2", "Normal", "Pulled"]]);
    expect(container.textContent).toContain("Pulled of e2");
    expect(container.textContent).not.toContain("BackOff of e1");
  });

  it("tells the server when nobody sees it", async () => {
    const {socket} = await open("f");
    const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
    document.dispatchEvent(new Event("visibilitychange"));
    expect(socket.sent.at(-1)).toEqual({type: "events", shown: false});
    hidden.mockRestore();
    document.dispatchEvent(new Event("visibilitychange"));
    expect(socket.sent.at(-1)).toEqual({type: "events", shown: true});
  });
});
