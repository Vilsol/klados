<script lang="ts">
  import BlockValue from "../blocks/BlockValue.svelte";
  import {uniqueKeys} from "../blocks/share";
  import ShowMore from "../blocks/ShowMore.svelte";
  import type {BlockTimeline} from "../model";
  import {Icon, TONE_FILL, TONE_TEXT} from "../values";

  // Entries in the host's order, along a rail. The tone colours the mark
  // only: the text says what happened.
  let {block}: {block: BlockTimeline} = $props();
  const items = $derived(block.items ?? []);
  const keys = $derived(uniqueKeys(items, (i) => i.k));
</script>

{#if items.length > 0}
  <ol class="flex flex-col min-w-0 w-full">
    {#each items as item, i (keys[i])}
      <li class="relative flex gap-3 min-w-0 pb-3 last:pb-0">
        {#if i < items.length - 1}<span aria-hidden="true" class="absolute start-[7px] top-4 bottom-0 w-px bg-border"></span>{/if}
        <span class="shrink-0 w-4 h-5 flex items-center justify-center">
          {#if item.icon}<Icon name={item.icon} size="s" class={TONE_TEXT[item.tone ?? "neutral"]} />{:else}<span
              aria-hidden="true"
              class="w-2 h-2 rounded-full {TONE_FILL[item.tone ?? 'neutral']}"
            ></span>{/if}
        </span>
        <div class="min-w-0 flex-1">
          <div class="flex flex-wrap items-baseline gap-x-2">
            <p dir="auto" class="text-sm font-medium break-words min-w-0">
              {#if item.ref}<BlockValue value={{t: "ref", ref: item.ref, text: item.title}} />{:else}{item.title}{/if}
            </p>
            <div class="text-xs text-muted"><BlockValue value={{t: "time", at: item.time, format: "relative"}} /></div>
          </div>
          {#if item.body}<p dir="auto" class="text-xs text-muted break-words whitespace-pre-line">{item.body}</p>{/if}
        </div>
      </li>
    {/each}
  </ol>
{:else}
  <p class="text-xs text-muted">Nothing to show</p>
{/if}
<ShowMore k={block.k} shown={block.items?.length ?? 0} more={block.more} next={block.next} />
