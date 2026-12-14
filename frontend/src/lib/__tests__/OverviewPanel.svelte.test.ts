import {describe, it, expect} from "vitest";
import {render, screen} from "@testing-library/svelte";
import OverviewPanel from "$lib/components/panels/OverviewPanel.svelte";
import type {DescriptorDef} from "$lib/registry/index";
import LiveDetailHarness, {fakeLiveDetail} from "./stubs/LiveDetailHarness.svelte";

const descriptor: DescriptorDef = {
  group: "apps",
  version: "v1",
  resource: "deployments",
  kind: "",
  gvr: "apps.v1.deployments",
  columns: [],
  overviewFields: [
    {label: "Namespace", expr: "metadata.namespace", renderType: "text"},
    {label: "Strategy", expr: "spec.strategy.type", renderType: "badge"},
    {label: "Age", expr: "metadata.creationTimestamp", renderType: "age"},
  ],
  detailPanels: ["overview"],
  actions: [],
};

const obj = {
  metadata: {namespace: "production", creationTimestamp: new Date(Date.now() - 3600 * 1000).toISOString()},
  spec: {strategy: {type: "RollingUpdate"}},
  status: {},
};

// The values are the server's cells, not the object's fields.
const served = {Namespace: "served-ns", Strategy: "served-strategy", Age: obj.metadata.creationTimestamp};

function renderOverview(overview: Record<string, unknown> = served) {
  return render(LiveDetailHarness, {props: {component: OverviewPanel, live: fakeLiveDetail(overview), childProps: {obj, descriptor}}});
}

describe("OverviewPanel", () => {
  it("renders all overview field labels", () => {
    renderOverview();
    expect(screen.getByText("Namespace")).toBeTruthy();
    expect(screen.getByText("Strategy")).toBeTruthy();
    expect(screen.getByText("Age")).toBeTruthy();
  });

  it("renders the server's field values", () => {
    renderOverview();
    expect(screen.getByText("served-ns")).toBeTruthy();
    expect(screen.getByText("served-strategy")).toBeTruthy();
    expect(screen.queryByText("RollingUpdate")).toBeNull();
  });

  it("renders age as human-readable", () => {
    renderOverview();
    expect(screen.getByText("1h")).toBeTruthy();
  });

  it("renders fields without a value as a dash", () => {
    renderOverview({});
    expect(screen.getByText("Namespace")).toBeTruthy();
    expect(screen.getAllByText("—").length).toBe(3);
  });
});
