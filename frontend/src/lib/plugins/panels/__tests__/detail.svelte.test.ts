import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import {ErrorCode, PanelStatus, SubKind} from "../../../../gen/klados/v1/realtime_pb";
import {FakeScheduler, type FakeSession, FakeServer, tick} from "$lib/realtime/__tests__/fake";
import {RealtimeClient} from "$lib/realtime/client";
import {ownBanner, type TemplateEntry} from "../../template-entry";
import type {PanelModel} from "../../ui/model";

const {RunAction, RevealSecret} = vi.hoisted(() => ({RunAction: vi.fn(), RevealSecret: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", async (original) => ({
  ...(await original<Record<string, unknown>>()),
  RunAction,
  RevealSecret,
  ListPlugins: vi.fn().mockResolvedValue([]),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({GetResource: vi.fn(), ListResources: vi.fn(), GetResourceRaw: vi.fn()}));

import {slotRegistry} from "../../slots.svelte.js";
import {renderer} from "../renderer.svelte";
import DetailHarness from "./DetailHarness.svelte";

const NODES = "core.v1.nodes";

function entry(slot: string, id: string, over: Partial<TemplateEntry> = {}): TemplateEntry {
  return {key: `template:p/${slot}/${id}`, plugin: "p", slot, id, gvr: NODES, label: id, order: 100, depends: false, ...over};
}

// The chunk that the app loads with the first panel.
// Loaded here, where no test or hook has to be done in time.
await import("../index");

let client: RealtimeClient;
let session: FakeSession;
let revision = 0n;

beforeEach(async () => {
  const server = new FakeServer();
  client = new RealtimeClient({transport: server.transport, scheduler: new FakeScheduler(), random: () => 1});
  client.start();
  session = await server.session(0);
  session.welcome(45, ["panels", "model/1.0"]);
  await tick();
});

afterEach(() => {
  client.close();
  slotRegistry.templates = [];
  vi.restoreAllMocks();
  RunAction.mockReset();
});

const node = (name: string) => ({metadata: {name, uid: name}, spec: {}, status: {}});
const opened = (id: string) => session.of("openPanel").filter((m) => m.templateId === id);
const closed = () => session.of("closePanel").map((m) => m.panelId);
const hosts = (id: string) => session.of("updatePanelHost").filter((m) => opened(id).some((o) => o.panelId === m.panelId)).map((m) => m.host);

async function show(id: string, model: Partial<PanelModel> | null): Promise<void> {
  await waitFor(() => expect(opened(id).length).toBeGreaterThan(0));
  const at = opened(id).at(-1);
  const modelJson = model ? new TextEncoder().encode(JSON.stringify({model: "model/1.0", slot: at?.slot, template: id, ...model})) : new Uint8Array();
  revision++;
  session.send({case: "panelState", value: {panelId: at?.panelId ?? 0, revision, status: PanelStatus.LIVE, targetUid: "u1", modelJson}});
  await tick();
}

const text = (t: string): Partial<PanelModel> => ({blocks: [{t: "text", k: "0", text: t}]});
const tabNames = () => [...document.querySelectorAll("button")].map((b) => b.textContent?.trim()).filter((t) => ["Overview", "Conditions", "Events", "Related", "one", "two", "Named"].includes(t ?? ""));
const tab = (name: string) => screen.getByRole("button", {name});

/** The yes of a question, once it takes one. */
const yes = (name: string) =>
  waitFor(() => {
    const button = screen.getByRole("button", {name});
    expect(button.getAttribute("aria-disabled")).toBeNull();
    return button;
  });

describe("template tabs", () => {
  it("stand among the app's by order, for their kind only, and cost nothing until one is shown", async () => {
    slotRegistry.templates = [entry("detailTab", "one", {order: 150}), entry("detailTab", "two", {order: 900}), entry("detailTab", "pods", {gvr: "core.v1.pods"})];
    render(DetailHarness, {client, node: node("a")});
    expect(tabNames()).toEqual(["Overview", "one", "Events", "Related", "two"]);
    await tick();
    expect(session.of("openPanel").map((m) => m.templateId)).toEqual(["warnings", "overview"]);
  });

  it("open when shown, are hidden behind another tab with what they hold, and close with the page", async () => {
    slotRegistry.templates = [entry("detailTab", "one")];
    const page = render(DetailHarness, {client, node: node("a")});
    await fireEvent.click(tab("one"));
    await show("one", text("hello"));
    const el = await screen.findByText("hello");
    expect(opened("one")[0]).toMatchObject({plugin: "p", slot: "detailTab", context: "k1", target: {gvr: NODES, name: "a"}, host: {hidden: false}});

    await fireEvent.click(tab("Overview"));
    await waitFor(() => expect(hosts("one").at(-1)?.hidden).toBe(true));
    await fireEvent.click(tab("one"));
    await waitFor(() => expect(hosts("one").at(-1)?.hidden).toBe(false));
    expect(screen.getByText("hello")).toBe(el);
    expect(opened("one")).toHaveLength(1);

    page.unmount();
    await waitFor(() => expect(closed()).toEqual([opened("warnings")[0].panelId, opened("overview")[0].panelId, opened("one")[0].panelId]));
  });

  it("one that depends on the object appears once its panel says so, and goes when it no longer applies", async () => {
    slotRegistry.templates = [entry("detailTab", "one", {depends: true, label: ""})];
    render(DetailHarness, {client, node: node("a")});
    await show("one", null);
    expect(opened("one")[0].host?.hidden).toBe(false);
    expect(tabNames()).toEqual(["Overview", "Events", "Related"]);

    await show("one", {label: "Named", ...text("hello")});
    await waitFor(() => expect(tabNames()).toEqual(["Overview", "Named", "Events", "Related"]));
    await fireEvent.click(tab("Named"));
    await screen.findByText("hello");

    await show("one", null);
    await waitFor(() => expect(tabNames()).toEqual(["Overview", "Events", "Related"]));
    expect(tab("Overview").className).toContain("text-accent");
  });

  it("ask for the content of the tab chosen inside them", async () => {
    slotRegistry.templates = [entry("detailTab", "one")];
    render(DetailHarness, {client, node: node("a")});
    await fireEvent.click(tab("one"));
    const tabs = (chosen: string) => ({
      blocks: [{t: "tabs" as const, k: "0", tabs: ["x", "y"].map((id) => ({id, label: id, ...(id === chosen ? {blocks: [{t: "text" as const, k: id, text: `in ${id}`}]} : {state: "pending" as const})}))}],
    });
    await show("one", tabs("x"));
    await screen.findByText("in x");
    await fireEvent.click(screen.getByRole("tab", {name: "y"}));
    await waitFor(() => expect(hosts("one").at(-1)?.tabs).toEqual({"0": "y"}));
    await show("one", tabs("y"));
    await screen.findByText("in y");
  });

  it("follow the page to another object", async () => {
    slotRegistry.templates = [entry("detailTab", "one")];
    const page = render(DetailHarness, {client, node: node("a")});
    await fireEvent.click(tab("one"));
    await show("one", text("of a"));
    await page.rerender({client, node: node("b")});
    await waitFor(() => expect(opened("one").at(-1)?.target?.name).toBe("b"));
    expect(closed()).toContain(opened("one")[0].panelId);
    expect(screen.queryByText("of a")).toBeNull();
    await show("one", text("of b"));
    await screen.findByText("of b");
  });

  it("say why the server ended them, and open again", async () => {
    slotRegistry.templates = [entry("detailTab", "one")];
    render(DetailHarness, {client, node: node("a")});
    await fireEvent.click(tab("one"));
    await waitFor(() => expect(opened("one")).toHaveLength(1));
    session.send({case: "subError", value: {kind: SubKind.PANEL, id: opened("one")[0].panelId, code: ErrorCode.UNAVAILABLE, message: "the plugin is not running"}});
    await screen.findByText("the plugin is not running");
    await fireEvent.click(screen.getByRole("button", {name: "Try again"}));
    await waitFor(() => expect(opened("one")).toHaveLength(2));
    await show("one", text("hello"));
    await screen.findByText("hello");
    expect(screen.queryByText("the plugin is not running")).toBeNull();
  });

  it("that cannot be drawn say so in their place, and leave the page alone", async () => {
    vi.stubGlobal("failsOnPurpose", true);
    slotRegistry.templates = [entry("detailTab", "one")];
    render(DetailHarness, {client, node: node("a")});
    await fireEvent.click(tab("one"));
    await show("one", {blocks: [null as never]});
    await screen.findByText(/^Klados failed to show this view/);
    vi.unstubAllGlobals();
    await fireEvent.click(tab("Overview"));
    await show("overview", text("Kernel"));
    expect(screen.getByText("Kernel")).toBeTruthy();
  });

  it("stay while their plugin is loaded anew, and go with it", async () => {
    slotRegistry.templates = [entry("detailTab", "one")];
    render(DetailHarness, {client, node: node("a")});
    await fireEvent.click(tab("one"));
    await show("one", text("hello"));
    slotRegistry.unregisterPlugin("p");
    slotRegistry.templates = [entry("detailTab", "one", {label: "one"})];
    await tick();
    await screen.findByText("hello");
    expect(opened("one")).toHaveLength(1);

    slotRegistry.templates = [];
    await waitFor(() => expect(tabNames()).toEqual(["Overview", "Events", "Related"]));
    await waitFor(() => expect(closed()).toHaveLength(1));
  });
});

describe("klados' own templates", () => {
  const panels = ["overview", "conditions", "related"];

  it("stand where the descriptor has them, open with the page, and are drawn in the frame of the first click", async () => {
    render(DetailHarness, {client, node: node("a"), panels});
    expect(tabNames()).toEqual(["Overview", "Conditions", "Related"]);
    await show("overview", text("what it is"));
    await show("conditions", text("hello"));
    expect(opened("conditions")).toMatchObject([{plugin: "@klados", slot: "detailTab", target: {gvr: NODES, name: "a"}, host: {hidden: false}}]);
    expect(screen.queryByText("hello")).toBeNull();
    await fireEvent.click(tab("Conditions"));
    expect(screen.getByText("hello")).toBeTruthy();
    expect(screen.queryByLabelText("Loading")).toBeNull();
    expect(opened("conditions")).toHaveLength(1);
  });

  it("read what is related to the object only while its tab is on the screen", async () => {
    render(DetailHarness, {client, node: node("a"), panels});
    await show("overview", text("what it is"));
    expect(opened("related")).toHaveLength(0);
    await fireEvent.click(tab("Related"));
    await show("related", text("a Service"));
    expect(screen.getByText("a Service")).toBeTruthy();
    await fireEvent.click(tab("Overview"));
    await waitFor(() => expect(closed()).toEqual([opened("related")[0].panelId]));
  });

  it("keep what they show of an object that is gone, and leave it to the page to say so", async () => {
    const page = render(DetailHarness, {client, node: node("a"), panels});
    await fireEvent.click(tab("Conditions"));
    await show("conditions", text("hello"));
    await page.rerender({deleted: true});
    const modelJson = new TextEncoder().encode(JSON.stringify({model: "model/1.0", slot: "detailTab", template: "conditions", ...text("hello")}));
    session.send({case: "panelState", value: {panelId: opened("conditions")[0].panelId, revision: ++revision, status: PanelStatus.ERROR, message: "a does not exist", targetUid: "u1", modelJson}});
    await tick();
    expect(screen.getByText("hello")).toBeTruthy();
    expect(screen.queryByText("a does not exist")).toBeNull();
    expect(screen.getByText(/no longer exists in the cluster/)).toBeTruthy();
  });

  it("drop what they revealed when nobody sees them", async () => {
    RevealSecret.mockResolvedValue(btoa("hunter2"));
    render(DetailHarness, {client, node: node("a"), panels: ["overview", "secret"]});
    await fireEvent.click(tab("Data"));
    await show("secret", {blocks: [{t: "fields", k: "0", items: [{label: "password", value: {t: "secret", key: "password", name: "a", namespace: "shop"}}]}]});
    const windowHidden = vi.spyOn(document, "hidden", "get").mockReturnValue(false);
    const looks = {
      "another tab": async (away: boolean) => fireEvent.click(tab(away ? "Overview" : "Data")),
      "another window": async (away: boolean) => {
        windowHidden.mockReturnValue(away);
        return fireEvent(document, new Event("visibilitychange"));
      },
    };
    for (const [name, look] of Object.entries(looks)) {
      await fireEvent.click(screen.getByRole("button", {name: "Reveal value of password"}));
      await waitFor(() => expect(screen.queryByText("hunter2"), name).toBeTruthy());
      await look(true);
      expect(document.body.innerHTML, name).not.toContain("hunter2");
      await look(false);
      expect(document.body.innerHTML, name).not.toContain("hunter2");
    }
  });

  // The tab bar is there before anything is asked of the server.
  it("have the label of the tab bar", async () => {
    const files = import.meta.glob<string>("../../../../../../internal/plugin/ui/builtin/*.yaml", {query: "?raw", import: "default", eager: true});
    const all = Object.values(files).filter((f) => /^slot: detailTab$/m.test(f)).map((f) => ({id: /^id: (.*)$/m.exec(f)?.[1] ?? "", label: /^label: (.*)$/m.exec(f)?.[1] ?? ""}));
    expect(all.length).toBeGreaterThan(0);
    render(DetailHarness, {client, node: node("a"), panels: all.map((t) => t.id)});
    for (const {id, label} of all) {
      if (id === "related") {
        await fireEvent.click(tab(label));
      }
      await waitFor(() => expect(opened(id), id).toHaveLength(1));
      expect(screen.getAllByRole("button", {name: label}).length, label).toBeGreaterThan(0);
    }
  });
});

describe("the banner above the tabs", () => {
  it("is there while something is in it, that of the kind or else of every kind", async () => {
    render(DetailHarness, {client, node: node("a")});
    await show("warnings", {blocks: []});
    expect(document.querySelector("[data-object-banner]")).toBeNull();
    await show("warnings", {blocks: [{t: "callout", k: "0", title: "DiskPressure"}]});
    expect((await screen.findByText("DiskPressure")).closest("[data-object-banner]")).toBeTruthy();
    expect(opened("warnings")).toMatchObject([{plugin: "@klados", slot: "detailBanner", target: {gvr: NODES, name: "a"}}]);
    expect(opened("pod-diagnosis")).toHaveLength(0);
    await show("warnings", {blocks: []});
    await waitFor(() => expect(document.querySelector("[data-object-banner]")).toBeNull());
  });

  // The page names them, as it does the tabs.
  it("is a template of klados", () => {
    const files = Object.keys(import.meta.glob("../../../../../../internal/plugin/ui/builtin/*.yaml"));
    for (const gvr of ["core.v1.pods", NODES]) {
      expect(files.some((f) => f.endsWith(`/${ownBanner(gvr).id}.yaml`))).toBe(true);
    }
  });
});

describe("template fields", () => {
  it("keep their place in the overview from the start, and leave it when they do not apply", async () => {
    slotRegistry.templates = [entry("overviewField", "one", {order: 150}), entry("overviewField", "two", {order: 150, depends: true})];
    render(DetailHarness, {client, node: node("a")});
    const value = {t: "text" as const, text: "x"};
    await show("overview", {blocks: [{t: "overview", k: "0", for: {gvr: NODES, name: "a"}, items: [{label: "Status", value}, {label: "Kernel", value}]}]});
    const labels = () => [...document.querySelectorAll("dl > div > :first-child")].map((d) => d.textContent?.trim());
    await waitFor(() => expect(document.querySelectorAll("[data-template-field]")).toHaveLength(2));
    expect(labels()).toEqual(["Status", "one", "two", "Kernel"]);
    await waitFor(() => expect(session.of("openPanel").map((m) => m.templateId)).toEqual(["warnings", "overview", "one", "two"]));

    await show("one", {label: "Taints", value: {t: "badge", text: "2 taints"}});
    await screen.findByText("2 taints");
    await show("two", null);
    await waitFor(() => expect(labels()).toEqual(["Status", "Taints", "Kernel"]));
  });
});

describe("template actions", () => {
  const cordon = {t: "action" as const, k: "action", id: "cordon", label: "Cordon", kind: "patch" as const, mutates: true};

  it("ask, run and tell, by what is on screen", async () => {
    slotRegistry.templates = [entry("objectAction", "one", {label: "Cordon"})];
    render(DetailHarness, {client, node: node("a")});
    expect(screen.getByRole("button", {name: "Cordon"})).toHaveProperty("disabled", true);
    await show("one", {action: cordon});
    await waitFor(() => expect(screen.getByRole("button", {name: "Cordon"})).toHaveProperty("disabled", false));
    expect(screen.getByRole("button", {name: "Cordon"}).closest("[data-template-action]")?.querySelector("[data-plugin-mark]")?.getAttribute("title")).toBe("From the plugin p");

    RunAction.mockResolvedValueOnce({
      status: "confirm",
      confirmation: {id: "q1", plugin: "P", cluster: "prod", effect: {kind: "patch", text: "Patches the node."}, pluginTexts: {label: "Cordon", title: "Cordon a?"}},
    });
    await fireEvent.click(screen.getByRole("button", {name: "Cordon"}));
    await screen.findByText("Cordon a?");
    screen.getByText("Patches the node.");
    expect(RunAction.mock.lastCall?.[0]).toMatchObject({panel: {pluginName: "p", slot: "objectAction", templateId: "one", context: "k1", revision, targetUid: "u1"}, action: "action"});
    RunAction.mockResolvedValueOnce({status: "ok", success: {toast: "Cordoned"}});
    await fireEvent.click(await yes("Change"));
    await waitFor(() => expect(RunAction.mock.lastCall?.[0]).toMatchObject({confirms: "q1"}));
  });

  it("are off with the reason, and gone when they do not apply", async () => {
    slotRegistry.templates = [entry("objectAction", "one", {label: "Cordon", depends: true})];
    render(DetailHarness, {client, node: node("a")});
    expect(screen.queryByRole("button", {name: "Cordon"})).toBeNull();
    await show("one", {action: {...cordon, disabled: true, disabledReason: "Read-only mode is on for prod"}});
    const button = await screen.findByRole("button", {name: "Cordon"});
    expect(button.getAttribute("aria-disabled")).toBe("true");
    expect(button.title).toBe("Read-only mode is on for prod");
    await fireEvent.click(button);
    expect(RunAction).not.toHaveBeenCalled();
    await show("one", {});
    await waitFor(() => expect(screen.queryByRole("button", {name: "Cordon"})).toBeNull());
  });
});
