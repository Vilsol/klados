import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, cleanup, waitFor} from "@testing-library/svelte";
import {EditorView} from "@codemirror/view";
import {LogViewer, YAMLEditor} from "@klados/ui";
import {shortcutStore} from "$lib/stores/shortcuts.svelte";
import DrawerYamlHarness from "./DrawerYamlHarness.svelte";

class FakeWebSocket {
  static OPEN = 1;
  static instances: FakeWebSocket[] = [];
  readyState = 1;
  binaryType = "blob";
  onmessage: ((e: {data: unknown}) => void) | null = null;
  onerror: (() => void) | null = null;
  constructor(public url: string) {
    FakeWebSocket.instances.push(this);
  }
  send() {}
  close() {
    this.readyState = 3;
  }
}

const cm = {apiVersion: "v1", kind: "ConfigMap", metadata: {name: "cm", namespace: "default"}, data: {key: "value"}};

// The bindings ResourceList registers while a list is on screen.
const selectAllRows = vi.fn();
const deleteSelected = vi.fn();
const dispatch = (e: KeyboardEvent) => shortcutStore.dispatch(e);

function press(target: Element, init: KeyboardEventInit): KeyboardEvent {
  const event = new KeyboardEvent("keydown", {bubbles: true, cancelable: true, ...init});
  target.dispatchEvent(event);
  return event;
}

const ctrlA = {key: "a", code: "KeyA", ctrlKey: true};

// Clicking text focuses its nearest focusable ancestor, which jsdom does not
// emulate; focusing that ancestor directly is the same end state.
function selectionWithin(region: Element): boolean {
  const sel = window.getSelection()!;
  return sel.rangeCount === 1 && !sel.isCollapsed && region.contains(sel.anchorNode) && region.contains(sel.focusNode);
}

function clickInto(el: Element): HTMLElement {
  const focusable = el.closest<HTMLElement>("[tabindex]");
  expect(focusable).not.toBeNull();
  focusable!.focus();
  expect(document.activeElement).toBe(focusable);
  return focusable!;
}

beforeEach(() => {
  vi.stubGlobal("WebSocket", FakeWebSocket);
  shortcutStore.setMode("normal");
  shortcutStore.register({id: "select-all", keys: "Control+a", description: "", category: "Resources", action: selectAllRows});
  shortcutStore.register({id: "delete-selected", keys: "Delete", description: "", category: "Resources", action: deleteSelected});
  window.addEventListener("keydown", dispatch);
  selectAllRows.mockClear();
  deleteSelected.mockClear();
  window.getSelection()?.removeAllRanges();
});

afterEach(() => {
  window.removeEventListener("keydown", dispatch);
  shortcutStore.unregister("select-all");
  shortcutStore.unregister("delete-selected");
  cleanup();
  vi.unstubAllGlobals();
});

describe("shortcuts yield to text the user is focused on", () => {
  it("Ctrl+A on the page still selects all rows", () => {
    press(document.body, ctrlA);
    expect(selectAllRows).toHaveBeenCalledTimes(1);
  });

  it("Ctrl+A in the log viewer selects the log text, not the rows", async () => {
    const {container} = render(LogViewer, {props: {streamID: "s1", streamingConfig: {port: 1, token: "", origin: "http://klados.test"}}});
    FakeWebSocket.instances.at(-1)!.onmessage?.({data: new TextEncoder().encode("hello\n").buffer});
    const lines = await waitFor(() => {
      const el = container.querySelector(".font-mono");
      expect(el).not.toBeNull();
      return el!;
    });
    const region = clickInto(lines);

    const event = press(region, ctrlA);
    press(region, {key: "Delete"});

    expect(selectAllRows).not.toHaveBeenCalled();
    expect(deleteSelected).not.toHaveBeenCalled();
    expect(event.defaultPrevented).toBe(true);
    expect(selectionWithin(region)).toBe(true);
  });

  it("Ctrl+A in a read-only YAML view selects the document", async () => {
    const {container} = render(YAMLEditor, {props: {obj: cm, ctxName: "ctx", gvr: "core.v1.configmaps", namespace: "default", name: "cm"}});
    const view = EditorView.findFromDOM(container.querySelector(".cm-editor") as HTMLElement)!;
    clickInto(view.contentDOM);

    press(view.contentDOM, ctrlA);

    expect(selectAllRows).not.toHaveBeenCalled();
    await waitFor(() => expect(view.state.selection.main.to - view.state.selection.main.from).toBe(view.state.doc.length));
  });

  it("Ctrl+A in the detail drawer selects drawer text, not the rows", () => {
    const {container} = render(DrawerYamlHarness, {props: {item: cm, onclose: vi.fn()}});
    const drawer = container.querySelector('[role="dialog"]')!;
    const region = clickInto(drawer.querySelector(".flex-1.overflow-hidden")!);

    press(region, ctrlA);

    expect(selectAllRows).not.toHaveBeenCalled();
    expect(selectionWithin(region)).toBe(true);
  });
});
