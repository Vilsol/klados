import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";
import "$lib/utils/webkit-keys";

function press(init: KeyboardEventInit, el: EventTarget = document.activeElement ?? document.body): KeyboardEvent {
  const e = new KeyboardEvent("keydown", {bubbles: true, cancelable: true, ...init});
  el.dispatchEvent(e);
  return e;
}

describe("the keys of WebKitGTK", () => {
  it("knows Shift+Tab as Tab, and leaves other unknown keys alone", () => {
    const seen: string[] = [];
    const listener = (e: KeyboardEvent) => seen.push(e.key);
    document.addEventListener("keydown", listener);
    press({key: "Unidentified", code: "Tab", shiftKey: true});
    press({key: "Unidentified", code: "Lang1"});
    document.removeEventListener("keydown", listener);
    expect(seen).toEqual(["Tab", "Unidentified"]);
  });

  describe("in a text field", () => {
    const command = vi.fn();
    const input = document.createElement("input");
    beforeEach(() => {
      command.mockReset();
      document.execCommand = command;
      document.body.append(input);
      input.focus();
    });
    afterEach(() => input.remove());

    it.each([
      ["Ctrl+Z", {key: "z"}, "undo"],
      ["Ctrl+Z with Caps Lock", {key: "Z"}, "undo"],
      ["Ctrl+Shift+Z", {key: "Z", shiftKey: true}, "redo"],
      ["Ctrl+Y", {key: "y"}, "redo"],
    ])("%s", (_, init, want) => {
      expect(press({ctrlKey: true, ...init}).defaultPrevented).toBe(true);
      expect(command.mock.calls).toEqual([[want]]);
    });

    it("leaves other keys alone", () => {
      expect(press({ctrlKey: true, key: "a"}).defaultPrevented).toBe(false);
      expect(press({key: "z"}).defaultPrevented).toBe(false);
      expect(command).not.toHaveBeenCalled();
    });
  });
});
