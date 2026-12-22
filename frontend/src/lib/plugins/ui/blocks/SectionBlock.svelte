<script lang="ts">
  import {untrack} from "svelte";
  import type {BlockSection} from "../model";
  import {Icon} from "../values";
  import BlockView from "./Block.svelte";
  import Blocks from "./Blocks.svelte";
  import {getPanel, getPlacement, headingTag, setPlacement} from "./context";
  import {actionsBlock} from "./registry";

  let {block}: {block: BlockSection} = $props();
  const id = $props.id();
  const panel = getPanel();
  const placement = getPlacement();
  setPlacement({
    get level() {
      return headed ? placement.level + 1 : placement.level;
    },
    get raised() {
      return placement.top || placement.raised;
    },
    top: false,
  });

  // collapsed is where the section starts; after that it is the user's.
  const startsOpen = untrack(() => !block.collapsed);
  const open = $derived(!block.collapsible || (panel.memory.sectionOpen(block.k) ?? startsOpen));
  const headed = $derived(Boolean(block.title) || block.collapsible === true);
  const title = $derived(block.title || "Details");
  const actions = $derived(actionsBlock(block.k, block.actions, "end"));
</script>

<section
  aria-labelledby={headed ? `${id}-title` : undefined}
  aria-describedby={block.description ? `${id}-description` : undefined}
  class="w-full min-w-0 {placement.top ? 'bg-surface border border-border rounded-lg p-4' : ''}"
>
  {#if headed || actions}
    <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
      {#if headed}
        <svelte:element
          this={headingTag(placement.level)}
          id="{id}-title"
          dir="auto"
          class="min-w-0 break-words font-semibold {placement.top ? 'text-xs text-muted uppercase tracking-wide' : 'text-sm'}"
        >
          {#if block.collapsible}
            <button
              type="button"
              class="inline-flex items-center gap-1 min-h-6 max-w-full text-start cursor-pointer rounded-sm hover:text-fg focus-visible:outline-2 focus-visible:outline-accent"
              aria-expanded={open}
              aria-controls="{id}-body"
              onclick={() => panel.memory.setSectionOpen(block.k, !open)}
              ><Icon name="chevron-right" size="s" class="transition-transform motion-reduce:transition-none {open ? 'rotate-90' : 'rtl:-scale-x-100'}" /><span
                class="min-w-0 break-words">{title}</span
              ></button
            >
          {:else}{title}{/if}
        </svelte:element>
      {/if}
      {#if actions}<div class="ms-auto"><BlockView block={actions} /></div>{/if}
    </div>
  {/if}
  {#if block.description}
    <p id="{id}-description" dir="auto" class="mt-1 text-xs text-muted max-w-prose whitespace-pre-line break-words">{block.description}</p>
  {/if}
  <div id="{id}-body" hidden={!open}>
    {#if open}
      <div class="flex flex-col gap-4 min-w-0 {headed || actions || block.description ? 'mt-3' : ''}"><Blocks blocks={block.blocks} /></div>
    {/if}
  </div>
</section>
