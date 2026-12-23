<script lang="ts">
  import {untrack} from "svelte";
  import type {BlockCard} from "../model";
  import {Icon} from "../values";
  import ActionLink from "./ActionLink.svelte";
  import BlockView from "./Block.svelte";
  import Blocks from "./Blocks.svelte";
  import BlockValue from "./BlockValue.svelte";
  import {getPanel, getPlacement, headingTag, setPlacement} from "./context";
  import {actionsBlock} from "./registry";

  let {block}: {block: BlockCard} = $props();
  const id = $props.id();
  const panel = getPanel();
  const placement = getPlacement();
  setPlacement({
    get level() {
      return placement.level + 1;
    },
    get raised() {
      return !placement.raised;
    },
    top: false,
  });
  const actions = $derived(actionsBlock(block.k, block.actions));
  // collapsed is how the card starts; after that it is the user's.
  const startsOpen = untrack(() => !block.collapsed);
  const open = $derived(!block.collapsible || (panel.memory.cardOpen(block.k) ?? startsOpen));
  // A title that leads somewhere keeps its click; the arrow beside it folds.
  const linked = $derived(block.onClick !== undefined && panel.runner.can(block.onClick));
</script>

{#snippet body()}
  <Blocks blocks={block.blocks} />
  {#if actions}<BlockView block={actions} />{/if}
{/snippet}

{#snippet fold(label?: string)}
  <button
    type="button"
    class="inline-flex items-start gap-1 min-h-6 min-w-6 max-w-full text-start cursor-pointer rounded-sm hover:text-muted focus-visible:outline-2 focus-visible:outline-accent"
    aria-expanded={open}
    aria-controls="{id}-body"
    aria-label={label}
    onclick={() => panel.memory.setCardOpen(block.k, !open)}
    ><Icon name="chevron-right" size="s" class="mt-1 transition-transform motion-reduce:transition-none {open ? 'rotate-90' : 'rtl:-scale-x-100'}" />{#if !label}<span
        class="min-w-0 break-words">{block.title}</span
      >{/if}</button
  >
{/snippet}

<article
  aria-labelledby="{id}-title"
  class="w-full min-w-0 flex flex-col {open ? 'gap-3' : ''} border border-border rounded-lg p-3 {placement.raised ? 'bg-bg' : 'bg-surface'}"
>
  <div class="flex items-start gap-2 min-w-0">
    {#if block.collapsible && linked}{@render fold(`Details of ${block.title}`)}{/if}
    {#if block.icon}<Icon name={block.icon} size="m" class="text-muted mt-0.5" />{/if}
    <div class="flex min-w-0 flex-1 flex-wrap items-start gap-x-2 gap-y-1">
      <div class="min-w-0 grow basis-32">
        <svelte:element this={headingTag(placement.level)} id="{id}-title" dir="auto" class="text-sm font-medium break-words"
          >{#if block.collapsible && !linked}{@render fold()}{:else}<ActionLink action={block.onClick}>{block.title}</ActionLink>{/if}</svelte:element
        >
        {#if block.subtitle}<p dir="auto" class="text-xs text-muted break-words">{block.subtitle}</p>{/if}
      </div>
      {#if block.badge}<div class="max-w-full [overflow-wrap:anywhere]"><BlockValue value={block.badge} name={block.title} /></div>{/if}
    </div>
  </div>
  {#if block.collapsible}
    <div id="{id}-body" hidden={!open}>{#if open}<div class="flex flex-col gap-3">{@render body()}</div>{/if}</div>
  {:else}{@render body()}{/if}
</article>
