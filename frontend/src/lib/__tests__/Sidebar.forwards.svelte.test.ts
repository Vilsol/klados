import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, screen, waitFor} from "@testing-library/svelte";
import {Events} from "@wailsio/runtime";
import Sidebar from "$lib/components/Sidebar.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";
import {sessionStore} from "$lib/stores/session.svelte";

const {mockListForwards} = vi.hoisted(() => ({mockListForwards: vi.fn()}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  ListAPIResources: vi.fn().mockResolvedValue([]),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/portforwardservice.js", () => ({
  ListForwards: mockListForwards,
  StopForward: vi.fn(),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({
  GetPluginSidebarEntries: vi.fn().mockResolvedValue([]),
}));

const active = {
  id: "f1",
  contextName: "ctx",
  namespace: "default",
  targetKind: "pod",
  targetName: "api",
  localPort: 8080,
  remotePort: 80,
  enabled: true,
  status: "active",
};

describe("Sidebar port forwards", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    sessionStore.sidebarCollapsed = false;
    mockListForwards.mockResolvedValue([active]);
  });

  afterEach(() => {
    clusterStore.activeContext = null;
    clusterStore.connectionStatus = {};
  });

  it("lists the running forwards of the active connected context", async () => {
    clusterStore.connectionStatus = {ctx: "connected"};
    clusterStore.activeContext = "ctx";
    render(Sidebar);

    await waitFor(() => expect(screen.getByText("8080→api")).toBeTruthy());
    expect(screen.queryByText("No active forwards")).toBeNull();
  });

  it("is not emptied by a late list for the context it switched away from", async () => {
    let resolveOther: (v: unknown[]) => void = () => {};
    mockListForwards.mockImplementation((ctxName: string) =>
      ctxName === "other" ? new Promise((r) => (resolveOther = r)) : Promise.resolve([active]),
    );
    clusterStore.connectionStatus = {ctx: "connected", other: "connected"};
    clusterStore.activeContext = "other";
    render(Sidebar);
    await new Promise((r) => setTimeout(r, 0));
    clusterStore.activeContext = "ctx";
    await waitFor(() => expect(screen.getByText("8080→api")).toBeTruthy());

    resolveOther([]);
    await new Promise((r) => setTimeout(r, 20));

    expect(screen.queryByText("No active forwards")).toBeNull();
    expect(screen.getByText("8080→api")).toBeTruthy();
  });

  it("keeps listing them after an updated event", async () => {
    const handlers: ((ev: {data?: unknown}) => void)[] = [];
    vi.mocked(Events.On).mockImplementation(((name: string, cb: (ev: {data?: unknown}) => void) => {
      if (name === "portforward:ctx:updated") {
        handlers.push(cb);
      }
      return vi.fn();
    }) as unknown as typeof Events.On);
    clusterStore.connectionStatus = {ctx: "connected"};
    clusterStore.activeContext = "ctx";
    render(Sidebar);
    await waitFor(() => expect(screen.getByText("8080→api")).toBeTruthy());

    for (const h of handlers) {
      h({data: [active]});
    }

    await new Promise((r) => setTimeout(r, 20));
    expect(screen.getByText("8080→api")).toBeTruthy();
  });
});
