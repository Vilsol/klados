<script lang="ts">
  import type {BlockColumns} from "../model";
  import Blocks from "./Blocks.svelte";

  // Beside each other from 640 px of panel width, else under each other. The
  // widths are shares, 1 to 4; anything else the model could say is not CSS.
  let {block}: {block: BlockColumns} = $props();
  const columns = $derived(block.columns ?? []);
  const shares = $derived(columns.map((c) => `minmax(0, ${Math.min(4, Math.max(1, Math.trunc(Number(c.width)) || 1))}fr)`).join(" "));
</script>

<div class="w-full grid gap-4 grid-cols-1 @[640px]/panel:grid-cols-(--shares)" style:--shares={shares}>
  {#each columns as column, i (i)}
    <div class="flex flex-col gap-4 min-w-0"><Blocks blocks={column.blocks} /></div>
  {/each}
</div>
