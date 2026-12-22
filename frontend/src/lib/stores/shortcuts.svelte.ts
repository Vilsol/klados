import {preferencesStore} from "./preferences.svelte";

export type FocusMode = "normal" | "terminal" | "editor";

export interface ShortcutDef {
  id: string;
  // Key combo string: modifiers first, then key. E.g. 'Control+k', 'Control+Shift+Escape'
  keys: string;
  action: () => void;
  description: string;
  // Modes in which this shortcut fires. Defaults to ['normal'].
  modes?: FocusMode[];
  // Grouping category for the shortcut help dialog.
  category?: string;
  // If true, this shortcut is hidden from the help dialog (e.g. alias bindings).
  hidden?: boolean;
}

function buildKeyCombo(e: KeyboardEvent): string {
  const parts: string[] = [];
  if (e.ctrlKey) {
    parts.push("Control");
  }
  if (e.altKey) {
    parts.push("Alt");
  }
  if (e.shiftKey) {
    // Don't include Shift for symbol characters — Shift is already encoded
    // in the key value (e.g., Shift+/ produces e.key="?", so the combo
    // should be "?" not "Shift+?"). Only include Shift for letters/digits
    // and non-printable keys.
    const isShiftedSymbol = e.key.length === 1 && !/[a-zA-Z0-9]/.test(e.key);
    if (!isShiftedSymbol) {
      parts.push("Shift");
    }
  }
  if (e.metaKey) {
    parts.push("Meta");
  }
  if (!["Control", "Alt", "Shift", "Meta"].includes(e.key)) {
    parts.push(e.key);
  }
  return parts.join("+");
}

// A focused element inside [data-focus-mode] puts shortcuts in that mode, so
// readable text (logs, YAML, the detail drawer) keeps its own keys.
function regionMode(el: Element | null): FocusMode | null {
  const mode = el?.closest<HTMLElement>("[data-focus-mode]")?.dataset.focusMode;
  return mode === "editor" || mode === "terminal" ? mode : null;
}

export class ShortcutStore {
  focusMode = $state<FocusMode>("normal");
  private readonly _shortcuts: ShortcutDef[] = [];

  setMode(mode: FocusMode) {
    this.focusMode = mode;
  }

  register(def: ShortcutDef) {
    const idx = this._shortcuts.findIndex((s) => s.id === def.id);
    if (idx >= 0) {
      this._shortcuts[idx] = def;
    } else {
      this._shortcuts.push(def);
    }
  }

  unregister(id: string) {
    const idx = this._shortcuts.findIndex((s) => s.id === id);
    if (idx >= 0) {
      this._shortcuts.splice(idx, 1);
    }
  }

  getEffectiveKeys(def: ShortcutDef): string {
    const override = preferencesStore.getKeybinding(def.id);
    return override ?? def.keys;
  }

  getAll(): ShortcutDef[] {
    return [...this._shortcuts];
  }

  dispatch(e: KeyboardEvent) {
    const combo = buildKeyCombo(e);

    // A modifier-only keydown (e.g. pressing Shift alone) can produce an empty
    // combo on some platforms — WebKitGTK fires the initial Shift keydown with
    // e.shiftKey=false, and since the key itself is filtered out as a modifier,
    // parts ends up empty. An empty combo cannot represent a real shortcut, so
    // bailing out here also stops it from matching unbound (keys: "") shortcuts.
    if (combo === "") {
      return;
    }

    // A dialog or menu closed with it.
    if (e.key === "Escape" && e.defaultPrevented) {
      return;
    }

    if (this.focusMode === "terminal") {
      // Only the escape chord exits terminal capture mode
      if (combo === "Control+Shift+Escape") {
        this.focusMode = "normal";
        e.preventDefault();
      }
      return;
    }

    // Skip shortcuts when focus is on a text input and the key combo is a
    // standard text-editing operation (select-all, copy, paste, cut, undo, redo)
    // or an unmodified single key.
    const el = document.activeElement;
    const inTextInput =
      el instanceof HTMLInputElement ||
      el instanceof HTMLTextAreaElement ||
      (el instanceof HTMLElement && el.isContentEditable);

    if (inTextInput) {
      const hasModifier = e.ctrlKey || e.altKey || e.metaKey;
      if (!hasModifier) {
        return;
      }
      const textEditKeys = new Set(["a", "c", "v", "x", "z"]);
      if ((e.ctrlKey || e.metaKey) && !e.altKey && textEditKeys.has(e.key.toLowerCase())) {
        return;
      }
    }

    const mode = this.focusMode === "normal" ? (regionMode(el) ?? "normal") : this.focusMode;
    for (const def of this._shortcuts) {
      const effective = this.getEffectiveKeys(def);
      if (effective === "") {
        // Unbound shortcut — opt-in only, never matches.
        continue;
      }
      if (combo !== effective) {
        continue;
      }
      const modes = def.modes ?? ["normal"];
      if (!modes.includes(mode)) {
        continue;
      }
      e.preventDefault();
      def.action();
      return;
    }
  }
}

export const shortcutStore = new ShortcutStore();
