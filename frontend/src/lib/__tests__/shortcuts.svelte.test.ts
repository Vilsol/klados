import {describe, it, expect, vi, beforeEach} from "vitest";
import {System} from "@wailsio/runtime";
import {ShortcutStore} from "$lib/stores/shortcuts.svelte";

function makeKeyEvent(overrides: Partial<KeyboardEvent> = {}): KeyboardEvent {
  return {
    ctrlKey: false,
    altKey: false,
    shiftKey: false,
    metaKey: false,
    key: "",
    preventDefault: vi.fn(),
    ...overrides,
  } as unknown as KeyboardEvent;
}

describe("ShortcutStore", () => {
  let store: ShortcutStore;

  beforeEach(() => {
    store = new ShortcutStore();
  });

  it("starts in normal mode", () => {
    expect(store.focusMode).toBe("normal");
  });

  it("setMode changes focusMode", () => {
    store.setMode("terminal");
    expect(store.focusMode).toBe("terminal");
    store.setMode("editor");
    expect(store.focusMode).toBe("editor");
    store.setMode("normal");
    expect(store.focusMode).toBe("normal");
  });

  it("fires registered shortcut in normal mode", () => {
    const action = vi.fn();
    store.register({id: "test", keys: "Control+k", action, description: "Test"});
    const e = makeKeyEvent({ctrlKey: true, key: "k"});
    store.dispatch(e);
    expect(action).toHaveBeenCalledOnce();
    expect(e.preventDefault).toHaveBeenCalledOnce();
  });

  it("leaves the page alone when Escape closed a dialog on it", () => {
    const action = vi.fn();
    store.register({id: "escape", keys: "Escape", action, description: "Back"});
    store.dispatch(makeKeyEvent({key: "Escape", defaultPrevented: true}));
    expect(action).not.toHaveBeenCalled();
    store.dispatch(makeKeyEvent({key: "Escape", defaultPrevented: false}));
    expect(action).toHaveBeenCalledOnce();
  });

  it("does not fire shortcut in terminal mode", () => {
    const action = vi.fn();
    store.register({id: "test", keys: "Control+k", action, description: "Test"});
    store.setMode("terminal");
    const e = makeKeyEvent({ctrlKey: true, key: "k"});
    store.dispatch(e);
    expect(action).not.toHaveBeenCalled();
  });

  it("takes Cmd for Ctrl on a Mac, and there only", () => {
    const action = vi.fn();
    store.register({id: "palette", keys: "Control+k", action, description: "Palette"});
    store.dispatch(makeKeyEvent({metaKey: true, key: "k"}));
    expect(action).not.toHaveBeenCalled();
    vi.mocked(System.IsMac).mockReturnValue(true);
    store.dispatch(makeKeyEvent({metaKey: true, key: "k"}));
    store.dispatch(makeKeyEvent({ctrlKey: true, key: "k"}));
    expect(action).toHaveBeenCalledTimes(2);

    const own = vi.fn();
    store.register({id: "own", keys: "Meta+k", action: own, description: "The user's own"});
    store.dispatch(makeKeyEvent({metaKey: true, key: "k"}));
    expect(own).toHaveBeenCalledOnce();
    expect(action).toHaveBeenCalledTimes(2);
    vi.mocked(System.IsMac).mockReturnValue(false);
  });

  it("escape chord exits terminal mode", () => {
    store.setMode("terminal");
    const e = makeKeyEvent({ctrlKey: true, shiftKey: true, key: "Escape"});
    store.dispatch(e);
    expect(store.focusMode).toBe("normal");
    expect(e.preventDefault).toHaveBeenCalledOnce();
  });

  it("does not fire normal-only shortcut in editor mode", () => {
    const action = vi.fn();
    store.register({id: "test", keys: "Control+z", action, description: "Test"});
    store.setMode("editor");
    store.dispatch(makeKeyEvent({ctrlKey: true, key: "z"}));
    expect(action).not.toHaveBeenCalled();
  });

  it("fires shortcut with editor mode when explicitly listed", () => {
    const action = vi.fn();
    store.register({id: "test", keys: "Control+k", action, description: "Test", modes: ["normal", "editor"]});
    store.setMode("editor");
    const e = makeKeyEvent({ctrlKey: true, key: "k"});
    store.dispatch(e);
    expect(action).toHaveBeenCalledOnce();
  });

  it.each([
    ["with Caps Lock", {key: "K", code: "KeyK"}],
    ["on a Cyrillic layout", {key: "л", code: "KeyK"}],
  ])("fires a Ctrl shortcut %s, and not the one with Shift", (_, key) => {
    const [plain, shifted] = [vi.fn(), vi.fn()];
    store.register({id: "a", keys: "Control+k", description: "", action: plain});
    store.register({id: "b", keys: "Control+Shift+K", description: "", action: shifted});
    store.dispatch(makeKeyEvent({...key, ctrlKey: true}));
    expect([plain.mock.calls.length, shifted.mock.calls.length]).toEqual([1, 0]);
    store.dispatch(makeKeyEvent({...key, ctrlKey: true, shiftKey: true}));
    expect([plain.mock.calls.length, shifted.mock.calls.length]).toEqual([1, 1]);
  });

  it("unregister removes shortcut", () => {
    const action = vi.fn();
    store.register({id: "test", keys: "Control+k", action, description: "Test"});
    store.unregister("test");
    store.dispatch(makeKeyEvent({ctrlKey: true, key: "k"}));
    expect(action).not.toHaveBeenCalled();
  });

  it("unbound shortcut (keys: '') never fires", () => {
    const action = vi.fn();
    store.register({id: "test", keys: "", action, description: "Unbound"});
    // Some platforms (WebKitGTK) fire Shift keydown with shiftKey=false, producing
    // an empty combo. Either way an unbound shortcut must not match.
    store.dispatch(makeKeyEvent({shiftKey: false, key: "Shift"}));
    store.dispatch(makeKeyEvent({shiftKey: true, key: "Shift"}));
    store.dispatch(makeKeyEvent({key: ""}));
    expect(action).not.toHaveBeenCalled();
  });

  it("re-registering same id replaces shortcut", () => {
    const action1 = vi.fn();
    const action2 = vi.fn();
    store.register({id: "test", keys: "Control+k", action: action1, description: "Test"});
    store.register({id: "test", keys: "Control+k", action: action2, description: "Test v2"});
    store.dispatch(makeKeyEvent({ctrlKey: true, key: "k"}));
    expect(action1).not.toHaveBeenCalled();
    expect(action2).toHaveBeenCalledOnce();
  });
});
