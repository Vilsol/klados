import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, fireEvent, waitFor} from "@testing-library/svelte";
import type {ColumnDef} from "$lib/registry/index";

const {mockListSaved, mockListForwards, mockSetEnabled, mockRemove, mockConnectSaved, mockStartForward} = vi.hoisted(() => ({
  mockListSaved: vi.fn().mockResolvedValue([]),
  mockListForwards: vi.fn().mockResolvedValue([]),
  mockSetEnabled: vi.fn().mockResolvedValue(undefined),
  mockRemove: vi.fn().mockResolvedValue(undefined),
  mockConnectSaved: vi.fn().mockResolvedValue(undefined),
  mockStartForward: vi.fn().mockResolvedValue({
    id: "new-id",
    status: "connecting",
    localPort: 8080,
    remotePort: 80,
    namespace: "default",
    targetKind: "pod",
    targetName: "my-pod",
    targetGVR: "",
  }),
}));

vi.mock("$lib/stores/capabilities.svelte.js", () => ({
  capabilitiesStore: {portForwarding: true, osWindows: true, nativeDialogs: true, mode: "desktop", loaded: true},
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/portforwardservice.js", () => ({
  ListSavedPortForwards: mockListSaved,
  ListForwards: mockListForwards,
  SetPortForwardEnabled: mockSetEnabled,
  RemoveSavedPortForward: mockRemove,
  ConnectSavedForward: mockConnectSaved,
  StartForward: mockStartForward,
}));

vi.mock("$api/github.com/Vilsol/klados/internal/config/models.js", () => {
  const makeModel = () => vi.fn().mockImplementation((obj: unknown) => obj);
  const makeModelWithCreateFrom = () => {
    const M = vi.fn().mockImplementation((obj: unknown) => obj) as unknown as {createFrom: ReturnType<typeof vi.fn>};
    M.createFrom = vi.fn().mockImplementation((obj: unknown) => obj);
    return M;
  };
  return {
    SavedPortForward: makeModel(),
    ClusterPrefs: makeModelWithCreateFrom(),
    GVRColumnPrefs: makeModelWithCreateFrom(),
    Config: makeModelWithCreateFrom(),
    ResolvedPrefs: makeModelWithCreateFrom(),
    SavedFilter: makeModelWithCreateFrom(),
    ColumnSettings: makeModel(),
    MetricsConfig: makeModel(),
    SortPrefs: makeModel(),
    ResourceReqs: makeModelWithCreateFrom(),
    VolumeBrowserConfig: makeModelWithCreateFrom(),
  };
});

const {mockVisibleColumns, mockSortState} = vi.hoisted(() => ({
  mockVisibleColumns: {value: [] as ColumnDef[]},
  mockSortState: {value: null as null | {column: string; direction: "asc" | "desc"}},
}));

vi.mock("$lib/stores/columns.svelte", () => ({
  columnStore: {
    get visibleColumns() {
      return mockVisibleColumns.value;
    },
    get allColumns() {
      return mockVisibleColumns.value.map((c) => ({col: c, visible: true}));
    },
    get sortState() {
      return mockSortState.value;
    },
    get compact() {
      return false;
    },
    loadForGVR: vi.fn().mockResolvedValue(undefined),
    resizeColumn: vi.fn(),
    autoFitColumn: vi.fn(),
    setSort: vi.fn(),
    setColumnVisible: vi.fn(),
    reorderVisible: vi.fn(),
    setPinned: vi.fn(),
    isPinned: vi.fn().mockReturnValue(false),
    pinnedNames: vi.fn().mockReturnValue([]),
    reset: vi.fn(),
    setCompact: vi.fn(),
  },
}));

vi.mock("$lib/registry/index", () => ({
  descriptorRegistry: {
    registerVirtual: vi.fn(),
    get: vi.fn().mockReturnValue({
      columns: [],
      overviewFields: [],
      detailPanels: [],
      actions: [],
    }),
  },
  evalExpr: vi.fn((expr: string, item: Record<string, unknown>) => item[expr] ?? ""),
  defaultAlign: vi.fn().mockReturnValue("left"),
}));

vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {
    setActiveContext: vi.fn(),
    getSelectedNamespaces: vi.fn().mockReturnValue([]),
    canMutate: vi.fn().mockReturnValue(false),
  },
}));

vi.mock("$lib/stores/selection.svelte", () => ({
  selectionStore: {
    selectedKeys: new Set(),
    selectedGVR: "",
    count: 0,
    notVisibleCount: 0,
    isSelected: vi.fn().mockReturnValue(false),
    toggle: vi.fn(),
    selectRange: vi.fn(),
    selectAll: vi.fn(),
    deselectAll: vi.fn(),
    setVisibleKeys: vi.fn(),
    setGVR: vi.fn(),
    items: vi.fn().mockReturnValue([]),
  },
}));

vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {
    push: vi.fn(),
    error: vi.fn(),
  },
}));

vi.mock("$lib/plugins/slots.svelte.js", () => ({
  slotRegistry: {
    getListColumns: vi.fn().mockReturnValue([]),
    getContextMenuItems: vi.fn().mockReturnValue([]),
  },
}));

vi.mock("$lib/stores/streaming.svelte.js", () => ({
  streamingStore: {config: null},
}));

vi.mock("$lib/plugins/loader.js", () => ({
  loadPluginComponent: vi.fn().mockResolvedValue(null),
}));

vi.mock("@klados/ui", () => ({
  ConfirmDialog: vi.fn(),
  Combobox: vi.fn(),
}));

vi.mock("@tanstack/svelte-virtual", () => ({
  createVirtualizer: ({count: initialCount}: {count: number}) => {
    let currentCount = initialCount;
    let emit: ((v: unknown) => void) | null = null;
    const buildValue = () => ({
      getTotalSize: () => currentCount * 36,
      getVirtualItems: () =>
        Array.from({length: currentCount}, (_, i) => ({index: i, start: i * 36, size: 36})),
      setOptions: (opts: {count?: number}) => {
        if (opts.count !== undefined && opts.count !== currentCount) {
          currentCount = opts.count;
          emit?.(buildValue());
        }
      },
    });
    return {
      subscribe: (fn: (v: unknown) => void) => {
        emit = fn;
        fn(buildValue());
        return () => {
          emit = null;
        };
      },
    };
  },
}));

import PortForwardPage from "../../routes/portforwards/PortForwardPage.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";

function saved(id: string, extra: Record<string, unknown> = {}) {
  return {
    id,
    resource: "my-pod",
    namespace: "default",
    targetKind: "pod",
    targetName: "my-pod",
    targetGVR: "",
    localPort: 8080,
    remotePort: 80,
    enabled: true,
    ...extra,
  };
}

function live(id: string, status: string, extra: Record<string, unknown> = {}) {
  return {...saved(id), contextName: "test-ctx", status, ...extra};
}

function gridTemplate(el: HTMLElement): string {
  return el.getAttribute("style")?.match(/grid-template-columns:\s*([^;]+)/)?.[1].trim() ?? "";
}

function lastTrackPx(template: string): number {
  return Number(template.match(/(\d+(?:\.\d+)?)px$/)?.[1] ?? Number.NaN);
}

async function renderPage() {
  render(PortForwardPage, {props: {params: {ctx: "test-ctx"}}});
  await waitFor(() => expect(mockListForwards).toHaveBeenCalledWith("test-ctx"));
}

describe("PortForwardPage", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockVisibleColumns.value = [
      {name: "Target", expr: "target", renderType: "text"},
      {name: "Remote Port", expr: "remotePortDisplay", renderType: "text"},
      {name: "Status", expr: "statusLabel", renderType: "badge"},
      {name: "Message", expr: "error", renderType: "text"},
    ];
    mockSortState.value = null;
    mockListSaved.mockResolvedValue([]);
    mockListForwards.mockResolvedValue([]);
  });

  it("shows each forward's real state and reason", async () => {
    mockListSaved.mockResolvedValue([
      saved("gone"),
      saved("retrying", {targetName: "api"}),
      saved("off", {enabled: false, targetName: "db"}),
    ]);
    mockListForwards.mockResolvedValue([
      live("gone", "target-gone", {error: "pod my-pod no longer exists"}),
      live("retrying", "reconnecting", {targetName: "api", error: "connection refused"}),
    ]);

    await renderPage();

    await waitFor(() => expect(screen.getByText("Target gone")).toBeTruthy());
    expect(screen.getByText("pod my-pod no longer exists")).toBeTruthy();
    expect(screen.getByText("Reconnecting")).toBeTruthy();
    expect(screen.getByText("connection refused")).toBeTruthy();
    expect(screen.getByText("Stopped")).toBeTruthy();
  });

  it("shows the resolved pod port of a Service forward", async () => {
    mockListSaved.mockResolvedValue([saved("svc", {targetKind: "selector", targetGVR: "core.v1.services", targetName: "web"})]);
    mockListForwards.mockResolvedValue([live("svc", "active", {targetKind: "selector", podPort: 8080, podName: "web-a"})]);

    await renderPage();

    await waitFor(() => expect(screen.getByText("services/web")).toBeTruthy());
    expect(screen.getByText("80 → 8080")).toBeTruthy();
  });

  it("Stop disables a running forward", async () => {
    mockListSaved.mockResolvedValue([saved("f1")]);
    mockListForwards.mockResolvedValue([live("f1", "active")]);
    await renderPage();

    await fireEvent.click(await screen.findByTitle("Stop"));

    expect(mockSetEnabled).toHaveBeenCalledWith("test-ctx", "f1", false);
  });

  it("Start enables a stopped forward", async () => {
    mockListSaved.mockResolvedValue([saved("f1", {enabled: false})]);
    await renderPage();

    await fireEvent.click(await screen.findByTitle("Start"));

    expect(mockConnectSaved).toHaveBeenCalledWith("test-ctx", "f1");
  });

  it("offers Retry and Stop for a forward whose target is gone", async () => {
    mockListSaved.mockResolvedValue([saved("f1")]);
    mockListForwards.mockResolvedValue([live("f1", "target-gone", {error: "pod my-pod no longer exists"})]);
    await renderPage();

    await fireEvent.click(await screen.findByTitle("Retry"));
    expect(mockConnectSaved).toHaveBeenCalledWith("test-ctx", "f1");
    expect(screen.getByTitle("Stop")).toBeTruthy();
  });

  it("sizes the actions column to fit the row with the most buttons", async () => {
    mockListSaved.mockResolvedValue([saved("gone"), saved("off", {enabled: false, targetName: "db"})]);
    mockListForwards.mockResolvedValue([live("gone", "target-gone")]);
    await renderPage();

    const cell = (await screen.findByTitle("Retry")).parentElement as HTMLElement;
    const buttons = Array.from(cell.querySelectorAll("button"));
    expect(buttons.map((b) => b.title)).toEqual(["Retry", "Stop", "Copy URL", "Remove"]);
    // The width below assumes p-1 icon buttons with 13px icons, gap-1 apart.
    expect(cell.className).toContain("gap-1");
    for (const b of buttons) {
      expect(b.className.split(" ")).toContain("p-1");
      expect(b.querySelector("svg")?.getAttribute("width")).toBe("13");
    }

    const needed = buttons.length * (13 + 2 * 4) + (buttons.length - 1) * 4;
    const templates = new Set(Array.from(document.querySelectorAll<HTMLElement>(".grid.flex-1"), gridTemplate));
    expect(templates.size).toBe(1);
    expect(lastTrackPx(gridTemplate(cell.parentElement as HTMLElement))).toBeGreaterThanOrEqual(needed);
  });

  it("Remove deletes the saved forward and drops the row", async () => {
    mockListSaved.mockResolvedValue([saved("f1")]);
    mockListForwards.mockResolvedValue([live("f1", "active")]);
    await renderPage();
    await screen.findByText("Active");

    mockListSaved.mockResolvedValue([]);
    mockListForwards.mockResolvedValue([]);
    await fireEvent.click(screen.getByTitle("Remove"));

    expect(mockRemove).toHaveBeenCalledWith("test-ctx", "f1");
    await waitFor(() => expect(screen.queryByText("Active")).toBeNull());
  });

  it("reports a failed action", async () => {
    mockListSaved.mockResolvedValue([saved("f1", {enabled: false})]);
    mockConnectSaved.mockRejectedValueOnce(new Error("local port 8080 is not available"));
    await renderPage();

    await fireEvent.click(await screen.findByTitle("Start"));

    await waitFor(() => expect(notificationStore.error).toHaveBeenCalledWith("Failed to start port forward", expect.stringContaining("8080")));
  });

  it("New Port Forward button opens dialog", async () => {
    render(PortForwardPage, {props: {params: {ctx: "test-ctx"}}});

    await fireEvent.click(screen.getByText("New Port Forward"));

    await waitFor(() => expect(screen.queryAllByText("Cancel").length).toBeGreaterThan(0));
  });
});
