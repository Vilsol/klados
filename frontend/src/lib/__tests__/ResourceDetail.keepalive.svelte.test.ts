import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, fireEvent} from "@testing-library/svelte";
import type {DescriptorDef} from "$lib/registry/index";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  GetResource: vi.fn().mockResolvedValue({}),
  ListResources: vi.fn().mockResolvedValue([]),
}));


vi.mock("@klados/ui", () => ({
  YAMLEditor: vi.fn(),
  ConfirmDialog: vi.fn(),
  Tooltip: vi.fn(),
  SectionHeader: vi.fn(),
  KeyValueBadge: vi.fn(),
  EmptyState: vi.fn(),
  StatusBadge: vi.fn(),
  KeyValuePairEditor: vi.fn(),
  DataTable: vi.fn(),
  CopyableValue: vi.fn(),
  confirmDiscardEdits: () => true,
}));

vi.mock("$lib/components/panels/LogsPanel.svelte", async () => ({
  default: (await import("./stubs/LogsPanelStub.svelte")).default,
}));
vi.mock("$lib/components/panels/TerminalPanel.svelte", async () => ({
  default: (await import("./stubs/TerminalPanelStub.svelte")).default,
}));

vi.mock("$lib/realtime/components/detail/LivePodDiagnosisBanner.svelte", () => ({default: vi.fn()}));

import ResourceDetail from "$lib/components/ResourceDetail.svelte";
import LiveDetailHarness from "./stubs/LiveDetailHarness.svelte";
import {logsLifecycle} from "./stubs/LogsPanelStub.svelte";
import {terminalAsks, terminalLifecycle} from "./stubs/TerminalPanelStub.svelte";

const podDescriptor: DescriptorDef = {
  group: "",
  version: "v1",
  resource: "pods",
  kind: "Pod",
  gvr: "core.v1.pods",
  columns: [],
  overviewFields: [],
  detailPanels: ["overview", "logs", "terminal"],
  actions: [],
};

const pod = {
  metadata: {name: "web-1", namespace: "default", uid: "uid-1"},
  spec: {containers: [{name: "app"}]},
  status: {phase: "Running"},
};

function renderPod() {
  return render(LiveDetailHarness, {
    props: {component: ResourceDetail, childProps: {obj: pod, descriptor: podDescriptor, ctxName: "ctx", gvr: "core.v1.pods", namespace: "default", name: "web-1"}},
  });
}

// A shell or a log stream is lost work: switching tabs inside one detail view
// keeps it; closing the view ends it.
describe("ResourceDetail terminal and logs lifetime", () => {
  beforeEach(() => {
    terminalLifecycle.length = 0;
    terminalAsks.length = 0;
    logsLifecycle.length = 0;
  });

  it("keeps the shell across a tab switch", async () => {
    renderPod();
    await fireEvent.click(screen.getByText("Terminal"));
    expect(terminalLifecycle).toEqual(["mount"]);

    await fireEvent.click(screen.getByText("Overview"));
    expect(terminalLifecycle).toEqual(["mount"]);
    expect(screen.getByTestId("terminal-stub").closest(".hidden")).not.toBeNull();

    await fireEvent.click(screen.getByText("Terminal"));
    expect(terminalLifecycle).toEqual(["mount"]);
    expect(screen.getByTestId("terminal-stub").closest(".hidden")).toBeNull();
  });

  it("keeps the log stream across a tab switch", async () => {
    renderPod();
    await fireEvent.click(screen.getByText("Logs"));
    await fireEvent.click(screen.getByText("Terminal"));
    await fireEvent.click(screen.getByText("Logs"));
    expect(logsLifecycle).toEqual(["mount"]);
  });

  it("does not open a shell before the tab is visited", () => {
    renderPod();
    expect(terminalLifecycle).toEqual([]);
    expect(screen.queryByTestId("terminal-stub")).toBeNull();
  });

  it("asks for a shell when the user goes to the tab, and not when it is still the tab of another object", async () => {
    const childProps = {obj: pod, descriptor: podDescriptor, ctxName: "ctx", gvr: "core.v1.pods", namespace: "default", name: "web-1", tab: "terminal"};
    const {rerender} = render(LiveDetailHarness, {props: {component: ResourceDetail, childProps}});
    expect(screen.getByTestId("terminal-stub")).toBeTruthy();
    expect(terminalAsks).toEqual([]);
    await fireEvent.click(screen.getByText("Terminal"));
    expect(terminalAsks).toEqual([""]);
    await rerender({component: ResourceDetail, childProps: {...childProps, obj: {...pod, metadata: {...pod.metadata, name: "web-2"}}, name: "web-2"}});
    expect(terminalAsks).toEqual([""]);
    await fireEvent.click(screen.getByText("Terminal"));
    expect(terminalAsks).toEqual(["", ""]);
  });

  it("ends the shell when the view closes", async () => {
    const {unmount} = renderPod();
    await fireEvent.click(screen.getByText("Terminal"));
    await fireEvent.click(screen.getByText("Overview"));
    unmount();
    expect(terminalLifecycle).toEqual(["mount", "destroy"]);
  });
});
