<script lang="ts">
  // Shows, on keyboard focus and on a press of a help mark, the tooltip that
  // hover shows: the title of the element, or of what a focusable wrapper holds. One listener for a
  // whole panel. The title already is the accessible description, so this is
  // for the eyes only.
  let {root}: {root: HTMLElement | undefined} = $props();
  let tip = $state.raw<{text: string; x: number; y: number} | undefined>();

  $effect(() => {
    if (!root) {
      return;
    }
    const hide = () => {
      tip = undefined;
    };
    // Also when the focused element is taken away while Svelte updates the page, in which no state may be set.
    const leave = () => {
      const left = tip;
      queueMicrotask(() => {
        if (tip === left) {
          tip = undefined;
        }
      });
    };
    const showFor = (el: HTMLElement) => {
      const text = el.title || (el.hasAttribute("data-more") ? el.querySelector<HTMLElement>("[title]")?.title : undefined);
      if (!text) {
        hide();
        return;
      }
      const box = el.getBoundingClientRect();
      tip = {text, x: Math.max(8, Math.min(box.left, window.innerWidth - 328)), y: box.bottom + 4};
    };
    const focus = (e: FocusEvent) => {
      const el = e.target as HTMLElement;
      if (el.matches(":focus-visible")) {
        showFor(el);
      }
    };
    const click = (e: MouseEvent) => {
      const help = (e.target as Element).closest<HTMLElement>("[data-help]");
      if (help) {
        showFor(help);
      }
    };
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        hide();
      }
    };
    root.addEventListener("focusin", focus);
    root.addEventListener("click", click);
    root.addEventListener("focusout", leave);
    root.addEventListener("keydown", key);
    window.addEventListener("scroll", hide, true);
    return () => {
      root.removeEventListener("focusin", focus);
      root.removeEventListener("click", click);
      root.removeEventListener("focusout", leave);
      root.removeEventListener("keydown", key);
      window.removeEventListener("scroll", hide, true);
    };
  });
</script>

{#if tip}
  <div
    aria-hidden="true"
    data-focus-tooltip
    class="fixed z-50 max-w-80 rounded border border-border bg-bg px-2 py-1 text-xs text-fg shadow-lg break-words whitespace-pre-line pointer-events-none"
    style:left="{tip.x}px"
    style:top="{tip.y}px"
  >{tip.text}</div>
{/if}
