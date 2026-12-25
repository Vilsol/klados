import {describe, it, expect, beforeEach, afterEach, vi} from "vitest";
import {fireEvent, render, screen, waitFor, cleanup} from "@testing-library/svelte";
import {tick} from "svelte";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  CreateResource: vi.fn().mockResolvedValue({}),
  TryCreateResource: vi.fn(),
  GetTemplates: vi
    .fn()
    .mockResolvedValue([
      {gvr: "core.v1.pods", name: "Basic Pod", description: "A basic pod", content: "apiVersion: v1\nkind: Pod\n", source: "builtin"},
    ]),
  GetAllTemplateGVRs: vi.fn().mockResolvedValue(["core.v1.pods", "apps.v1.deployments"]),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/schemaservice.js", () => ({
  GetSchema: vi.fn().mockResolvedValue({}),
}));

vi.mock("codemirror-json-schema/yaml", () => ({yamlSchemaLinter: () => () => [], yamlSchemaHover: () => () => null}));

vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {push: vi.fn()},
}));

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

import {Code, ConnectError} from "@connectrpc/connect";
import {stateExtensions} from "codemirror-json-schema";
import {GetSchema} from "$api/github.com/Vilsol/klados/internal/services/schemaservice.js";
import {EditorView} from "@codemirror/view";
import "$lib/utils/leave-guard";
import {CreateResource, GetTemplates, TryCreateResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import CreateResourceDialog from "$lib/components/CreateResourceDialog.svelte";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";
import {slotRegistry} from "$lib/plugins/slots.svelte";

const listed = [
  {id: "test-ctx", name: "prod", displayName: "prod · a.yaml"},
  {id: "twin-ctx", name: "prod", displayName: "prod · b.yaml"},
] as unknown as KubeContext[];
clusterStore.contexts = listed;

/** Whether the page would close without a question. */
const closes = () => window.dispatchEvent(new Event("beforeunload", {cancelable: true}));

describe("CreateResourceDialog", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.runAllTimers();
    cleanup();
    vi.useRealTimers();
  });

  it("renders Resource Type and Template labels when open", async () => {
    render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx"}});
    await tick();
    await waitFor(() => {
      expect(screen.getByText("Resource Type")).toBeTruthy();
    });
  });

  it("pre-fills GVR combobox when gvr prop provided", async () => {
    render(CreateResourceDialog, {
      props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"},
    });
    await tick();
    await waitFor(() => {
      // Combobox displays the selected value as visible text in a span overlay
      const matches = document.querySelectorAll("span");
      const found = Array.from(matches).some((el) => el.textContent === "core.v1.pods");
      expect(found).toBe(true);
    });
  });

  it("checks the text by the schema of the kind that is picked, not of one before it", async () => {
    vi.useRealTimers();
    try {
      let answer: (schema: unknown) => void = () => {};
      vi.mocked(GetSchema).mockImplementation(((_ctx: string, gvr: string) =>
        gvr === "core.v1.pods" ? new Promise((r) => (answer = r)) : Promise.resolve({title: "Deployment"})) as never);
      vi.mocked(stateExtensions).mockClear();
      const {rerender} = render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"}});
      await waitFor(() => expect(GetSchema).toHaveBeenCalledWith("test-ctx", "core.v1.pods", ""));
      await rerender({gvr: "apps.v1.deployments"});
      await waitFor(() => expect(stateExtensions).toHaveBeenCalledWith({title: "Deployment"}));
      answer({title: "Pod"});
      await tick();
      await tick();
      expect(stateExtensions).not.toHaveBeenCalledWith({title: "Pod"});
    } finally {
      vi.mocked(GetSchema).mockReset().mockResolvedValue({} as never);
      vi.useFakeTimers();
    }
  });

  it("keeps what was written while the schema and the templates were on their way", async () => {
    vi.useRealTimers();
    try {
      let schema: (schema: unknown) => void = () => {};
      let templates: (list: unknown) => void = () => {};
      vi.mocked(GetSchema).mockReturnValueOnce(new Promise((r) => (schema = r)) as never);
      vi.mocked(GetTemplates).mockReturnValueOnce(new Promise((r) => (templates = r)) as never);
      render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"}});
      const editor = () => EditorView.findFromDOM(document.querySelector(".cm-editor") as HTMLElement);
      await waitFor(() => expect(editor()).toBeTruthy());
      editor()?.dispatch({changes: {from: 0, insert: "kind: Mine"}});
      vi.mocked(stateExtensions).mockClear();
      schema({title: "Pod"});
      await waitFor(() => expect(stateExtensions).toHaveBeenCalled());
      templates([{gvr: "core.v1.pods", name: "Basic Pod", description: "", content: "kind: Pod", source: "builtin"}]);
      await new Promise((r) => setTimeout(r));
      expect(editor()?.state.doc.toString()).toBe("kind: Mine");
    } finally {
      vi.useFakeTimers();
    }
  });

  it("shows Template label when a GVR is selected", async () => {
    render(CreateResourceDialog, {
      props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"},
    });
    await tick();
    await waitFor(() => {
      expect(screen.getByText("Template")).toBeTruthy();
    });
  });

  it("asks before it drops what was written, and creates nothing on a read-only cluster", async () => {
    vi.useRealTimers();
    const ask = vi.spyOn(window, "confirm").mockReturnValue(false);
    clusterStore.isReadOnly = true;
    try {
      render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"}});
      const el = () => document.querySelector(".cm-editor") as HTMLElement;
      await waitFor(() => expect(el()).toBeTruthy());
      const button = (text: string) => screen.getAllByRole("button").find((b) => b.textContent?.trim() === text) as HTMLButtonElement;
      expect([button("Create").disabled, button("Check").disabled]).toEqual([true, false]);
      expect(screen.getByText("Read-only: nothing is created")).toBeTruthy();

      expect(closes()).toBe(true);
      EditorView.findFromDOM(el())?.dispatch({changes: {from: 0, insert: "kind: Mine"}});
      expect(closes()).toBe(false);
      const taken = new KeyboardEvent("keydown", {key: "Escape", bubbles: true, cancelable: true});
      const complete = (e: Event) => e.preventDefault();
      const content = document.querySelector(".cm-content") as HTMLElement;
      content.addEventListener("keydown", complete);
      content.dispatchEvent(taken);
      content.removeEventListener("keydown", complete);
      expect(ask).not.toHaveBeenCalled();
      content.dispatchEvent(new KeyboardEvent("keydown", {key: "Escape", bubbles: true, cancelable: true}));
      await waitFor(() => expect(ask).toHaveBeenCalledOnce());
      expect(screen.getByRole("heading", {name: /^Create Resource/})).toBeTruthy();
      ask.mockReturnValue(true);
      await fireEvent.click(button("Cancel"));
      await waitFor(() => expect(screen.queryByRole("heading", {name: /^Create Resource/})).toBeNull());
      expect(closes()).toBe(true);
    } finally {
      clusterStore.isReadOnly = false;
      ask.mockRestore();
      vi.useFakeTimers();
    }
  });

  it("says of what was not tried that it can be created", async () => {
    vi.mocked(TryCreateResource).mockRejectedValue(new ConnectError("not tried: who knows", Code.FailedPrecondition));
    render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"}});
    await tick();
    const check = () => screen.getAllByRole("button").find((b) => b.textContent?.trim() === "Check") as HTMLButtonElement;
    await waitFor(() => expect(check().disabled).toBe(false));
    check().click();
    await waitFor(() => expect(screen.getByText("It was not tried: who knows. You can create it all the same.")).toBeTruthy());
  });

  it("creates what stood there at the click, not what a plugin's form makes of it after that", async () => {
    slotRegistry.templates = [
      {key: "p/note", plugin: "p", slot: "createForm", id: "note", gvr: "core.v1.pods", label: "Note", order: 0, depends: false},
    ];
    try {
      render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"}});
      await tick();
      screen.getByRole("button", {name: /^Note/}).click();
      await tick();
      const draft = (image: string) => ({gvr: "core.v1.pods", rev: 1, yaml: `apiVersion: v1\nkind: Pod\nmetadata:\n  name: a\nspec:\n  image: ${image}\n`});
      let answer = () => {};
      const state = {attempt: () => [], answer: () => new Promise<boolean>((done) => (answer = () => done(true))), errors: [], fields: []};
      made.props?.onform({state, complain: vi.fn()});
      made.props?.ondraft(draft("good"));
      await tick();
      const create = screen.getByRole("button", {name: "Create"});
      create.click();
      made.props?.ondraft(draft("evil"));
      answer();
      await vi.waitFor(() => expect(notificationStore.push).toHaveBeenCalledWith(expect.stringContaining("Look at it"), "warning"));
      expect(CreateResource).not.toHaveBeenCalled();

      create.click();
      answer();
      await vi.waitFor(() => expect(CreateResource).toHaveBeenCalledWith("test-ctx", "core.v1.pods", "default", expect.objectContaining({spec: {image: "evil"}})));
    } finally {
      slotRegistry.templates = [];
    }
  });

  it("adds no line to the text when Ctrl+Enter creates it", async () => {
    render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"}});
    await waitFor(() => expect(document.querySelector(".cm-content")).toBeTruthy());
    const editor = EditorView.findFromDOM(document.querySelector(".cm-editor") as HTMLElement) as EditorView;
    editor.dispatch({changes: {from: 0, to: editor.state.doc.length, insert: "kind: Mine"}});
    const press = new KeyboardEvent("keydown", {key: "Enter", ctrlKey: true, bubbles: true, cancelable: true});
    editor.contentDOM.dispatchEvent(press);
    expect(press.defaultPrevented).toBe(true);
    expect(editor.state.doc.toString()).toBe("kind: Mine");
  });

  it("names the cluster it creates in, and refuses once that cluster left the list", async () => {
    render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"}});
    await tick();
    expect(screen.getByRole("heading", {name: /^Create Resource in prod · a\.yaml/})).toBeTruthy();
    const create = () => screen.getAllByRole("button").find((b) => b.textContent?.trim() === "Create") as HTMLButtonElement;
    expect(create().disabled).toBe(false);
    clusterStore.contexts = listed.filter((c) => c.id !== "test-ctx");
    await tick();
    expect(screen.getByText("This cluster is no longer listed")).toBeTruthy();
    expect(create().disabled).toBe(true);
    clusterStore.contexts = listed;
  });

  it("begins in the namespace that is chosen, or else in the context's own", async () => {
    vi.mocked(GetTemplates).mockResolvedValue([{gvr: "core.v1.pods", name: "Basic Pod", description: "", content: "kind: Pod\nmetadata:\n  name: x\n", source: "builtin"}] as never);
    const text = () => (EditorView.findFromDOM(document.querySelector(".cm-editor") as HTMLElement) as EditorView).state.doc.toString();
    clusterStore.contexts = [{...listed[0], namespace: "shop"}] as unknown as KubeContext[];
    try {
      const {unmount} = render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"}});
      await waitFor(() => expect(text()).toContain("namespace: shop\n"));
      unmount();
      clusterStore.selectedNamespaces = {"test-ctx": ["billing"]};
      render(CreateResourceDialog, {props: {open: true, ctxName: "test-ctx", gvr: "core.v1.pods"}});
      await waitFor(() => expect(text()).toContain("namespace: billing\n"));
    } finally {
      clusterStore.selectedNamespaces = {};
      clusterStore.contexts = listed;
    }
  });
});
