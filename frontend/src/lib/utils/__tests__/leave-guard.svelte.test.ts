import {afterEach, describe, expect, it, vi} from "vitest";
import {flushSync} from "svelte";
import {guardLeaving} from "../leave-guard.svelte";

/** What the browser does when a link of the app is followed. */
function goTo(hash: string) {
  history.pushState(null, "", hash);
  window.dispatchEvent(new HashChangeEvent("hashchange"));
}

describe("guardLeaving", () => {
  const router = vi.fn();
  let stop = () => {};
  afterEach(() => {
    stop();
    window.removeEventListener("hashchange", router);
    router.mockClear();
  });

  it("asks before the router hears of another page, and goes there once the user says so", () => {
    let unsaved = $state(false);
    let go: (() => void) | undefined;
    history.replaceState(null, "", "#/settings/plugins/a");
    window.addEventListener("hashchange", router);
    stop = $effect.root(() =>
      guardLeaving(
        () => unsaved,
        (then) => {
          go = then;
        },
      ),
    );
    flushSync();
    goTo("#/settings");
    expect([go, router.mock.calls.length]).toEqual([undefined, 1]);

    history.replaceState(null, "", "#/settings/plugins/a");
    unsaved = true;
    flushSync();
    expect(window.dispatchEvent(new Event("beforeunload", {cancelable: true}))).toBe(false);
    goTo("#/settings/general");
    expect([location.hash, router.mock.calls.length]).toEqual(["#/settings/plugins/a", 1]);
    go?.();
    expect(location.hash).toBe("#/settings/general");
    window.dispatchEvent(new HashChangeEvent("hashchange"));
    expect(router.mock.calls.length).toBeGreaterThan(1);

    unsaved = false;
    flushSync();
    expect(window.dispatchEvent(new Event("beforeunload", {cancelable: true}))).toBe(true);
  });
});
