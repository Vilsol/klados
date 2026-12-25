import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, fireEvent, waitFor} from "@testing-library/svelte";
import {Events} from "@wailsio/runtime";

const {mockListSaved, mockListForwards, mockSetEnabled, mockRemove, mockConnectSaved, mockStartForward, mockCopyText} = vi.hoisted(() => ({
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
  mockCopyText: vi.fn().mockResolvedValue(undefined),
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

vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {
    setActiveContext: vi.fn(),
    getSelectedNamespaces: vi.fn().mockReturnValue([]),
    homeNamespace: () => "default",
    canMutate: vi.fn().mockReturnValue(false),
    label: vi.fn().mockReturnValue("prod"),
  },
}));

vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {
    push: vi.fn(),
    error: vi.fn(),
  },
}));

vi.mock("@klados/ui", () => ({
  Combobox: vi.fn(),
  copyText: mockCopyText,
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

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((r) => {
    resolve = r;
  });
  return {promise, resolve};
}

function gridTemplate(el: HTMLElement): string {
  return el.getAttribute("style")?.match(/grid-template-columns:\s*([^;]+)/)?.[1].trim() ?? "";
}

function lastTrackPx(template: string): number {
  return Number(template.match(/(\d+(?:\.\d+)?)px$/)?.[1] ?? Number.NaN);
}

function rows(): HTMLElement[] {
  return Array.from(document.querySelectorAll<HTMLElement>("[data-col='Target']")).map((c) => c.closest<HTMLElement>(".group")!);
}

function cellText(row: HTMLElement, col: string): string {
  return row.querySelector(`[data-col='${col}']`)?.textContent?.trim() ?? "";
}

function actionTitles(row: HTMLElement): string[] {
  return Array.from(row.querySelectorAll("button")).map((b) => b.title);
}

function emitUpdated() {
  for (const [topic, cb] of vi.mocked(Events.On).mock.calls) {
    if (topic === "portforward:test-ctx:updated") {
      (cb as (e: {data?: unknown}) => void)({data: undefined});
    }
  }
}

async function renderPage() {
  render(PortForwardPage, {props: {params: {ctx: "test-ctx"}}});
  await waitFor(() => expect(mockListForwards).toHaveBeenCalledWith("test-ctx"));
}

async function renderRows(savedList: unknown[], liveList: unknown[] = []) {
  mockListSaved.mockResolvedValue(savedList);
  mockListForwards.mockResolvedValue(liveList);
  await renderPage();
  await waitFor(() => expect(rows().length).toBe(savedList.length));
  return rows();
}

describe("PortForwardPage", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockListSaved.mockResolvedValue([]);
    mockListForwards.mockResolvedValue([]);
  });

  it("does not render through the descriptor registry or the column store", async () => {
    const src = (await import("../../routes/portforwards/PortForwardPage.svelte?raw")).default;
    expect(src).not.toMatch(/\$lib\/registry/);
    expect(src).not.toMatch(/registerVirtual|columnStore/);
  });

  it("renders the columns in order", async () => {
    await renderRows([saved("f1")]);
    const headers = Array.from(document.querySelectorAll<HTMLElement>("[data-header-col]"), (h) => h.dataset.headerCol);
    expect(headers).toEqual(["Target", "Namespace", "Local Port", "Remote Port", "Pod", "Status", "Message"]);
  });

  it("has no selection checkboxes and no row context menu", async () => {
    const [row] = await renderRows([saved("f1")], [live("f1", "active")]);
    expect(screen.queryByLabelText("Select")).toBeNull();
    expect(screen.queryByLabelText("Select all")).toBeNull();
    await fireEvent.contextMenu(row);
    expect(screen.queryByText("Copy YAML")).toBeNull();
    expect(screen.queryByText("View YAML")).toBeNull();
  });

  it("offers only the header controls that work here: sort and auto-fit, no pin, hide or drag", async () => {
    await renderRows([saved("f1")]);
    const header = document.querySelector<HTMLElement>('[data-header-col="Status"]');
    expect(header?.parentElement?.getAttribute("aria-describedby")).toBe("dnd-zone-drag-disabled");
    await fireEvent.contextMenu(header?.querySelector("[role=button]") as HTMLElement);
    expect(screen.getByText("Sort ascending")).toBeTruthy();
    expect(screen.getByText("Auto-fit width")).toBeTruthy();
    expect(screen.queryByText("Pin to left")).toBeNull();
    expect(screen.queryByText("Hide column")).toBeNull();
  });

  it("shows each forward's real state and reason", async () => {
    await renderRows(
      [saved("gone"), saved("retrying", {targetName: "api"}), saved("off", {enabled: false, targetName: "db"})],
      [
        live("gone", "target-gone", {error: "pod my-pod no longer exists"}),
        live("retrying", "reconnecting", {targetName: "api", error: "connection refused"}),
      ],
    );

    expect(screen.getByText("Target gone")).toBeTruthy();
    expect(screen.getByText("pod my-pod no longer exists")).toBeTruthy();
    expect(screen.getByText("Reconnecting")).toBeTruthy();
    expect(screen.getByText("connection refused")).toBeTruthy();
    expect(screen.getByText("Stopped")).toBeTruthy();
  });

  it("shows an enabled forward without live state as connecting", async () => {
    const [row] = await renderRows([saved("f1")]);
    expect(cellText(row, "Status")).toBe("Connecting");
  });

  it("fills every cell from the saved and live forward", async () => {
    const [row] = await renderRows(
      [saved("f1", {namespace: "apps", localPort: 0, remotePort: 443})],
      [live("f1", "active", {namespace: "apps", localPort: 34567, remotePort: 443, podName: "my-pod-xyz"})],
    );
    expect(cellText(row, "Target")).toBe("pods/my-pod");
    expect(cellText(row, "Namespace")).toBe("apps");
    expect(cellText(row, "Local Port")).toBe("34567");
    expect(cellText(row, "Remote Port")).toBe("443");
    expect(cellText(row, "Pod")).toBe("my-pod-xyz");
    expect(cellText(row, "Status")).toBe("Active");
    expect(cellText(row, "Message")).toBe("");
  });

  it("shows auto for a forward with no local port yet", async () => {
    const [row] = await renderRows([saved("f1", {enabled: false, localPort: 0})]);
    expect(cellText(row, "Local Port")).toBe("auto");
  });

  it("hides the pod and message of a stopped forward", async () => {
    const [row] = await renderRows([saved("f1", {enabled: false})], [live("f1", "failed", {podName: "my-pod", error: "boom"})]);
    expect(cellText(row, "Pod")).toBe("");
    expect(cellText(row, "Message")).toBe("");
    expect(cellText(row, "Status")).toBe("Stopped");
  });

  it("shows the resolved pod port of a Service forward", async () => {
    await renderRows(
      [saved("svc", {targetKind: "selector", targetGVR: "core.v1.services", targetName: "web"})],
      [live("svc", "active", {targetKind: "selector", podPort: 8080, podName: "web-a"})],
    );

    expect(screen.getByText("services/web")).toBeTruthy();
    expect(screen.getByText("80 → 8080")).toBeTruthy();
  });

  it("shows only the remote port when the pod port matches it", async () => {
    const [row] = await renderRows([saved("f1")], [live("f1", "active", {podPort: 80})]);
    expect(cellText(row, "Remote Port")).toBe("80");
  });

  it("renders the status as a toned badge", async () => {
    await renderRows([saved("a"), saved("b"), saved("c", {enabled: false})], [live("a", "active"), live("b", "failed")]);
    expect(screen.getByText("Active").className).toContain("text-accent");
    expect(screen.getByText("Failed").className).toContain("text-destructive");
    expect(screen.getByText("Stopped").className).toContain("border-border");
  });

  it("offers Start for a stopped forward", async () => {
    const [row] = await renderRows([saved("f1", {enabled: false})]);
    expect(actionTitles(row)).toEqual(["Start", "Copy URL", "Remove"]);

    await fireEvent.click(screen.getByTitle("Start"));

    expect(mockConnectSaved).toHaveBeenCalledWith("test-ctx", "f1");
  });

  it.each(["active", "connecting", "reconnecting", "waiting"])("offers Stop for a %s forward", async (status) => {
    const [row] = await renderRows([saved("f1")], [live("f1", status)]);
    expect(actionTitles(row)).toEqual(["Stop", "Copy URL", "Remove"]);

    await fireEvent.click(screen.getByTitle("Stop"));

    expect(mockSetEnabled).toHaveBeenCalledWith("test-ctx", "f1", false);
  });

  it.each(["target-gone", "failed"])("offers Retry and Stop for a %s forward", async (status) => {
    const [row] = await renderRows([saved("f1")], [live("f1", status, {error: "pod my-pod no longer exists"})]);
    expect(actionTitles(row)).toEqual(["Retry", "Stop", "Copy URL", "Remove"]);

    await fireEvent.click(screen.getByTitle("Retry"));
    expect(mockConnectSaved).toHaveBeenCalledWith("test-ctx", "f1");

    await fireEvent.click(screen.getByTitle("Stop"));
    expect(mockSetEnabled).toHaveBeenCalledWith("test-ctx", "f1", false);
  });

  it("offers Copy URL only once the forward has a local port", async () => {
    const [row] = await renderRows([saved("f1", {localPort: 0})], [live("f1", "connecting", {localPort: 0})]);
    expect(actionTitles(row)).toEqual(["Stop", "Remove"]);
  });

  it("Copy URL copies the localhost URL", async () => {
    await renderRows([saved("f1", {localPort: 0})], [live("f1", "active", {localPort: 34567})]);

    await fireEvent.click(screen.getByTitle("Copy URL"));

    await waitFor(() => expect(notificationStore.push).toHaveBeenCalledWith("URL copied", "success"));
    expect(mockCopyText).toHaveBeenCalledWith("http://localhost:34567");
  });

  it("Remove drops the row at once and deletes the saved forward", async () => {
    await renderRows([saved("f1"), saved("f2", {targetName: "other"})], [live("f1", "active"), live("f2", "active")]);
    const pending = deferred<void>();
    mockRemove.mockReturnValueOnce(pending.promise);
    mockListSaved.mockResolvedValue([saved("f2", {targetName: "other"})]);

    await fireEvent.click(rows()[0].querySelector<HTMLElement>("[title='Remove']")!);

    expect(mockRemove).toHaveBeenCalledWith("test-ctx", "f1");
    expect(rows().map((r) => cellText(r, "Target"))).toEqual(["pods/other"]);
    pending.resolve();
    await waitFor(() => expect(mockListSaved).toHaveBeenCalledTimes(2));
    expect(rows().map((r) => cellText(r, "Target"))).toEqual(["pods/other"]);
  });

  it("reports a failed action", async () => {
    mockConnectSaved.mockRejectedValueOnce(new Error("local port 8080 is not available"));
    await renderRows([saved("f1", {enabled: false})]);

    await fireEvent.click(screen.getByTitle("Start"));

    await waitFor(() => expect(notificationStore.error).toHaveBeenCalledWith("Failed to start port forward", expect.stringContaining("8080")));
  });

  it("row actions are labelled buttons reachable by keyboard", async () => {
    await renderRows([saved("f1")], [live("f1", "active")]);
    for (const name of ["Stop", "Copy URL", "Remove"]) {
      const button = screen.getByRole("button", {name});
      expect(button.getAttribute("type")).toBe("button");
      expect(button.tabIndex).toBe(0);
    }
  });

  it("sizes the actions column to fit the row with the most buttons", async () => {
    await renderRows([saved("gone"), saved("off", {enabled: false, targetName: "db"})], [live("gone", "target-gone")]);

    const cell = screen.getByTitle("Retry").parentElement as HTMLElement;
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

  it("sorts by a column, numbers numerically", async () => {
    await renderRows([
      saved("a", {targetName: "a", localPort: 9000}),
      saved("b", {targetName: "b", localPort: 80}),
      saved("c", {targetName: "c", localPort: 1234}),
    ]);
    const header = document.querySelector<HTMLElement>("[data-header-col='Local Port'] [role='button']")!;

    await fireEvent.click(header);
    expect(rows().map((r) => cellText(r, "Local Port"))).toEqual(["80", "1234", "9000"]);

    await fireEvent.click(header);
    expect(rows().map((r) => cellText(r, "Local Port"))).toEqual(["9000", "1234", "80"]);
  });

  it("refreshes on the context's updated event", async () => {
    await renderRows([saved("f1", {enabled: false})]);
    mockListSaved.mockResolvedValue([saved("f1", {enabled: false}), saved("f2", {targetName: "new", enabled: false})]);

    emitUpdated();

    await waitFor(() => expect(rows().length).toBe(2));
  });

  it("picks up live state pushed through the store", async () => {
    const [row] = await renderRows([saved("f1")], [live("f1", "connecting")]);
    expect(cellText(row, "Status")).toBe("Connecting");
    mockListForwards.mockResolvedValue([live("f1", "active")]);

    emitUpdated();

    await waitFor(() => expect(cellText(rows()[0], "Status")).toBe("Active"));
  });

  it("refreshes when the window becomes visible again", async () => {
    await renderRows([saved("f1")]);
    expect(mockListSaved).toHaveBeenCalledTimes(1);

    document.dispatchEvent(new Event("visibilitychange"));

    await waitFor(() => expect(mockListSaved).toHaveBeenCalledTimes(2));
  });

  it("serialises a burst of refreshes into one follow-up", async () => {
    const first = deferred<unknown[]>();
    mockListSaved.mockReturnValueOnce(first.promise).mockResolvedValue([saved("f1"), saved("f2")]);
    render(PortForwardPage, {props: {params: {ctx: "test-ctx"}}});
    await waitFor(() => expect(mockListSaved).toHaveBeenCalledTimes(1));

    emitUpdated();
    emitUpdated();
    emitUpdated();
    expect(mockListSaved).toHaveBeenCalledTimes(1);

    first.resolve([saved("f1")]);
    await waitFor(() => expect(rows().length).toBe(2));
    await new Promise((r) => setTimeout(r, 20));
    expect(mockListSaved).toHaveBeenCalledTimes(2);
  });

  it("shows a loading skeleton, then the empty state", async () => {
    const first = deferred<unknown[]>();
    mockListSaved.mockReturnValueOnce(first.promise);
    render(PortForwardPage, {props: {params: {ctx: "test-ctx"}}});

    await waitFor(() => expect(document.querySelector(".animate-pulse")).not.toBeNull());

    first.resolve([]);
    await waitFor(() => expect(screen.getByText(/^No port forwards on this cluster/)).toBeTruthy());
    expect(document.querySelector(".animate-pulse")).toBeNull();
  });

  it("New Port Forward button opens dialog", async () => {
    render(PortForwardPage, {props: {params: {ctx: "test-ctx"}}});

    await fireEvent.click(screen.getByText("New Port Forward"));

    await waitFor(() => expect(screen.queryAllByText("Cancel").length).toBeGreaterThan(0));
  });
});
