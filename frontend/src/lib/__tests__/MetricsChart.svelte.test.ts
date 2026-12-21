import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, waitFor} from "@testing-library/svelte";

const mockSetData = vi.hoisted(() => vi.fn());
const mockDestroy = vi.hoisted(() => vi.fn());
const mockSetSeries = vi.hoisted(() => vi.fn());
const mockSetSize = vi.hoisted(() => vi.fn());
const mockSetScale = vi.hoisted(() => vi.fn());
const mockInstances = vi.hoisted(() => [] as unknown[]);

vi.mock("uplot", () => {
  class UPlot {
    setData = mockSetData;
    destroy = mockDestroy;
    setSeries = mockSetSeries;
    setSize = mockSetSize;
    setScale = mockSetScale;
    opts: unknown;
    data: unknown;
    series: unknown[];
    over = {addEventListener: vi.fn(), clientWidth: 400};
    root = document.createElement("div");
    cursor = {idx: null as number | null, left: 0, top: 0};
    scales = {x: {min: 0, max: 0}};

    constructor(_opts: unknown, _data: unknown, el: HTMLElement) {
      this.opts = _opts;
      this.data = _data;
      this.series = (_opts as {series?: unknown[]})?.series ?? [];
      const canvas = document.createElement("canvas");
      el?.appendChild(canvas);
      mockInstances.push(this);
    }
  }
  return {default: UPlot};
});

vi.mock("uplot/dist/uPlot.min.css", () => ({}));

import MetricsChart from "$lib/components/charts/MetricsChart.svelte";
import type {TimeSeries} from "$lib/components/charts/types";

function makeSeries(n = 2): TimeSeries[] {
  return Array.from({length: n}, (_, i) => ({
    labels: {container: `c${i}`},
    points: [
      {t: 1000, v: 0.1 * (i + 1)},
      {t: 1015, v: 0.2 * (i + 1)},
    ],
  }));
}

beforeEach(() => {
  mockSetData.mockClear();
  mockDestroy.mockClear();
  mockInstances.length = 0;
  vi.clearAllMocks();
});

describe("MetricsChart", () => {
  it("creates a canvas element on mount", async () => {
    const {container} = render(MetricsChart, {
      props: {title: "CPU", unit: "cores", series: makeSeries()},
    });
    await waitFor(() => expect(container.querySelector("canvas")).toBeTruthy());
  });

  it("calls setData on data change and does not call destroy", async () => {
    // Uses a Svelte 5 wrapper component to test reactive data updates
    // without @testing-library/svelte rerender's prop-object-replacement side-effects
    const {default: DataWrapper} = await import("./MetricsChartDataWrapper.svelte");
    const {container} = render(DataWrapper);

    await waitFor(() => expect(container.querySelector("canvas")).toBeTruthy());

    // Trigger the state update (wrapper's button updates series data)
    const btn = container.querySelector('[data-testid="update-data"]') as HTMLButtonElement;
    btn?.click();

    await waitFor(() => expect(mockSetData).toHaveBeenCalled());
    // destroy should NOT have been called from a data update
    expect(mockDestroy).not.toHaveBeenCalled();
  });

  it("calls destroy on unmount", async () => {
    const {unmount} = render(MetricsChart, {
      props: {title: "CPU", unit: "cores", series: makeSeries()},
    });
    await waitFor(() => expect(mockInstances.length).toBeGreaterThan(0));
    unmount();
    expect(mockDestroy).toHaveBeenCalled();
  });

  it("shows loading skeleton when loading is true", () => {
    const {container} = render(MetricsChart, {
      props: {title: "CPU", unit: "cores", series: [], loading: true},
    });
    expect(container.querySelector(".animate-pulse")).toBeTruthy();
  });

  it("renders cluster-controlled labels in the tooltip as text", async () => {
    const payload = '<img src=x onerror="window.__xss=1">';
    const {container} = render(MetricsChart, {
      props: {
        title: "CPU",
        unit: "cores",
        series: [{labels: {container: payload}, points: [{t: 1000, v: 0.1}]}],
        thresholds: [{label: `${payload}: limit`, series: [{t: 1000, v: 1}]}],
        annotations: [{t: 1000, label: payload, severity: "warning"}],
      },
    });
    await waitFor(() => expect(mockInstances.length).toBeGreaterThan(0));

    const u = mockInstances[0] as {
      opts: {hooks: {setCursor: ((u: unknown) => void)[]}};
      cursor: {idx: number | null; left: number; top: number};
      valToPos: (v: number) => number;
      over: {getBoundingClientRect: () => DOMRect};
    };
    u.cursor = {idx: 0, left: 0, top: 0};
    u.valToPos = () => 0;
    u.over.getBoundingClientRect = () => container.getBoundingClientRect();
    u.opts.hooks.setCursor[0](u);

    const tooltip = container.querySelector(".pointer-events-none") as HTMLElement;
    expect(tooltip.style.display).toBe("block");
    expect(tooltip.querySelector("img")).toBeNull();
    expect(tooltip.textContent?.split(payload).length).toBe(4);
  });

  it("zooms on a drag only, and keeps the zoom when new samples arrive", async () => {
    const onzoom = vi.fn();
    const {rerender} = render(MetricsChart, {props: {title: "CPU", unit: "cores", series: makeSeries(), onzoom}});
    await waitFor(() => expect(mockInstances).toHaveLength(1));
    const {hooks} = (mockInstances[0] as {opts: {hooks: Record<string, ((u: unknown, key?: string) => void)[]>}}).opts;
    const u = {select: {left: 10, width: 0}, posToVal: (px: number) => 1000 + px, scales: {x: {min: 1000, max: 1015}}};
    for (const hook of [...(hooks.setScale ?? []), ...(hooks.setSelect ?? [])]) {
      hook(u, "x");
    }
    expect(onzoom).not.toHaveBeenCalled();
    u.select.width = 3;
    for (const hook of hooks.setSelect) {
      hook(u);
    }
    expect(onzoom).toHaveBeenCalledExactlyOnceWith({min: 1010, max: 1013});

    await rerender({zoomRange: {min: 1010, max: 1013}});
    mockSetScale.mockClear();
    mockSetData.mockClear();
    await rerender({series: makeSeries()});
    await waitFor(() => expect(mockSetData).toHaveBeenCalled());
    expect(mockSetScale).toHaveBeenLastCalledWith("x", {min: 1010, max: 1013});
  });
});
