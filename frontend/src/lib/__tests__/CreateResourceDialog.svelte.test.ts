import {describe, it, expect, beforeEach, afterEach, vi} from "vitest";
import {fireEvent, render, screen, waitFor, within} from "@testing-library/svelte";
import {flushSync, tick} from "svelte";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  GetTemplates: vi.fn(),
  GetAllTemplateGVRs: vi.fn().mockResolvedValue(["core.v1.pods", "apps.v1.deployments"]),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/schemaservice.js", () => ({
  GetSchema: vi.fn().mockResolvedValue({}),
}));

vi.mock("codemirror-json-schema/yaml", () => ({yamlSchemaLinter: () => () => [], yamlSchemaHover: () => () => null}));

vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {push: vi.fn()},
}));

vi.mock("svelte-spa-router", () => ({push: vi.fn()}));

// The form of a plugin, driven by the test.
const made = vi.hoisted(() => ({props: undefined as undefined | {ondraft: (d: unknown) => void; onform: (f: unknown) => void}}));
vi.mock("$lib/plugins/panels/renderer.svelte", () => ({
  renderer: {
    use: () => ({
      CreatePanel: (_anchor: unknown, props: typeof made.props) => {
        made.props = props;
      },
    }),
  },
}));

import {stateExtensions} from "codemirror-json-schema";
import {push} from "svelte-spa-router";
import {GetSchema} from "$api/github.com/Vilsol/klados/internal/services/schemaservice.js";
import {EditorView} from "@codemirror/view";
import {undo} from "@codemirror/commands";
import "$lib/utils/leave-guard";
import {GetTemplates} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import CreateResourceDialog from "$lib/components/CreateResourceDialog.svelte";
import {LogsSocket as Socket} from "$lib/logs/__tests__/socket";
import type {DraftPage} from "$lib/manifest/draft.svelte";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";
import {preferencesStore} from "$lib/stores/preferences.svelte";
import {fireShortcutAction} from "$lib/stores/shortcutActions";
import {slotRegistry} from "$lib/plugins/slots.svelte";

const listed = [
  {id: "test-ctx", name: "prod", displayName: "prod · a.yaml"},
  {id: "twin-ctx", name: "prod", displayName: "prod · b.yaml"},
] as unknown as KubeContext[];

const template = (name: string, content: string, gvr = "core.v1.pods") => ({
  gvr,
  name,
  description: `About ${name}`,
  content,
  source: "builtin",
});
const POD = "apiVersion: v1\nkind: Pod\n";

/** Whether the page would close without a question. */
const closes = () => window.dispatchEvent(new Event("beforeunload", {cancelable: true}));
const settle = () => new Promise((resolve) => setTimeout(resolve, 50));
const button = (name: string | RegExp) => screen.queryByRole("button", {name}) as HTMLButtonElement;
const title = () => screen.queryByRole("heading", {name: /^Create Resource in prod · a\.yaml/});
const editor = () => EditorView.findFromDOM(document.querySelector(".cm-editor") as HTMLElement) as EditorView;
const text = () => editor().state.doc.toString();
const write = (all: string) => {
  editor().dispatch({changes: {from: 0, to: editor().state.doc.length, insert: all}});
  flushSync();
};

async function opened(gvr = "core.v1.pods", first = POD) {
  const rendered = render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr}});
  await waitFor(() => expect(text()).toBe(first));
  return rendered;
}

let seq = 0;
function says(message: object) {
  Socket.last.say({seq: ++seq, ...message});
  flushSync();
}
const asking: DraftPage = {stage: "asking", title: "Create 1 object in prod?", summary: "1 new", send: "Create 1 object"};
const item = {id: 0, title: "Pod shop/web", says: "would be created", sign: "+", tone: "ok", line: 1};

async function checked() {
  await fireEvent.click(button("Check"));
  await settle();
  says({page: asking, order: [0], items: [item]});
}

const note = {
  key: "p/note",
  plugin: "p",
  slot: "createForm" as const,
  id: "note",
  gvr: "core.v1.pods",
  label: "Note",
  order: 0,
  depends: false,
};
const drafted = (image: string, over: object = {}) => ({
  gvr: "core.v1.pods",
  rev: 1,
  yaml: `${POD}metadata:\n  name: a\nspec:\n  image: ${image}\n`,
  ...over,
});

describe("CreateResourceDialog", () => {
  beforeEach(() => {
    vi.stubGlobal("WebSocket", Socket);
    Socket.all = [];
    seq = 0;
    clusterStore.contexts = listed;
    clusterStore.activeContext = preferencesStore.forContext = "test-ctx";
    clusterStore.selectedNamespaces = {"test-ctx": ["shop"]};
    vi.mocked(GetTemplates)
      .mockReset()
      .mockResolvedValue([template("Basic Pod", POD), template("Worker Pod", "kind: Worker\n")] as never);
    vi.mocked(push).mockClear();
    vi.mocked(notificationStore.push).mockClear();
  });
  afterEach(() => {
    preferencesStore.forContext = null;
    slotRegistry.templates = [];
    vi.unstubAllGlobals();
  });

  it("begins with the first template of the kind it was opened for, and says what that is", async () => {
    await opened();
    expect(Array.from(document.querySelectorAll("span")).some((el) => el.textContent === "core.v1.pods")).toBe(true);
    expect(GetTemplates).toHaveBeenCalledWith("test-ctx", "core.v1.pods", "shop");
    expect(screen.getByText("About Basic Pod")).toBeTruthy();
    expect(closes()).toBe(true);
  });

  it("asks for a kind where it was opened without one", async () => {
    render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx"}});
    await waitFor(() => expect(screen.getByText("Resource Type")).toBeTruthy());
    expect([GetTemplates, GetSchema].map((f) => vi.mocked(f).mock.calls.some(([, kind]) => !kind))).toEqual([false, false]);
    expect(screen.queryByText("Template")).toBeNull();
    expect(button("Check").disabled).toBe(true);
  });

  it("says that there is no template", async () => {
    vi.mocked(GetTemplates).mockRejectedValue(new Error("no answer"));
    render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"}});
    await waitFor(() => expect(screen.getByText("There is no template: no answer")).toBeTruthy());
  });

  it("checks the text by the schema of the kind that is picked, not of one before it", async () => {
    let answer: (schema: unknown) => void = () => {};
    vi.mocked(GetSchema).mockImplementation(((_ctx: string, gvr: string) =>
      gvr === "core.v1.pods" ? new Promise((r) => (answer = r)) : Promise.resolve({title: "Deployment"})) as never);
    vi.mocked(stateExtensions).mockClear();
    try {
      const {rerender} = await opened();
      await rerender({gvr: "apps.v1.deployments"});
      await waitFor(() => expect(stateExtensions).toHaveBeenCalledWith({title: "Deployment"}));
      answer({title: "Pod"});
      await settle();
      expect(stateExtensions).not.toHaveBeenCalledWith({title: "Pod"});
    } finally {
      vi.mocked(GetSchema)
        .mockReset()
        .mockResolvedValue({} as never);
    }
  });

  it("keeps what was written while the schema and the templates were on their way, and what can be undone", async () => {
    let schema: (schema: unknown) => void = () => {};
    let templates: (list: unknown) => void = () => {};
    vi.mocked(GetSchema).mockReturnValueOnce(new Promise((r) => (schema = r)) as never);
    vi.mocked(GetTemplates).mockReturnValueOnce(new Promise((r) => (templates = r)) as never);
    render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"}});
    await waitFor(() => expect(editor()).toBeTruthy());
    write("kind: Mine");
    vi.mocked(stateExtensions).mockClear();
    schema({title: "Pod"});
    await waitFor(() => expect(stateExtensions).toHaveBeenCalled());
    templates([template("Basic Pod", POD)]);
    await settle();
    expect(text()).toBe("kind: Mine");
    undo(editor());
    expect(text()).toBe("");
  });

  it("begins in the namespace that is chosen, or else in the context's own", async () => {
    clusterStore.contexts = [{...listed[0], namespace: "billing"}] as unknown as KubeContext[];
    clusterStore.selectedNamespaces = {};
    await opened();
    expect(GetTemplates).toHaveBeenLastCalledWith("test-ctx", "core.v1.pods", "billing");
    await fireEvent.click(button("Check"));
    await settle();
    expect(Socket.last.sent).toEqual([{context: "test-ctx", namespace: "billing", text: POD, create: true}]);
  });

  it("checks by Ctrl+Enter, creates what was shown once the user says so, and goes to the object", async () => {
    await opened();
    write(`${POD}# mine`);
    const press = new KeyboardEvent("keydown", {key: "Enter", ctrlKey: true, bubbles: true, cancelable: true});
    editor().contentDOM.dispatchEvent(press);
    expect([press.defaultPrevented, text()]).toEqual([true, `${POD}# mine`]);
    fireShortcutAction("confirmDialog");
    fireShortcutAction("confirmDialog");
    await settle();
    expect(Socket.all).toHaveLength(1);
    expect(Socket.last.url).toMatch(/\/ws\/manifest$/);
    says({page: asking, order: [0], items: [item]});
    expect(within(screen.getByRole("listbox", {name: "Objects"})).getByRole("option").textContent).toContain("would be created");
    fireShortcutAction("confirmDialog");
    expect(Socket.last.sent.some((m) => m.type === "send")).toBe(false);
    await fireEvent.click(button("Create 1 object"));
    expect(Socket.last.sent.at(-1)).toEqual({type: "send", seq: 1});
    says({
      page: {stage: "done", title: "Created in prod", summary: "1 created", complete: true},
      made: {gvr: "core.v1.pods", namespace: "shop", name: "web", says: "Created Pod shop/web"},
    });
    await waitFor(() => expect(title()).toBeNull());
    expect(notificationStore.push).toHaveBeenCalledExactlyOnceWith("Created Pod shop/web", "success");
    expect(push).toHaveBeenCalledExactlyOnceWith("/c/test-ctx/core.v1.pods/shop/web");
    expect(closes()).toBe(true);
  });

  it("goes nowhere when the user is at another cluster by now", async () => {
    const said = {
      page: {...asking, stage: "done", complete: true},
      made: {gvr: "core.v1.pods", namespace: "shop", name: "web", says: "Created Pod shop/web"},
    };
    const first = await opened();
    await checked();
    clusterStore.activeContext = "twin-ctx";
    says(said);
    await waitFor(() => expect(title()).toBeNull());
    expect([vi.mocked(notificationStore.push).mock.calls.length, vi.mocked(push).mock.calls.length]).toEqual([1, 0]);
    first.unmount();
  });

  it("shows what was refused, and goes back to the text at its line", async () => {
    await opened();
    write("a: 1\n---\nkind: Pod\n");
    await fireEvent.click(button("Check"));
    await settle();
    says({
      page: {...asking, title: "None of it can be sent to prod", send: "Create", off: "there is nothing that can be sent"},
      order: [0],
      items: [{...item, says: 'is left out: pods "web" already exists', sign: "×", tone: "bad", line: 3}],
    });
    expect(screen.getByRole("option").textContent).toContain("already exists");
    expect(button("Create").disabled).toBe(true);
    await fireEvent.click(button("Back to the text"));
    expect(text()).toBe("a: 1\n---\nkind: Pod\n");
    expect(editor().state.doc.lineAt(editor().state.selection.main.head).number).toBe(3);
  });

  it("asks before it drops what was written, and says that nothing is created on a read-only cluster", async () => {
    const ask = vi.spyOn(window, "confirm").mockReturnValue(false);
    clusterStore.isReadOnly = true;
    try {
      await opened();
      expect([button("Create"), button("Check").disabled]).toEqual([null, false]);
      expect(screen.getByText("Read-only: it can be checked, and nothing is created")).toBeTruthy();

      expect(closes()).toBe(true);
      write("kind: Mine");
      expect(closes()).toBe(false);
      const content = document.querySelector(".cm-content") as HTMLElement;
      const complete = (e: Event) => e.preventDefault();
      content.addEventListener("keydown", complete);
      content.dispatchEvent(new KeyboardEvent("keydown", {key: "Escape", bubbles: true, cancelable: true}));
      content.removeEventListener("keydown", complete);
      expect(ask).not.toHaveBeenCalled();
      content.dispatchEvent(new KeyboardEvent("keydown", {key: "Escape", bubbles: true, cancelable: true}));
      await waitFor(() => expect(ask).toHaveBeenCalledOnce());
      expect(title()).toBeTruthy();
      ask.mockReturnValue(true);
      await fireEvent.click(button("Cancel"));
      await waitFor(() => expect(title()).toBeNull());
      expect(closes()).toBe(true);
    } finally {
      clusterStore.isReadOnly = false;
      ask.mockRestore();
    }
  });

  it("follows a plugin's form, and creates what was shown, not what the form makes of it after that", async () => {
    slotRegistry.templates = [note];
    await opened();
    await fireEvent.click(button(/^Note/));
    let answer = () => {};
    const state = {attempt: () => [], answer: () => new Promise<boolean>((done) => (answer = () => done(true))), errors: [], fields: []};
    made.props?.onform({state, complain: vi.fn()});
    made.props?.ondraft(drafted("good"));
    await tick();
    expect(text()).toContain("image: good");
    expect(editor().state.readOnly).toBe(true);
    await fireEvent.click(button("Check"));
    await fireEvent.click(button("Check"));
    expect(Socket.all).toHaveLength(0);
    answer();
    await waitFor(() => expect(Socket.all).toHaveLength(1));
    await settle();
    expect(Socket.last.sent[0].text).toContain("image: good");
    says({page: asking, order: [0], items: [item]});
    made.props?.ondraft(drafted("evil"));
    await tick();
    await fireEvent.click(button("Create 1 object"));
    expect(Socket.last.sent.at(-1)).toEqual({type: "send", seq: 1});
    expect(Socket.last.sent.filter((m) => JSON.stringify(m).includes("evil"))).toEqual([]);
  });

  it("does not check a form with a mistake, and leaves what only the server can make to it", async () => {
    slotRegistry.templates = [note];
    await opened();
    await fireEvent.click(button(/^Note/));
    const complain = vi.fn();
    const submit = vi.fn().mockResolvedValue(true);
    const state = {attempt: () => [{}], answer: async () => true, errors: ["no name"], fields: []};
    made.props?.onform({state, complain, submit});
    made.props?.ondraft(drafted("•••", {masked: true}));
    await tick();
    expect([button("Check"), button("YAML").disabled]).toEqual([null, true]);
    clusterStore.isReadOnly = true;
    flushSync();
    expect(button("Create").disabled).toBe(true);
    expect(screen.getByText("Read-only: nothing is created")).toBeTruthy();
    clusterStore.isReadOnly = false;
    flushSync();
    await fireEvent.click(button("Create"));
    await waitFor(() => expect(complain).toHaveBeenCalledOnce());
    expect(submit).not.toHaveBeenCalled();
    state.errors = [];
    await fireEvent.click(button("Create"));
    await waitFor(() => expect(title()).toBeNull());
    expect([submit.mock.calls.length, Socket.all.length]).toEqual([1, 0]);
  });

  it("asks before it drops what was typed into a form, for another form or kind", async () => {
    slotRegistry.templates = [note, {...note, key: "p/other", id: "other", label: "Other"}];
    await opened();
    await fireEvent.click(button(/^Note/));
    made.props?.onform({state: {unsaved: true, attempt: () => [], answer: async () => true, errors: [], fields: []}});
    made.props?.ondraft(drafted("mine"));
    await tick();
    const ask = vi.spyOn(window, "confirm").mockReturnValue(false);
    try {
      await fireEvent.click(button(/^Other/));
      expect(ask).toHaveBeenCalledTimes(1);
      expect(button(/^Note/).getAttribute("aria-pressed")).toBe("true");
      const pick = async () => {
        await fireEvent.click(screen.getByRole("combobox", {name: /resource type/}));
        await fireEvent.pointerUp(await screen.findByRole("option", {name: "apps.v1.deployments"}));
        await settle();
      };
      await pick();
      expect(ask).toHaveBeenCalledTimes(2);
      expect(text()).toContain("image: mine");
      expect(button(/^Note/).getAttribute("aria-pressed")).toBe("true");
      ask.mockReturnValue(true);
      await pick();
      expect(ask).toHaveBeenCalledTimes(3);
      expect(button(/^Note/)).toBeNull();
    } finally {
      ask.mockRestore();
    }
  });

  it("never sends the marks that stand for what was typed as secret", async () => {
    slotRegistry.templates = [note];
    await opened();
    await fireEvent.click(button(/^Note/));
    const submit = vi.fn().mockResolvedValue(true);
    const answer = async () => {
      made.props?.ondraft(drafted("•••", {masked: true}));
      return true;
    };
    made.props?.onform({state: {attempt: () => [], answer, errors: [], fields: []}, complain: vi.fn(), submit});
    await tick();
    await fireEvent.click(button("Check"));
    await settle();
    expect([Socket.all.length, submit.mock.calls.length]).toEqual([0, 0]);
    expect(button("Create")).toBeTruthy();
  });

  it("names the cluster it creates in, and refuses once that cluster left the list", async () => {
    await opened();
    expect(title()).toBeTruthy();
    expect(button("Check").disabled).toBe(false);
    clusterStore.contexts = listed.filter((c) => c.id !== "test-ctx");
    flushSync();
    expect(screen.getByText("This cluster is no longer listed")).toBeTruthy();
    expect(button("Check").disabled).toBe(true);
    fireShortcutAction("confirmDialog");
    await settle();
    expect(Socket.all).toHaveLength(0);
  });
});
