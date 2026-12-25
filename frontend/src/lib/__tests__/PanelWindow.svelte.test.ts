import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen} from "@testing-library/svelte";
import {tick} from "svelte";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  GetResource: vi.fn().mockResolvedValue({}),
}));


vi.mock("@klados/ui", () => ({YAMLEditor: vi.fn()}));
vi.mock("$lib/components/panels/AggregateLogsPanel.svelte", () => ({default: vi.fn()}));

// Capture the props Svelte hands the pod panel instead of rendering the real one.
const {liveProps} = vi.hoisted(() => ({
  liveProps: {current: null as Record<string, unknown> | null},
}));

vi.mock("$lib/realtime/components/detail/LivePodPanel.svelte", () => ({
  default: vi.fn((_anchor: unknown, props: Record<string, unknown>) => {
    liveProps.current = props;
  }),
}));

import {Events} from "@wailsio/runtime";
import PanelWindow from "$lib/components/PanelWindow.svelte";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";

async function openLogsPopout(extra: Record<string, unknown> = {}) {
  const r = render(PanelWindow, {props: {panelId: "panel-1"}});
  await tick();

  const call = (Events.On as ReturnType<typeof vi.fn>).mock.calls.find((c) => c[0] === "panel:init:panel-1");
  if (!call) throw new Error("no subscription for panel:init:panel-1");

  call[1]({
    data: {
      kind: "logs",
      resourceKind: "Pod",
      resourceName: "mypod",
      ctxName: "ctx",
      gvr: "core.v1.pods",
      namespace: "default",
      name: "mypod",
      container: "sidecar",
      obj: {},
      ...extra,
    },
  });
  await tick();
  return r;
}

describe("PanelWindow", () => {
  beforeEach(() => {
    liveProps.current = null;
    clusterStore.connectionStatus = {ctx: "connected"};
    (Events.On as ReturnType<typeof vi.fn>).mockClear();
  });

  it("passes the container from panel:init through to the live pod panel", async () => {
    await openLogsPopout();

    expect(liveProps.current?.panel).toBe("logs");
    expect(liveProps.current?.initialContainer).toBe("sidecar");
  });

  it("says that nobody answers, and asks again on request", async () => {
    vi.useFakeTimers();
    render(PanelWindow, {props: {panelId: "p1"}});
    await vi.advanceTimersByTimeAsync(7000);
    const emit = vi.mocked(Events.Emit);
    emit.mockClear();
    expect(screen.getByRole("alert").textContent).toContain("did not answer");
    await vi.advanceTimersByTimeAsync(7000);
    expect(emit).not.toHaveBeenCalled();
    screen.getByRole("button", {name: "Try again"}).click();
    await vi.advanceTimersByTimeAsync(0);
    expect(emit).toHaveBeenCalledWith("panel:ready", "p1");
    expect(screen.queryByRole("alert")).toBeNull();
    vi.useRealTimers();
  });

  it("shows the terminal of a volume whose pod was still starting", async () => {
    await openLogsPopout({kind: "terminal-pending"});
    expect(liveProps.current?.panel).toBe("terminal");
  });

  it("names the tab's cluster in the toolbar", async () => {
    clusterStore.contexts = [
      {id: "ctx", name: "prod", displayName: "prod · a.yaml"},
      {id: "kb", name: "prod", displayName: "prod · b.yaml"},
    ] as unknown as KubeContext[];
    clusterStore.contextsLoaded = true;
    const {container} = await openLogsPopout({ctxLabel: "prod · a.yaml"});

    const root = container.querySelector<HTMLElement>("[data-panel-context]");
    expect(root?.dataset.panelContext).toBe("ctx");
    expect(root?.hasAttribute("data-panel-cluster-gone")).toBe(false);
    expect(container.querySelector("[data-panel-cluster-label]")?.textContent).toBe("prod · a.yaml");
    expect(liveProps.current?.clusterGone).toBe(false);
  });

  it("connects the cluster that it is about, and has the panel when that is there", async () => {
    clusterStore.contexts = [{id: "ctx", name: "prod", displayName: "prod"}] as unknown as KubeContext[];
    clusterStore.connectionStatus = {};
    const visit = vi.spyOn(clusterStore, "visit").mockResolvedValue(undefined);
    await openLogsPopout();
    expect(visit.mock.calls).toEqual([["ctx"]]);
    expect(liveProps.current).toBeNull();
    clusterStore.connectionStatus.ctx = "connecting";
    await tick();
    expect(screen.getByText("Connecting to prod…")).toBeTruthy();
    clusterStore.connectionStatus.ctx = "connected";
    await tick();
    expect(liveProps.current).not.toBeNull();
    visit.mockRestore();
  });

  // A browser pop-out (the window.open fallback) loads index.html, whose
  // title replaces the one its opener set: the panel names its cluster itself.
  it("names the tab's cluster in the window title", async () => {
    clusterStore.contexts = [
      {id: "ctx", name: "prod", displayName: "prod · a.yaml"},
      {id: "kb", name: "prod", displayName: "prod · b.yaml"},
    ] as unknown as KubeContext[];
    clusterStore.contextsLoaded = true;
    await openLogsPopout({ctxLabel: "prod · a.yaml"});
    expect(document.title).toBe("Pod: mypod on prod · a.yaml");
  });

  it("says so when the tab's context is no longer listed, and the panel refuses to act", async () => {
    clusterStore.contexts = [{id: "kb", name: "prod", displayName: "prod · b.yaml"}] as unknown as KubeContext[];
    clusterStore.contextsLoaded = true;
    const {container} = await openLogsPopout({ctxLabel: "prod · a.yaml"});

    const root = container.querySelector<HTMLElement>("[data-panel-context]");
    expect(root?.hasAttribute("data-panel-cluster-gone")).toBe(true);
    expect(container.querySelector("[data-panel-cluster-label]")?.textContent).toBe("prod · a.yaml");
    expect(container.querySelector("[data-panel-cluster-gone-text]")?.textContent).toBe("cluster no longer listed");
    expect(liveProps.current?.clusterGone).toBe(true);
  });
});
