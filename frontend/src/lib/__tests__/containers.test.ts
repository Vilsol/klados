import {describe, it, expect} from "vitest";
import {resolveLogContainer} from "$lib/kubernetes/containers";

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
