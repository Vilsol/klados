import {trackUnsavedEdits, type Typed} from "@klados/ui";
import {keymap} from "@codemirror/view";
import {Prec} from "@codemirror/state";

/** Ctrl+Enter confirms the dialog around the editor, and adds no line to its text. */
export const confirmKey = Prec.highest(keymap.of([{key: "Mod-Enter", run: () => true}]));

/** An Escape that the editor took, to close its completions, does not close the dialog around it. */
export function keepEscape(el: HTMLElement) {
  el.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && e.defaultPrevented) {
      e.stopPropagation();
    }
  });
}

/** Has the browser ask before the page goes away with what somebody typed (leave-guard.ts). */
export function holdsPage(el: HTMLElement, {written, typed}: {written: () => boolean; typed: () => Typed}) {
  return {destroy: trackUnsavedEdits(el, written, typed)};
}

/** What a dialog may do that was asked to close: written is whether that loses what somebody typed. */
export function mayClose(written: boolean): boolean {
  // biome-ignore lint/suspicious/noAlert: as for unsaved YAML edits
  return !written || confirm("Discard what you wrote?");
}
