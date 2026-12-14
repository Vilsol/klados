import {describe, it, expect, vi, beforeEach} from "vitest";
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
    liveProps.current = null;
    (Events.On as ReturnType<typeof vi.fn>).mockClear();
  });

  it("passes the container from panel:init through to the live pod panel", async () => {
    await openLogsPopout();

    expect(liveProps.current?.panel).toBe("logs");
    expect(liveProps.current?.initialContainer).toBe("sidecar");
  });
});
