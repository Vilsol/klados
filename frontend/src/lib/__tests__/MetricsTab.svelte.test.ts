import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, waitFor} from "@testing-library/svelte";
import {Events} from "@wailsio/runtime";

const charts = vi.hoisted(() => [] as {data: unknown[]; setData: ReturnType<typeof vi.fn>}[]);

vi.mock("uplot", () => {
  class UPlot {
    setData = vi.fn();
    destroy = vi.fn();
    setSeries = vi.fn();
    setSize = vi.fn();
    setScale = vi.fn();
    over = {addEventListener: vi.fn()};
    cursor = {idx: null, left: 0, top: 0};
    scales = {x: {min: 0, max: 0}};
    series = [];
    data: unknown[] = [];
    constructor(_opts: unknown, _data: unknown, el: HTMLElement) {
      this.data = _data as unknown[];
      charts.push(this);
      const canvas = document.createElement("canvas");
      el?.appendChild(canvas);
    }
  }
  return {default: UPlot};
});
vi.mock("uplot/dist/uPlot.min.css", () => ({}));

const mockGetCapabilities = vi.hoisted(() => vi.fn());
const mockGetResourceMetrics = vi.hoisted(() => vi.fn());

vi.mock("$api/github.com/Vilsol/klados/internal/services/metricsservice.js", () => ({
  GetCapabilities: mockGetCapabilities,
  GetResourceMetrics: mockGetResourceMetrics,
  GetPluginMetrics: vi.fn().mockResolvedValue({}),
}));

const makeCapability = (opts: {metricsServer?: boolean; prometheus?: boolean} = {}) => ({
  hasMetricsServer: opts.metricsServer ?? true,
  hasPrometheus: opts.prometheus ?? false,
});

const makeResponse = () => ({
  metrics: [
    {
      name: "CPU Usage",
      unit: "cores",
      series: [{labels: {container: "nginx"}, points: [{t: 1000, v: 0.1}]}],
    },
    {
      name: "Memory Usage",
      unit: "bytes",
      series: [{labels: {container: "nginx"}, points: [{t: 1000, v: 134_217_728}]}],
    },
  ],
  thresholds: [],
  annotations: [],
});

beforeEach(() => {
  vi.clearAllMocks();
  charts.length = 0;
  mockGetCapabilities.mockResolvedValue(makeCapability());
  mockGetResourceMetrics.mockResolvedValue(makeResponse());
});

const defaultProps = {
  obj: {},
  ctxName: "test-ctx",
  gvr: "core.v1.pods",
  namespace: "default",
  name: "nginx-abc",
};

describe("MetricsTab", () => {
  it("calls GetCapabilities on mount", async () => {
    const MetricsTab = (await import("$lib/components/charts/MetricsTab.svelte")).default;
    render(MetricsTab, {props: defaultProps});
    await waitFor(() => expect(mockGetCapabilities).toHaveBeenCalledWith("test-ctx"));
  });

  it("calls GetResourceMetrics on mount when capabilities are available", async () => {
    const MetricsTab = (await import("$lib/components/charts/MetricsTab.svelte")).default;
    render(MetricsTab, {props: defaultProps});
    await waitFor(() => expect(mockGetResourceMetrics).toHaveBeenCalledWith("test-ctx", "core.v1.pods", "default", "nginx-abc", 15));
  });

  it("sets up polling interval and clears it on unmount", async () => {
    const setIntervalSpy = vi.spyOn(globalThis, "setInterval");
    const clearIntervalSpy = vi.spyOn(globalThis, "clearInterval");

    const MetricsTab = (await import("$lib/components/charts/MetricsTab.svelte")).default;
    const {unmount} = render(MetricsTab, {props: defaultProps});

    await waitFor(() => expect(setIntervalSpy).toHaveBeenCalled());
    unmount();
    expect(clearIntervalSpy).toHaveBeenCalled();
  });

  it("renders nothing when no metric sources are available", async () => {
    mockGetCapabilities.mockResolvedValue(makeCapability({metricsServer: false, prometheus: false}));
    const MetricsTab = (await import("$lib/components/charts/MetricsTab.svelte")).default;
    const {container} = render(MetricsTab, {props: defaultProps});

    // Wait for capability fetch to complete
    await waitFor(() => expect(mockGetCapabilities).toHaveBeenCalled());

    // No charts or content should be rendered
    expect(container.querySelector("canvas")).toBeNull();
  });

  it("says so and keeps the live samples when Prometheus has none and metrics-server answers", async () => {
    vi.useFakeTimers({shouldAdvanceTime: true});
    try {
      mockGetCapabilities.mockResolvedValue(makeCapability({prometheus: true}));
      const answer = (t: number, v: number) => ({
        ...makeResponse(),
        source: "metrics-server",
        metrics: [{name: "CPU Usage", unit: "cores", series: [{labels: {container: "nginx"}, points: [{t, v}]}]}],
      });
      mockGetResourceMetrics.mockResolvedValueOnce(answer(1000, 0.1)).mockResolvedValue(answer(1015, 0.2));
      const MetricsTab = (await import("$lib/components/charts/MetricsTab.svelte")).default;
      const {findByText} = render(MetricsTab, {props: defaultProps});
      await findByText("metrics-server (live only)");
      await vi.advanceTimersByTimeAsync(15_000);
      const cpu = [
        [1000, 1015],
        [0.1, 0.2],
      ];
      await waitFor(() => expect(charts.some((c) => c.setData.mock.calls.some(([d]) => JSON.stringify(d) === JSON.stringify(cpu)))).toBe(true));
    } finally {
      vi.useRealTimers();
    }
  });

  // What a plugin's query gives as a number has no labels, and an empty list is null.
  it("shows series without labels and metrics without series", async () => {
    mockGetCapabilities.mockResolvedValue(makeCapability({prometheus: true}));
    mockGetResourceMetrics.mockResolvedValue({
      ...makeResponse(),
      thresholds: [{label: "Limit", series: null}],
      metrics: [
        {name: "CPU Usage", unit: "cores", series: [{labels: null, points: [{t: 1000, v: 0.1}]}, {labels: {container: "nginx"}, points: null}]},
        {name: "Memory Usage", unit: "bytes", series: null},
      ],
    });
    const MetricsTab = (await import("$lib/components/charts/MetricsTab.svelte")).default;
    const {findAllByText} = render(MetricsTab, {props: defaultProps});
    expect((await findAllByText(/Memory Usage/)).length).toBeGreaterThan(0);
  });

  it("starts to show metrics when a source is found after it opened", async () => {
    mockGetCapabilities.mockResolvedValue(makeCapability({metricsServer: false}));
    const MetricsTab = (await import("$lib/components/charts/MetricsTab.svelte")).default;
    const {findByText} = render(MetricsTab, {props: defaultProps});
    await findByText("No metrics sources available");
    const [topic, found] = vi.mocked(Events.On).mock.calls[0];
    expect(topic).toBe("metrics:test-ctx:capabilities");
    mockGetResourceMetrics.mockResolvedValue({...makeResponse(), source: "prometheus"});
    (found as (e: {data: unknown}) => void)({data: makeCapability({prometheus: true})});
    await findByText("prometheus");
  });

  it("keeps a source that was found while the first answer was on its way", async () => {
    let answer: (cap: unknown) => void = () => {};
    mockGetCapabilities.mockReturnValue(new Promise((r) => (answer = r)));
    const MetricsTab = (await import("$lib/components/charts/MetricsTab.svelte")).default;
    const {findByText} = render(MetricsTab, {props: defaultProps});
    await waitFor(() => expect(mockGetCapabilities).toHaveBeenCalled());
    mockGetResourceMetrics.mockResolvedValue({...makeResponse(), source: "prometheus"});
    (vi.mocked(Events.On).mock.calls[0][1] as (e: {data: unknown}) => void)({data: makeCapability({prometheus: true})});
    answer(makeCapability({metricsServer: false}));
    await findByText("prometheus");
  });
});
