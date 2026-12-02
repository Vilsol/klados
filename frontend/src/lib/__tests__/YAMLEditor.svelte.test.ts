import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, screen, fireEvent, waitFor, cleanup} from "@testing-library/svelte";
import {EditorView} from "@codemirror/view";
import {parse} from "yaml";
import type {DescriptorDef} from "$lib/registry/index";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  UpdateResource: vi.fn().mockResolvedValue(null),
  GetResource: vi.fn().mockResolvedValue(null),
  GetEvents: vi.fn().mockResolvedValue([]),
  StartWatch: vi.fn().mockResolvedValue(undefined),
  StopWatch: vi.fn().mockResolvedValue(undefined),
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
import DrawerYamlHarness from "./DrawerYamlHarness.svelte";
import ResourceDetail from "$lib/components/ResourceDetail.svelte";
import BottomPanel from "$lib/components/BottomPanel.svelte";
import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
import {experiments} from "$lib/stores/experiments.svelte";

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

  it("Refresh after a conflict keeps the edits and rebases them on the latest resourceVersion", async () => {
    const latest = withRV(base, "5", {key: "theirs"});
    const onSave = vi.fn().mockRejectedValue(new Error("409 Conflict"));
    const onGetResource = vi.fn().mockResolvedValue(latest);
    renderEditor({onSave, onGetResource});

    await fireEvent.click(screen.getByText("Edit"));
    typeInto("key: old", "key: mine # keep me");
    await fireEvent.click(screen.getByText("Save"));
    await screen.findByText("Refresh");

    await fireEvent.click(screen.getByText("Refresh"));

    await waitFor(() => expect((parse(docText()) as {metadata: {resourceVersion: string}}).metadata.resourceVersion).toBe("5"));
    expect(docText()).toContain("key: mine # keep me");
    expect(screen.getByText("Save")).toBeTruthy();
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
    render(ResourceDetail, {
      props: {obj: base, descriptor, ctxName: "ctx", gvr: "core.v1.configmaps", namespace: "default", name: "cm", onrefresh: vi.fn()},
    });
    await fireEvent.click(await screen.findByText("Edit"));
    typeInto("key: old", "key: unsaved");

    await fireEvent.click(screen.getByText("Events"));

    expect(confirmSpy).toHaveBeenCalledTimes(1);
    expect(docText()).toContain("key: unsaved");
  });

  it("closing a bottom-panel YAML tab with unsaved edits asks first on the old engine", async () => {
    experiments.newListEngine = false;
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
    experiments.newListEngine = true;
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
