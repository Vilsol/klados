import {describe, it, expect, vi} from "vitest";
import {onShortcutAction, fireShortcutAction} from "$lib/stores/shortcutActions";

describe("shortcutActions", () => {
  it("does nothing when no handler is registered", () => {
    expect(() => fireShortcutAction("confirmDialog")).not.toThrow();
  });

  it("does not replay a fire to handlers registered later", () => {
    fireShortcutAction("focusSearch");
    const handler = vi.fn();
    const off = onShortcutAction("focusSearch", handler);
    expect(handler).not.toHaveBeenCalled();
    fireShortcutAction("focusSearch");
    expect(handler).toHaveBeenCalledTimes(1);
    off();
  });

  it("calls only the most recently registered handler", () => {
    const back = vi.fn();
    const front = vi.fn();
    const offBack = onShortcutAction("confirmDialog", back);
    const offFront = onShortcutAction("confirmDialog", front);

    fireShortcutAction("confirmDialog");
    expect(front).toHaveBeenCalledTimes(1);
    expect(back).not.toHaveBeenCalled();

    offFront();
    fireShortcutAction("confirmDialog");
    expect(back).toHaveBeenCalledTimes(1);
    expect(front).toHaveBeenCalledTimes(1);

    offBack();
    fireShortcutAction("confirmDialog");
    expect(back).toHaveBeenCalledTimes(1);
  });

  it("unregistering a handler below the top keeps the top active", () => {
    const back = vi.fn();
    const front = vi.fn();
    const offBack = onShortcutAction("focusSearch", back);
    const offFront = onShortcutAction("focusSearch", front);

    offBack();
    fireShortcutAction("focusSearch");
    expect(front).toHaveBeenCalledTimes(1);
    expect(back).not.toHaveBeenCalled();
    offFront();
  });
});
