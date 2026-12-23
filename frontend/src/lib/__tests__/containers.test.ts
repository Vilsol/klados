import {describe, it, expect} from "vitest";
import {podDiagnosis, resolveLogContainer} from "$lib/kubernetes/containers";

describe("podDiagnosis", () => {
  it("hides for a healthy running pod", () => {
    const obj = {status: {phase: "Running", containerStatuses: [
      {name: "app", ready: true, state: {running: {}}},
    ]}};
    expect(podDiagnosis(obj).show).toBe(false);
  });
  it("hides for a completed pod", () => {
    const obj = {status: {phase: "Succeeded", containerStatuses: [
      {name: "app", ready: false, state: {terminated: {reason: "Completed", exitCode: 0}}},
    ]}};
    expect(podDiagnosis(obj).show).toBe(false);
  });
  it("shows pod-level eviction reason and message", () => {
    const obj = {status: {phase: "Failed", reason: "Evicted", message: "low on memory"}};
    const d = podDiagnosis(obj);
    expect(d.show).toBe(true);
    expect(d.reason).toBe("Evicted");
    expect(d.message).toBe("low on memory");
  });
  it("counts unhealthy containers", () => {
    const obj = {status: {phase: "Running", containerStatuses: [
      {name: "app", ready: false, state: {waiting: {reason: "CrashLoopBackOff"}}},
      {name: "side", ready: true, state: {running: {}}},
    ]}};
    const d = podDiagnosis(obj);
    expect(d.show).toBe(true);
    expect(d.unhealthy).toBe(1);
    expect(d.total).toBe(2);
  });
  it("ignores ContainerCreating as unhealthy", () => {
    const obj = {status: {phase: "Pending", containerStatuses: [
      {name: "app", ready: false, state: {waiting: {reason: "ContainerCreating"}}},
    ]}};
    expect(podDiagnosis(obj).show).toBe(false);
  });
  it("skips native sidecars but flags failed init", () => {
    const obj = {status: {phase: "Pending", initContainerStatuses: [
      {name: "proxy", started: true, ready: true, state: {running: {}}},
      {name: "migrate", state: {terminated: {reason: "Error", exitCode: 1}}},
    ]}};
    expect(podDiagnosis(obj).show).toBe(true);
  });
});

describe("resolveLogContainer", () => {
  const names = [{name: "app"}, {name: "sidecar"}, {name: "init-setup"}];

  it("passes through a container that exists on the pod", () => {
    expect(resolveLogContainer("sidecar", names)).toBe("sidecar");
  });

  it("keeps the empty string — it means All, and the backend fans out over every container", () => {
    expect(resolveLogContainer("", names)).toBe("");
  });

  it("falls back to the first container when the selection is stale", () => {
    expect(resolveLogContainer("removed-container", names)).toBe("app");
  });

  it("returns empty for a pod with no containers", () => {
    expect(resolveLogContainer("app", [])).toBe("");
  });
});
