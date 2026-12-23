import {afterEach, describe, expect, it, vi} from "vitest";
import {guardLeaving} from "../leave-guard";

/** What the browser does when a link of the app is followed. */
function goTo(hash: string) {
  history.pushState(null, "", hash);
  window.dispatchEvent(new HashChangeEvent("hashchange"));
}
const closes = () => window.dispatchEvent(new Event("beforeunload", {cancelable: true}));

describe("guardLeaving", () => {
  const router = vi.fn();
  afterEach(() => {
    window.removeEventListener("hashchange", router);
    router.mockClear();
  });

  it("asks before the router hears of another page, and goes there once the user says so", () => {
    window.addEventListener("hashchange", router);
    goTo("#/settings/plugins/a");
    expect(router).toHaveBeenCalledTimes(1);

    let go: (() => void) | undefined;
    guardLeaving((then) => {
      go = then;
    });
    expect(closes()).toBe(false);
    goTo("#/settings/general");
    expect([location.hash, router.mock.calls.length]).toEqual(["#/settings/plugins/a", 1]);
    go?.();
    expect([location.hash, closes()]).toEqual(["#/settings/general", true]);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
    expect(router.mock.calls.length).toBeGreaterThan(1);
  });

  it("lets go once there is nothing to lose", () => {
    window.addEventListener("hashchange", router);
    const ask = vi.fn();
    guardLeaving(ask)();
    goTo("#/settings");
    expect([ask.mock.calls.length, router.mock.calls.length, closes()]).toEqual([0, 1, true]);
  });
});
