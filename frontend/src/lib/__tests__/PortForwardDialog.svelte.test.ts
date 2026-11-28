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

vi.mock("$lib/stores/cluster.svelte", () => ({
  clusterStore: {activeContext: "ctx", getSelectedNamespaces: vi.fn().mockReturnValue([])},
}));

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
});
