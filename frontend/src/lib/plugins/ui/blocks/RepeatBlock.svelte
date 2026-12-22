<script lang="ts">
  import type {BlockRepeat} from "../model";
  import Blocks from "./Blocks.svelte";
  import Empty from "./Empty.svelte";
  import {uniqueKeys} from "./share";

  // Draws no element of its own, so that repeated cards are cells of a grid.
  let {block}: {block: BlockRepeat} = $props();
  const items = $derived(block.items ?? []);
  const keys = $derived(uniqueKeys(items, (item) => item.k));
</script>

{#each items as item, i (keys[i])}
  <Blocks blocks={item.blocks} />
{:else}
  {#if block.empty !== undefined}<Empty empty={block.empty} />{/if}
{/each}
{#if block.more}
  <!-- The model has no way to ask for the rest. -->
  <p class="col-span-full text-xs text-muted">{block.more} more not shown</p>
{/if}
