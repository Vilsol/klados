<script lang="ts">
  import type {BlockRepeat} from "../model";
  import Blocks from "./Blocks.svelte";
  import Empty from "./Empty.svelte";
  import {uniqueKeys} from "./share";
  import ShowMore from "./ShowMore.svelte";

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
<ShowMore k={block.k} shown={items.length} more={block.more} next={block.next} class="col-span-full" />
