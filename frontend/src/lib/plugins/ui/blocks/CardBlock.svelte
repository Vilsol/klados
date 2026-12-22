<script lang="ts">
  import type {BlockCard} from "../model";
  import {Icon} from "../values";
  import ActionLink from "./ActionLink.svelte";
  import BlockView from "./Block.svelte";
  import Blocks from "./Blocks.svelte";
  import BlockValue from "./BlockValue.svelte";
  import {getPlacement, headingTag, setPlacement} from "./context";
  import {actionsBlock} from "./registry";

  let {block}: {block: BlockCard} = $props();
  const id = $props.id();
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
</script>

<article
  aria-labelledby="{id}-title"
  class="w-full min-w-0 flex flex-col gap-3 border border-border rounded-lg p-3 {placement.raised ? 'bg-bg' : 'bg-surface'}"
>
  <div class="flex items-start gap-2 min-w-0">
    {#if block.icon}<Icon name={block.icon} size="m" class="text-muted mt-0.5" />{/if}
    <div class="min-w-0 flex-1">
      <svelte:element this={headingTag(placement.level)} id="{id}-title" dir="auto" class="text-sm font-medium break-words"
        ><ActionLink action={block.onClick}>{block.title}</ActionLink></svelte:element
      >
      {#if block.subtitle}<p dir="auto" class="text-xs text-muted break-words">{block.subtitle}</p>{/if}
    </div>
    {#if block.badge}<div class="shrink-0 max-w-1/2 [overflow-wrap:anywhere]"><BlockValue value={block.badge} name={block.title} /></div>{/if}
  </div>
  <Blocks blocks={block.blocks} />
  {#if actions}<BlockView block={actions} />{/if}
</article>
