import {confirmDiscardEdits, hasUnsavedEdits} from "@klados/ui";

// What stands between the user and another page while something is unsaved. main.ts
// imports it before the router: a window calls its listeners for a hash change in
// the order they came.
let leaving: (() => void) | undefined;
// The router's replace() sends a hash change of its own, which names no addresses.
const pathOf = (url?: string) => url?.split("#")[1]?.split("?")[0];
window.addEventListener("hashchange", (e) => {
  if (leaving) {
    e.stopImmediatePropagation();
    leaving();
  } else if (pathOf(e.oldURL) !== pathOf(e.newURL) && !confirmDiscardEdits(document.getElementById("main-content"))) {
    e.stopImmediatePropagation();
    history.replaceState(history.state, "", e.oldURL);
  }
});
// A pop-out is closed by the window that opened it, which has asked.
if (!new URLSearchParams(window.location.search).has("panel")) {
  window.addEventListener("beforeunload", (e) => {
    if (hasUnsavedEdits(document.body)) {
      e.preventDefault();
    }
  });
}

/** Asks before the user leaves this page or the app: ask gets what goes where they wanted. Returns what ends it. */
export function guardLeaving(ask: (go: () => void) => void): () => void {
  const here = window.location.hash;
  const guard = () => {
    const there = window.location.hash;
    history.replaceState(history.state, "", here || "#/");
    ask(() => {
      stop();
      window.location.hash = there;
    });
  };
  const onbeforeunload = (e: BeforeUnloadEvent) => e.preventDefault();
  const stop = () => {
    window.removeEventListener("beforeunload", onbeforeunload);
    if (leaving === guard) {
      leaving = undefined;
    }
  };
  leaving = guard;
  window.addEventListener("beforeunload", onbeforeunload);
  return stop;
}
