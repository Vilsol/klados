<script lang="ts">
  import {renderer} from "./panels/renderer.svelte";
  import {windowAt} from "./panels/window-at";
  import {slotRegistry} from "./slots.svelte.js";

  // The overviewCard templates, below what klados says of the cluster.
  let {context}: {context: string} = $props();
  const cards = $derived(slotRegistry.getTemplates("overviewCard"));
</script>

{#if cards.length > 0}
  {@const r = renderer.use()}
  <section class="hidden has-[[data-plugin-card]]:flex flex-col gap-3" data-plugin-cards>
    <h2 class="text-xs font-semibold uppercase tracking-wider text-muted">From plugins</h2>
    <div class="grid gap-3 grid-cols-[repeat(auto-fill,minmax(min(100%,22rem),1fr))] items-start">
      {#each cards as entry (entry.key)}
        {#if r}<r.CardPanel {entry} at={windowAt(context)} />{/if}
      {/each}
    </div>
  </section>
{/if}
