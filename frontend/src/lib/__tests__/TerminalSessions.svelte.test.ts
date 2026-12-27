import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, screen, waitFor, fireEvent, cleanup} from "@testing-library/svelte";

const exec = vi.hoisted(() => ({
  OpenExecSession: vi.fn(),
  CloseExecSession: vi.fn(),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/execservice.js", () => exec);

const rights = vi.hoisted(() => ({GetRefusals: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", async (original) => ({...(await original<object>()), ...rights}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({
  GetResource: vi.fn().mockResolvedValue({}),
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/volumebrowserservice.js", () => ({
  Stop: vi.fn(),
  Replace: vi.fn(),
  Spawn: vi.fn(),
  AttachTab: vi.fn(),
}));

vi.mock("$lib/stores/streaming.svelte", () => ({
  streamingStore: {config: {port: 9999, token: "t", origin: "http://klados.test"}},
}));

vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    cols = 80;
    rows = 24;
    textarea = null;
    element = null;
    options = {};
    open() {}
    write() {}
    writeln() {}
    clear() {}
    dispose() {}
    loadAddon() {}
    onData() {}
    attachCustomKeyEventHandler() {}
  },
}));
vi.mock("@xterm/addon-fit", () => ({FitAddon: class { fit() {} }}));
vi.mock("@xterm/addon-clipboard", () => ({ClipboardAddon: class {}}));
const webgl = vi.hoisted(() => ({created: 0}));
vi.mock("@xterm/addon-webgl", () => ({
  WebglAddon: class {
    constructor() {
      webgl.created++;
    }
    onContextLoss() {}
    dispose() {}
  },
}));

import TerminalPanel from "$lib/components/panels/TerminalPanel.svelte";
import {preferencesStore} from "$lib/stores/preferences.svelte";

class FakeWebSocket {
  static OPEN = 1;
  static instances: FakeWebSocket[] = [];
  readyState = 1;
  binaryType = "";
  closedByClient = false;
  onopen: (() => void) | null = null;
  onmessage: ((e: {data: unknown}) => void) | null = null;
  onclose: ((e: {code: number; reason: string}) => void) | null = null;
  onerror: (() => void) | null = null;

  constructor(public url: string) {
    FakeWebSocket.instances.push(this);
  }

  send() {}

  close() {
    if (this.readyState === 3) {
      return;
    }
    this.closedByClient = true;
    this.readyState = 3;
    queueMicrotask(() => this.onclose?.({code: 1000, reason: ""}));
  }

  serverClose(code = 1000, reason = "") {
    this.readyState = 3;
    this.onclose?.({code, reason});
  }

  runs(name: string) {
    this.onmessage?.({data: JSON.stringify({type: "shell", name})});
  }

  receive(text: string) {
    this.onmessage?.({data: new TextEncoder().encode(text).buffer});
  }
}

function socketFor(id: string): FakeWebSocket {
  const ws = FakeWebSocket.instances.find((w) => w.url.endsWith(`/ws/exec/${id}`));
  if (!ws) {
    throw new Error(`no socket for ${id}`);
  }
  return ws;
}

const podObj = {spec: {containers: [{name: "app"}], initContainers: []}};

const status = (name: string, state: object) => ({name, state});

async function openTwoSessions() {
  render(TerminalPanel, {props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"}});
  await fireEvent.click(screen.getByText("Connect"));
  await waitFor(() => socketFor("A"));
  await fireEvent.click(screen.getByLabelText("New terminal session"));
  await waitFor(() => socketFor("B"));
}

function sessionTabs(): string[] {
  return screen.getAllByLabelText("Remove session").map((x) => x.closest("button")?.textContent?.replace("×", "").trim() ?? "");
}

describe("TerminalPanel sessions", () => {
  beforeEach(() => {
    FakeWebSocket.instances = [];
    vi.stubGlobal("WebSocket", FakeWebSocket);
    exec.OpenExecSession.mockReset();
    exec.OpenExecSession.mockResolvedValueOnce("A").mockResolvedValueOnce("B");
    exec.CloseExecSession.mockReset();
    exec.CloseExecSession.mockResolvedValue(undefined);
    rights.GetRefusals.mockReset();
    rights.GetRefusals.mockResolvedValue({});
  });

  it("says why the cluster lets nobody in, and opens while that is not known", async () => {
    let answer: (refusals: Record<string, string>) => void = () => undefined;
    rights.GetRefusals.mockReturnValue(new Promise((r) => (answer = r)));
    render(TerminalPanel, {props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"}});
    expect(screen.getByText("Connect")).toBeTruthy();
    expect(rights.GetRefusals.mock.lastCall?.slice(0, 4)).toEqual(["ctx", "core.v1.pods", [{namespace: "default", name: "mypod"}], ["exec"]]);
    const why = "The cluster does not let you open a shell in pods in namespace default";
    answer({exec: why});
    expect(await screen.findByText(why)).toBeTruthy();
    expect(screen.queryByText("Connect")).toBeNull();
    expect(exec.OpenExecSession).not.toHaveBeenCalled();
  });

  it("keeps the shells that are open, and opens no more", async () => {
    let answer: (refusals: Record<string, string>) => void = () => undefined;
    rights.GetRefusals.mockReturnValue(new Promise((r) => (answer = r)));
    await openTwoSessions();
    answer({exec: "not any more"});
    const more = screen.getByLabelText("New terminal session") as HTMLButtonElement;
    await waitFor(() => expect([more.disabled, more.title]).toEqual([true, "not any more"]));
    expect(sessionTabs()).toHaveLength(2);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it("removing one session leaves the other one's socket alone", async () => {
    await openTwoSessions();

    await fireEvent.click(screen.getAllByLabelText("Remove session")[0]);
    await new Promise((r) => setTimeout(r, 0));

    expect(socketFor("A").closedByClient).toBe(true);
    expect(socketFor("B").closedByClient).toBe(false);
    expect(exec.CloseExecSession).toHaveBeenCalledTimes(1);
    expect(exec.CloseExecSession).toHaveBeenCalledWith("A");
    expect(sessionTabs()).toHaveLength(1);
  });

  it("draws with WebGL when the settings say so", async () => {
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(private cb: (e: unknown[]) => void) {}
        observe() {
          this.cb([{contentRect: {width: 800, height: 400}}]);
        }
        disconnect() {}
      },
    );
    webgl.created = 0;
    await openTwoSessions();
    expect(webgl.created).toBe(0);
    preferencesStore.prefs.terminalWebGL = true;
    await waitFor(() => expect(webgl.created).toBe(2));
    preferencesStore.prefs.terminalWebGL = false;
  });

  it("removing a session before the shown one keeps the shown one", async () => {
    exec.OpenExecSession.mockResolvedValueOnce("C");
    await openTwoSessions();
    await fireEvent.click(screen.getByLabelText("New terminal session"));
    await waitFor(() => socketFor("C"));
    const tabs = () => screen.getAllByLabelText("Remove session").map((x) => x.closest("button") as HTMLButtonElement);
    await fireEvent.click(tabs()[1]);
    await fireEvent.click(screen.getAllByLabelText("Remove session")[0]);
    await waitFor(() => expect(tabs().map((t) => t.className.includes("text-accent"))).toEqual([true, false]));
  });

  it("says why another session could not be opened", async () => {
    await openTwoSessions();
    exec.OpenExecSession.mockRejectedValueOnce(new Error("pods is forbidden"));
    await fireEvent.click(screen.getByLabelText("New terminal session"));
    expect((await screen.findByRole("alert")).textContent).toContain("pods is forbidden");
  });

  it("a session that ends on the server stays open with a message and does not end the others", async () => {
    await openTwoSessions();
    socketFor("A").receive("$ ");
    socketFor("B").runs("bash");

    socketFor("A").serverClose();
    await new Promise((r) => setTimeout(r, 0));

    expect(socketFor("B").closedByClient).toBe(false);
    expect(sessionTabs()).toHaveLength(2);
    expect(screen.getByRole("status").textContent).toMatch(/session ended/i);
  });

  it("a shell the server closed because its cluster turned read-only says so", async () => {
    await openTwoSessions();
    socketFor("A").receive("$ ");
    socketFor("B").runs("bash");

    socketFor("A").serverClose(1008, 'shell closed: cluster "prod" is read-only');
    await new Promise((r) => setTimeout(r, 0));

    expect(screen.getByRole("status").textContent).toContain('shell closed: cluster "prod" is read-only');
    expect(exec.CloseExecSession).toHaveBeenCalledWith("A");
  });

  it("a session that closes before any output explains the likely cause instead of vanishing", async () => {
    exec.OpenExecSession.mockReset();
    exec.OpenExecSession.mockResolvedValueOnce("A");
    render(TerminalPanel, {props: {obj: podObj, ctxName: "ctx", namespace: "default", name: "mypod"}});
    await fireEvent.click(screen.getByText("Connect"));
    await waitFor(() => socketFor("A"));

    expect(screen.getByRole("status").textContent).toBe("Opening a shell in app…");
    socketFor("A").serverClose(1011, "exec failed");

    await waitFor(() => expect(screen.getByRole("status").textContent?.trim()).toBe("No shell could be opened: exec failed"));
    expect(sessionTabs()).toHaveLength(1);
  });

  it("says which shell was found, once the server tells", async () => {
    await openTwoSessions();
    expect(exec.OpenExecSession.mock.lastCall?.at(-1)).toBe("auto");
    expect(sessionTabs()).toEqual(["shell:app", "shell:app"]);
    socketFor("A").runs("bash");
    socketFor("B").runs("");
    await waitFor(() => expect(sessionTabs()).toEqual(["bash:app", "shell:app"]));
    expect(screen.queryByRole("status")).toBeNull();
  });

  describe("somebody asks for a shell", () => {
    const props = {ctxName: "ctx", namespace: "default", name: "mypod"};
    const two = {spec: {containers: [{name: "app"}, {name: "sidecar"}]}};
    const opened = () => exec.OpenExecSession.mock.calls.map((c) => c[3]);

    it("opens one without Connect, once the rights are known, and no other for the same wish", async () => {
      let answer: (refusals: Record<string, string>) => void = () => undefined;
      rights.GetRefusals.mockReturnValue(new Promise((r) => (answer = r)));
      const ask = {container: ""};
      const {rerender} = render(TerminalPanel, {props: {...props, obj: podObj, ask}});
      expect(await screen.findByText("Connecting…")).toBeTruthy();
      expect(opened()).toEqual([]);
      answer({});
      await waitFor(() => socketFor("A"));
      await fireEvent.click(screen.getByLabelText("Remove session"));
      await rerender({...props, obj: {...podObj}, ask});
      expect(await screen.findByText("Connect")).toBeTruthy();
      expect(opened()).toEqual(["app"]);
      await rerender({...props, obj: podObj, ask: {container: ""}});
      await waitFor(() => socketFor("B"));
    });

    it("opens none that is refused", async () => {
      rights.GetRefusals.mockResolvedValue({exec: "not you"});
      render(TerminalPanel, {props: {...props, obj: podObj, ask: {container: ""}}});
      expect(await screen.findByText("not you")).toBeTruthy();
      expect(opened()).toEqual([]);
    });

    it("shows the one that is there, and opens one in another container", async () => {
      const {rerender} = render(TerminalPanel, {props: {...props, obj: two, ask: {container: ""}}});
      await waitFor(() => socketFor("A"));
      await rerender({...props, obj: two, ask: {container: ""}});
      await rerender({...props, obj: two, initialContainer: "sidecar", ask: {container: "sidecar"}});
      await waitFor(() => socketFor("B"));
      await rerender({...props, obj: two, initialContainer: "app", ask: {container: "app"}});
      await waitFor(() => expect(screen.getAllByLabelText("Remove session")[0].closest("button")?.className).toContain("text-accent"));
      expect(opened()).toEqual(["app", "sidecar"]);
    });

    it("opens one for two clicks, and a shell that comes late is not the next pod's", async () => {
      let come: (id: string) => void = () => undefined;
      exec.OpenExecSession.mockReset();
      exec.OpenExecSession.mockReturnValue(new Promise((r) => (come = r)));
      const {rerender} = render(TerminalPanel, {props: {...props, obj: podObj, ask: {container: ""}}});
      await waitFor(() => expect(opened()).toHaveLength(1));
      await rerender({...props, obj: podObj, ask: {container: ""}});
      expect(opened()).toHaveLength(1);
      await rerender({...props, name: "other", obj: podObj, ask: undefined});
      come("A");
      await waitFor(() => expect(exec.CloseExecSession).toHaveBeenCalledWith("A"));
      expect(await screen.findByText("Connect")).toBeTruthy();
      expect(opened()).toHaveLength(1);
      expect(FakeWebSocket.instances).toEqual([]);
    });

    it("waits for a container that does not run yet", async () => {
      const waits = {...two, metadata: {annotations: {"kubectl.kubernetes.io/default-container": "sidecar"}}, status: {containerStatuses: [status("app", {running: {}}), status("sidecar", {waiting: {reason: "ContainerCreating"}})]}};
      const {rerender} = render(TerminalPanel, {props: {...props, obj: waits, ask: {container: ""}}});
      expect(await screen.findByText("A shell opens as soon as the container runs.")).toBeTruthy();
      expect(opened()).toEqual([]);
      await rerender({obj: {...waits, status: {containerStatuses: [status("sidecar", {running: {}})]}}});
      await waitFor(() => expect(opened()).toEqual(["sidecar"]));
    });
  });

  it("says what the server said about a shell that failed", async () => {
    await openTwoSessions();
    socketFor("B").runs("bash");
    socketFor("A").onmessage?.({data: JSON.stringify({type: "error", message: "the container is gone"})});
    socketFor("A").serverClose(1006, "");

    await waitFor(() => expect(screen.getByRole("status").textContent).toContain("the container is gone"));
  });
});
