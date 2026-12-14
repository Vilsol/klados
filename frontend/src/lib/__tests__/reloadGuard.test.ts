import {afterEach, describe, expect, it} from "vitest";
import {installReloadGuard} from "$lib/utils/reloadGuard";

let remove: (() => void) | undefined;

afterEach(() => {
  remove?.();
  remove = undefined;
  document.body.innerHTML = "";
});

function press(init: KeyboardEventInit, target: EventTarget = document.body): {event: KeyboardEvent; reached: boolean} {
  let reached = false;
  const listener = () => {
    reached = true;
  };
  target.addEventListener("keydown", listener);
  const event = new KeyboardEvent("keydown", {bubbles: true, cancelable: true, ...init});
  target.dispatchEvent(event);
  target.removeEventListener("keydown", listener);
  return {event, reached};
}

describe("reload guard", () => {
  it("cancels F5 and Ctrl+R in the desktop app, also from an editor, and still delivers the keys", () => {
    remove = installReloadGuard(() => true);
    const editor = document.createElement("textarea");
    document.body.append(editor);
    for (const [init, target] of [
      [{key: "F5"}, document.body],
      [{key: "F5", ctrlKey: true}, document.body],
      [{key: "r", ctrlKey: true}, document.body],
      [{key: "R", ctrlKey: true, shiftKey: true}, document.body],
      [{key: "r", metaKey: true}, document.body],
      [{key: "F5"}, editor],
      [{key: "r", ctrlKey: true}, editor],
    ] as const) {
      const {event, reached} = press(init, target);
      expect(event.defaultPrevented, JSON.stringify(init)).toBe(true);
      expect(reached, JSON.stringify(init)).toBe(true);
    }
  });

  it("leaves other keys alone", () => {
    remove = installReloadGuard(() => true);
    for (const init of [{key: "r"}, {key: "t", ctrlKey: true}, {key: "r", ctrlKey: true, altKey: true}, {key: "F6"}]) {
      expect(press(init).event.defaultPrevented, JSON.stringify(init)).toBe(false);
    }
  });

  it("leaves the browser's reload to a browser tab (klados serve)", () => {
    remove = installReloadGuard(() => false);
    expect(press({key: "F5"}).event.defaultPrevented).toBe(false);
    expect(press({key: "r", ctrlKey: true}).event.defaultPrevented).toBe(false);
  });

  it("asks at each key press, so it follows the capabilities once they load", () => {
    let desktop = false;
    remove = installReloadGuard(() => desktop);
    expect(press({key: "F5"}).event.defaultPrevented).toBe(false);
    desktop = true;
    expect(press({key: "F5"}).event.defaultPrevented).toBe(true);
  });

  it("stops when removed", () => {
    installReloadGuard(() => true)();
    expect(press({key: "F5"}).event.defaultPrevented).toBe(false);
  });
});
