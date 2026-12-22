<script lang="ts" module>
  const MIN = {
    s: "grid-cols-[repeat(auto-fill,minmax(min(100%,12rem),1fr))]",
    m: "grid-cols-[repeat(auto-fill,minmax(min(100%,18rem),1fr))]",
    l: "grid-cols-[repeat(auto-fill,minmax(min(100%,26rem),1fr))]",
  };
</script>

<script lang="ts">
  import type {BlockGrid} from "../model";
  import Blocks from "./Blocks.svelte";

  let {block}: {block: BlockGrid} = $props();
</script>

<div class="w-full grid gap-3 {MIN[block.minWidth ?? 'm']}"><Blocks blocks={block.blocks} /></div>
