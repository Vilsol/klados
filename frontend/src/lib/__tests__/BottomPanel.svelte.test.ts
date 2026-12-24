import {describe, it, expect, vi, beforeEach} from "vitest";
import {fireEvent, render, waitFor} from "@testing-library/svelte";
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

vi.mock("@klados/ui", () => ({YAMLEditor: vi.fn(), confirmDiscardEdits: () => true}));
vi.mock("$lib/components/panels/LogsPanel.svelte", () => ({default: vi.fn()}));
vi.mock("$lib/components/panels/TerminalPanel.svelte", () => ({default: vi.fn()}));
vi.mock("$lib/components/panels/AggregateLogsPanel.svelte", () => ({default: vi.fn()}));

import {Events} from "@wailsio/runtime";
import BottomPanel from "$lib/components/BottomPanel.svelte";
import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";

function handlerFor(topic: string): (e: {data: string}) => void {
  const call = (Events.On as ReturnType<typeof vi.fn>).mock.calls.find((c) => c[0] === topic);
  if (!call) throw new Error(`no subscription for ${topic}`);
  return call[1];
}

function addPoppedOutTab(): string {
  const id = bottomPanelStore.addTab({
    kind: "logs",
    resourceKind: "Pod",
    resourceName: "mypod",
    ctxName: "ctx",
    gvr: "core.v1.pods",
    namespace: "default",
    name: "mypod",
    obj: {},
  });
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

  it("keeps the tab when its window cannot be opened", async () => {
    const id = addPoppedOutTab();
    bottomPanelStore.popIn(id);
    mockOpenPanelWindow.mockRejectedValueOnce(new Error("no window"));
    const {container} = render(BottomPanel);
    await fireEvent.click(container.querySelector('[title="Pop out to window"]') as Element);
    expect(mockOpenPanelWindow).toHaveBeenCalled();
    await waitFor(() => expect(bottomPanelStore.visibleTabs.map((t) => t.id)).toContain(id));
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
