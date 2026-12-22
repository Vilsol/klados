import {describe, it, expect, beforeEach, vi} from "vitest";
import {fireEvent, render, screen} from "@testing-library/svelte";
import ConnectionProblemBar from "$lib/components/ConnectionProblemBar.svelte";
import {clusterStore, type KubeContext} from "$lib/stores/cluster.svelte";

vi.mock("$api/github.com/Vilsol/klados/internal/services/clusterservice", () => ({
  ListContexts: vi.fn().mockResolvedValue([]),
  Connect: vi.fn().mockResolvedValue(undefined),
}));

describe("ConnectionProblemBar", () => {
  beforeEach(() => {
    clusterStore.contexts = [{id: "k1", name: "prod", displayName: "prod · work.yaml"}] as unknown as KubeContext[];
    clusterStore.activeContext = "k1";
    clusterStore.connectionStatus = {k1: "connected"};
    clusterStore.connectionProblem = {};
  });

  it("is not there while nothing is wrong", () => {
    const {container} = render(ConnectionProblemBar);
    expect(container.querySelector("[data-connection-problem]")).toBeNull();
  });

  it("names the unreachable cluster and the cause, and retries", async () => {
    clusterStore.connectionStatus = {k1: "error"};
    clusterStore.connectionProblem = {k1: {kind: "unreachable", message: "10.0.0.1:6443: connection refused"}};
    const connect = vi.spyOn(clusterStore, "connect").mockResolvedValue(undefined);
    render(ConnectionProblemBar);
    const bar = screen.getByRole("status");
    expect(bar.textContent).toContain("prod · work.yaml: unreachable.");
    expect(bar.textContent).toContain("10.0.0.1:6443: connection refused");
    await fireEvent.click(screen.getByRole("button", {name: "Retry now"}));
    expect(connect).toHaveBeenCalledWith("k1");
  });

  it("reports rejected credentials of a cluster that is there without offering a retry", () => {
    clusterStore.connectionProblem = {k1: {kind: "unauthorized", message: "the cluster rejected the credentials of this context (401 Unauthorized)"}};
    render(ConnectionProblemBar);
    expect(screen.getByRole("status").getAttribute("data-connection-problem")).toBe("unauthorized");
    expect(screen.queryByRole("button")).toBeNull();
  });
});
