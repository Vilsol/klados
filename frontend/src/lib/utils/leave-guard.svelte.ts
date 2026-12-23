/**
 * Asks before the user leaves a page with something unsaved: for another page of
 * the app, before the router hears of it, and for the browser. ask gets what goes
 * there. Call during component init.
 */
export function guardLeaving(unsaved: () => boolean, ask: (go: () => void) => void): void {
  $effect(() => {
    if (!unsaved()) {
      return;
    }
    const here = window.location.hash;
    let going = false;
    const onhashchange = (e: Event) => {
      const there = window.location.hash;
      if (going || there === here) {
        return;
      }
      e.stopImmediatePropagation();
      history.replaceState(history.state, "", here || "#/");
      ask(() => {
        going = true;
        window.location.hash = there;
      });
    };
    const onbeforeunload = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("hashchange", onhashchange, {capture: true});
    window.addEventListener("beforeunload", onbeforeunload);
    return () => {
      window.removeEventListener("hashchange", onhashchange, {capture: true});
      window.removeEventListener("beforeunload", onbeforeunload);
    };
  });
}
