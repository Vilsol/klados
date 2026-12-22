<script lang="ts">
  import type {Block} from "../model";
  import BlockView from "./Block.svelte";
  import {uniqueKeys} from "./share";

  // Sibling blocks, each kept by its key: an update moves, adds and removes
  // blocks but never rebuilds one that stays. Draws no element of its own.
  let {blocks = []}: {blocks?: Block[]} = $props();
  const keys = $derived(uniqueKeys(blocks, (b) => b.k));
</script>

{#each blocks as block, i (keys[i])}
  <BlockView {block} />
{/each}
