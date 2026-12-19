import {describe, it, expect, vi, beforeEach} from "vitest";
import {render} from "@testing-library/svelte";
import {tick} from "svelte";

const {mockOpenPanelWindow, panelProps} = vi.hoisted(() => ({
  mockOpenPanelWindow: vi.fn().mockResolvedValue(undefined),
  panelProps: {} as Record<string, Record<string, unknown>>,
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/windowservice.js", () => ({
  OpenPanelWindow: mockOpenPanelWindow,
  ClosePanelWindow: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/volumebrowserservice.js", () => ({
  Stop: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("@klados/ui", () => ({confirmDiscardEdits: () => true}));

// Capture the props each tab's content receives instead of rendering it.
vi.mock("$lib/realtime/components/detail/LivePodPanel.svelte", () => ({
  default: vi.fn((_a: unknown, props: Record<string, unknown>) => {
    panelProps.pod = props;
  }),
}));
vi.mock("$lib/realtime/components/detail/LiveYamlEditor.svelte", () => ({
  default: vi.fn((_a: unknown, props: Record<string, unknown>) => {
    panelProps.yaml = props;
  }),
}));
vi.mock("$lib/components/panels/AggregateLogsPanel.svelte", () => ({
  default: vi.fn((_a: unknown, props: Record<string, unknown>) => {
    panelProps.aggregate = props;
  }),
}));

import {Events} from "@wailsio/runtime";
import BottomPanel from "$lib/components/BottomPanel.svelte";
import {bottomPanelStore, type PanelKind} from "$lib/stores/bottom-panel.svelte";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";

const twinA = {id: "ka", name: "prod", displayName: "prod · a.yaml"};
const twinB = {id: "kb", name: "prod", displayName: "prod · b.yaml"};
const staging = {id: "ks", name: "staging", displayName: ""};

function listed(...ctxs: Array<{id: string; name: string; displayName: string}>) {
  clusterStore.contexts = ctxs as unknown as KubeContext[];
  clusterStore.contextsLoaded = true;
}

function addTab(ctxName: string, kind: PanelKind = "logs"): string {
  return bottomPanelStore.addTab({
    kind,
    resourceKind: "Pod",
    resourceName: "api-7f9c",
    ctxName,
    gvr: "core.v1.pods",
    namespace: "default",
    name: "api-7f9c",
    obj: {},
  });
}

function tabEl(container: HTMLElement): HTMLElement {
  const el = container.querySelector<HTMLElement>('[role="tab"]');
  if (!el) throw new Error("no tab");
  return el;
}

describe("BottomPanel tabs name their cluster", () => {
  beforeEach(() => {
    bottomPanelStore.tabs = [];
    bottomPanelStore.activeTabId = null;
    clusterStore.connectionStatus = {};
    for (const k of Object.keys(panelProps)) delete panelProps[k];
    mockOpenPanelWindow.mockClear();
    (Events.On as ReturnType<typeof vi.fn>).mockClear();
    vi.mocked(Events.Emit).mockClear();
  });

  it("shows the display name of a twin in the label and the tooltip", async () => {
    listed(twinA, twinB);
    clusterStore.connectionStatus = {kb: "connected"};
    addTab("kb");
    const {container} = render(BottomPanel);
    await tick();

    const tab = tabEl(container);
    expect(tab.dataset.panelContext).toBe("kb");
    expect(tab.hasAttribute("data-panel-cluster-gone")).toBe(false);
    expect(tab.title).toBe("Logs: api-7f9c on prod · b.yaml");
    expect(tab.querySelector("[data-panel-cluster-label]")?.textContent).toBe("prod · b.yaml");
    expect(panelProps.pod?.clusterGone).toBe(false);
  });

  it("names the cluster in the tooltip only while one cluster of a unique name is connected", async () => {
    listed(twinA, staging);
    clusterStore.connectionStatus = {ks: "connected"};
    addTab("ks");
    const {container} = render(BottomPanel);
    await tick();

    const tab = tabEl(container);
    expect(tab.title).toBe("Logs: api-7f9c on staging");
    expect(tab.querySelector("[data-panel-cluster-label]")).toBeNull();

    clusterStore.connectionStatus = {ks: "connected", ka: "connected"};
    await tick();
    expect(tab.querySelector("[data-panel-cluster-label]")?.textContent).toBe("staging");
  });

  it("says so when the tab's context leaves the list, and the panels refuse to act", async () => {
    listed(twinA, twinB);
    clusterStore.connectionStatus = {kb: "connected"};
    addTab("kb");
    const {container} = render(BottomPanel);
    await tick();

    listed(twinA);
    await tick();

    const tab = tabEl(container);
    expect(tab.hasAttribute("data-panel-cluster-gone")).toBe(true);
    expect(tab.querySelector("[data-panel-cluster-gone-text]")?.textContent).toBe("cluster no longer listed");
    expect(tab.title).toBe("Logs: api-7f9c on prod · b.yaml (cluster no longer listed)");
    expect(panelProps.pod?.clusterGone).toBe(true);
  });

  it("refuses YAML saves and aggregate logs of a context no longer listed", async () => {
    listed(twinA);
    addTab("kb", "yaml");
    addTab("kb", "aggregate-logs");
    render(BottomPanel);
    await tick();

    expect(panelProps.yaml?.clusterGone).toBe(true);
    expect(panelProps.aggregate?.clusterGone).toBe(true);
  });

  it("titles the pop-out window with the cluster and hands it the label in panel:init", async () => {
    listed(twinA, twinB);
    const id = addTab("ka");
    const {container} = render(BottomPanel);
    await tick();

    (container.querySelector('[aria-label="Pop out to window"]') as HTMLButtonElement).click();
    await tick();
    expect(mockOpenPanelWindow).toHaveBeenCalledWith(id, "Logs: api-7f9c on prod · a.yaml");

    const ready = (Events.On as ReturnType<typeof vi.fn>).mock.calls.find((c) => c[0] === "panel:ready");
    ready?.[1]({data: id});
    const init = vi.mocked(Events.Emit).mock.calls.find((c) => String(c[0]) === `panel:init:${id}`);
    expect(init?.[1]).toMatchObject({ctxName: "ka", ctxLabel: "prod · a.yaml"});
  });
});
