<script lang="ts">
  import type {BlockEmptyState} from "../model";
  import {Icon} from "../values";
  import BlockView from "./Block.svelte";
  import {actionsBlock} from "./registry";

  let {block}: {block: BlockEmptyState} = $props();
  const actions = $derived(actionsBlock(block.k, block.action && [block.action]));
</script>

<div class="flex flex-col items-center gap-1 px-4 py-6 text-center min-w-0">
  {#if block.icon}<Icon name={block.icon} size="xl" class="text-muted mb-1" />{/if}
  <p dir="auto" class="text-sm font-medium max-w-prose break-words w-full">{block.title}</p>
  {#if block.body}<p dir="auto" class="text-xs text-muted max-w-prose whitespace-pre-line break-words w-full">{block.body}</p>{/if}
  {#if actions}<div class="mt-2"><BlockView block={actions} /></div>{/if}
</div>
