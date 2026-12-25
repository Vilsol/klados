import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import type {Component} from "svelte";
import {push, router} from "svelte-spa-router";
import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {ErrorCode, PanelStatus, SubKind} from "../../../../gen/klados/v1/realtime_pb";
import {FakeScheduler, type FakeSession, FakeServer, tick} from "$lib/realtime/__tests__/fake";
import {rows, ScriptedView} from "$lib/realtime/__tests__/scripted-view";
import {RealtimeClient} from "$lib/realtime/client";
import type {TemplateEntry} from "../../template-entry";
import type {Action, PanelModel} from "../../ui/model";

const {RunAction} = vi.hoisted(() => ({RunAction: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", async (original) => ({
  ...(await original<Record<string, unknown>>()),
  RunAction,
  ListPlugins: vi.fn().mockResolvedValue([]),
}));

import CommandPalette from "$lib/components/CommandPalette.svelte";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";
import PluginPage from "../../../../routes/PluginPage.svelte";
import PluginBanners from "../../PluginBanners.svelte";
import PluginCards from "../../PluginCards.svelte";
import PluginSidebarGroup from "../../PluginSidebarGroup.svelte";
import PluginWidgets from "../../PluginWidgets.svelte";
import {Pointing} from "../../pointing.svelte";
import {slotRegistry} from "../../slots.svelte.js";
import {renderer} from "../renderer.svelte";
import ClientHarness from "./ClientHarness.svelte";

const NODES = "core.v1.nodes";

function entry(slot: string, id: string, over: Partial<TemplateEntry> = {}): TemplateEntry {
  return {key: `template:p/${slot}/${id}`, plugin: "p", slot, id, gvr: "", label: id, order: 100, depends: false, ...over};
}

// The chunk that the app loads with the first panel.
// Loaded here, where no test or hook has to be done in time.
await import("../index");

let client: RealtimeClient;
let session: FakeSession;
let scheduler: FakeScheduler;
let revision = 0n;

beforeEach(async () => {
  const server = new FakeServer();
  scheduler = new FakeScheduler();
  client = new RealtimeClient({transport: server.transport, scheduler, random: () => 1});
  client.start();
  session = await server.session(0);
  session.welcome(45, ["panels", "model/1.0"]);
  clusterStore.contexts = [{id: "k1", name: "prod", displayName: "prod", status: 0}] as unknown as KubeContext[];
  clusterStore.activeContext = "k1";
  clusterStore.connectionStatus = {k1: "connected"};
  slotRegistry.statuses = {p: {status: "active"}};
  await push("/c/k1");
  await tick();
});

afterEach(() => {
  client.close();
  slotRegistry.templates = [];
  clusterStore.activeContext = null;
  vi.restoreAllMocks();
  RunAction.mockReset();
});

const part = (of: unknown, props: Record<string, unknown> = {}) => render(ClientHarness, {client, of: of as Component<Record<string, unknown>>, given: props});
const opened = (id: string) => session.of("openPanel").filter((m) => m.templateId === id);
const closed = () => session.of("closePanel").map((m) => m.panelId);
const host = (id: string) => [...opened(id).map((m) => m.host), ...session.of("updatePanelHost").filter((m) => opened(id).some((o) => o.panelId === m.panelId)).map((m) => m.host)].at(-1);

async function show(id: string, model: Partial<PanelModel> | null, nth = 1): Promise<void> {
  await waitFor(() => expect(opened(id).length).toBeGreaterThanOrEqual(nth));
  const at = opened(id).at(-1);
  const modelJson = model ? new TextEncoder().encode(JSON.stringify({model: "model/1.0", slot: at?.slot, template: id, ...model})) : new Uint8Array();
  revision++;
  session.send({case: "panelState", value: {panelId: at?.panelId ?? 0, revision, status: PanelStatus.LIVE, targetUid: "", modelJson}});
  await tick();
}

const action = (over: Partial<Action>): Action => ({t: "action", k: "action", id: "a", label: "Do it", kind: "command", mutates: false, ...over}) as Action;
const text = (t: string): Partial<PanelModel> => ({blocks: [{t: "text", k: "0", text: t}]});

describe("without templates", () => {
  it("no part of the window asks for the renderer or a panel", async () => {
    const use = vi.spyOn(renderer, "use");
    part(PluginWidgets, {slot: "headerWidget"});
    part(PluginWidgets, {slot: "statusBar"});
    part(PluginCards, {context: "k1"});
    part(PluginBanners, {context: "k1", gvr: NODES});
    part(CommandPalette, {open: true});
    await fireEvent.input(screen.getByLabelText("Command palette search"), {target: {value: "x"}});
    await tick();
    expect(use).not.toHaveBeenCalled();
    expect(session.of("openPanel")).toHaveLength(0);
  });
});

describe("the header's and the status bar's widgets", () => {
  it("show one marked line for the viewed cluster, while the window is seen", async () => {
    slotRegistry.templates = [entry("statusBar", "sync"), entry("headerWidget", "other")];
    part(PluginWidgets, {slot: "statusBar"});
    await show("sync", {value: {t: "text", text: "In sync"}});
    const line = await screen.findByText("In sync");
    expect(opened("sync")[0]).toMatchObject({plugin: "p", slot: "statusBar", context: "k1", target: {gvr: "", name: ""}, host: {hidden: false}});
    expect(opened("other")).toHaveLength(0);
    expect(line.closest("[data-plugin-widget]")?.querySelector("[data-plugin-mark=p]")).not.toBeNull();

    const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
    document.dispatchEvent(new Event("visibilitychange"));
    await waitFor(() => expect(host("sync")?.hidden).toBe(true));
    hidden.mockReturnValue(false);
    document.dispatchEvent(new Event("visibilitychange"));
    await waitFor(() => expect(host("sync")?.hidden).toBe(false));
  });

  it("run their onClick", async () => {
    slotRegistry.templates = [entry("headerWidget", "sync")];
    part(PluginWidgets, {slot: "headerWidget"});
    await show("sync", {value: {t: "text", text: "3 behind"}, onClick: action({kind: "navigate", navigate: {to: "page", page: "fleet"}})});
    await fireEvent.click(await screen.findByText("3 behind"));
    await waitFor(() => expect(router.location).toBe("/c/k1/p/p/fleet"));
  });

  it("wait for the cluster's connection, and open again when they were refused before it", async () => {
    clusterStore.connectionStatus = {};
    slotRegistry.templates = [entry("statusBar", "sync")];
    const {container} = part(PluginWidgets, {slot: "statusBar"});
    await tick();
    expect(opened("sync")).toHaveLength(0);

    clusterStore.connectionStatus = {k1: "connecting"};
    await waitFor(() => expect(opened("sync")).toHaveLength(1));
    session.send({case: "subError", value: {kind: SubKind.PANEL, id: opened("sync")[0].panelId, code: ErrorCode.UNAVAILABLE, message: "cluster prod is not connected"}});
    await tick();
    expect(opened("sync")).toHaveLength(1);
    clusterStore.connectionStatus = {k1: "connected"};
    await show("sync", {value: {t: "text", text: "In sync"}}, 2);
    await screen.findByText("In sync");
    expect(container.querySelector("[data-value-state=error]")).toBeNull();
  });

  it("open again, once, when the connection was replaced so fast that it never showed as gone", async () => {
    vi.useFakeTimers({toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true});
    try {
      slotRegistry.templates = [entry("statusBar", "sync")];
      part(PluginWidgets, {slot: "statusBar"});
      await show("sync", {value: {t: "text", text: "In sync"}});
      await screen.findByText("In sync");
      const end = (nth: number) =>
        session.send({case: "subError", value: {kind: SubKind.PANEL, id: opened("sync")[nth].panelId, code: ErrorCode.UNAVAILABLE, message: "cluster prod was disconnected"}});
      end(0);
      await tick();
      await vi.advanceTimersByTimeAsync(1000);
      expect(opened("sync")).toHaveLength(2);
      // One that is refused then is not asked for again and again.
      end(1);
      await tick();
      await vi.advanceTimersByTimeAsync(5000);
      expect(opened("sync")).toHaveLength(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("go at once when the plugin does", async () => {
    slotRegistry.templates = [entry("statusBar", "sync")];
    part(PluginWidgets, {slot: "statusBar"});
    await show("sync", {value: {t: "text", text: "In sync"}});
    await screen.findByText("In sync");
    slotRegistry.templates = [];
    await waitFor(() => expect(closed()).toEqual([opened("sync")[0].panelId]));
    expect(screen.queryByText("In sync")).toBeNull();
  });
});

describe("a group of the sidebar", () => {
  const link = (e: TemplateEntry) => ({...e, group: "Fleet", to: e.to ?? {}, template: e});
  const group = (entries: TemplateEntry[]) => part(PluginSidebarGroup, {category: "Fleet", entries: entries.map(link), ctx: "k1", activePath: "", expanded: true, ontoggle: vi.fn()});

  it("leads to pages and lists without a panel, and says whose it is", async () => {
    group([entry("sidebarEntry", "Overview", {to: {page: "fleet"}}), entry("sidebarEntry", "Machines", {to: {gvr: NODES}})]);
    expect(screen.getByLabelText("From plugins")).toBeTruthy();
    const overview = screen.getByRole("button", {name: "Overview"});
    expect(overview.title).toBe("From the plugin p");
    await fireEvent.click(overview);
    await waitFor(() => expect(router.location).toBe("/c/k1/p/p/fleet"));
    await fireEvent.click(screen.getByRole("button", {name: "Machines"}));
    await waitFor(() => expect(router.location).toBe(`/c/k1/${NODES}`));
    expect(session.of("openPanel")).toHaveLength(0);
  });

  it("has the badge and the label that a panel gives, and hides an entry that does not apply", async () => {
    group([entry("sidebarEntry", "counted", {label: "Nodes", to: {gvr: NODES}, badge: true}), entry("sidebarEntry", "maybe", {label: "", depends: true, to: {page: "fleet"}})]);
    const entryOf = (label: string) => ({category: "Fleet", label, to: {page: "fleet"}});
    await show("counted", {entry: {...entryOf("Nodes"), badge: {t: "number", value: 7}}});
    await waitFor(() => expect(screen.getByRole("button", {name: /Nodes/}).textContent).toContain("7"));
    const maybe = () => document.querySelectorAll("[data-plugin-group] .ml-4 > button")[1];
    expect(maybe().className).toContain("hidden");
    await show("maybe", {entry: entryOf("Behind")});
    await waitFor(() => expect(maybe().className).not.toContain("hidden"));
    expect(maybe().textContent).toContain("Behind");
    await show("maybe", null);
    await waitFor(() => expect(maybe().className).toContain("hidden"));
  });
});

describe("a page", () => {
  it("shows the template for the params of its address, under a title marked as the plugin's", async () => {
    slotRegistry.templates = [entry("page", "fleet", {label: "Fleet"})];
    push("/c/k1/p/p/fleet?zone=eu&max=3");
    await waitFor(() => expect(router.querystring).toBe("zone=eu&max=3"));
    part(PluginPage, {params: {ctx: "k1", plugin: "p", page: "fleet"}});
    await show("fleet", {label: "Fleet of eu", ...text("hello")});
    await screen.findByText("hello");
    expect(JSON.parse(new TextDecoder().decode(opened("fleet")[0].paramsJson))).toEqual({zone: "eu", max: 3});
    expect(screen.getByRole("heading", {level: 1}).textContent).toBe("Fleet of eu");
    expect(screen.getByText("Plugin p")).toBeTruthy();

    await push("/c/k1/p/p/fleet?zone=us");
    await waitFor(() => expect(opened("fleet")).toHaveLength(2));
    expect(JSON.parse(new TextDecoder().decode(opened("fleet")[1].paramsJson))).toEqual({zone: "us"});

    push("/c/k1?zone=else");
    await waitFor(() => expect(router.location).toBe("/c/k1"));
    await tick();
    expect(opened("fleet")).toHaveLength(2);
  });

  it("says why it is not there, and comes back with its plugin", async () => {
    slotRegistry.statuses = undefined;
    part(PluginPage, {params: {ctx: "k1", plugin: "p", page: "fleet"}});
    await screen.findByText("Loading plugins…");
    slotRegistry.statuses = {};
    await screen.findByText("The plugin p is not installed.");
    slotRegistry.statuses = {p: {status: "disabled"}};
    await screen.findByText("The plugin p is turned off.");
    slotRegistry.statuses = {p: {status: "errored", error: "still loading"}};
    await screen.findByText("The plugin p does not run now: still loading");
    slotRegistry.statuses = {p: {status: "active"}};
    await screen.findByText("The plugin p has no page “fleet”.");
    slotRegistry.templates = [entry("page", "fleet")];
    await show("fleet", text("hello"));
    await screen.findByText("hello");
  });
});

describe("cards and banners", () => {
  it("a card stands on the overview with its plugin's name, and one that does not apply leaves no trace", async () => {
    slotRegistry.templates = [entry("overviewCard", "health", {label: "Health"}), entry("overviewCard", "maybe", {depends: true})];
    const {container} = part(PluginCards, {context: "k1"});
    await show("health", text("all well"));
    await show("maybe", null);
    const card = (await screen.findByText("all well")).closest("[data-plugin-card]");
    expect(card?.textContent).toContain("Plugin p");
    expect(container.querySelectorAll("[data-plugin-card]")).toHaveLength(1);
  });

  it("a banner is for its kind, and stays away once it is put away", async () => {
    slotRegistry.templates = [entry("listBanner", "hint", {gvr: NODES}), entry("listBanner", "pods", {gvr: "core.v1.pods"})];
    const {container, unmount} = part(PluginBanners, {context: "k1", gvr: NODES});
    await waitFor(() => expect(opened("hint")).toHaveLength(1));
    expect(container.querySelector("[data-plugin-banner]")).toBeNull();
    await show("hint", {blocks: []});
    expect(container.querySelector("[data-plugin-banner]")).toBeNull();
    await show("hint", text("two nodes are cordoned"));
    await screen.findByText("two nodes are cordoned");
    expect(opened("hint")[0].target).toMatchObject({gvr: NODES, name: ""});
    expect(opened("pods")).toHaveLength(0);
    await fireEvent.click(screen.getByRole("button", {name: "Put away the notice of the plugin p"}));
    await waitFor(() => expect(closed()).toEqual([opened("hint")[0].panelId]));
    unmount();
    part(PluginBanners, {context: "k1", gvr: NODES});
    await tick();
    expect(opened("hint")).toHaveLength(1);
  });
});

describe("a banner above rows that somebody aims at", () => {
  it("comes and goes only once the pointer is elsewhere", async () => {
    slotRegistry.templates = [entry("listBanner", "late", {gvr: NODES})];
    const given = {context: "k1", gvr: NODES};
    const {container, rerender} = part(PluginBanners, {...given, aimed: true});
    const banner = () => container.querySelector("[data-plugin-banner]");
    await show("late", text("two nodes are cordoned"));
    expect(banner()).toBeNull();
    await rerender({given: {...given, aimed: false}});
    await waitFor(() => expect(banner()).not.toBeNull());

    await rerender({given: {...given, aimed: true}});
    await show("late", {blocks: []});
    await waitFor(() => expect(banner()).toBeNull());
    expect(container.querySelector("[style*=height]")).not.toBeNull();
    await rerender({given: {...given, aimed: false}});
    await waitFor(() => expect(container.querySelector("[style*=height]")).toBeNull());
  });

  it("a pointer aims while it moves, and for a while after", () => {
    vi.useFakeTimers();
    const pointing = new Pointing();
    pointing.moved();
    vi.advanceTimersByTime(2000);
    pointing.moved();
    vi.advanceTimersByTime(2000);
    expect(pointing.aimed).toBe(true);
    vi.advanceTimersByTime(1000);
    expect(pointing.aimed).toBe(false);
    pointing.moved();
    pointing.left();
    expect(pointing.aimed).toBe(false);
    vi.useRealTimers();
  });
});

describe("commands in the palette", () => {
  const search = () => screen.getByLabelText("Command palette search");
  const type = (value: string) => fireEvent.input(search(), {target: {value}});
  const options = () => screen.queryAllByRole("option").map((o) => o.textContent?.replace(/\s+/g, " ").trim());

  it("are found by a keyword, are open while they are listed only, and run", async () => {
    RunAction.mockResolvedValue({status: "ok"});
    slotRegistry.templates = [entry("command", "report", {label: "Report", keywords: ["taint"]}), entry("command", "other", {label: "Other"})];
    part(CommandPalette, {open: true});
    await tick();
    await type("TAINT");
    await show("report", {action: action({label: "Report 3 nodes"})});
    await waitFor(() => expect(options()).toEqual(["Report 3 nodes p · prod"]));
    expect(closed()).toEqual(opened("other").map((m) => m.panelId));
    await fireEvent.keyDown(search(), {key: "Enter"});
    await waitFor(() => expect(RunAction).toHaveBeenCalledTimes(1));
    expect(RunAction.mock.calls[0][0]).toMatchObject({panel: {pluginName: "p", slot: "command", templateId: "report", context: "k1"}, action: "action"});
    await waitFor(() => expect(screen.queryByRole("option")).toBeNull());
  });

  it("run once they are there when they were chosen before", async () => {
    RunAction.mockResolvedValue({status: "ok"});
    slotRegistry.templates = [entry("command", "report", {label: "Report"})];
    part(CommandPalette, {open: true});
    await tick();
    await type("report");
    await fireEvent.keyDown(search(), {key: "Enter"});
    await tick();
    expect(RunAction).not.toHaveBeenCalled();
    await show("report", {action: action({label: "Report"})});
    await waitFor(() => expect(RunAction).toHaveBeenCalledTimes(1));
  });

  it("say why they are off, and go when they do not apply", async () => {
    slotRegistry.templates = [entry("command", "one", {label: "One of p"}), entry("command", "two", {label: "Two of p", depends: true})];
    part(CommandPalette, {open: true});
    await tick();
    await type("of p");
    await show("one", {action: action({label: "One of p", disabled: true, disabledReason: "Read-only mode is on for prod"})});
    await show("two", null);
    await waitFor(() => expect(options()).toEqual(["One of p Read-only mode is on for prod p · prod"]));
    await fireEvent.click(screen.getByRole("option"));
    expect(screen.getByRole("option").getAttribute("aria-disabled")).toBe("true");
    expect(RunAction).not.toHaveBeenCalled();
  });

  it("let the user pick the object they are about, that in view first", async () => {
    RunAction.mockResolvedValue({status: "ok"});
    await push(`/c/k1/${NODES}/_/node-000001`);
    slotRegistry.templates = [entry("command", "check", {label: "Check", gvr: NODES, picker: true})];
    part(CommandPalette, {open: true});
    await tick();
    await type("check");
    expect(opened("check")).toHaveLength(0);
    await fireEvent.keyDown(search(), {key: "Enter"});
    await waitFor(() => expect(options()[0]).toContain("node-000001"));
    expect(options()[0]).toContain("in view");
    await session.waitFor("openView");
    const [open] = session.of("openView");
    expect(open.query).toMatchObject({context: "k1", gvr: NODES});
    const data = rows(3).map((r, i) => ({...r, namespace: "", name: `node-00000${i}`}));
    const view = new ScriptedView(session, open.viewId, data);
    for (let i = 0; i < 3; i++) {
      view.push();
      await tick();
      scheduler.runFrames();
      await tick();
    }
    await waitFor(() => expect(options()).toHaveLength(3));
    await fireEvent.click(screen.getAllByRole("option")[1]);
    await waitFor(() => expect(opened("check")[0]?.target).toMatchObject({gvr: NODES, name: "node-000000"}));
    await show("check", {action: action({label: "Check"})});
    await waitFor(() => expect(RunAction).toHaveBeenCalledTimes(1));
  });
});
