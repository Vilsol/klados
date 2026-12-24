import {cleanup, fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import type {ComponentProps} from "svelte";
import {afterEach, beforeAll, describe, expect, it, vi} from "vitest";
import {PanelStatus} from "../../../../gen/klados/v1/realtime_pb";
import {FakeScheduler, type FakeSession, FakeServer, tick} from "$lib/realtime/__tests__/fake";
import {rows, ScriptedView} from "$lib/realtime/__tests__/scripted-view";
import {RealtimeClient} from "$lib/realtime/client";
import type {TemplateEntry} from "../../template-entry";
import type {Action, PanelModel, TableColumn} from "../../ui/model";

const {RunAction, prefs} = vi.hoisted(() => ({RunAction: vi.fn(), prefs: {value: null as unknown}}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", async (original) => ({
  ...(await original<Record<string, unknown>>()),
  RunAction,
  ListPlugins: vi.fn().mockResolvedValue([]),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", async (original) => ({
  ...(await original<Record<string, unknown>>()),
  GetColumnPrefs: vi.fn(async () => prefs.value),
  GetCompactRows: vi.fn().mockResolvedValue(false),
  SetColumnPrefs: vi.fn(),
  GetSavedFilters: vi.fn().mockResolvedValue([]),
  GetClusterPrefs: vi.fn().mockResolvedValue(null),
}));

import ViewList from "$lib/realtime/components/ViewList.svelte";
import {SetColumnPrefs} from "$api/github.com/Vilsol/klados/internal/services/configservice.js";
import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";
import {slotRegistry} from "../../slots.svelte.js";

const PODS = "core.v1.pods";

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, "clientHeight", {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute("role") === "grid" ? 360 : 0;
    },
  });
});
// Loaded here, where no test or hook has to be done in time.
await import("../index");

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
  slotRegistry.templates = [];
  prefs.value = null;
  RunAction.mockReset();
  vi.mocked(SetColumnPrefs).mockClear();
});

function entry(slot: string, id: string, over: Partial<TemplateEntry> = {}): TemplateEntry {
  return {key: `template:p/${slot}/${id}`, plugin: "p", slot, id, gvr: PODS, label: id, order: 100, depends: false, ...over};
}

const ready: TableColumn = {
  id: "ready",
  label: "Ready",
  align: "end",
  width: "s",
  sortable: true,
  sort: "cel:size(x)",
  cell: {t: "badge", main: "badge", parts: {badge: "cel:x", tone: "cel:toneOf(x)"}, options: {empty: "—", variant: "pill"}},
};

async function mount(props: Partial<ComponentProps<typeof ViewList>> = {}) {
  const server = new FakeServer();
  const scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome(45, ["panels", "model/1.0"]);
  await tick();
  const {container} = render(ViewList, {contextName: "k1", gvr: PODS, client, scheduler, searchDebounceMs: 0, ...props});
  await session.waitFor("openView");
  const data = rows(3).map((r, i) => ({...r, cells: {...r.cells, "cel:x": {v: {case: "s" as const, value: `ready ${i}`}}, "cel:toneOf(x)": {v: {case: "s" as const, value: "ok"}}}}));
  const view = new ScriptedView(session, session.of("openView")[0]?.viewId ?? 0, data);
  const push = async () => {
    for (let i = 0; i < 2; i++) {
      view.push();
      for (let j = 0; j < 3; j++) {
        await tick();
        scheduler.runFrames();
      }
      await tick();
    }
  };
  await push();
  return {session, container, data, push, query: () => (session.of("updateView").at(-1) ?? session.of("openView").at(-1))?.query};
}

const headers = (c: HTMLElement) => [...c.querySelectorAll("[data-header-col]")].map((h) => h.getAttribute("data-header-col"));

/** The yes of a question, once it takes one. */
const yes = (name: string) =>
  waitFor(() => {
    const button = screen.getByRole("button", {name});
    expect(button.getAttribute("aria-disabled")).toBeNull();
    return button;
  });

describe("template columns", () => {
  it("draw the cells the server computed, sort by theirs, and are saved like the others", async () => {
    slotRegistry.templates = [entry("listColumn", "ready", {column: ready})];
    const {container, query, push} = await mount();
    expect(headers(container).at(-1)).toBe("p/ready");
    expect(query()?.columnIds).toEqual(expect.arrayContaining(["cel:x", "cel:toneOf(x)"]));
    expect(query()?.columnIds).not.toContain("p/ready");
    const cell = () => container.querySelector('[data-row-index="1"] [data-col="p/ready"]');
    await waitFor(() => expect(cell()?.textContent?.trim()).toBe("ready 1"));

    await fireEvent.click(container.querySelector('[data-header-col="p/ready"] [role=button]') as HTMLElement);
    await waitFor(() => expect(query()?.sort).toMatchObject({columnId: "cel:size(x)", descending: false}));
    await push();
    const saved = vi.mocked(SetColumnPrefs).mock.lastCall?.[1];
    expect(saved?.sort).toMatchObject({column: "p/ready", direction: "asc"});
    expect(saved?.order).toContain("p/ready");
  });

  it("start hidden when the template says so, and stand in the column picker", async () => {
    slotRegistry.templates = [entry("listColumn", "ready", {column: {...ready, hidden: true}})];
    const {container, query} = await mount();
    expect(headers(container)).not.toContain("p/ready");
    expect(query()?.columnIds).not.toContain("cel:x");
    await fireEvent.click(screen.getByRole("button", {name: "Manage columns"}));
    await fireEvent.click(await screen.findByText("Ready"));
    await waitFor(() => expect(headers(container)).toContain("p/ready"));
    await waitFor(() => expect(query()?.columnIds).toContain("cel:x"));
  });

  it("come and go with their plugin, and stay through its reload without a new query", async () => {
    slotRegistry.templates = [entry("listColumn", "ready", {column: ready})];
    const {container, session} = await mount();
    const asked = session.of("updateView").length;
    slotRegistry.unregisterPlugin("p");
    slotRegistry.templates = [entry("listColumn", "ready", {column: {...ready}})];
    await tick();
    expect(headers(container)).toContain("p/ready");
    expect(session.of("updateView")).toHaveLength(asked);
    slotRegistry.templates = [];
    await waitFor(() => expect(headers(container)).not.toContain("p/ready"));
  });
});

describe("a click on a cell of a template column", () => {
  const press: Action = {t: "action", k: "value:edit", id: "edit", label: "Edit", kind: "dialog", mutates: false};
  const cell = (c: HTMLElement) => c.querySelector('[data-row-index="1"] [data-col="p/ready"] button') as HTMLElement;
  const last = (session: FakeSession, templateId: string) => session.of("openPanel").filter((m) => m.templateId === templateId).at(-1);
  function answer(session: FakeSession, over: Partial<PanelModel>, targetUid: string, templateId = "ready") {
    const {panelId = 0} = last(session, templateId) ?? {};
    const modelJson = new TextEncoder().encode(JSON.stringify({model: "model/1.0", slot: "listColumn", template: templateId, ...over}));
    session.send({case: "panelState", value: {panelId, revision: BigInt(panelId), status: PanelStatus.LIVE, targetUid, modelJson}});
  }
  const value = (over: Partial<Action>) => ({value: {t: "badge" as const, text: "ready 1", onClick: {...press, ...over}}});
  async function clicked(onopenresource = vi.fn()) {
    slotRegistry.templates = [entry("listColumn", "ready", {column: {...ready, onClick: press}})];
    const at = await mount({onopenresource});
    await waitFor(() => expect(cell(at.container)).toBeTruthy());
    expect(at.session.of("openPanel")).toHaveLength(0);
    await fireEvent.click(cell(at.container));
    await waitFor(() => expect(at.session.of("openPanel")).toHaveLength(1));
    // The click is the cell's, not the row's.
    expect(onopenresource).not.toHaveBeenCalled();
    const uid = at.data[1].uid;
    return {...at, uid, onopenresource};
  }

  it("opens the dialog of its template for the object of its row", async () => {
    const {session, uid} = await clicked();
    expect(last(session, "ready")).toMatchObject({plugin: "p", slot: "listColumn", context: "k1", target: {gvr: PODS, namespace: "default", name: "pod-0000001"}});
    answer(session, value({dialog: "d", params: {n: 1}}), uid);
    await waitFor(() => expect(last(session, "ready#d")).toMatchObject({slot: "listColumn", target: {name: "pod-0000001"}}));
    answer(session, {dialog: {t: "dialog", k: "dialog:d", title: "Edit pod-0000001"}}, uid, "ready#d");
    await screen.findByRole("dialog", {name: /Edit pod-0000001/});
    await waitFor(() => expect(session.of("closePanel").map((m) => m.panelId)).toContain(session.of("openPanel")[0].panelId));
  });

  it("opens the app's panel for the object of its row", async () => {
    const {session, uid} = await clicked();
    const tabs = vi.spyOn(bottomPanelStore, "addTab").mockImplementation(() => undefined as never);
    answer(session, value({kind: "openPanel", panel: "yaml", target: {gvr: PODS, namespace: "default", name: "pod-0000001"}}), uid);
    await waitFor(() => expect(tabs).toHaveBeenCalledWith(expect.objectContaining({kind: "yaml", name: "pod-0000001", ctxName: "k1"})));
  });

  it("does nothing for another object of the name, one that it is not for, or when it is off, and says so", async () => {
    const toast = vi.spyOn(notificationStore, "push");
    for (const [model, uid, why] of [
      [value({dialog: "d"}), "other", "pod-0000001 is not the object you clicked any more"],
      [{value: {t: "badge", text: "x"}}, undefined, "Not for pod-0000001"],
      [value({dialog: "d", disabled: true, disabledReason: "Read-only mode is on"}), undefined, "Read-only mode is on"],
    ] as [Partial<PanelModel>, string | undefined, string][]) {
      const at = await clicked();
      answer(at.session, model, uid ?? at.uid);
      await waitFor(() => expect(toast).toHaveBeenLastCalledWith(`Edit: ${why}`, "warning"));
      expect(last(at.session, "ready#d")).toBeUndefined();
      cleanup();
    }
  });
});

describe("template entries of the row menu", () => {
  const mark = {t: "action" as const, k: "action", id: "mark", label: "Mark", kind: "patch" as const, mutates: true};

  async function open(session: FakeSession, container: HTMLElement) {
    await fireEvent.contextMenu(container.querySelector('[data-row-index="1"]') as HTMLElement);
    await waitFor(() => expect(session.of("openPanel").length).toBeGreaterThan(0));
  }
  function show(session: FakeSession, id: string, model: Partial<PanelModel> | null) {
    const at = session.of("openPanel").filter((m) => m.templateId === id).at(-1);
    const modelJson = model ? new TextEncoder().encode(JSON.stringify({model: "model/1.0", slot: "contextMenu", template: id, ...model})) : new Uint8Array();
    session.send({case: "panelState", value: {panelId: at?.panelId ?? 0, revision: BigInt(at?.panelId ?? 0), status: PanelStatus.LIVE, targetUid: "u", modelJson}});
  }
  const items = () => screen.getAllByRole("menuitem").map((i) => i.textContent?.trim());

  it("open no panel before the menu does", async () => {
    slotRegistry.templates = [entry("contextMenu", "mark")];
    const {session} = await mount();
    expect(session.of("openPanel")).toHaveLength(0);
  });

  it("stand below the app's from the start, and act on the row after the menu has closed", async () => {
    slotRegistry.templates = [entry("contextMenu", "mark", {label: "Mark"}), entry("contextMenu", "gone", {label: "Gone", depends: true}), entry("contextMenu", "more", {label: "More", group: "Tools"})];
    const {session, container} = await mount();
    await open(session, container);
    const own = items().slice(0, -3);
    expect(items().slice(-3)).toEqual(["Mark", "Gone", "More"]);
    await waitFor(() => expect(session.of("openPanel")).toHaveLength(3));
    expect(session.of("openPanel")[0]).toMatchObject({slot: "contextMenu", context: "k1", target: {gvr: PODS, namespace: "default", name: "pod-0000001"}});
    show(session, "mark", {action: mark});
    show(session, "gone", null);
    show(session, "more", {label: "More", actions: [mark, {...mark, k: "a2", label: "Off", disabled: true, disabledReason: "Read-only mode is on for prod"}]});
    await waitFor(() => expect(items()).toEqual([...own, "Mark", "More"]));
    await waitFor(() => expect(screen.getByRole("menuitem", {name: "More"}).getAttribute("aria-expanded")).toBe("false"));
    expect(["Mark", "More"].map((name) => screen.getByRole("menuitem", {name}).parentElement?.querySelector("[data-plugin-mark]")?.getAttribute("title"))).toEqual(Array(2).fill("From the plugin p"));
    await fireEvent.click(screen.getByRole("menuitem", {name: "More"}));
    expect(items().slice(-2)).toEqual(["Mark", "Off Read-only mode is on for prod"]);
    const off = screen.getAllByRole("menuitem").at(-1) as HTMLElement;
    expect(off.getAttribute("aria-disabled")).toBe("true");
    await fireEvent.click(off);
    expect(RunAction).not.toHaveBeenCalled();

    RunAction.mockResolvedValueOnce({status: "confirm", confirmation: {id: "q", plugin: "P", cluster: "prod", effect: {kind: "patch", text: "Patches."}, pluginTexts: {label: "Mark", title: "Mark it?"}}});
    await fireEvent.click(screen.getAllByRole("menuitem", {name: "Mark"})[0]);
    await waitFor(() => expect(screen.queryAllByRole("menuitem")).toHaveLength(0));
    await screen.findByText("Mark it?");
    const panel = session.of("openPanel")[0].panelId;
    expect(session.of("closePanel").map((m) => m.panelId)).not.toContain(panel);
    RunAction.mockResolvedValueOnce({status: "ok", success: {toast: "Marked"}});
    await fireEvent.click(await yes("Change"));
    await waitFor(() => expect(session.of("closePanel").map((m) => m.panelId)).toContain(panel));
    expect(RunAction.mock.lastCall?.[0]).toMatchObject({confirms: "q", action: "action", panel: {targetUid: "u"}});
    expect(screen.queryByText("Mark it?")).toBeNull();
  });
});
