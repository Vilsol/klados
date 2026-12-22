import {tick} from "svelte";

/**
 * Keeps the keyboard's place when an update removes the focused control of
 * root(), as Suspend goes when Resume comes: what stands there next gets the
 * focus. selector names the stops; what() is what the update changes. Call it
 * during component init.
 */
export function keepFocusNear(root: () => HTMLElement | undefined, what: () => unknown, selector = "button"): void {
  $effect.pre(() => {
    what();
    const el = root();
    const focused = document.activeElement;
    if (!(el && focused instanceof HTMLElement && el.contains(focused))) {
      return;
    }
    const at = [...el.querySelectorAll(selector)].indexOf(focused);
    tick().then(() => {
      if (at >= 0 && !focused.isConnected && document.activeElement === document.body) {
        const stops = root()?.querySelectorAll<HTMLElement>(selector) ?? [];
        stops[Math.min(at, stops.length - 1)]?.focus({preventScroll: true});
      }
    });
  });
}
