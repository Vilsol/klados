import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render} from "@testing-library/svelte";
import {tick} from "svelte";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  UpdateResource: vi.fn().mockResolvedValue(undefined),
  GetResource: vi.fn().mockResolvedValue({}),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/schemaservice.js", () => ({
  GetSchema: vi.fn().mockResolvedValue(null),
}));

vi.mock("@klados/ui", () => ({YAMLEditor: vi.fn()}));
vi.mock("$lib/components/panels/TerminalPanel.svelte", () => ({default: vi.fn()}));
vi.mock("$lib/components/panels/AggregateLogsPanel.svelte", () => ({default: vi.fn()}));

// Capture the props Svelte hands each logs panel instead of rendering the real one.
const {logsProps, liveProps} = vi.hoisted(() => ({
  logsProps: {current: null as Record<string, unknown> | null},
  liveProps: {current: null as Record<string, unknown> | null},
}));

vi.mock("$lib/components/panels/LogsPanel.svelte", () => ({
  default: vi.fn((_anchor: unknown, props: Record<string, unknown>) => {
    logsProps.current = props;
  }),
}));
vi.mock("$lib/realtime/components/detail/LivePodPanel.svelte", () => ({
  default: vi.fn((_anchor: unknown, props: Record<string, unknown>) => {
    liveProps.current = props;
  }),
}));

import {Events} from "@wailsio/runtime";
import PanelWindow from "$lib/components/PanelWindow.svelte";
import {experiments} from "$lib/stores/experiments.svelte";

async function openLogsPopout() {
  render(PanelWindow, {props: {panelId: "panel-1"}});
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
    },
  });
  await tick();
}

describe("PanelWindow", () => {
  beforeEach(() => {
    logsProps.current = null;
    liveProps.current = null;
    (Events.On as ReturnType<typeof vi.fn>).mockClear();
  });

  afterEach(() => {
    experiments.newListEngine = true;
  });

  it("passes the container from panel:init through to the logs panel on the old engine", async () => {
    experiments.newListEngine = false;
    await openLogsPopout();

    expect(logsProps.current?.initialContainer).toBe("sidecar");
    expect(liveProps.current).toBeNull();
  });

  it("follows the list engine, which is the new one when nothing is stored", async () => {
    await openLogsPopout();

    expect(liveProps.current?.panel).toBe("logs");
    expect(liveProps.current?.initialContainer).toBe("sidecar");
    expect(logsProps.current).toBeNull();
  });
});
