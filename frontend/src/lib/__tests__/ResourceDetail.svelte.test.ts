import {describe, it, expect, vi} from "vitest";
import {fireEvent, render, screen, waitFor} from "@testing-library/svelte";
import type {DescriptorDef} from "$lib/registry/index";

// Mock all service bindings used by child components
vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  UpdateResource: vi.fn().mockResolvedValue({}),
  DeleteResource: vi.fn().mockResolvedValue(undefined),
  ForceDeleteResource: vi.fn().mockResolvedValue(undefined),
  ScaleResource: vi.fn().mockResolvedValue(undefined),
  RestartResource: vi.fn().mockResolvedValue(undefined),
  PauseRollout: vi.fn().mockResolvedValue(undefined),
  ResumeRollout: vi.fn().mockResolvedValue(undefined),
  RollbackToRevision: vi.fn().mockResolvedValue(undefined),
  DeleteJobCascade: vi.fn().mockResolvedValue(undefined),
  DeleteJobOrphan: vi.fn().mockResolvedValue(undefined),
  TriggerCronJob: vi.fn().mockResolvedValue(undefined),
  SuspendCronJob: vi.fn().mockResolvedValue(undefined),
  ResumeCronJob: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/drainservice.js", () => ({
  StartDrain: vi.fn().mockResolvedValue(undefined),
  CancelDrain: vi.fn().mockResolvedValue(undefined),
  CordonNode: vi.fn().mockResolvedValue(undefined),
  UncordonNode: vi.fn().mockResolvedValue(undefined),
  IsActive: vi.fn().mockResolvedValue(false),
  ListActive: vi.fn().mockResolvedValue([]),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/schemaservice.js", () => ({
  GetSchema: vi.fn().mockResolvedValue({}),
}));

// CodeMirror DOM operations don't work in jsdom — skip by mocking YAMLEditor
// ConfirmDialog and Tooltip are used by ActionsToolbar (child of ResourceDetail), whose buttons are in tooltips
vi.mock("@klados/ui", async () => ({
  YAMLEditor: vi.fn(),
  ConfirmDialog: vi.fn(),
  Tooltip: (await import("./stubs/TooltipStub.svelte")).default,
  SectionHeader: vi.fn(),
  KeyValueBadge: vi.fn(),
  EmptyState: vi.fn(),
  StatusBadge: vi.fn(),
  KeyValuePairEditor: vi.fn(),
  DataTable: vi.fn(),
  CopyableValue: vi.fn(),
}));

import ResourceDetail from "$lib/components/ResourceDetail.svelte";
import LiveDetailHarness, {fakeLiveDetail} from "./stubs/LiveDetailHarness.svelte";

const deployDescriptor: DescriptorDef = {
  group: "apps",
  version: "v1",
  resource: "deployments",
  kind: "",
  gvr: "apps.v1.deployments",
  columns: [],
  overviewFields: [],
  detailPanels: ["overview", "events"],
  actions: [
    {name: "scale", label: "Scale"},
    {name: "restart", label: "Restart"},
    {name: "delete", label: "Delete"},
  ],
};

const obj = {
  metadata: {name: "my-deploy", namespace: "default", uid: "uid-123", creationTimestamp: new Date().toISOString()},
  spec: {replicas: 2, strategy: {type: "RollingUpdate"}},
  status: {replicas: 2, readyReplicas: 2},
};

function renderDetail(over: Record<string, unknown> = {}) {
  return render(LiveDetailHarness, {
    props: {
      component: ResourceDetail,
      live: fakeLiveDetail(),
      childProps: {obj, descriptor: deployDescriptor, ctxName: "ctx", gvr: "apps.v1.deployments", namespace: "default", name: "my-deploy", ...over},
    },
  });
}

describe("ResourceDetail", () => {
  it("renders tabs from descriptor detailPanels", () => {
    renderDetail();
    expect(screen.getByText("Overview")).toBeTruthy();
    expect(screen.getByText("Events")).toBeTruthy();
  });

  it("tells a screen reader which tab is open", async () => {
    renderDetail();
    const open = () => screen.getAllByRole("button").filter((b) => b.getAttribute("aria-current")).map((b) => b.textContent?.trim());
    expect(open()).toEqual(["Overview"]);
    await fireEvent.click(screen.getByText("Events"));
    expect(open()).toEqual(["Events"]);
  });

  it("shows the Overview by default, a template", async () => {
    await import("$lib/plugins/panels"); // the chunk that the app loads with the first panel
    const {container} = renderDetail();
    await waitFor(() => expect(container.querySelector('[data-template-tab="overview"]')).toBeTruthy());
  }, 60_000);

  it("renders actions toolbar when actions are defined", () => {
    renderDetail();
    expect(screen.getByText("Scale")).toBeTruthy();
    expect(screen.getByText("Restart")).toBeTruthy();
    expect(screen.getByText("Delete")).toBeTruthy();
  });

  it("hides actions and says so when the object was deleted", () => {
    renderDetail({deleted: true});
    expect(screen.getByText(/no longer exists/)).toBeTruthy();
    expect(screen.queryByText("Delete")).toBeNull();
  });

  it("does not crash with unknown panel keys", () => {
    renderDetail({descriptor: {...deployDescriptor, detailPanels: ["overview", "unknown-panel-xyz"]}});
    expect(screen.getByText("Overview")).toBeTruthy();
    expect(screen.queryByText("unknown-panel-xyz")).toBeNull();
  });
});
