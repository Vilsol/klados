import {describe, it, expect, beforeEach, vi} from "vitest";
import {fireEvent, render, screen} from "@testing-library/svelte";
import ConnectionProblemBar from "$lib/components/ConnectionProblemBar.svelte";
import {flushSync} from "svelte";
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

  it("leads from a refused certificate to the setting, and says what is wrong first", async () => {
    clusterStore.connectionStatus = {k1: "error"};
    clusterStore.connectionProblem = {k1: {kind: "certificate", message: "10.0.0.1:6443: its certificate is not trusted: x509: certificate signed by unknown authority"}};
    render(ConnectionProblemBar);
    const bar = screen.getByRole("status");
    expect(bar.textContent).toContain("prod · work.yaml: certificate refused.");
    expect(bar.textContent).toContain("signed by unknown authority. Klados keeps trying.");
    expect(bar.textContent).not.toMatch(/skip/i);
    await fireEvent.click(screen.getByRole("button", {name: "About TLS verification"}));
    expect(window.location.hash).toBe("#/settings/clusters/k1?tls");
    expect(screen.getByRole("button", {name: "Retry now"})).toBeTruthy();
  });

  it("says at a place in it that the user disconnected the cluster, unless the page says so", async () => {
    clusterStore.connectionStatus = {k1: "disconnected"};
    clusterStore.contexts[0].byHand = true;
    const connect = vi.spyOn(clusterStore, "connect").mockResolvedValue(undefined);
    const {container} = render(ConnectionProblemBar);
    expect(container.querySelector("[role=status]")).toBeNull();
    clusterStore.place = "k1";
    flushSync();
    expect(screen.getByRole("status").textContent).toContain("prod · work.yaml is not connected.");
    expect(screen.getByRole("status").textContent).toContain("You disconnected it.");
    await fireEvent.click(screen.getByRole("button", {name: "Connect"}));
    expect(connect).toHaveBeenCalledWith("k1");
    clusterStore.waiting = true;
    flushSync();
    expect(container.querySelector("[role=status]")).toBeNull();
    clusterStore.waiting = false;
    clusterStore.place = null;
  });

  it("reports rejected credentials of a cluster that is there without offering a retry", () => {
    clusterStore.connectionProblem = {k1: {kind: "unauthorized", message: "the cluster rejected the credentials of this context (401 Unauthorized)"}};
    render(ConnectionProblemBar);
    expect(screen.getByRole("status").getAttribute("data-connection-problem")).toBe("unauthorized");
    expect(screen.getByRole("status").textContent).toContain("prod · work.yaml: login refused.");
    expect(screen.getByRole("status").textContent).toContain("Log in again as you do for kubectl");
    expect(screen.queryByRole("button")).toBeNull();
  });
});
