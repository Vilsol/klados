import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, fireEvent, waitFor} from "@testing-library/svelte";

const {mockStart, mockList, openURL, notifyError} = vi.hoisted(() => ({
  mockStart: vi.fn(),
  mockList: vi.fn(),
  openURL: vi.fn(),
  notifyError: vi.fn(),
}));

vi.mock("@wailsio/runtime", () => ({
  Events: {On: vi.fn().mockReturnValue(vi.fn()), Emit: vi.fn()},
  Browser: {OpenURL: openURL},
}));

vi.mock("$api/github.com/Vilsol/klados/internal/services/portforwardservice.js", () => ({
  StartForward: mockStart,
  ListForwards: mockList,
}));

vi.mock("$lib/stores/capabilities.svelte.js", () => ({
  capabilitiesStore: {portForwarding: true, loaded: true},
}));

const cluster = vi.hoisted(() => ({
  activeContext: "ctx" as string | null,
  homeNamespace: vi.fn(() => "default"),
  label: (id: string) => ({ctx: "prod · a.yaml", k2: "prod · b.yaml"})[id] ?? "Unlisted cluster",
}));

vi.mock("$lib/stores/cluster.svelte", () => ({clusterStore: cluster}));

vi.mock("$lib/stores/notification.svelte", () => ({
  notificationStore: {error: notifyError, push: vi.fn()},
}));

vi.mock("@klados/ui", () => ({Combobox: vi.fn()}));

import PortForwardDialog from "$lib/components/PortForwardDialog.svelte";

const base = {id: "f1", contextName: "ctx", namespace: "default", targetKind: "pod", targetName: "api-x", localPort: 0, remotePort: 80, enabled: true};

function renderQuick() {
  const onclose = vi.fn();
  render(PortForwardDialog, {
    props: {onclose, prefillContext: "ctx", prefillNamespace: "default", prefillTargetKind: "pod", prefillTarget: "api-x", prefillRemotePort: 80},
  });
  return onclose;
}

describe("PortForwardDialog", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    cluster.activeContext = "ctx";
    mockStart.mockResolvedValue({...base, status: "connecting"});
  });

  it("opens the browser once the forward is active", async () => {
    mockList.mockResolvedValue([{...base, status: "active", localPort: 40123}]);
    const onclose = renderQuick();

    await fireEvent.click(screen.getByText("Start"));

    expect(mockStart).toHaveBeenCalledWith("ctx", "default", "pod", "api-x", "", 0, 80);
    expect(onclose).toHaveBeenCalled();
    await waitFor(() => expect(openURL).toHaveBeenCalledWith("http://localhost:40123"));
  });

  it("starts on Enter in a field, in the cluster's namespace, once it is complete", async () => {
    mockList.mockResolvedValue([{...base, status: "active", localPort: 40123}]);
    cluster.homeNamespace.mockReturnValueOnce("shop");
    render(PortForwardDialog, {props: {onclose: vi.fn()}});
    await fireEvent.input(screen.getByPlaceholderText("my-pod-abc123"), {target: {value: "api-x"}});
    await fireEvent.keyDown(screen.getByPlaceholderText("my-pod-abc123"), {key: "Enter"});
    expect(mockStart).not.toHaveBeenCalled();
    await fireEvent.input(screen.getByPlaceholderText("8080"), {target: {value: "80"}});
    await fireEvent.keyDown(screen.getByPlaceholderText("8080"), {key: "Enter"});
    expect(mockStart).toHaveBeenCalledWith("ctx", "shop", "pod", "api-x", "", 0, 80);
  });

  it("leaves the target-gone notification to the store so it is not shown twice", async () => {
    mockList.mockResolvedValue([{...base, status: "target-gone", error: "pod api-x no longer exists"}]);
    renderQuick();

    await fireEvent.click(screen.getByText("Start"));

    await waitFor(() => expect(mockList).toHaveBeenCalled());
    await new Promise((r) => setTimeout(r, 350));
    expect(mockList).toHaveBeenCalledTimes(1);
    expect(notifyError).not.toHaveBeenCalled();
    expect(openURL).not.toHaveBeenCalled();
  });

  it("shows a start error from the backend", async () => {
    mockStart.mockRejectedValue(new Error("local port 8080 is not available"));
    const onclose = renderQuick();

    await fireEvent.click(screen.getByText("Start"));

    await waitFor(() => expect(notifyError).toHaveBeenCalled());
    expect(onclose).not.toHaveBeenCalled();
  });

  async function fillFullMode() {
    await fireEvent.input(screen.getByLabelText("Pod name"), {target: {value: "api-x"}});
    await fireEvent.input(screen.getByLabelText("Remote port"), {target: {value: "80"}});
  }

  it("full mode forwards on the cluster it was opened for, whatever is active at submit", async () => {
    mockList.mockResolvedValue([]);
    render(PortForwardDialog, {props: {onclose: vi.fn()}});
    expect(screen.getByTestId("pf-cluster").textContent).toBe("prod · a.yaml");

    cluster.activeContext = "k2";
    await fillFullMode();
    await fireEvent.click(screen.getByText("Start"));

    expect(mockStart).toHaveBeenCalledWith("ctx", "default", "pod", "api-x", "", 0, 80);
  });

  it("full mode uses prefillContext over the active context", async () => {
    mockList.mockResolvedValue([]);
    render(PortForwardDialog, {props: {onclose: vi.fn(), prefillContext: "k2"}});
    expect(screen.getByTestId("pf-cluster").textContent).toBe("prod · b.yaml");

    await fillFullMode();
    await fireEvent.click(screen.getByText("Start"));

    expect(mockStart).toHaveBeenCalledWith("k2", "default", "pod", "api-x", "", 0, 80);
  });

  it("closes on Escape, which goes no further", async () => {
    const onclose = renderQuick();
    const e = new KeyboardEvent("keydown", {key: "Escape", bubbles: true, cancelable: true});
    (await screen.findByRole("dialog", {name: "Forward Port"})).dispatchEvent(e);
    await waitFor(() => expect(onclose).toHaveBeenCalledOnce());
    expect(e.defaultPrevented).toBe(true);
  });

  it("does not forward to a random port for a custom one that is none", async () => {
    mockList.mockResolvedValue([]);
    renderQuick();
    await fireEvent.click(screen.getByLabelText(/^Custom:/));
    const port = screen.getByPlaceholderText("80");
    await fireEvent.input(port, {target: {value: "http"}});
    expect(screen.getByRole("alert").textContent).toContain("1 to 65535");
    expect((screen.getByText("Start") as HTMLButtonElement).disabled).toBe(true);
    await fireEvent.input(port, {target: {value: ""}});
    await fireEvent.click(screen.getByText("Start"));
    expect(mockStart).toHaveBeenCalledWith("ctx", "default", "pod", "api-x", "", 80, 80);
  });

  it("full mode says that a remote port is none, and does not just do nothing", async () => {
    render(PortForwardDialog, {props: {onclose: vi.fn()}});
    await fillFullMode();
    await fireEvent.input(screen.getByLabelText("Remote port"), {target: {value: "70000"}});
    expect(screen.getByRole("alert").textContent).toContain("1 to 65535");
    expect((screen.getByText("Start") as HTMLButtonElement).disabled).toBe(true);
  });
});
