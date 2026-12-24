import {describe, it, expect, vi, beforeEach} from "vitest";
import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import {tick} from "svelte";

const {mockOpenPanelWindow, mockClosePanelWindow} = vi.hoisted(() => ({
  mockOpenPanelWindow: vi.fn().mockResolvedValue(undefined),
  mockClosePanelWindow: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/windowservice.js", () => ({
  OpenPanelWindow: mockOpenPanelWindow,
  ClosePanelWindow: mockClosePanelWindow,
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  UpdateResource: vi.fn().mockResolvedValue(undefined),
  GetResource: vi.fn().mockResolvedValue({}),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/schemaservice.js", () => ({
  GetSchema: vi.fn().mockResolvedValue(null),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/volumebrowserservice.js", () => ({
  Stop: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("@klados/ui", async (original) => ({...(await original<typeof import("@klados/ui")>()), YAMLEditor: vi.fn()}));
vi.mock("$lib/components/panels/LogsPanel.svelte", () => ({default: vi.fn()}));
vi.mock("$lib/components/panels/TerminalPanel.svelte", () => ({default: vi.fn()}));
vi.mock("$lib/components/panels/AggregateLogsPanel.svelte", () => ({default: vi.fn()}));

import {Events} from "@wailsio/runtime";
import BottomPanel from "$lib/components/BottomPanel.svelte";
import {bottomPanelStore, type PanelKind} from "$lib/stores/bottom-panel.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";

function handlerFor(topic: string): (e: {data: string}) => void {
  const call = (Events.On as ReturnType<typeof vi.fn>).mock.calls.find((c) => c[0] === topic);
  if (!call) throw new Error(`no subscription for ${topic}`);
  return call[1];
}

function addTab(kind: PanelKind): string {
  return bottomPanelStore.addTab({
    kind,
    resourceKind: "Pod",
    resourceName: "mypod",
    ctxName: "ctx",
    gvr: "core.v1.pods",
    namespace: "default",
    name: "mypod",
    obj: {},
  });
}

function addPoppedOutTab(): string {
  const id = addTab("logs");
  bottomPanelStore.popOut(id);
  return id;
}

describe("BottomPanel pop-in", () => {
  beforeEach(() => {
    bottomPanelStore.tabs = [];
    bottomPanelStore.activeTabId = null;
    mockOpenPanelWindow.mockClear();
    mockClosePanelWindow.mockClear();
    (Events.On as ReturnType<typeof vi.fn>).mockClear();
  });

  it("closes the OS window when a tab pops back in", async () => {
    const id = addPoppedOutTab();
    render(BottomPanel);

    handlerFor("panel:pop-in")({data: id});

    await waitFor(() => expect(mockClosePanelWindow).toHaveBeenCalledWith(id));
    expect(bottomPanelStore.visibleTabs.map((t) => t.id)).toContain(id);
  });

  it("keeps the tab when the pop-in close comes back as panel:closed", async () => {
    // The desktop shell suppresses panel:closed for a programmatic close, but
    // the browser fallback has no such hook — a stray event must not undo the
    // pop-in that just restored the tab.
    const id = addPoppedOutTab();
    render(BottomPanel);

    handlerFor("panel:pop-in")({data: id});
    await waitFor(() => expect(mockClosePanelWindow).toHaveBeenCalled());
    handlerFor("panel:closed")({data: id});

    expect(bottomPanelStore.visibleTabs.map((t) => t.id)).toContain(id);
  });

  it("still closes the tab when the user closes the window directly", async () => {
    const id = addPoppedOutTab();
    render(BottomPanel);

    handlerFor("panel:closed")({data: id});

    expect(bottomPanelStore.tabs.map((t) => t.id)).not.toContain(id);
    expect(mockClosePanelWindow).not.toHaveBeenCalled();
  });

  it("includes the container in the panel:init payload", async () => {
    const emit = vi.mocked(Events.Emit);
    emit.mockClear();

    bottomPanelStore.addTab({
      kind: "logs",
      container: "sidecar",
      resourceKind: "Pod",
      resourceName: "mypod",
      ctxName: "ctx",
      gvr: "core.v1.pods",
      namespace: "default",
      name: "mypod",
      obj: {},
    });
    const id = bottomPanelStore.tabs.at(-1)!.id;

    render(BottomPanel);
    await tick();

    // The pop-out handshake replays panel:init when the window reports ready.
    handlerFor("panel:ready")({data: id});
    await tick();

    const init = emit.mock.calls.find((c) => String(c[0]).startsWith("panel:init:"));
    expect(init?.[1]).toMatchObject({container: "sidecar"});
  });
});

describe("BottomPanel tabs", () => {
  beforeEach(() => {
    bottomPanelStore.tabs = [];
    bottomPanelStore.activeTabId = null;
    bottomPanelStore.collapsed = false;
    mockOpenPanelWindow.mockClear();
  });

  it("keeps the shells of its tabs when it is collapsed", async () => {
    const id = addTab("terminal");
    render(BottomPanel);
    const content = document.querySelector<HTMLElement>(`[data-panel-tab="${id}"]`);
    await fireEvent.click(screen.getByRole("button", {name: "Collapse panel"}));
    expect(content?.isConnected).toBe(true);
    expect(content?.parentElement?.style.display).toBe("none");
    await fireEvent.click(screen.getByRole("button", {name: "Expand panel"}));
    expect(content?.parentElement?.style.display).toBe("");
  });

  it("a new version of a tab's object is the same tab, with nothing else changed", () => {
    const id = addTab("logs");
    const tab = bottomPanelStore.tabs[0];
    bottomPanelStore.setObj(id, {metadata: {resourceVersion: "2"}});
    bottomPanelStore.setKind(id, "terminal");
    expect(bottomPanelStore.tabs[0]).toBe(tab);
    expect(tab).toMatchObject({kind: "terminal", obj: {metadata: {resourceVersion: "2"}}});
  });

  it("brings the tab back when its window could not be opened, and says why", async () => {
    const id = addTab("logs");
    mockOpenPanelWindow.mockRejectedValueOnce(new Error("no display"));
    const push = vi.spyOn(notificationStore, "push");
    render(BottomPanel);
    await fireEvent.click(screen.getByRole("button", {name: "Pop out to window"}));
    await waitFor(() => expect(push).toHaveBeenCalledWith(expect.stringContaining("no display"), "error"));
    expect(bottomPanelStore.visibleTabs.map((t) => t.id)).toEqual([id]);
  });

  it("asks before it moves a tab with shells, which end", async () => {
    const id = addTab("terminal");
    const ask = vi.spyOn(window, "confirm").mockReturnValue(false);
    render(BottomPanel);
    document.querySelector(`[data-panel-tab="${id}"]`)?.append(Object.assign(document.createElement("div"), {className: "xterm"}));
    await fireEvent.click(screen.getByRole("button", {name: "Pop out to window"}));
    expect(ask).toHaveBeenCalledOnce();
    expect(mockOpenPanelWindow).not.toHaveBeenCalled();
    ask.mockReturnValue(true);
    await fireEvent.click(screen.getByRole("button", {name: "Pop out to window"}));
    expect(mockOpenPanelWindow).toHaveBeenCalledOnce();
    ask.mockRestore();
  });

  it("does not offer a window for a volume browser that is still starting", () => {
    addTab("terminal-pending");
    render(BottomPanel);
    expect(screen.queryByRole("button", {name: "Pop out to window"})).toBeNull();
  });
});
