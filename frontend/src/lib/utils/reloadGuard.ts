// The desktop webview reloads the whole application on F5 and Ctrl+R (Cmd+R),
// dropping unsaved YAML edits, open shells and panel state; lists are live,
// so nothing needs it. A browser tab (klados serve) keeps its own reload.
// Only the default action is cancelled: the keys still reach the page, so a
// shell keeps Ctrl+R for its history search.

export function isReloadKey(e: KeyboardEvent): boolean {
  return e.key === "F5" || ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "r");
}

/** Cancels the reload keys while isDesktop() holds; returns the remover. */
export function installReloadGuard(isDesktop: () => boolean): () => void {
  const onKeyDown = (e: KeyboardEvent) => {
    if (isDesktop() && isReloadKey(e)) {
      e.preventDefault();
    }
  };
  window.addEventListener("keydown", onKeyDown, {capture: true});
  return () => window.removeEventListener("keydown", onKeyDown, {capture: true});
}
