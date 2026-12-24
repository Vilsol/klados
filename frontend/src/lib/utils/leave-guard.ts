import {confirmDiscardEdits, hasUnsavedEdits} from "@klados/ui";

// What stands between the user and another page while something is unsaved. main.ts
// imports it before the router: a window calls its listeners for a hash change in
// the order they came.
let leaving: (() => void) | undefined;
const pathOf = (url: string) => url.split("#")[1]?.split("?")[0];
// The address of the page that is shown. That of the event is another one when two
// links were followed before the first of their events came.
let shown = window.location.href;
window.addEventListener("hashchange", (e) => {
  if (leaving) {
    e.stopImmediatePropagation();
    leaving();
    return;
  }
  // The router's replace() sends a hash change of its own, which names no addresses.
  if (e.oldURL && pathOf(shown) !== pathOf(window.location.href) && !confirmDiscardEdits(document.getElementById("main-content"))) {
    e.stopImmediatePropagation();
    history.replaceState(history.state, "", shown);
    return;
  }
  shown = window.location.href;
});
let agreed = false;
window.addEventListener("beforeunload", (e) => {
  if (!agreed && hasUnsavedEdits(document.body)) {
    e.preventDefault();
  }
});

/** The user has agreed to lose what is unsaved here: this window closes without another question. */
export function closeUnasked() {
  agreed = true;
}

/** Asks before the user leaves this page or the app: ask gets what goes where they wanted. Returns what ends it. */
export function guardLeaving(ask: (go: () => void) => void): () => void {
  const here = window.location.hash || "#/";
  const guard = () => {
    const there = window.location.hash;
    if (there === here) {
      return; // the second of two changes: the first was asked about
    }
    history.replaceState(history.state, "", here);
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
