<script lang="ts">
  import {tick} from "svelte";
  import {getPanel} from "./context";

  // What a list does not show, and the way to more of it: the host draws as many
  // entries as the window asks for, below those that are there, so the reader
  // keeps the place. note says what else follows from it.
  let {k, shown, more = 0, next, note = "", class: cls = ""}: {k: string; shown: number; more?: number; next?: number; note?: string; class?: string} = $props();
  const panel = getPanel();
  const ask = $derived(next ? panel.on.onselecttab : undefined);
  let asked = $state(0);
  const waits = $derived(asked > shown && next !== undefined && asked >= next);

  // The button goes with the last of the entries. Who used it from the keyboard
  // goes on from here.
  let end = $state<HTMLElement>();
  let used = false;
  $effect(() => {
    if (more === 0 && used) {
      used = false;
      tick().then(() => end?.focus({preventScroll: true}));
    }
  });
</script>

{#if more > 0}
  <p class="text-xs text-muted {cls}">
    {#if ask && next}
      <button
        type="button"
        class="text-accent min-h-6 pe-1 cursor-pointer hover:underline rounded-sm focus-visible:outline-2 focus-visible:outline-accent aria-disabled:cursor-default aria-disabled:no-underline"
        aria-disabled={waits || undefined}
        aria-busy={waits || undefined}
        onclick={() => {
          if (!waits) {
            asked = next;
            used = true;
            ask(k, String(next));
          }
        }}>Show {(next - shown).toLocaleString()} more</button
      >{#if next - shown < more}of {more.toLocaleString()}{/if}
    {:else}
      {more.toLocaleString()} more not shown
    {/if}{note}
  </p>
{:else if asked}
  <p bind:this={end} tabindex="-1" class="text-xs text-muted focus-visible:outline-none {cls}">All {shown.toLocaleString()} are shown</p>
{/if}
