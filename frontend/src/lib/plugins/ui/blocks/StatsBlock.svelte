<script lang="ts">
  import type {BlockStats} from "../model";
  import {TONE_TEXT} from "../values";
  import ActionLink from "./ActionLink.svelte";
  import BlockValue from "./BlockValue.svelte";
  import {getPlacement} from "./context";
  import {uniqueKeys} from "./share";

  let {block}: {block: BlockStats} = $props();
  const id = $props.id();
  const placement = getPlacement();
  const items = $derived(block.items ?? []);
  const keys = $derived(uniqueKeys(items, (s) => s.label));
</script>

<div role="group" class="w-full grid grid-cols-[repeat(auto-fill,minmax(min(100%,7rem),1fr))] gap-3">
  {#each items as stat, i (keys[i])}
    {@const tile = `${id}-${i}`}
    <div
      role="group"
      aria-labelledby="{tile}-label {tile}-value {tile}-sub"
      class="flex flex-col items-center justify-center gap-0.5 min-w-0 border border-border rounded-lg p-3 text-center {placement.raised ? 'bg-bg' : 'bg-surface'}"
      data-copy-scope
    >
      <div id="{tile}-label" dir="auto" class="order-2 text-xs text-muted max-w-full break-words">
        <ActionLink action={stat.onClick}>{stat.label}</ActionLink>
      </div>
      <div class="order-1 max-w-full flex flex-wrap items-baseline justify-center gap-x-1.5 min-w-0">
        <span id="{tile}-value" class="text-2xl font-semibold tabular-nums min-w-0 max-w-full break-words {TONE_TEXT[stat.tone ?? '']}"
          ><BlockValue value={stat.value} name={stat.label} /></span
        >
        {#if stat.sub}<span id="{tile}-sub" dir="auto" class="text-xs text-muted break-words min-w-0">{stat.sub}</span>{/if}
      </div>
      {#if stat.sparkline}<div class="order-3 mt-1"><BlockValue value={stat.sparkline} name={stat.label} /></div>{/if}
    </div>
  {/each}
</div>
