import {describe, it, expect, vi, beforeAll, beforeEach, afterEach} from "vitest";
import {render, cleanup, fireEvent, waitFor} from "@testing-library/svelte";
import {EditorView} from "@codemirror/view";
import {LogViewer, YAMLEditor} from "@klados/ui";
import {shortcutStore} from "$lib/stores/shortcuts.svelte";
import {RealtimeClient} from "$lib/realtime/client";
import ViewList from "$lib/realtime/components/ViewList.svelte";
import {FakeScheduler, FakeServer, tick} from "$lib/realtime/__tests__/fake";
import {ScriptedView, rows} from "$lib/realtime/__tests__/scripted-view";
import DrawerYamlHarness from "./DrawerYamlHarness.svelte";

vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetColumnPrefs: vi.fn().mockResolvedValue(null),
  GetCompactRows: vi.fn().mockResolvedValue(false),
  SetColumnPrefs: vi.fn(),
  DeleteColumnPrefs: vi.fn(),
  SetCompactRows: vi.fn(),
  GetSavedFilters: vi.fn().mockResolvedValue([]),
  GetResolvedPrefs: vi.fn().mockResolvedValue(null),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({DeleteResource: vi.fn(), GetResource: vi.fn()}));
vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {canMutate: () => true, connectionStatus: {}, getSelectedNamespaces: () => [], setNamespaces: vi.fn(), resolveOwnerGVR: () => undefined, label: () => "kind", contexts: []},
}));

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

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, "clientHeight", {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute("role") === "grid" ? 360 : 0;
    },
  });
});

const clients: RealtimeClient[] = [];
let scheduler: FakeScheduler;
let list: HTMLElement;

async function flush() {
  for (let i = 0; i < 3; i++) {
    await tick();
    scheduler.runFrames();
  }
  await tick();
}

// The list on screen, whose bindings (select-all, delete-selected) are the ones under test, with pod-0000000 selected.
async function mountList() {
  const server = new FakeServer();
  scheduler = new FakeScheduler();
  const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
  clients.push(client);
  client.start();
  const session = await server.session(0);
  session.welcome();
  await tick();
  list = render(ViewList, {contextName: "kind", gvr: "core.v1.pods", client, scheduler, searchDebounceMs: 0}).container;
  await session.waitFor("openView");
  const view = new ScriptedView(session, session.of("openView")[0]?.viewId ?? 0, rows(3));
  view.push();
  await flush();
  view.push();
  await flush();
  const box = list.querySelector<HTMLElement>('[role=checkbox][aria-label="Select pod-0000000"]');
  expect(box).not.toBeNull();
  await fireEvent.click(box!);
  expect(bulkBar()).toBe("1 selected");
}

function bulkBar(): string | undefined {
  return list.querySelector("[data-bulk-bar] span")?.textContent?.trim();
}

// What the list's Ctrl+A and Delete would have done had they fired.
async function expectListUntouched() {
  await flush();
  expect(bulkBar()).toBe("1 selected");
  expect(document.querySelector("[data-bulk-dialog]")).toBeNull();
}

beforeEach(async () => {
  vi.stubGlobal("WebSocket", FakeWebSocket);
  shortcutStore.setMode("normal");
  window.addEventListener("keydown", dispatch);
  window.getSelection()?.removeAllRanges();
  await mountList();
});

afterEach(() => {
  window.removeEventListener("keydown", dispatch);
  cleanup();
  for (const c of clients.splice(0)) {
    c.close();
  }
  vi.unstubAllGlobals();
});

describe("shortcuts yield to text the user is focused on", () => {
  it("Ctrl+A on the page still toggles every row, and Delete opens the bulk delete", async () => {
    press(document.body, ctrlA);
    await flush();
    expect(bulkBar()).toBeUndefined();
    press(document.body, ctrlA);
    await flush();
    expect(bulkBar()).toBe("All 3 matching rows selected");

    press(document.body, {key: "Delete"});
    await flush();
    expect(document.querySelector("[data-bulk-dialog=delete]")).not.toBeNull();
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

    await expectListUntouched();
    expect(event.defaultPrevented).toBe(true);
    expect(selectionWithin(region)).toBe(true);
  });

  it("Ctrl+A in a read-only YAML view selects the document", async () => {
    const {container} = render(YAMLEditor, {props: {obj: cm, ctxName: "ctx", gvr: "core.v1.configmaps", namespace: "default", name: "cm"}});
    const view = EditorView.findFromDOM(container.querySelector(".cm-editor") as HTMLElement)!;
    clickInto(view.contentDOM);

    press(view.contentDOM, ctrlA);

    await expectListUntouched();
    await waitFor(() => expect(view.state.selection.main.to - view.state.selection.main.from).toBe(view.state.doc.length));
  });

  it("Ctrl+A in the detail drawer selects drawer text, not the rows", async () => {
    const {container} = render(DrawerYamlHarness, {props: {item: cm, onclose: vi.fn()}});
    const drawer = container.querySelector('[role="dialog"]')!;
    const region = clickInto(drawer.querySelector(".flex-1.overflow-hidden")!);

    press(region, ctrlA);
    press(region, {key: "Delete"});

    await expectListUntouched();
    expect(selectionWithin(region)).toBe(true);
  });
});
