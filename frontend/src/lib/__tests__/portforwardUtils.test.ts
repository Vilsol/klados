import {describe, it, expect} from "vitest";
import {podPortOf, statusTone, type ForwardSpec} from "$lib/utils/portforward";

describe("statusTone", () => {
  it.each([
    ["active", "ok"],
    ["connecting", "pending"],
    ["reconnecting", "pending"],
    ["waiting", "pending"],
    ["target-gone", "error"],
    ["failed", "error"],
  ])("%s is %s", (status, tone) => {
    expect(statusTone(status)).toBe(tone);
  });
});

describe("podPortOf", () => {
  const base: ForwardSpec = {
    id: "f",
    contextName: "ctx",
    namespace: "default",
    targetKind: "selector",
    targetName: "web",
    localPort: 8080,
    remotePort: 80,
    enabled: true,
    status: "active",
  };

  it("uses the resolved pod port of a Service forward", () => {
    expect(podPortOf({...base, podPort: 8080})).toBe(8080);
  });

  it("falls back to the remote port before the target is resolved", () => {
    const waiting: ForwardSpec = {...base, targetKind: "pod", status: "waiting"};
    expect(podPortOf(waiting)).toBe(80);
  });
});
