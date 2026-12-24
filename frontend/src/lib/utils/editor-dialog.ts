/** An Escape that the editor took, to close its completions, does not close the dialog around it. */
export function keepEscape(el: HTMLElement) {
  el.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && e.defaultPrevented) {
      e.stopPropagation();
    }
  });
}

/** What a dialog may do that was asked to close: written is whether that loses what somebody typed. */
export function mayClose(written: boolean): boolean {
  // biome-ignore lint/suspicious/noAlert: as for unsaved YAML edits
  return !written || confirm("Discard what you wrote?");
}
