import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, screen, fireEvent, waitFor, cleanup} from "@testing-library/svelte";
import {EditorView} from "@codemirror/view";
import {parse} from "yaml";
import {Code, ConnectError} from "@connectrpc/connect";
import type {DescriptorDef} from "$lib/registry/index";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  UpdateResource: vi.fn().mockResolvedValue(null),
  GetResource: vi.fn().mockResolvedValue(null),
  GetResourceRaw: vi.fn().mockResolvedValue(null),
  UpdateResourceRaw: vi.fn().mockResolvedValue(null),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/schemaservice.js", () => ({
  GetSchema: vi.fn().mockResolvedValue({}),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/drainservice.js", () => ({
  IsActive: vi.fn().mockResolvedValue(false),
  ListActive: vi.fn().mockResolvedValue([]),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/windowservice.js", () => ({
  OpenPanelWindow: vi.fn().mockResolvedValue(undefined),
  ClosePanelWindow: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("$lib/components/panels/LogsPanel.svelte", () => ({default: vi.fn()}));
vi.mock("$lib/components/panels/TerminalPanel.svelte", () => ({default: vi.fn()}));
vi.mock("$lib/components/panels/AggregateLogsPanel.svelte", () => ({default: vi.fn()}));

import {YAMLEditor} from "@klados/ui";
import {isConflict} from "$lib/transport/errors";
import DrawerYamlHarness from "./DrawerYamlHarness.svelte";
import ResourceDetail from "$lib/components/ResourceDetail.svelte";
import LiveDetailHarness from "./stubs/LiveDetailHarness.svelte";
import BottomPanel from "$lib/components/BottomPanel.svelte";
import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
import {GetResourceRaw, UpdateResourceRaw} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";

function editorView(root: ParentNode = document): EditorView {
  const el = root.querySelector(".cm-editor") as HTMLElement;
  const view = EditorView.findFromDOM(el);
  if (!view) {
    throw new Error("no editor");
  }
  return view;
}

function docText(root?: ParentNode): string {
  return editorView(root).state.doc.toString();
}

function typeInto(find: string, replace: string, root?: ParentNode) {
  const view = editorView(root);
  const from = view.state.doc.toString().indexOf(find);
  expect(from).toBeGreaterThanOrEqual(0);
  view.dispatch({changes: {from, to: from + find.length, insert: replace}});
}

function escape(target: EventTarget = document.body) {
  target.dispatchEvent(new KeyboardEvent("keydown", {key: "Escape", bubbles: true, cancelable: true}));
}

const base = {
  apiVersion: "v1",
  kind: "ConfigMap",
  metadata: {name: "cm", namespace: "default", resourceVersion: "1", managedFields: [{manager: "kubectl"}]},
  data: {key: "old"},
};

function withRV(o: Record<string, unknown>, rv: string, data: Record<string, string>) {
  return {...o, metadata: {...(o.metadata as object), resourceVersion: rv}, data};
}

function renderEditor(props: Record<string, unknown>) {
  return render(YAMLEditor, {
    props: {obj: base, ctxName: "ctx", gvr: "core.v1.configmaps", namespace: "default", name: "cm", ...props},
  });
}

let confirmSpy: ReturnType<typeof vi.fn>;

beforeEach(() => {
  confirmSpy = vi.fn().mockReturnValue(false);
  window.confirm = confirmSpy as unknown as typeof window.confirm;
});

afterEach(() => cleanup());

describe("YAMLEditor saving", () => {
  it("takes no key and no paste while it only shows", async () => {
    render(YAMLEditor, {props: {obj: base, ctxName: "ctx", gvr: "core.v1.configmaps", namespace: "default", name: "cm"}});
    await waitFor(() => expect(docText()).toContain("old"));
    const {contentDOM} = editorView();
    const shown = docText();
    contentDOM.focus();
    contentDOM.dispatchEvent(new KeyboardEvent("keydown", {key: "Enter", bubbles: true, cancelable: true}));
    const clipboardData = {getData: () => "pasted", types: ["text/plain"]};
    contentDOM.dispatchEvent(Object.assign(new Event("paste", {bubbles: true, cancelable: true}), {clipboardData}));
    expect(docText()).toBe(shown);
  });

  it("saves a second time against the object the first save returned", async () => {
    const onSave = vi.fn(async (_c: string, _g: string, _n: string, parsed: Record<string, unknown>) =>
      withRV(parsed, String(onSave.mock.calls.length + 1), parsed.data as Record<string, string>),
    );
    renderEditor({onSave});

    await fireEvent.click(screen.getByText("Edit"));
    typeInto("key: old", "key: first");
    await fireEvent.click(screen.getByText("Save"));
    await waitFor(() => expect(screen.getByText("Edit")).toBeTruthy());

    await fireEvent.click(screen.getByText("Edit"));
    expect(docText()).toContain("key: first");
    typeInto("key: first", "key: second");
    await fireEvent.click(screen.getByText("Save"));

    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(2));
    const second = onSave.mock.calls[1][3] as {metadata: {resourceVersion: string}};
    expect(second.metadata.resourceVersion).toBe("2");
  });

  it("toggling managedFields after a save keeps showing the saved object", async () => {
    const onSave = vi.fn().mockResolvedValue(withRV(base, "2", {key: "saved"}));
    renderEditor({onSave});

    await fireEvent.click(screen.getByText("Edit"));
    typeInto("key: old", "key: saved");
    await fireEvent.click(screen.getByText("Save"));
    await waitFor(() => expect(screen.getByText("Edit")).toBeTruthy());

    await fireEvent.click(screen.getByLabelText("Hide managedFields"));
    await waitFor(() => expect(docText()).toContain("managedFields"));
    expect(docText()).toContain("key: saved");
  });

  const CONFLICT =
    'updating core.v1.configmaps/cm: Operation cannot be fulfilled on configmaps "cm": the object has been modified; please apply your changes to the latest version and try again';

  function conflictThenSaved() {
    return vi
      .fn()
      .mockRejectedValueOnce(new ConnectError(CONFLICT, Code.Aborted))
      .mockImplementation(async (_c: string, _g: string, _n: string, parsed: Record<string, unknown>) => withRV(parsed, "6", parsed.data as Record<string, string>));
  }

  it("a conflict says what changed, Refresh keeps the edits on the latest resourceVersion, and the next save goes against it", async () => {
    const latest = withRV(base, "5", {key: "theirs"});
    const onSave = conflictThenSaved();
    const onGetResource = vi.fn().mockResolvedValue(latest);
    renderEditor({onSave, onGetResource, isConflict});

    await fireEvent.click(screen.getByText("Edit"));
    typeInto("key: old", "key: mine # keep me");
    await fireEvent.click(screen.getByText("Save"));
    await screen.findByText("Refresh");
    expect(screen.getByText(/resourceVersion 1 → 5/).textContent).toContain("Changed: data");

    await fireEvent.click(screen.getByText("Refresh"));
    await waitFor(() => expect((parse(docText()) as {metadata: {resourceVersion: string}}).metadata.resourceVersion).toBe("5"));
    expect(docText()).toContain("key: mine # keep me");

    await fireEvent.click(await screen.findByText("Apply"));
    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(2));
    const [, , , sent, base5] = onSave.mock.calls[1] as [string, string, string, {metadata: {resourceVersion: string}; data: unknown}, typeof latest];
    expect(sent.metadata.resourceVersion).toBe("5");
    expect(sent.data).toEqual({key: "mine"});
    expect(base5).toEqual(latest);
    await waitFor(() => expect(screen.getByText("Edit")).toBeTruthy());
    expect(docText()).toContain("resourceVersion: \"6\"");
  });

  it("a conflict can be discarded: Cancel shows the latest object", async () => {
    const onGetResource = vi.fn().mockResolvedValue(withRV(base, "5", {key: "theirs"}));
    renderEditor({onSave: conflictThenSaved(), onGetResource, isConflict});

    await fireEvent.click(screen.getByText("Edit"));
    typeInto("key: old", "key: mine");
    await fireEvent.click(screen.getByText("Save"));
    await screen.findByText("Refresh");

    await fireEvent.click(screen.getByText("Cancel"));
    await waitFor(() => expect(docText()).toContain("key: theirs"));
    expect(screen.queryByText("Refresh")).toBeNull();
  });

  it("recognises a conflict by its code, not by text: any other failure is a toast", async () => {
    const onNotify = vi.fn();
    const onGetResource = vi.fn();
    const err = new ConnectError('configmaps "cm" is forbidden: 409 Conflict in a webhook message', Code.PermissionDenied);
    renderEditor({onSave: vi.fn().mockRejectedValue(err), onGetResource, onNotify, isConflict});

    await fireEvent.click(screen.getByText("Edit"));
    typeInto("key: old", "key: mine");
    await fireEvent.click(screen.getByText("Save"));

    await waitFor(() => expect(onNotify).toHaveBeenCalledWith(err.message, "error"));
    expect(screen.queryByText("Refresh")).toBeNull();
    expect(onGetResource).not.toHaveBeenCalled();
    expect(docText()).toContain("key: mine");
  });
});

describe("detail drawer Escape and unsaved edits", () => {
  function renderDrawer() {
    const onclose = vi.fn();
    render(DrawerYamlHarness, {props: {item: base, onclose}});
    return onclose;
  }

  it("closes on Escape when nothing is being edited", () => {
    const onclose = renderDrawer();
    escape();
    expect(onclose).toHaveBeenCalledTimes(1);
  });

  it("ignores Escape that another handler already consumed", () => {
    const onclose = renderDrawer();
    escape(screen.getByText("handles keys"));
    expect(onclose).not.toHaveBeenCalled();
  });

  it("ignores Escape typed into a field inside the drawer", () => {
    const onclose = renderDrawer();
    escape(screen.getByLabelText("drawer search"));
    expect(onclose).not.toHaveBeenCalled();
  });

  it("asks before Escape discards unsaved YAML edits", async () => {
    const onclose = renderDrawer();
    await fireEvent.click(screen.getByText("Edit"));
    typeInto("key: old", "key: unsaved");

    escape();
    expect(confirmSpy).toHaveBeenCalledTimes(1);
    expect(onclose).not.toHaveBeenCalled();
    expect(docText()).toContain("key: unsaved");

    confirmSpy.mockReturnValue(true);
    await fireEvent.click(screen.getByLabelText("Close"));
    expect(onclose).toHaveBeenCalledTimes(1);
  });

  it("does not ask when the edit was not changed", async () => {
    const onclose = renderDrawer();
    await fireEvent.click(screen.getByText("Edit"));
    escape();
    expect(confirmSpy).not.toHaveBeenCalled();
    expect(onclose).toHaveBeenCalledTimes(1);
  });
});

describe("hosts guard unsaved YAML edits", () => {
  const descriptor: DescriptorDef = {
    group: "",
    version: "v1",
    resource: "configmaps",
    kind: "ConfigMap",
    gvr: "core.v1.configmaps",
    columns: [],
    overviewFields: [],
    detailPanels: ["yaml", "events"],
    actions: [],
  };

  it("switching away from a dirty YAML tab asks first", async () => {
    vi.mocked(GetResourceRaw).mockResolvedValueOnce(base);
    render(LiveDetailHarness, {
      props: {component: ResourceDetail, childProps: {obj: base, descriptor, ctxName: "ctx", gvr: "core.v1.configmaps", namespace: "default", name: "cm"}},
    });
    await fireEvent.click(await screen.findByText("Edit"));
    typeInto("key: old", "key: unsaved");

    await fireEvent.click(screen.getByText("Events"));

    expect(confirmSpy).toHaveBeenCalledTimes(1);
    expect(docText()).toContain("key: unsaved");
  });

  it("keeps what was typed when the object is deleted and made anew, and saves it to the new one", async () => {
    const [old, anew] = [{...base, metadata: {...base.metadata, uid: "u1"}}, {...base, metadata: {...base.metadata, uid: "u2", resourceVersion: "9"}}];
    vi.mocked(GetResourceRaw).mockResolvedValue(anew).mockResolvedValueOnce(old);
    const props = (obj: object) => ({
      component: ResourceDetail,
      childProps: {obj, descriptor, ctxName: "ctx", gvr: "core.v1.configmaps", namespace: "default", name: "cm"},
    });
    const {rerender} = render(LiveDetailHarness, {props: props(old)});
    await fireEvent.click(await screen.findByText("Edit"));
    typeInto("key: old", "key: unsaved");
    await rerender(props(anew));
    expect(docText()).toContain("key: unsaved");

    vi.mocked(UpdateResourceRaw).mockRejectedValueOnce(new ConnectError("uid", Code.Aborted));
    await fireEvent.click(screen.getByText("Save"));
    await fireEvent.click(await screen.findByText("Refresh"));
    await waitFor(() => expect((parse(docText()) as typeof anew).metadata).toMatchObject({uid: "u2", resourceVersion: "9"}));
    expect(docText()).toContain("key: unsaved");
  });

  it("closing a bottom-panel YAML tab with unsaved edits asks first", async () => {
    vi.mocked(GetResourceRaw).mockResolvedValueOnce(base);
    bottomPanelStore.tabs = [];
    const id = bottomPanelStore.addTab({
      kind: "yaml",
      resourceKind: "ConfigMap",
      resourceName: "cm",
      ctxName: "ctx",
      gvr: "core.v1.configmaps",
      namespace: "default",
      name: "cm",
      obj: base,
    });
    render(BottomPanel);
    await fireEvent.click(await screen.findByText("Edit"));
    typeInto("key: old", "key: unsaved");

    await fireEvent.click(screen.getByLabelText("Close tab"));

    expect(confirmSpy).toHaveBeenCalledTimes(1);
    expect(bottomPanelStore.tabs.some((t) => t.id === id)).toBe(true);
    bottomPanelStore.tabs = [];
  });
});

describe("YAMLEditor place", () => {
  it("goes on where the reader was, with the keyboard in the text, when Edit is pressed", async () => {
    // jsdom lays nothing out: a window of some lines, so that the caret is in view.
    const tall = vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(400);
    renderEditor({});
    const editor = () => EditorView.findFromDOM(document.querySelector(".cm-editor") as HTMLElement) as EditorView;
    const at = editor().state.doc.toString().indexOf("name:");
    editor().dispatch({selection: {anchor: at}});
    const before = editor();
    await fireEvent.click(screen.getByText("Edit"));
    expect(editor()).not.toBe(before);
    expect(editor().state.selection.main.head).toBe(at);
    expect(document.activeElement).toBe(editor().contentDOM);
    tall.mockRestore();
  });
});

describe("YAMLEditor link handling", () => {
  function click(el: Element): MouseEvent {
    const ev = new MouseEvent("click", {bubbles: true, cancelable: true});
    el.dispatchEvent(ev);
    return ev;
  }

  it("leaves links elsewhere in the app alone", () => {
    const onOpenUrl = vi.fn();
    renderEditor({onOpenUrl});
    const link = document.createElement("a");
    link.href = "#/c/ctx/core.v1.pods";
    link.textContent = "Pods";
    document.body.appendChild(link);

    const ev = click(link);

    expect(ev.defaultPrevented).toBe(false);
    expect(onOpenUrl).not.toHaveBeenCalled();
    link.remove();
  });

  it("routes external links in editor tooltips through onOpenUrl", () => {
    const onOpenUrl = vi.fn();
    renderEditor({onOpenUrl});
    const tooltip = document.createElement("div");
    tooltip.className = "cm-tooltip";
    const link = document.createElement("a");
    link.href = "https://kubernetes.io/docs/";
    tooltip.appendChild(link);
    document.body.appendChild(tooltip);

    const ev = click(link);

    expect(ev.defaultPrevented).toBe(true);
    expect(onOpenUrl).toHaveBeenCalledWith("https://kubernetes.io/docs/");
    tooltip.remove();
  });
});
