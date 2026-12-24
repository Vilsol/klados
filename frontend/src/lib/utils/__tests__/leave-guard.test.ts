import {afterEach, describe, expect, it, vi} from "vitest";
import {trackUnsavedEdits} from "../../../../../packages/ui/src/lib/unsavedEdits";
import {guardLeaving} from "../leave-guard";

/** What the browser does when a link of the app is followed. */
function goTo(hash: string) {
  const oldURL = location.href;
  history.pushState(null, "", hash);
  window.dispatchEvent(new HashChangeEvent("hashchange", {oldURL, newURL: location.href}));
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

describe("unsaved YAML", () => {
  it("is asked for before another page takes the editor away, and stays with a no", () => {
    goTo("#/c/k1/core.v1.pods/ns/a");
    const router = vi.fn();
    window.addEventListener("hashchange", router);
    const main = document.body.appendChild(Object.assign(document.createElement("main"), {id: "main-content"}));
    const editor = main.appendChild(document.createElement("div"));
    let dirty = true;
    const untrack = trackUnsavedEdits(editor, () => dirty);
    const ask = vi.spyOn(window, "confirm").mockReturnValue(false);

    goTo("#/c/k1/core.v1.pods");
    expect([location.hash, router.mock.calls.length, ask.mock.calls.length]).toEqual(["#/c/k1/core.v1.pods/ns/a", 0, 1]);
    expect(closes()).toBe(false);
    goTo("#/c/k1/core.v1.pods/ns/a?tab=yaml");
    expect([router.mock.calls.length, ask.mock.calls.length]).toEqual([1, 1]);
    ask.mockReturnValue(true);
    goTo("#/c/k1/core.v1.pods");
    expect([location.hash, router.mock.calls.length]).toEqual(["#/c/k1/core.v1.pods", 2]);

    // As the router's replace() says it.
    const failed = vi.fn((e: ErrorEvent) => e.preventDefault());
    window.addEventListener("error", failed);
    window.dispatchEvent(new Event("hashchange"));
    window.removeEventListener("error", failed);
    expect([failed.mock.calls.length, router.mock.calls.length]).toEqual([0, 3]);

    dirty = false;
    goTo("#/settings");
    expect([ask.mock.calls.length, closes()]).toEqual([2, true]);
    untrack();
    main.remove();
    ask.mockRestore();
    window.removeEventListener("hashchange", router);
  });
});
