import {describe, it, expect, vi, beforeEach} from "vitest";
import {clusterStore, ConnectionStatus} from "$lib/stores/cluster.svelte";

// Mock the binding module
vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice.js", () => ({
  ListContexts: vi.fn(),
  Connect: vi.fn(),
  Disconnect: vi.fn(),
  Activate: vi.fn().mockResolvedValue(undefined),
  Deactivate: vi.fn().mockResolvedValue(undefined),
  ListNamespaces: vi.fn(),
  CreateNamespace: vi.fn(),
  DeleteNamespace: vi.fn(),
  SwitchNamespace: vi.fn(),
  GetActiveNamespace: vi.fn().mockResolvedValue(""),
  GetStatus: vi.fn(),
  ListKubeconfigIssues: vi.fn().mockResolvedValue({errors: [], shadowed: []}),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({
  SetReadOnly: vi.fn().mockResolvedValue(undefined),
  SetLastActiveContext: vi.fn().mockResolvedValue(undefined),
  LogFrontend: vi.fn().mockResolvedValue(undefined),
  GetStreamingConfig: vi.fn().mockResolvedValue({port: 0, token: ""}),
  GetClusterHealth: vi.fn(),
  SaveUIState: vi.fn(),
  GetSession: vi.fn(),
  BrowseKubeconfigFile: vi.fn(),
  BrowsePluginFile: vi.fn(),
  BrowseManifestFile: vi.fn(),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetConfig: vi.fn().mockResolvedValue({readOnly: false}),
}));

const liveNs = vi.hoisted(() => ({opened: [] as {context: string; onNames: (names: string[]) => void; closed: boolean}[]}));
vi.mock("$lib/realtime/index", () => ({realtimeClient: () => ({})}));
vi.mock("$lib/realtime/namespace-list.svelte", () => ({
  LiveNamespaces: class {
    readonly context: string;
    readonly #entry: {context: string; onNames: (names: string[]) => void; closed: boolean};
    constructor(_client: unknown, context: string, onNames: (names: string[]) => void) {
      this.context = context;
      this.#entry = {context, onNames, closed: false};
      liveNs.opened.push(this.#entry);
    }
    close() {
      this.#entry.closed = true;
    }
  },
}));

import {
  ListContexts,
  Connect,
  Disconnect,
  Activate,
  Deactivate,
  ListNamespaces,
  ListKubeconfigIssues,
} from "$api/github.com/Vilsol/klados/internal/services/clusterservice";
import {SetLastActiveContext} from "$api/github.com/Vilsol/klados/internal/services/appservice";
import {GetConfig} from "$api/github.com/Vilsol/klados/internal/services/configservice.js";
import {Events} from "@wailsio/runtime";

const mockedListContexts = vi.mocked(ListContexts);
const mockedConnect = vi.mocked(Connect);
const mockedDisconnect = vi.mocked(Disconnect);
const mockedActivate = vi.mocked(Activate);
const mockedDeactivate = vi.mocked(Deactivate);
const mockedSetLastActive = vi.mocked(SetLastActiveContext);
const mockedListNamespaces = vi.mocked(ListNamespaces);
const mockedEventsOn = vi.mocked(Events.On);

function invokeStatusHandler(ctx: string, status: string) {
  const call = mockedEventsOn.mock.calls.find((c) => c[0] === `status:${ctx}:connection`);
  if (!call) throw new Error(`no status handler for ${ctx}`);
  (call[1] as (e: unknown) => void)({data: status});
}

describe("clusterStore", () => {
  beforeEach(async () => {
    // Tear down any namespace watch left active by the previous test before
    // clearing mock call history.
    await clusterStore.setActiveContext(null);
    vi.clearAllMocks();
    liveNs.opened = [];
    clusterStore.contexts = [];
    clusterStore.activeContext = null;
    clusterStore.selectedNamespaces = {};
    clusterStore.namespaces = {};
    clusterStore.connectionStatus = {};
    clusterStore.heldNames = [];
  });

  it("loadContexts populates contexts and status, keyed by id", async () => {
    mockedListContexts.mockResolvedValue([
      {id: "k1", name: "prod", displayName: "prod · a.yaml", cluster: "c1", user: "u1", namespace: "default", status: ConnectionStatus.StatusConnected},
      {id: "k2", name: "prod", displayName: "prod · b.yaml", cluster: "c2", user: "u2", namespace: "ns2", status: ConnectionStatus.StatusDisconnected},
    ] as never);

    await clusterStore.loadContexts();

    expect(clusterStore.contexts).toHaveLength(2);
    expect(clusterStore.connectionStatus).toEqual({k1: "connected", k2: "disconnected"});
    const topics = mockedEventsOn.mock.calls.map((c) => c[0]);
    for (const t of ["status:k1:connection", "status:k2:connection", "metadata:k2:cluster", "cluster:k2:permissions"]) {
      expect(topics).toContain(t);
    }
    expect(topics).not.toContain("status:prod:connection");
    expect(clusterStore.label("k2")).toBe("prod · b.yaml");
    expect(clusterStore.label("gone")).not.toContain("gone");
  });

  it("a context that leaves the list stops being the active one", async () => {
    mockedListContexts.mockResolvedValue([
      {id: "k1", name: "prod", displayName: "prod", status: ConnectionStatus.StatusConnected},
    ] as never);
    await clusterStore.loadContexts();
    expect(clusterStore.activeContext).toBe("k1");

    mockedListContexts.mockResolvedValue([] as never);
    await clusterStore.loadContexts();

    expect(clusterStore.activeContext).toBeNull();
    expect(clusterStore.connectionStatus).toEqual({});
    expect(mockedDeactivate).toHaveBeenCalledWith("k1");
  });

  it("reads held names from the config and keys their state by name", async () => {
    vi.mocked(GetConfig).mockResolvedValueOnce({readOnly: false, heldContextNames: ["prod"]} as never);
    mockedListContexts.mockResolvedValue([
      {id: "k1", name: "prod", status: ConnectionStatus.StatusDisconnected},
      {id: "k2", name: "prod", status: ConnectionStatus.StatusDisconnected},
      {id: "k3", name: "dev", status: ConnectionStatus.StatusDisconnected},
    ] as never);
    await clusterStore.loadContexts();

    expect(clusterStore.heldNames).toEqual(["prod"]);
    expect(clusterStore.stateKey("k1")).toBe("prod");
    expect(clusterStore.stateKey("k2")).toBe("k2");
    expect(clusterStore.stateKey("k3")).toBe("k3");
    expect(clusterStore.contextOfStateKey("prod")?.id).toBe("k1");
    expect(clusterStore.migrateRef("prod")).toBe("k1");
    expect(clusterStore.migrateRef("dev")).toBe("k3");
  });

  it("loadContexts fetches kubeconfig problems", async () => {
    const issues = {
      errors: [{path: "/kube/bad.yaml", error: "/kube/bad.yaml: not a valid kubeconfig"}],
      shadowed: [{name: "prod", sourcePath: "/kube/b.yaml", hiddenBy: "/kube/a.yaml"}],
    };
    mockedListContexts.mockResolvedValue([] as never);
    vi.mocked(ListKubeconfigIssues).mockResolvedValueOnce(issues as never);

    await clusterStore.loadContexts();

    await vi.waitFor(() => expect(clusterStore.kubeconfigIssues).toEqual(issues));
  });

  it("connect updates status without auto-setting active context", async () => {
    mockedConnect.mockResolvedValue(undefined);
    mockedListNamespaces.mockResolvedValue(["default", "kube-system"] as never);

    await clusterStore.connect("ctx1");

    expect(mockedConnect).toHaveBeenCalledWith("ctx1");
    expect(clusterStore.connectionStatus.ctx1).toBe("connected");
    expect(clusterStore.activeContext).toBeNull();
    expect(mockedActivate).not.toHaveBeenCalled();
    expect(clusterStore.getNamespaces("ctx1")).toEqual(["default", "kube-system"]);
  });

  it("connect does not override activeContext when already set", async () => {
    clusterStore.activeContext = "ctx1";
    mockedConnect.mockResolvedValue(undefined);
    mockedListNamespaces.mockResolvedValue([] as never);

    await clusterStore.connect("ctx2");

    expect(clusterStore.activeContext).toBe("ctx1");
    expect(clusterStore.connectionStatus.ctx2).toBe("connected");
  });

  it("setActiveContext activates new and deactivates previous", async () => {
    clusterStore.activeContext = "ctx1";

    await clusterStore.setActiveContext("ctx2");

    expect(mockedDeactivate).toHaveBeenCalledWith("ctx1");
    expect(mockedActivate).toHaveBeenCalledWith("ctx2");
    expect(mockedSetLastActive).toHaveBeenCalledWith("ctx2");
    expect(clusterStore.activeContext).toBe("ctx2");
  });

  it("setActiveContext is no-op when same context", async () => {
    clusterStore.activeContext = "ctx1";

    await clusterStore.setActiveContext("ctx1");

    expect(mockedActivate).not.toHaveBeenCalled();
    expect(mockedDeactivate).not.toHaveBeenCalled();
  });

  it("setActiveContext(null) deactivates current and persists empty", async () => {
    clusterStore.activeContext = "ctx1";

    await clusterStore.setActiveContext(null);

    expect(mockedDeactivate).toHaveBeenCalledWith("ctx1");
    expect(mockedActivate).not.toHaveBeenCalled();
    expect(mockedSetLastActive).toHaveBeenCalledWith("");
    expect(clusterStore.activeContext).toBeNull();
  });

  it("connect sets error status on failure", async () => {
    mockedConnect.mockRejectedValue(new Error("fail"));

    await clusterStore.connect("ctx1");

    expect(clusterStore.connectionStatus.ctx1).toBe("error");
  });

  it("disconnect clears active context", async () => {
    clusterStore.activeContext = "ctx1";
    clusterStore.namespaces = {ctx1: ["default"]};
    mockedDisconnect.mockResolvedValue(undefined);

    await clusterStore.disconnect("ctx1");

    expect(mockedDisconnect).toHaveBeenCalledWith("ctx1");
    expect(clusterStore.connectionStatus.ctx1).toBe("disconnected");
    expect(clusterStore.activeContext).toBeNull();
    expect(clusterStore.getNamespaces("ctx1")).toEqual([]);
  });

  it("disconnect preserves other connected context as active", async () => {
    clusterStore.activeContext = "ctx1";
    clusterStore.connectionStatus = {ctx1: "connected", ctx2: "connected"};
    mockedDisconnect.mockResolvedValue(undefined);

    await clusterStore.disconnect("ctx1");

    expect(clusterStore.activeContext).toBe("ctx2");
  });

  it("setActiveContext opens a namespace view for the new context", async () => {
    await clusterStore.setActiveContext("ctx1");

    expect(liveNs.opened.map((v) => v.context)).toEqual(["ctx1"]);
    liveNs.opened[0].onNames(["default", "new-ns"]);
    expect(clusterStore.getNamespaces("ctx1")).toEqual(["default", "new-ns"]);
  });

  it("switching active context closes the previous namespace view", async () => {
    await clusterStore.setActiveContext("ctx1");
    await clusterStore.setActiveContext("ctx2");

    expect(liveNs.opened.map((v) => [v.context, v.closed])).toEqual([
      ["ctx1", true],
      ["ctx2", false],
    ]);
  });

  it("setNamespaces updates selected namespaces per context", async () => {
    await clusterStore.setNamespaces("ctx1", ["kube-system"]);

    expect(clusterStore.getSelectedNamespaces("ctx1")).toEqual(["kube-system"]);
    expect(clusterStore.getSelectedNamespaces("ctx2")).toEqual([]);
  });

  it("reconnect of the active context reopens the namespace view", async () => {
    mockedListContexts.mockResolvedValue([
      {id: "ctx1", name: "ctx1", cluster: "c1", user: "u1", namespace: "default", status: ConnectionStatus.StatusConnected},
    ] as never);
    await clusterStore.loadContexts(); // registers status handler + auto-restores ctx1
    const before = liveNs.opened.length;

    invokeStatusHandler("ctx1", "error");
    invokeStatusHandler("ctx1", "connected");

    await vi.waitFor(() => expect(liveNs.opened.length).toBe(before + 1));
    expect(liveNs.opened.at(-2)?.closed).toBe(true);
    expect(liveNs.opened.at(-1)).toMatchObject({context: "ctx1", closed: false});
  });
});
