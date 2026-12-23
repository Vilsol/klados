<script lang="ts" module>
  // grid is the overview's: label over value, one to three columns by the
  // block's own width. stack is label beside value, where both have room.
  const LIST = {
    grid: "grid grid-cols-1 @sm:grid-cols-2 @2xl:grid-cols-3 gap-x-6 gap-y-3 text-xs",
    stack: "grid grid-cols-1 gap-y-3 @2xs:grid-cols-[fit-content(45%)_minmax(0,1fr)] @2xs:gap-x-6 @2xs:gap-y-1 text-xs",
    inline: "flex flex-wrap gap-x-8 gap-y-3 text-sm",
  };
  const ITEM = {
    grid: "min-w-0",
    stack: "min-w-0 @2xs:grid @2xs:grid-cols-subgrid @2xs:col-span-2 items-baseline",
    inline: "min-w-0 max-w-full",
  };
</script>

<script lang="ts">
  import type {BlockFields} from "../model";
  import {Icon} from "../values";
  import BlockValue from "./BlockValue.svelte";
  import {uniqueKeys} from "./share";

  let {block}: {block: BlockFields} = $props();
  const items = $derived(block.items ?? []);
  // The model gives fields no key; a field whose "when" turns false takes its
  // place in the list with it, so the label names it, not the position.
  const keys = $derived(uniqueKeys(items, (f) => f.label));
  const layout = $derived(block.layout ?? "grid");
</script>

<div class="@container w-full">
  <dl class={LIST[layout]}>
    {#each items as field, i (keys[i])}
      <div class={ITEM[layout]} data-copy-scope>
        <dt dir="auto" class="text-xs text-muted break-words {layout === 'stack' ? '' : 'mb-0.5'}" title={field.help}>
          {field.label}{#if field.help}<button
              type="button"
              aria-label="Help"
              title={field.help}
              data-help
              class="inline-flex items-center justify-center min-w-6 min-h-6 -my-1.5 align-middle rounded-sm cursor-help hover:text-fg focus-visible:outline-2 focus-visible:outline-accent"
              ><Icon name="info" size="xs" /></button
            >{/if}
        </dt>
        <dd dir="auto" class="min-w-0 break-words leading-5 {layout === 'inline' ? 'font-medium' : ''}"><BlockValue value={field.value} name={field.label} /></dd>
      </div>
    {/each}
  </dl>
</div>
