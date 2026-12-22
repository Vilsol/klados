<script lang="ts">
  import {Check, Minus} from "lucide-svelte";

  // The list's checkbox (ViewList), with a target of 24 px.
  let {checked, name, onclick}: {checked: boolean | "mixed"; name: string; onclick: (e: MouseEvent) => void} = $props();
</script>

<button
  type="button"
  role="checkbox"
  aria-checked={checked}
  aria-label={name}
  class="inline-flex items-center justify-center min-w-6 min-h-6 rounded cursor-pointer focus-visible:outline-2 focus-visible:outline-accent group/check"
  {onclick}
>
  <span
    class="flex items-center justify-center size-4 rounded border transition-colors {checked
      ? 'bg-accent border-accent text-accent-fg'
      : 'border-muted group-hover/check:border-accent'}"
  >
    {#if checked === "mixed"}<Minus size={10} aria-hidden="true" />{:else if checked}<Check size={10} aria-hidden="true" />{/if}
  </span>
</button>
