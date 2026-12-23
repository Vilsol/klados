// What stands between the user and another page while something is unsaved. main.ts
// imports it before the router: a window calls its listeners for a hash change in
// the order they came.
let leaving: (() => void) | undefined;
window.addEventListener("hashchange", (e) => {
  if (leaving) {
    e.stopImmediatePropagation();
    leaving();
  }
});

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
