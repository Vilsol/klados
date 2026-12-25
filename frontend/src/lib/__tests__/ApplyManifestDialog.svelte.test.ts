import {afterEach, beforeEach, describe, it, expect, vi} from "vitest";
import {render, screen, waitFor, fireEvent, within} from "@testing-library/svelte";
import {flushSync, tick} from "svelte";

vi.mock("$lib/stores/capabilities.svelte.js", () => ({
  capabilitiesStore: {nativeDialogs: true, osWindows: true, portForwarding: true, mode: "desktop", loaded: true},
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({
  BrowseManifestFile: vi.fn().mockResolvedValue("kind: FromAFile\n"),
  LogFrontend: vi.fn().mockResolvedValue(undefined),
  GetCapabilities: vi.fn().mockResolvedValue({nativeDialogs: true, osWindows: true, portForwarding: true, mode: "desktop"}),
}));

import ApplyManifestDialog from "$lib/components/ApplyManifestDialog.svelte";
import {LogsSocket as Socket} from "$lib/logs/__tests__/socket";
import type {DraftItem, DraftPage} from "$lib/manifest/draft.svelte";
import {fireShortcutAction} from "$lib/stores/shortcutActions";
import "$lib/utils/leave-guard";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";

const listed = [
  {id: "test-ctx", name: "prod", displayName: "prod · a.yaml"},
  {id: "twin-ctx", name: "prod", displayName: "prod · b.yaml"},
] as unknown as KubeContext[];

const YAML = "kind: ConfigMap\n---\nkind: Deployment\n";
const settle = () => new Promise((resolve) => setTimeout(resolve, 50));
const button = (name: string | RegExp) => screen.queryByRole("button", {name}) as HTMLButtonElement;
const title = () => screen.queryByRole("heading", {name: /^Apply Manifest to prod · a\.yaml/});
const said = () => Socket.last.sent.filter((m) => m.type !== "taken" && m.type !== "show").slice(1);

/** Whether the page would close without a question. */
const closes = () => window.dispatchEvent(new Event("beforeunload", {cancelable: true}));

async function paste(text: string) {
  Object.defineProperty(navigator, "clipboard", {value: {readText: async () => text}, writable: true, configurable: true});
  await fireEvent.click(screen.getByText("Paste from Clipboard"));
  await waitFor(() => expect(button("Check").disabled).toBe(!text));
}

const answers = (chosen: number) =>
  ["Leave the object out", "Leave those fields out", "Take them over"].map((label, choice) => ({choice, label, then: `then ${choice}`, chosen: choice === chosen}));
const web: DraftItem = {id: 1, title: "Deployment shop/web", says: "is left out", sign: "!", tone: "warn", line: 3, asked: true, answers: answers(0)};
const cm: DraftItem = {id: 0, title: "ConfigMap shop/cm", says: "would be created", sign: "+", tone: "ok", line: 1};
const asking: DraftPage = {stage: "asking", title: "Apply 1 object to prod?", summary: "1 new, 1 left out", send: "Apply 1 object"};

let seq = 0;
function says(message: object) {
  Socket.last.say({seq: ++seq, ...message});
  flushSync();
}

async function checked(page: DraftPage = asking, items = [web, cm]) {
  render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
  await tick();
  await paste(YAML);
  await fireEvent.click(button("Check"));
  await settle();
  says({page, order: items.map((i) => i.id), items});
}

describe("ApplyManifestDialog", () => {
  beforeEach(() => {
    vi.stubGlobal("WebSocket", Socket);
    Socket.all = [];
    seq = 0;
    clusterStore.contexts = listed;
    clusterStore.activeContext = "test-ctx";
    clusterStore.selectedNamespaces = {"test-ctx": ["shop"], "twin-ctx": ["bank"]};
  });
  afterEach(() => vi.unstubAllGlobals());

  it("checks a text by Ctrl+Enter or the button, once, and says where objects without a namespace go", async () => {
    render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
    await tick();
    expect(title()).toBeTruthy();
    expect(button("Check").disabled).toBe(true);
    expect(button(/^Apply/)).toBeNull();
    expect(screen.getByText("shop")).toBeTruthy();
    await paste(YAML);
    fireShortcutAction("confirmDialog");
    fireShortcutAction("confirmDialog");
    await settle();
    expect(Socket.all).toHaveLength(1);
    expect(Socket.last.url).toMatch(/\/ws\/manifest$/);
    expect(Socket.last.sent).toEqual([{context: "test-ctx", namespace: "shop", text: YAML, create: false}]);
  });

  it("takes the namespace that is chosen in its own cluster, or else the one of its context, or default", async () => {
    clusterStore.activeContext = "twin-ctx";
    render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
    expect(screen.getByText("shop")).toBeTruthy();
    clusterStore.selectedNamespaces = {"test-ctx": ["shop", "bank"]};
    flushSync();
    expect(screen.getByText("default")).toBeTruthy();
    clusterStore.selectedNamespaces = {};
    flushSync();
    expect(screen.getByText("default")).toBeTruthy();
    clusterStore.contexts = listed.map((c) => ({...c, namespace: "of-the-context"}));
    flushSync();
    expect(screen.getByText("of-the-context")).toBeTruthy();
  });

  it("refuses once its cluster left the list, by button and by Ctrl+Enter", async () => {
    render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
    await paste(YAML);
    clusterStore.contexts = listed.filter((c) => c.id !== "test-ctx");
    flushSync();
    expect(screen.getByText("This cluster is no longer listed")).toBeTruthy();
    expect(button("Check").disabled).toBe(true);
    fireShortcutAction("confirmDialog");
    await settle();
    expect(Socket.all).toHaveLength(0);
  });

  it("shows what would change, and sends what the last message showed", async () => {
    await checked();
    const list = screen.getByRole("listbox", {name: "Objects"});
    expect(within(list).getAllByRole("option").map((o) => o.textContent?.replace(/\s+/g, " ").trim())).toEqual(["! Deployment shop/web is left out", "+ ConfigMap shop/cm would be created"]);
    // The one with a question is at hand.
    expect(within(list).getByRole("option", {selected: true}).textContent).toContain("Deployment");
    says({shown: {id: 1, fields: [{field: "spec.replicas", manager: "autoscaler", from: "5", to: "2"}, {field: "data.password", manager: "vault", why: "They differ. The values are not shown."}]}});
    const table = screen.getByRole("table", {name: "Fields of Deployment shop/web that others manage"});
    expect(within(table).getAllByRole("cell").map((c) => c.textContent?.trim())).toEqual(["autoscaler", "5", "2", "vault", "They differ. The values are not shown."]);

    await fireEvent.keyDown(list, {key: "ArrowDown"});
    expect(Socket.last.sent.at(-1)).toEqual({type: "show", id: 0});
    says({shown: {id: 0, diff: "+ kind: ConfigMap\n@ 3 lines that stay the same\n- old: x"}});
    expect(screen.getByLabelText("Changes of ConfigMap shop/cm").textContent).toContain("+ kind: ConfigMap");
    fireShortcutAction("confirmDialog");
    await settle();
    expect([Socket.all.length, said()]).toEqual([1, []]);

    await fireEvent.click(button("Apply 1 object"));
    expect(said()).toEqual([{type: "send", seq: 3}]);
    says({page: {...asking, stage: "sending", title: "Apply 2 objects: on the way", send: undefined}});
    await fireEvent.click(button("Stop"));
    expect(said().at(-1)).toEqual({type: "stop"});
  });

  it("asks for the values of one Secret, and hides them again, also when the connection breaks", async () => {
    const secret: DraftItem = {id: 2, title: "Secret shop/s", says: "would be changed", sign: "~", tone: "info", line: 5};
    await checked(asking, [secret, cm]);
    const hidden = {id: 2, diff: "-   a: (hidden)\n+   a: (hidden, changed)", values: {says: "The values of this Secret are hidden."}};
    const shown = {id: 2, diff: "-   a: b2xk\n+   a: bmV3", values: {shown: true, says: "The values of this Secret are shown."}};
    says({shown: hidden});
    expect(screen.getByText("The values of this Secret are hidden.")).toBeTruthy();
    await fireEvent.click(button("Reveal values of Secret shop/s"));
    expect(said()).toEqual([{type: "values", id: 2, on: true}]);
    says({shown});
    expect(screen.getByLabelText("Changes of Secret shop/s").textContent).toContain("bmV3");
    await fireEvent.click(button("Hide values of Secret shop/s"));
    expect(said().at(-1)).toEqual({type: "values", id: 2, on: false});
    says({shown: hidden});
    expect(document.body.textContent).not.toContain("bmV3");
    says({shown: {id: 2, diff: "+ kind: ConfigMap"}});
    expect(button(/ values of /)).toBeNull();

    says({shown});
    await fireEvent.click(button("Apply 1 object"));
    Socket.last.drop();
    flushSync();
    expect(screen.getByRole("alert").textContent).toContain("it is not known what became of the rest");
    expect(document.body.textContent).not.toContain("bmV3");
  });

  it("answers for one object, or for all that are asked about", async () => {
    const other = {...web, id: 2, title: "Deployment shop/api", says: "is left out too"};
    await checked(asking, [web, other, cm]);
    says({all: answers(0)});
    await fireEvent.click(within(screen.getByRole("group", {name: "Deployment shop/web"})).getByRole("button", {name: "Take them over"}));
    await fireEvent.click(within(screen.getByRole("group", {name: "All 2 objects"})).getByRole("button", {name: "Leave those fields out"}));
    expect(said()).toEqual([{type: "choose", choice: 2, ids: [1]}, {type: "choose", choice: 1, ids: [1, 2]}]);
    says({items: [{...web, says: "would be changed", answers: answers(2)}], all: null});
    expect(within(screen.getByRole("group", {name: "Deployment shop/web"})).getByRole("button", {pressed: true}).textContent).toBe("Take them over");
    expect(screen.queryByRole("group", {name: "All 2 objects"})).toBeNull();
  });

  it("sends nothing until the last choice is in what it shows", async () => {
    await checked();
    const send = () => button("Apply 1 object");
    const choose = (name: string) => fireEvent.click(within(screen.getByRole("group", {name: "Deployment shop/web"})).getByRole("button", {name}));
    await choose("Take them over");
    await choose("Leave those fields out");
    expect([send().disabled, send().title]).toEqual([true, "What you chose is on its way to klados"]);
    says({choices: 1, items: [{...web, says: "would be changed", answers: answers(2)}]});
    expect(send().disabled).toBe(true);
    says({choices: 2, page: {...asking, off: "the cluster is still asked about 1 object"}, items: [{...web, says: "waiting", answers: answers(1)}]});
    expect([send().disabled, send().title]).toEqual([true, "the cluster is still asked about 1 object"]);
    says({choices: 2, page: asking, items: [{...web, says: "would be changed", answers: answers(1)}]});
    await fireEvent.click(send());
    expect(said().at(-1)).toEqual({type: "send", seq: 4});
  });

  it("says why nothing can be sent", async () => {
    await checked({...asking, off: "cluster prod is read-only in your settings", why: "Nothing can be sent: cluster prod is read-only in your settings."});
    expect(button("Apply 1 object").disabled).toBe(true);
    expect(screen.getByText("Nothing can be sent: cluster prod is read-only in your settings.")).toBeTruthy();
  });

  it("goes back to the text with what is wrong with it", async () => {
    await checked({stage: "writing", title: "", summary: "", trouble: "This cannot be read: line 3: no"}, []);
    await waitFor(() => expect(screen.getByRole("alert").textContent).toBe("This cannot be read: line 3: no"));
    expect(button("Check").disabled).toBe(false);
    await fireEvent.click(button("Check"));
    await settle();
    expect([Socket.all.length, screen.queryByRole("alert")]).toEqual([2, null]);
    expect(Socket.last.sent[0].text).toBe(YAML);
  });

  it("tells a connection that broke before anything was sent from one that broke after it", async () => {
    await checked();
    Socket.last.drop();
    await waitFor(() => expect(screen.getByRole("alert").textContent).toBe("The connection to klados broke. Nothing was sent."));
    await fireEvent.click(button("Check"));
    await settle();
    says({page: asking, order: [0], items: [cm]});
    await fireEvent.click(button("Apply 1 object"));
    Socket.last.drop();
    flushSync();
    expect(screen.getByRole("alert").textContent).toContain("it is not known what became of the rest");
    expect(button(/^Apply/)).toBeNull();
    await fireEvent.click(button("Back to the text"));
    expect(button("Check").disabled).toBe(false);
  });

  it("asks before it is closed, and not once all of it was applied", async () => {
    const ask = vi.spyOn(window, "confirm").mockReturnValue(false);
    await checked();
    await fireEvent.click(button("Cancel"));
    await settle();
    expect([ask.mock.calls.length, !!title(), closes()]).toEqual([1, true, false]);

    await fireEvent.click(button("Apply 1 object"));
    says({page: {...asking, stage: "sending"}});
    await fireEvent.keyDown(document.activeElement ?? document.body, {key: "Escape"});
    await waitFor(() => expect(ask.mock.lastCall?.[0]).toContain("Objects are on their way to prod · a.yaml."));
    expect(title()).toBeTruthy();

    says({page: {stage: "done", title: "Applied in prod", summary: "2 created", complete: true}});
    expect(closes()).toBe(true);
    ask.mockClear();
    await fireEvent.click(button("Close"));
    await waitFor(() => expect(title()).toBeNull());
    expect(ask).not.toHaveBeenCalled();
    ask.mockRestore();
  });

  it("asks still where something was refused, though it came from a file", async () => {
    const ask = vi.spyOn(window, "confirm").mockReturnValue(true);
    await checked({stage: "done", title: "Not all of it was done in prod", summary: "1 created, 1 failed"});
    await fireEvent.click(button("Close"));
    await waitFor(() => expect(title()).toBeNull());
    expect(ask).toHaveBeenCalledOnce();
    expect(Socket.last.readyState).toBe(3);
    ask.mockRestore();
  });

  it("marks what the server finds wrong with the text, after a pause in the typing", async () => {
    render(ApplyManifestDialog, {props: {open: true, ctxName: "test-ctx"}});
    await tick();
    expect(Socket.all).toHaveLength(0);
    await paste("a: 1\n");
    await paste(YAML);
    await waitFor(() => expect(Socket.last?.sent).toHaveLength(2), {timeout: 3000});
    expect(Socket.all).toHaveLength(1);
    const [asked, first] = Socket.last.sent;
    expect(asked).toEqual({of: "objects", context: "test-ctx", namespace: "shop", create: false});
    expect(first).toMatchObject({type: "lint", text: YAML});

    const marked = () => [...document.querySelectorAll(".cm-lintRange-error")].map((e) => e.textContent);
    Socket.last.say({seq: Number(first.seq) - 1, marks: [{line: 1, from: 0, to: 4, text: "of the text before"}]});
    Socket.last.say({seq: first.seq});
    await settle();
    expect(marked()).toEqual([]);
    // It knows more of the cluster now.
    Socket.last.say({seq: first.seq, marks: [{line: 3, from: 0, to: 16, text: "the cluster has no Deployment"}]});
    await waitFor(() => expect(marked()).toEqual(["kind: Deployment"]), {timeout: 3000});
    expect(Socket.last.sent.filter((m) => m.type === "lint")).toHaveLength(1);

    const checks = Socket.last;
    await fireEvent.click(button("Check"));
    await settle();
    expect([Socket.all.length, checks.readyState, Socket.last.sent[0].text]).toEqual([2, 3, YAML]);
  });
});
