import {configure, fireEvent, render, screen, waitFor, within} from "@testing-library/svelte";
import {EditorView} from "@codemirror/view";
import {tick} from "svelte";
import {afterEach, beforeAll, beforeEach, describe, expect, it, vi} from "vitest";
import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";
import type {Block, PanelModel} from "../../model";
import type {PanelPlace} from "../../blocks/context";
import {type ClusterFixture, FixtureCluster, installClusters} from "./cluster";
import Fixture from "./Fixture.svelte";
import {warm} from "./warm";

// The suite's own stand-in is no constructor.
vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    textarea = document.createElement("textarea");
    options = {};
    cols = 80;
    rows = 24;
    write = vi.fn();
    writeln = vi.fn();
    dispose = vi.fn();
    loadAddon = vi.fn();
    onData = vi.fn();
    attachCustomKeyEventHandler = vi.fn();
  },
}));
vi.mock("@xterm/addon-fit", () => ({FitAddon: class { fit = vi.fn(); }}));
vi.mock("@xterm/addon-clipboard", () => ({ClipboardAddon: class {}}));

configure({asyncUtilTimeout: 5000});
vi.setConfig({testTimeout: 30_000});

const byContext = new Map<string, FixtureCluster>();
installClusters(byContext);

const PODS = "core.v1.pods";
const ref = (name: string) => ({gvr: PODS, namespace: "shop", name});
const pod = (name: string, uid = `u-${name}`) => ({
  apiVersion: "v1",
  kind: "Pod",
  metadata: {uid, name, namespace: "shop", resourceVersion: "1"},
  spec: {containers: [{name: "app"}, {name: "proxy"}]},
  status: {containerStatuses: ["app", "proxy"].map((n) => ({name: n, restartCount: 0, state: {running: {}}}))},
});
const event = (name: string, uid: string, type: string, minutes: number) => ({
  apiVersion: "v1",
  kind: "Event",
  metadata: {uid: name, name, namespace: "shop"},
  involvedObject: {uid},
  type,
  reason: name,
  message: `${name} happened`,
  lastTimestamp: `2026-12-20T11:${String(minutes).padStart(2, "0")}:00Z`,
});

let cluster: FixtureCluster;
function serve(fixture: ClusterFixture = {}) {
  cluster = new FixtureCluster({objects: {[PODS]: [pod("web-1"), pod("web-2")]}, ...fixture});
  byContext.set("k1", cluster);
}
beforeAll(warm, 120_000);
beforeEach(() => serve());
afterEach(() => {
  cluster.close();
  byContext.clear();
  bottomPanelStore.tabs = [];
  vi.restoreAllMocks();
});

const model = (...blocks: unknown[]): PanelModel => ({model: "model/1.0", slot: "detailTab", template: "t", blocks: blocks.map((b, i) => ({k: String(i), ...(b as object)})) as Block[]});
const place = (access: PanelPlace["access"] = "app"): PanelPlace => ({context: "k1", object: ref("web-1"), access});
function show(...blocks: unknown[]) {
  const on = {onopen: vi.fn()};
  const view = render(Fixture, {client: cluster.client, model: model(...blocks), plugin: "p", place: place(), ...on});
  return {...view, on, update: (...next: unknown[]) => view.rerender({model: model(...next)})};
}
const settle = async () => {
  await new Promise((r) => setTimeout(r, 40));
  await tick();
};
const socket = () => [...cluster.sockets][0];

describe("events", () => {
  const list = [event("Pulled", "u-web-1", "Normal", 1), event("BackOff", "u-web-1", "Warning", 3), event("Started", "u-web-1", "Normal", 2), event("Other", "u-web-2", "Normal", 4)];
  beforeEach(() => {
    cluster.close();
    serve({objects: {[PODS]: [pod("web-1"), pod("web-2")], "core.v1.events": list}});
  });

  it("are the object's, newest first, in the types and number asked for", async () => {
    show({t: "events", for: ref("web-1")}, {t: "events", for: ref("web-1"), types: ["Normal"], limit: 1, compact: true});
    await waitFor(() => expect(screen.getAllByRole("row")).toHaveLength(4));
    expect(screen.getAllByRole("row").slice(1).map((r) => within(r).getAllByRole("cell")[1]?.textContent)).toEqual(["BackOff", "Started", "Pulled"]);
    const compact = await screen.findByRole("listitem");
    expect(compact.textContent).toContain("Started happened");
    expect(screen.getByText("1 older not shown")).toBeTruthy();
  });

  it("another object replaces them; another option keeps the rows", async () => {
    const {update, container} = show({t: "events", for: ref("web-1")});
    await waitFor(() => expect(screen.getAllByRole("row")).toHaveLength(4));
    const table = container.querySelector("table");
    await update({t: "events", for: ref("web-1"), types: ["Normal"]});
    await waitFor(() => expect(screen.getAllByRole("row")).toHaveLength(3));
    expect(container.querySelector("table")).toBe(table);
    await update({t: "events", for: ref("web-2")});
    await waitFor(() => expect(screen.getByText("Other happened")).toBeTruthy());
    expect(screen.queryByText("Pulled happened")).toBeNull();
  });
});

describe("logs", () => {
  it("stream as the block asks, and end with it", async () => {
    const {unmount} = show({t: "logs", pod: ref("web-1"), container: "proxy", tail: 50, previous: false, follow: false});
    await waitFor(() => expect(cluster.opened).toEqual([{namespace: "shop", podName: "web-1", container: "proxy", follow: false, previous: false, timestamps: true, tailLines: 50}]));
    await waitFor(() => expect(cluster.sockets.size).toBe(1));
    unmount();
    await waitFor(() => expect(cluster.streams.size).toBe(0));
    expect(cluster.sockets.size).toBe(0);
  });

  it("run on through changes that do not point elsewhere, and start anew for another pod", async () => {
    const {update} = show({t: "text", value: {t: "text", text: "a"}}, {t: "logs", pod: ref("web-1")});
    await waitFor(() => expect(cluster.sockets.size).toBe(1));
    const first = socket();
    await update({t: "text", value: {t: "text", text: "b"}}, {t: "logs", pod: ref("web-1"), timestamps: true});
    cluster.put(PODS, "web-1", {...pod("web-1"), extra: 1} as never);
    await settle();
    expect(cluster.opened).toHaveLength(1);
    expect(socket()).toBe(first);
    await update({t: "text", value: {t: "text", text: "b"}}, {t: "logs", pod: ref("web-2")});
    await waitFor(() => expect(cluster.opened).toHaveLength(2));
    await waitFor(() => expect([...cluster.streams.values()].map((s) => s.podName)).toEqual(["web-2"]));
    await waitFor(() => expect(cluster.sockets.size).toBe(1));
  });

  it("come back by themselves after an outage, but only when they broke", async () => {
    show({t: "logs", pod: ref("web-1")});
    await waitFor(() => expect(cluster.sockets.size).toBe(1));
    cluster.setState("down");
    await waitFor(() => expect(screen.getByRole("status").textContent).toContain("disconnected"));
    cluster.setState("live");
    await settle();
    expect(cluster.opened).toHaveLength(1);
    socket()?.eof();
    await waitFor(() => expect(cluster.opened).toHaveLength(2));
    await waitFor(() => expect(cluster.streams.size).toBe(1));
    await settle();
    socket()?.eof();
    await settle();
    expect(cluster.opened).toHaveLength(2);
  });

  it("say why they could not be opened, and open once the cluster is back", async () => {
    cluster.refuse = "the cluster cannot be reached";
    show({t: "logs", pod: ref("web-1")});
    expect((await screen.findByRole("alert")).textContent).toContain("the cluster cannot be reached");
    cluster.setState("down");
    await settle();
    cluster.refuse = "";
    cluster.setState("live");
    await waitFor(() => expect(cluster.streams.size).toBe(1));
  });

  it("open in the bottom panel", async () => {
    show({t: "logs", pod: ref("web-1"), container: "app"});
    await fireEvent.click(await screen.findByRole("button", {name: "Open in bottom panel"}));
    expect(bottomPanelStore.tabs).toMatchObject([{kind: "logs", ctxName: "k1", namespace: "shop", name: "web-1", container: "app"}]);
  });

  it("of the pods a selector names all end with the block, also one still being opened", async () => {
    const labelled = ["web-1", "web-2"].map((n) => ({...pod(n), metadata: {...pod(n).metadata, labels: {app: "web"}}}));
    cluster.objects.set(PODS, [...labelled, pod("db-1")]);
    const block = {t: "logs", selector: {namespace: "shop", labels: {app: "web"}}, tail: 20};
    const {unmount} = show(block);
    await waitFor(() => expect(cluster.sockets.size).toBe(2));
    expect(cluster.opened.map((s) => [s.podName, s.tailLines])).toEqual([["web-1", 20], ["web-2", 20]]);
    unmount();
    await waitFor(() => expect(cluster.streams.size + cluster.sockets.size).toBe(0));

    clusterStore.connectionStatus.k1 = "error";
    const again = show(block);
    expect(screen.getByText(/the cluster cannot be reached/)).toBeTruthy();
    clusterStore.connectionStatus.k1 = "connected";
    await waitFor(() => expect(cluster.opened.length).toBeGreaterThan(2));
    again.unmount();
    await settle();
    expect(cluster.streams.size + cluster.sockets.size).toBe(0);
  });
});

describe("terminal", () => {
  const connect = async () => fireEvent.click(await screen.findByRole("button", {name: "Connect"}));

  it("opens nothing until Connect, and closes the shell with the block", async () => {
    const {unmount} = show({t: "terminal", pod: ref("web-1"), container: "proxy"});
    const button = await screen.findByRole("button", {name: "Connect"});
    await settle();
    expect(cluster.opened).toEqual([]);
    await fireEvent.click(button);
    await waitFor(() => expect(cluster.shells.size).toBe(1));
    expect(cluster.opened).toMatchObject([{podName: "web-1", container: "proxy", shell: "bash"}]);
    unmount();
    await waitFor(() => expect(cluster.shells.size).toBe(0));
    expect(cluster.sockets.size).toBe(0);
  });

  it("closes a shell that opens after the block is gone", async () => {
    const {unmount} = show({t: "terminal", pod: ref("web-1")});
    await connect();
    unmount();
    await waitFor(() => expect(cluster.opened).toHaveLength(1));
    await waitFor(() => expect(cluster.shells.size).toBe(0));
  });

  it("is refused on a read-only cluster, with the reason", async () => {
    show({t: "terminal", pod: ref("web-1"), readOnly: {cluster: "prod", reason: "Read-only mode is on for prod"}});
    expect(await screen.findByText("Read-only mode is on for prod")).toBeTruthy();
    expect(screen.queryByRole("button", {name: "Connect"})).toBeNull();
  });

  it("runs the template's command, but not one with arguments", async () => {
    const {update} = show({t: "terminal", pod: ref("web-1"), command: ["psql"]});
    await connect();
    await waitFor(() => expect(cluster.opened).toMatchObject([{shell: "psql"}]));
    await update({t: "terminal", pod: ref("web-1"), command: ["psql", "-l"]});
    expect(await screen.findByText(/cannot start a command with arguments/)).toBeTruthy();
    await waitFor(() => expect(cluster.shells.size).toBe(0));
  });

  it("keeps a running shell through an update, and ends it for another pod", async () => {
    const {update} = show({t: "terminal", pod: ref("web-1")});
    await connect();
    await waitFor(() => expect(cluster.shells.size).toBe(1));
    await update({t: "terminal", pod: ref("web-1"), readOnly: {reason: "Read-only mode is on for prod"}});
    await settle();
    expect(cluster.shells.size).toBe(1);
    await update({t: "terminal", pod: ref("web-2")});
    await waitFor(() => expect(cluster.shells.size).toBe(0));
    expect(await screen.findByRole("button", {name: "Connect"})).toBeTruthy();
  });
});

describe("yaml and code", () => {
  it("follow the object as lines, keeping those that did not change", async () => {
    const {container} = show({t: "yaml", for: ref("web-1")});
    const lines = () => [...container.querySelectorAll("code > span")];
    await waitFor(() => expect(container.querySelector("code")?.textContent).toContain("name: web-1"));
    const first = lines()[0];
    cluster.put(PODS, "web-1", {...pod("web-1"), metadata: {...pod("web-1").metadata, resourceVersion: "2", labels: {a: "b"}}});
    await waitFor(() => expect(container.querySelector("code")?.textContent).toContain("a: b"));
    expect(lines()[0]).toBe(first);
    expect(container.querySelector(".cm-editor")).toBeNull();
  });

  it("an editable one is the app's editor, which keeps typed text when editing is refused later", async () => {
    const {container, update} = show({t: "yaml", for: ref("web-1"), editable: true});
    await fireEvent.click(await screen.findByRole("button", {name: "Edit"}));
    const editor = container.querySelector(".cm-editor");
    await update({t: "yaml", for: ref("web-1"), editable: true, readOnly: {reason: "Read-only mode is on for prod"}});
    expect(container.querySelector(".cm-editor")).toBe(editor);
    expect((screen.getByRole("button", {name: "Save"}) as HTMLButtonElement).disabled).toBe(true);
  });

  it("a new version of the object leaves the reader's selection where it is", async () => {
    const {container} = show({t: "yaml", for: ref("web-1"), editable: true});
    await screen.findByRole("button", {name: "Edit"});
    const view = EditorView.findFromDOM(container.querySelector(".cm-editor") as HTMLElement);
    const at = view?.state.doc.toString().indexOf("Pod") ?? -1;
    view?.dispatch({selection: {anchor: at, head: at + 3}});
    cluster.put(PODS, "web-1", {...pod("web-1"), metadata: {...pod("web-1").metadata, resourceVersion: "2"}});
    await waitFor(() => expect(view?.state.doc.toString()).toContain('resourceVersion: "2"'));
    expect(view?.state.selection.main).toMatchObject({from: at, to: at + 3});
  });

  it("is not editable without update, and says so", async () => {
    render(Fixture, {client: cluster.client, model: model({t: "yaml", for: ref("web-1"), editable: true}), plugin: "p", place: place({})});
    expect(await screen.findByText(/Not editable: plugin "p" is not permitted to update core.v1.pods/)).toBeTruthy();
  });

  it("a Secret's values wait for a click", async () => {
    const secret = {apiVersion: "v1", kind: "Secret", metadata: {uid: "s", name: "db", namespace: "shop", resourceVersion: "1"}, data: {password: "aHVudGVyMg=="}};
    cluster.objects.set("core.v1.secrets", [secret]);
    const {container} = show({t: "yaml", for: {gvr: "core.v1.secrets", namespace: "shop", name: "db"}, editable: true});
    const reveal = await screen.findByRole("button", {name: "Show the values and edit"});
    await waitFor(() => expect(container.textContent).toContain("(hidden)"));
    expect(container.textContent).not.toContain("aHVudGVyMg==");
    await fireEvent.click(reveal);
    await waitFor(() => expect(container.textContent).toContain("aHVudGVyMg=="));
  });
});

describe("states", () => {
  it("an object that is not there appears when it is made, and stays readable when it is deleted", async () => {
    show({t: "metadata", for: ref("web-1")});
    await screen.findByText("No labels.");
    cluster.put(PODS, "web-1", undefined);
    expect((await screen.findByRole("status")).textContent).toContain("web-1 no longer exists");
    expect(screen.getByText("No labels.")).toBeTruthy();
    cluster.put(PODS, "web-1", pod("web-1", "new"));
    await waitFor(() => expect(screen.queryByRole("status")).toBeNull());
  });

  it("of a cluster that cannot be reached, a block says so and appears when it is back", async () => {
    cluster.close();
    serve({objects: {}, state: "down"});
    show({t: "metadata", for: ref("web-1")});
    expect(await screen.findByText(/the cluster cannot be reached/)).toBeTruthy();
    cluster.objects.set(PODS, [pod("web-1")]);
    cluster.setState("live");
    expect(await screen.findByText("No labels.")).toBeTruthy();
  });

  it("nothing is asked of the cluster for what the plugin may not see", async () => {
    const blocks = [{t: "logs", pod: ref("web-1")}, {t: "terminal", pod: ref("web-1")}, {t: "yaml", for: ref("web-2")}, {t: "events", for: ref("web-2")}, {t: "related", for: ref("web-2")}];
    const watch = vi.spyOn(cluster.client, "watchObject");
    render(Fixture, {client: cluster.client, model: model(...blocks), plugin: "p", place: place({})});
    expect(screen.getAllByText(/^Not available: /)).toHaveLength(blocks.length);
    await settle();
    expect(watch).not.toHaveBeenCalled();
  });

  it("the owners that an outage hid appear when the cluster is back", async () => {
    const owner = (kind: string, name: string) => [{apiVersion: "apps/v1", kind, name, uid: name, controller: true}];
    cluster.objects.set(PODS, [{...pod("web-1"), metadata: {...pod("web-1").metadata, ownerReferences: owner("ReplicaSet", "web-7c9")}} as never]);
    cluster.objects.set("apps.v1.replicasets", [{metadata: {uid: "web-7c9", name: "web-7c9", namespace: "shop", ownerReferences: owner("Deployment", "web")}}]);
    cluster.refuse = "the cluster cannot be reached";
    show({t: "related", for: ref("web-1")});
    await screen.findByRole("button", {name: /web-7c9/});
    expect(screen.queryByRole("button", {name: /Deployment/})).toBeNull();
    cluster.setState("down");
    await settle();
    cluster.refuse = "";
    cluster.setState("live");
    expect(await screen.findByRole("button", {name: /Deployment/})).toBeTruthy();
  });

  it("opening an object goes through the panel", async () => {
    const owned = pod("web-1");
    cluster.objects.set(PODS, [{...owned, metadata: {...owned.metadata, ownerReferences: [{apiVersion: "apps/v1", kind: "ReplicaSet", name: "web", uid: "rs", controller: true}]}} as never]);
    const {on} = show({t: "metadata", for: ref("web-1")});
    await fireEvent.click(await screen.findByRole("button", {name: /web/}));
    expect(on.onopen).toHaveBeenCalledWith({gvr: "apps.v1.replicasets", namespace: "shop", name: "web"}, expect.anything());
  });
});
