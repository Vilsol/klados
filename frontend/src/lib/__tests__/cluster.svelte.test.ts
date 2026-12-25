import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {clusterStore, ConnectionStatus} from "$lib/stores/cluster.svelte";
import {notificationStore} from "$lib/stores/notification.svelte";
import {connectionLabel} from "$lib/utils/connection";

// Mock the binding module
vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice.js", () => ({
  ListContexts: vi.fn(),
  Connect: vi.fn(),
  Visit: vi.fn(),
  Disconnect: vi.fn(),
  Activate: vi.fn().mockResolvedValue(undefined),
  Deactivate: vi.fn().mockResolvedValue(undefined),
  ListNamespaces: vi.fn(),
  CreateNamespace: vi.fn(),
  DeleteNamespace: vi.fn(),
  SwitchNamespace: vi.fn(),
  GetActiveNamespace: vi.fn().mockResolvedValue(""),
  ListKubeconfigIssues: vi.fn().mockResolvedValue({errors: []}),
}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({
  SetReadOnly: vi.fn().mockResolvedValue(undefined),
  SetLastActiveContext: vi.fn().mockResolvedValue(undefined),
  LogFrontend: vi.fn().mockResolvedValue(undefined),
  GetStreamingConfig: vi.fn().mockResolvedValue({port: 0, token: ""}),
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
  Visit,
  Disconnect,
  Activate,
  Deactivate,
  ListNamespaces,
  ListKubeconfigIssues,
  GetActiveNamespace,
} from "$api/github.com/Vilsol/klados/internal/services/clusterservice";
import {SetLastActiveContext, SetReadOnly} from "$api/github.com/Vilsol/klados/internal/services/appservice";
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
    clearTimeout((clusterStore as unknown as {connectingTimer: ReturnType<typeof setTimeout> | undefined}).connectingTimer);
    (clusterStore as unknown as {connectingTimer: unknown}).connectingTimer = undefined;
    (clusterStore as unknown as {autoRestore: boolean}).autoRestore = true;
    (clusterStore as unknown as {popout: boolean}).popout = false;
    (clusterStore as unknown as {activated: string | null}).activated = null;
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
    for (const t of ["status:k1:connection", "status:k2:connection", "metadata:k2:cluster"]) {
      expect(topics).toContain(t);
    }
    expect(topics).not.toContain("status:prod:connection");
    expect(clusterStore.label("k2")).toBe("prod · b.yaml");
    expect(clusterStore.label("gone")).not.toContain("gone");
  });

  it("shows the backend's notice of kept settings applied by themselves, with the way to the kubeconfig problems, in the main window only", async () => {
    (clusterStore as unknown as {noticeUnsub: unknown}).noticeUnsub = null;
    mockedListContexts.mockResolvedValue([] as never);
    await clusterStore.loadContexts();
    const call = mockedEventsOn.mock.calls.find((c) => c[0] === "app:notice");
    expect(call).toBeDefined();
    const {notificationStore} = await import("$lib/stores/notification.svelte");
    const push = vi.spyOn(notificationStore, "push");
    const notice = (call?.[1] as (e: unknown) => void);
    notice({name: "app:notice", data: {level: "info", kind: "other", message: "x"}});
    expect(push).not.toHaveBeenCalled();
    notice({name: "app:notice", data: {level: "info", kind: "parked", message: "Settings kept for \"prod\" from before context ids. Into prod · b.yaml: read-only."}});
    expect(push).toHaveBeenCalledTimes(1);
    const [message, type, opts] = push.mock.calls[0] as [string, string, {actions: Array<{label: string; onClick: () => void}>}];
    expect(message).toContain("Into prod · b.yaml");
    expect(type).toBe("info");
    expect(opts.actions[0].label).toBe("Kubeconfig problems");
    clusterStore.issuesOpen = false;
    opts.actions[0].onClick();
    expect(clusterStore.issuesOpen).toBe(true);
    clusterStore.issuesOpen = false;
    clusterStore.enterPopout();
    notice({name: "app:notice", data: {level: "info", kind: "parked", message: "again"}});
    expect(push).toHaveBeenCalledTimes(1);
    push.mockRestore();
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

  it("never switches to another cluster, a same-named twin, when the viewed one leaves the list", async () => {
    mockedListContexts.mockResolvedValue([
      {id: "k1", name: "prod", displayName: "prod · a.yaml", status: ConnectionStatus.StatusConnected},
      {id: "k2", name: "prod", displayName: "prod · b.yaml", status: ConnectionStatus.StatusConnected},
    ] as never);
    await clusterStore.loadContexts();
    expect(clusterStore.activeContext).toBe("k1");

    mockedListContexts.mockResolvedValue([
      {id: "k2", name: "prod", displayName: "prod", status: ConnectionStatus.StatusConnected},
    ] as never);
    await clusterStore.loadContexts();
    expect(clusterStore.activeContext).toBeNull();

    // A connection event of the twin does not make it the viewed one either.
    invokeStatusHandler("k2", "connected");
    await Promise.resolve();
    expect(clusterStore.activeContext).toBeNull();
    expect(mockedActivate).not.toHaveBeenCalledWith("k2");
    expect(mockedSetLastActive).not.toHaveBeenCalledWith("k2");

    // Until the user picks one.
    await clusterStore.setActiveContext("k2");
    expect(clusterStore.activeContext).toBe("k2");
  });

  // A pop-out window loads the contexts for its own labels; it never makes
  // one the viewed context, activates it or records it as last active, so
  // the next start reconnects what the main window viewed.
  it("a pop-out never makes a context the viewed one or records it", async () => {
    clusterStore.enterPopout();
    mockedListContexts.mockResolvedValue([
      {id: "k1", name: "prod", displayName: "prod · a.yaml", status: ConnectionStatus.StatusConnected},
      {id: "k2", name: "prod", displayName: "prod · b.yaml", status: ConnectionStatus.StatusDisconnected},
    ] as never);
    await clusterStore.loadContexts();
    invokeStatusHandler("k2", "connected");
    await Promise.resolve();
    expect(clusterStore.activeContext).toBeNull();
    expect(mockedActivate).not.toHaveBeenCalled();
    expect(mockedSetLastActive).not.toHaveBeenCalled();
  });

  it("counts every finished load, so a caller can wait for the state to settle", async () => {
    mockedListContexts.mockResolvedValue([] as never);
    const before = clusterStore.settled;
    const load = clusterStore.loadContexts();
    expect(clusterStore.loading).toBe(1);
    await load;
    expect(clusterStore.loading).toBe(0);
    expect(clusterStore.settled).toBe(before + 1);
    mockedListContexts.mockRejectedValue(new Error("down"));
    await clusterStore.loadContexts();
    expect(clusterStore.settled).toBe(before + 2);
  });

  it("puts a saved namespace on the context it was read for, not the one switched to meanwhile", async () => {
    mockedListContexts.mockResolvedValue([
      {id: "k1", name: "a", status: ConnectionStatus.StatusConnected},
      {id: "k2", name: "b", status: ConnectionStatus.StatusConnected},
    ] as never);
    await clusterStore.setActiveContext("k1");
    let answer: (ns: string) => void = () => {};
    vi.mocked(GetActiveNamespace).mockImplementationOnce(() => new Promise((r) => (answer = r)) as never);
    const loading = clusterStore.loadContexts();
    await vi.waitFor(() => expect(GetActiveNamespace).toHaveBeenCalledWith("k1"));
    await clusterStore.setActiveContext("k2");
    answer("ns-of-k1");
    await loading;
    expect(clusterStore.getSelectedNamespaces("k2")).toEqual([]);
    expect(clusterStore.getSelectedNamespaces("k1")).toEqual(["ns-of-k1"]);
    expect(liveNs.opened.at(-1)).toMatchObject({context: "k2", closed: false});
  });

  it("a quick A, B, C leaves only C activated and last active", async () => {
    let finishDeactivate: () => void = () => {};
    mockedDeactivate.mockImplementationOnce(() => new Promise<void>((r) => (finishDeactivate = r)) as never);
    await clusterStore.setActiveContext("kA");
    const toB = clusterStore.setActiveContext("kB"); // waits in Deactivate(kA)
    const toC = clusterStore.setActiveContext("kC");
    finishDeactivate();
    await Promise.all([toB, toC]);
    expect(clusterStore.activeContext).toBe("kC");
    expect(mockedActivate).not.toHaveBeenCalledWith("kB");
    expect(mockedSetLastActive).toHaveBeenLastCalledWith("kC");
    expect(mockedSetLastActive).not.toHaveBeenCalledWith("kB");
    expect(liveNs.opened.filter((n) => !n.closed).map((n) => n.context)).toEqual(["kC"]);
  });

  it("takes back an activation that a newer switch overtook", async () => {
    let finishActivate: () => void = () => {};
    mockedActivate.mockImplementationOnce(() => new Promise<void>((r) => (finishActivate = r)) as never);
    const toB = clusterStore.setActiveContext("kB"); // waits in Activate(kB)
    await vi.waitFor(() => expect(mockedActivate).toHaveBeenCalledWith("kB"));
    const toC = clusterStore.setActiveContext("kC");
    finishActivate();
    await Promise.all([toB, toC]);
    expect(clusterStore.activeContext).toBe("kC");
    expect(mockedDeactivate).toHaveBeenCalledWith("kB");
    expect(mockedSetLastActive).not.toHaveBeenCalledWith("kB");
  });

  it("activates a cluster that is left and opened again at once, whatever the server is slow with", async () => {
    const server = {activated: null as string | null};
    let finishDeactivate: () => void = () => {};
    mockedActivate.mockImplementation((async (id: string) => {
      server.activated = id;
    }) as never);
    mockedDeactivate.mockImplementation((async (id: string) => {
      if (id === "kA") {
        await new Promise<void>((r) => (finishDeactivate = r));
      }
      if (server.activated === id) {
        server.activated = null;
      }
    }) as never);
    try {
      await clusterStore.setActiveContext("kA");
      const switches = [clusterStore.setActiveContext("kB"), clusterStore.setActiveContext("kA")];
      await new Promise((r) => setTimeout(r));
      finishDeactivate();
      await Promise.all(switches);
      expect(server.activated).toBe("kA");
    } finally {
      mockedActivate.mockReset().mockResolvedValue(undefined as never);
      mockedDeactivate.mockReset().mockResolvedValue(undefined as never);
    }
  });

  it("keeps the status that a cluster told while an older list was on its way", async () => {
    const listed = (status: number) => [{id: "k1", name: "prod", status}] as never;
    mockedListContexts.mockResolvedValue(listed(ConnectionStatus.StatusError));
    await clusterStore.loadContexts();
    let answer: (list: never) => void = () => {};
    mockedListContexts.mockImplementationOnce(() => new Promise((r) => (answer = r)) as never);
    const loading = clusterStore.loadContexts();
    invokeStatusHandler("k1", "connected");
    answer(listed(ConnectionStatus.StatusError));
    await loading;
    expect(clusterStore.connectionStatus.k1).toBe("connected");
  });

  it("keeps the contexts of the newest list, whichever answer comes last", async () => {
    let answer: (list: never) => void = () => {};
    mockedListContexts.mockImplementationOnce(() => new Promise((r) => (answer = r)) as never);
    const first = clusterStore.loadContexts();
    mockedListContexts.mockResolvedValue([{id: "kNew", name: "new", status: ConnectionStatus.StatusDisconnected}] as never);
    await clusterStore.loadContexts();
    answer([] as never);
    await first;
    expect(clusterStore.contexts.map((c) => c.id)).toEqual(["kNew"]);
  });

  it("is read-only as the user last clicked, whatever is on its way", async () => {
    mockedListContexts.mockResolvedValue([] as never);
    let answer: (cfg: never) => void = () => {};
    vi.mocked(GetConfig).mockImplementationOnce(() => new Promise((r) => (answer = r)) as never);
    const loading = clusterStore.loadContexts();
    await vi.waitFor(() => expect(GetConfig).toHaveBeenCalled());
    let save: () => void = () => {};
    vi.mocked(SetReadOnly).mockImplementationOnce(() => new Promise<void>((r) => (save = r)) as never);
    const clicks = [clusterStore.setReadOnly(false), clusterStore.setReadOnly(true)];
    await vi.waitFor(() => expect(SetReadOnly).toHaveBeenCalledExactlyOnceWith(false));
    answer({readOnly: false} as never);
    await loading;
    expect(clusterStore.isReadOnly).toBe(true);
    save();
    await Promise.all(clicks);
    expect(SetReadOnly).toHaveBeenLastCalledWith(true);
    clusterStore.isReadOnly = false;
  });

  it("hears the clusters while the rest of a list is loaded", async () => {
    mockedListContexts.mockResolvedValue([{id: "k1", name: "prod", status: ConnectionStatus.StatusError}] as never);
    let answer: (cfg: never) => void = () => {};
    vi.mocked(GetConfig).mockImplementationOnce(() => new Promise((r) => (answer = r)) as never);
    const loading = clusterStore.loadContexts();
    await vi.waitFor(() => expect(GetConfig).toHaveBeenCalled());
    invokeStatusHandler("k1", "connected");
    answer({readOnly: false} as never);
    await loading;
    expect(clusterStore.connectionStatus.k1).toBe("connected");
  });

  // Two browsers on one klados serve: the server has one state for both.
  it("has the server activate the viewed context again when another browser left it", async () => {
    mockedListContexts.mockResolvedValue([
      {id: "k1", name: "prod", status: ConnectionStatus.StatusConnected},
      {id: "k2", name: "dev", status: ConnectionStatus.StatusConnected},
    ] as never);
    await clusterStore.loadContexts();
    await clusterStore.setActiveContext("k1");
    mockedActivate.mockClear();
    const left = (id: string) =>
      mockedEventsOn.mock.calls.filter(([topic]) => topic === `cluster:${id}:deactivated`).at(-1)![1]({} as never);

    left("k2");
    left("k1");

    await vi.waitFor(() => expect(mockedActivate).toHaveBeenCalledExactlyOnceWith("k1"));
  });

  it("activates the cluster on screen, too, when a list says first that it is connected", async () => {
    mockedListContexts.mockResolvedValue([{id: "k1", name: "prod", status: ConnectionStatus.StatusDisconnected}] as never);
    await clusterStore.loadContexts();
    mockedActivate.mockRejectedValueOnce(new Error("not connected to prod"));
    await clusterStore.setActiveContext("k1");
    mockedActivate.mockClear();
    mockedListContexts.mockResolvedValue([{id: "k1", name: "prod", status: ConnectionStatus.StatusConnected}] as never);
    await clusterStore.loadContexts();
    expect(mockedActivate).toHaveBeenCalledExactlyOnceWith("k1");
  });

  it("keeps the namespace that the user picks while the saved one is read", async () => {
    mockedListContexts.mockResolvedValue([{id: "k1", name: "a", status: ConnectionStatus.StatusConnected}] as never);
    await clusterStore.setActiveContext("k1");
    let answer: (ns: string) => void = () => {};
    vi.mocked(GetActiveNamespace).mockImplementationOnce(() => new Promise((r) => (answer = r)) as never);
    const loading = clusterStore.loadContexts();
    await vi.waitFor(() => expect(GetActiveNamespace).toHaveBeenCalledWith("k1"));
    await clusterStore.setNamespaces("k1", []);
    answer("saved-before");
    await loading;
    expect(clusterStore.getSelectedNamespaces("k1")).toEqual([]);
  });

  it("reads everything again when the server is heard again after an interruption", async () => {
    (clusterStore as unknown as {openUnsub: unknown}).openUnsub = null;
    mockedListContexts.mockResolvedValue([{id: "k1", name: "a", status: ConnectionStatus.StatusConnected}] as never);
    await clusterStore.loadContexts();
    mockedActivate.mockClear();
    mockedListContexts.mockResolvedValue([{id: "k1", name: "a", status: ConnectionStatus.StatusError}] as never);
    const open = mockedEventsOn.mock.calls.find((c) => c[0] === "events:open");
    (open?.[1] as () => void)();
    await vi.waitFor(() => expect(clusterStore.connectionStatus.k1).toBe("error"));
    expect(mockedActivate).toHaveBeenCalledExactlyOnceWith("k1");
  });

  it("names the held parked settings that make a context read-only", async () => {
    mockedListContexts.mockResolvedValue([
      {id: "k1", name: "prod", status: ConnectionStatus.StatusDisconnected},
      {id: "k2", name: "prod", status: ConnectionStatus.StatusDisconnected},
      {id: "k3", name: "dev", status: ConnectionStatus.StatusDisconnected},
    ] as never);
    const held = {name: "prod", held: true, readOnly: true, reason: "", settings: {}, session: {}, contexts: []};
    vi.mocked(ListKubeconfigIssues).mockResolvedValueOnce({errors: [], parked: [held, {...held, name: "dev", readOnly: false}]} as never);
    await clusterStore.loadContexts();

    await vi.waitFor(() => expect(clusterStore.heldReadOnly("k2")?.name).toBe("prod"));
    expect(clusterStore.heldReadOnly("k1")?.name).toBe("prod");
    expect(clusterStore.heldReadOnly("k3")).toBeUndefined();
    expect(clusterStore.migrateRef("prod")).toBe("prod");
    expect(clusterStore.migrateRef("dev")).toBe("k3");
  });

  it("loadContexts fetches kubeconfig problems", async () => {
    const issues = {
      errors: [{path: "/kube/bad.yaml", error: "/kube/bad.yaml: not a valid kubeconfig"}],
    };
    mockedListContexts.mockResolvedValue([] as never);
    vi.mocked(ListKubeconfigIssues).mockResolvedValueOnce(issues as never);

    await clusterStore.loadContexts();

    await vi.waitFor(() => expect(clusterStore.kubeconfigIssues).toEqual(issues));
  });

  it("connect updates status without auto-setting active context", async () => {
    const contexts = [{id: "ctx1", name: "ctx1", status: ConnectionStatus.StatusConnected}] as never;
    clusterStore.contexts = contexts;
    mockedListContexts.mockResolvedValue(contexts);
    mockedConnect.mockResolvedValue(undefined);

    await clusterStore.connect("ctx1");

    expect(mockedConnect).toHaveBeenCalledWith("ctx1");
    expect(clusterStore.connectionStatus.ctx1).toBe("connected");
    expect(clusterStore.activeContext).toBeNull();
    expect(mockedActivate).not.toHaveBeenCalled();
  });

  it("connect does not override activeContext when already set", async () => {
    clusterStore.activeContext = "ctx1";
    const contexts = [{id: "ctx2", name: "ctx2", status: ConnectionStatus.StatusConnected}] as never;
    clusterStore.contexts = contexts;
    mockedListContexts.mockResolvedValue(contexts);
    mockedConnect.mockResolvedValue(undefined);

    await clusterStore.connect("ctx2");

    expect(clusterStore.activeContext).toBe("ctx1");
    expect(clusterStore.connectionStatus.ctx2).toBe("connected");
  });

  it("setActiveContext activates new and deactivates previous", async () => {
    await clusterStore.setActiveContext("ctx1");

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
    await clusterStore.setActiveContext("ctx1");
    mockedActivate.mockClear();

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
    expect(clusterStore.connectionProblem.ctx1).toEqual({kind: "kubeconfig", message: "fail"});
  });

  // Connect answers before the cluster does: the status stays "connecting"
  // until the server says what became of it, and never says "connected" for a
  // cluster that is down.
  it("shows a dead cluster as unreachable with its cause, until it is back", async () => {
    mockedConnect.mockResolvedValue(undefined);
    const at = (status: number, problem?: unknown) => [{id: "k1", name: "prod", status, problem}] as never;
    mockedListContexts.mockResolvedValue(at(ConnectionStatus.StatusDisconnected));
    await clusterStore.loadContexts();
    mockedListContexts.mockResolvedValue(at(ConnectionStatus.StatusConnecting));
    await clusterStore.connect("k1");
    expect(clusterStore.connectionStatus.k1).toBe("connecting");

    const handler = (topic: string) => mockedEventsOn.mock.calls.findLast((c) => c[0] === topic)?.[1] as (e: unknown) => void;
    const problem = {kind: "unreachable", message: "10.0.0.1:6443: connection refused"};
    handler("status:k1:problem")({data: problem});
    handler("status:k1:connection")({data: "error"});
    expect(clusterStore.connectionStatus.k1).toBe("error");
    expect(clusterStore.connectionProblem.k1).toEqual(problem);
    expect(connectionLabel("error", clusterStore.connectionProblem.k1)).toBe("unreachable");

    // Trying again does not hide what is known.
    mockedListContexts.mockResolvedValue(at(ConnectionStatus.StatusError, problem));
    await clusterStore.connect("k1");
    expect(clusterStore.connectionStatus.k1).toBe("error");
    expect(clusterStore.connectionProblem.k1).toEqual(problem);

    handler("status:k1:problem")({data: null});
    handler("status:k1:connection")({data: "connected"});
    expect(clusterStore.connectionStatus.k1).toBe("connected");
    expect(clusterStore.connectionProblem.k1).toBeNull();
  });

  // The status event of a connect can fall into the gap between a list and
  // the subscriptions made from it.
  it("does not stay connecting when the event was missed", async () => {
    vi.useFakeTimers();
    try {
      const at = (status: number) => [{id: "k1", name: "prod", status}] as never;
      mockedListContexts.mockResolvedValue(at(ConnectionStatus.StatusConnecting));
      await clusterStore.loadContexts();
      expect(clusterStore.connectionStatus.k1).toBe("connecting");
      mockedListContexts.mockResolvedValue(at(ConnectionStatus.StatusConnected));
      await vi.advanceTimersByTimeAsync(5000);
      expect(clusterStore.connectionStatus.k1).toBe("connected");
      const calls = mockedListContexts.mock.calls.length;
      await vi.advanceTimersByTimeAsync(60_000);
      expect(mockedListContexts.mock.calls.length).toBe(calls);
    } finally {
      vi.useRealTimers();
    }
  });

  describe("going to a place", () => {
    const mockedVisit = vi.mocked(Visit);
    const at = (status: number, more: object = {}) => [{id: "k1", name: "prod", displayName: "prod", status, ...more}] as never;
    const says = (topic: string, data: unknown) => (mockedEventsOn.mock.calls.findLast((c) => c[0] === topic)?.[1] as (e: unknown) => void)({data});

    beforeEach(async () => {
      mockedVisit.mockReset().mockResolvedValue(undefined);
      mockedListContexts.mockResolvedValue(at(ConnectionStatus.StatusDisconnected));
      await clusterStore.loadContexts();
      clusterStore.place = "k1";
    });

    afterEach(() => {
      clusterStore.place = null;
    });

    it("asks once for the page and its panels, however long the answer takes", async () => {
      const answer = Promise.withResolvers<undefined>();
      mockedVisit.mockReturnValue(answer.promise);
      const first = clusterStore.visit("k1");
      expect(clusterStore.connectionStatus.k1).toBe("connecting");
      await clusterStore.visit("k1");
      mockedListContexts.mockResolvedValue(at(ConnectionStatus.StatusConnected));
      answer.resolve(undefined);
      await first;
      expect(clusterStore.connectionStatus.k1).toBe("connected");
      await clusterStore.visit("k1");
      await clusterStore.visit("kgone");
      expect(mockedVisit.mock.calls).toEqual([["k1"]]);
      expect(mockedConnect).not.toHaveBeenCalled();
    });

    it("does not try again what failed, until the user says so", async () => {
      mockedVisit.mockRejectedValue(new Error("no such file"));
      await clusterStore.visit("k1");
      expect(clusterStore.connectionProblem.k1).toEqual({kind: "kubeconfig", message: "no such file"});
      await clusterStore.visit("k1");
      expect(mockedVisit).toHaveBeenCalledTimes(1);

      const answer = Promise.withResolvers<undefined>();
      mockedConnect.mockReturnValue(answer.promise);
      const again = clusterStore.connect("k1");
      expect(clusterStore.connectionStatus.k1).toBe("connecting");
      expect(clusterStore.connectionProblem.k1).toBeNull();
      mockedListContexts.mockResolvedValue(at(ConnectionStatus.StatusConnected));
      answer.resolve(undefined);
      await again;
      expect(clusterStore.connectionStatus.k1).toBe("connected");
    });

    it("leaves a cluster alone that another window disconnected, and follows when that connects it", async () => {
      mockedListContexts.mockResolvedValue(at(ConnectionStatus.StatusDisconnected, {byHand: true}));
      says("status:k1:connection", "disconnected");
      await vi.waitFor(() => expect(clusterStore.byId("k1")?.byHand).toBe(true));
      await clusterStore.visit("k1");
      expect(mockedVisit).not.toHaveBeenCalled();
      says("status:k1:connection", "connecting");
      expect(clusterStore.connectionStatus.k1).toBe("connecting");
    });

    it("cancelled, stays cancelled when the answer of the visit comes after that, and at its place", async () => {
      const visited = Promise.withResolvers<undefined>();
      mockedVisit.mockReturnValue(visited.promise);
      clusterStore.activeContext = "k1";
      const going = clusterStore.visit("k1");
      mockedDisconnect.mockResolvedValue(undefined);
      mockedListContexts.mockResolvedValue(at(ConnectionStatus.StatusDisconnected, {byHand: true}));
      await clusterStore.disconnect("k1");
      expect(clusterStore.connectionStatus.k1).toBe("disconnected");
      expect(clusterStore.byId("k1")?.byHand).toBe(true);
      expect(clusterStore.activeContext).toBe("k1");
      visited.resolve(undefined);
      await going;
      expect(clusterStore.connectionStatus.k1).toBe("disconnected");
      await clusterStore.visit("k1");
      expect(mockedVisit).toHaveBeenCalledTimes(1);
    });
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

  it("connects a cluster that is still being disconnected once that is done, and stays on it", async () => {
    let finish: () => void = () => {};
    mockedDisconnect.mockImplementationOnce(() => new Promise<void>((r) => (finish = r)) as never);
    mockedConnect.mockClear().mockResolvedValue(undefined as never);
    clusterStore.connectionStatus = {ctx1: "connected", ctx2: "connected"};
    await clusterStore.setActiveContext("ctx1");
    const leaving = clusterStore.disconnect("ctx1");
    const connecting = clusterStore.connect("ctx1");
    await new Promise((r) => setTimeout(r));
    expect(mockedConnect).not.toHaveBeenCalled();
    finish();
    await Promise.all([leaving, connecting]);
    expect(mockedConnect).toHaveBeenCalledExactlyOnceWith("ctx1");
    expect(clusterStore.activeContext).toBe("ctx1");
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

  // A click opens the page of a cluster and connects it, in no order.
  it("activates the cluster on screen once it is connected, if that was too early before", async () => {
    mockedListContexts.mockResolvedValue([{id: "k1", name: "prod", status: ConnectionStatus.StatusDisconnected}] as never);
    await clusterStore.loadContexts();
    mockedActivate.mockRejectedValueOnce(new Error("not connected to prod"));
    await clusterStore.setActiveContext("k1");
    mockedActivate.mockClear();
    mockedDeactivate.mockClear();

    invokeStatusHandler("k1", "connecting");
    expect(mockedActivate).not.toHaveBeenCalled();
    invokeStatusHandler("k1", "connected");
    await vi.waitFor(() => expect(mockedActivate).toHaveBeenCalledExactlyOnceWith("k1"));
    expect(mockedDeactivate).not.toHaveBeenCalled();
  });

  it("takes that back when another cluster is on screen by then", async () => {
    mockedListContexts.mockResolvedValue([{id: "k1", name: "prod", status: ConnectionStatus.StatusConnecting}] as never);
    await clusterStore.loadContexts();
    clusterStore.activeContext = "k1";
    let finish: () => void = () => {};
    mockedActivate.mockImplementationOnce(() => new Promise<void>((r) => (finish = r)) as never);
    invokeStatusHandler("k1", "connected");
    clusterStore.activeContext = "k2";
    mockedDeactivate.mockClear();
    finish();
    await vi.waitFor(() => expect(mockedDeactivate).toHaveBeenCalledWith("k1"));
  });

  describe("a cluster that klados connected for its port-forwards alone", () => {
    const listed = (id: string, status: ConnectionStatus, more = {}) => ({id, name: id, displayName: `${id} (label)`, status, ...more});
    const forForwards = (status: ConnectionStatus, more = {}) => listed("k1", status, {forForwards: true, ...more});
    const waits = {kind: "credentials", message: 'waiting for the credential plugin "sso"'};
    const says = (id: string, topic: string, data: unknown) =>
      (mockedEventsOn.mock.calls.find((c) => c[0] === `status:${id}:${topic}`)?.[1] as unknown as (e: unknown) => void)({data});

    afterEach(() => {
      for (const n of notificationStore.notifications) {
        notificationStore.dismiss(n.id);
      }
    });

    it("is not opened by itself", async () => {
      mockedListContexts.mockResolvedValue([forForwards(ConnectionStatus.StatusConnected), listed("k2", ConnectionStatus.StatusConnecting)] as never);
      await clusterStore.loadContexts();
      says("k1", "connection", "connected");
      expect(clusterStore.activeContext).toBeNull();
      says("k2", "connection", "connected");
      expect(clusterStore.activeContext).toBe("k2");

      mockedDisconnect.mockResolvedValue(undefined as never);
      await clusterStore.disconnect("k2");
      expect(clusterStore.activeContext).toBeNull();
    });

    it("is not opened by itself either when klados takes over from another one", async () => {
      (clusterStore as unknown as {forwardsUnsub: unknown}).forwardsUnsub = null;
      mockedListContexts.mockResolvedValue([listed("k1", ConnectionStatus.StatusDisconnected)] as never);
      await clusterStore.loadContexts();
      (mockedEventsOn.mock.calls.find((c) => c[0] === "app:forwards")?.[1] as unknown as (e: unknown) => void)({data: ["k1"]});
      says("k1", "connection", "connected");
      expect(clusterStore.activeContext).toBeNull();
    });

    it("is one like the others once the user connects it", async () => {
      mockedListContexts.mockResolvedValue([forForwards(ConnectionStatus.StatusError)] as never);
      await clusterStore.loadContexts();
      mockedConnect.mockResolvedValue(undefined as never);
      mockedListContexts.mockResolvedValue([listed("k1", ConnectionStatus.StatusConnecting)] as never);
      await clusterStore.connect("k1");
      says("k1", "connection", "connected");
      expect(clusterStore.activeContext).toBe("k1");
    });

    it("says that it waits for a login, and why, for as long as it does", async () => {
      mockedListContexts.mockResolvedValue([
        forForwards(ConnectionStatus.StatusConnecting, {problem: waits}),
        listed("k2", ConnectionStatus.StatusConnecting, {problem: waits}),
      ] as never);
      await clusterStore.loadContexts();
      says("k1", "problem", waits);
      const messages = () => notificationStore.notifications.map((n) => n.message);
      expect(messages()).toEqual([
        'k1 (label): waiting for the credential plugin "sso". Klados connects to it for the port-forwards that you left running; a login may be open in the browser.',
      ]);
      says("k1", "problem", {kind: "credentials", message: "sso failed"});
      expect(messages()).toHaveLength(1);
      expect(messages()[0]).toContain("sso failed");
      says("k1", "problem", null);
      expect(messages()).toEqual([]);

      says("k1", "problem", waits);
      expect(messages()).toHaveLength(1);
      await clusterStore.setActiveContext("k1");
      expect(messages()).toEqual([]);
      says("k1", "problem", waits);
      expect(messages()).toEqual([]);
    });

    it("says nothing in a pop-out", async () => {
      (clusterStore as unknown as {popout: boolean}).popout = true;
      mockedListContexts.mockResolvedValue([forForwards(ConnectionStatus.StatusConnecting, {problem: waits})] as never);
      await clusterStore.loadContexts();
      expect(notificationStore.notifications).toEqual([]);
    });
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
