<script lang="ts">
  import ActionBar from "../actions/ActionBar.svelte";
  import {keepFocusNear} from "../actions/focus.svelte";
  import ActionLink from "../blocks/ActionLink.svelte";
  import BlockValue from "../blocks/BlockValue.svelte";
  import Empty from "../blocks/Empty.svelte";
  import {uniqueKeys} from "../blocks/share";
  import ShowMore from "../blocks/ShowMore.svelte";
  import type {BlockList} from "../model";
  import {Icon} from "../values";

  let {block}: {block: BlockList} = $props();
  const items = $derived(block.items ?? []);
  const keys = $derived(uniqueKeys(items, (i) => i.k));
  let list = $state<HTMLElement>();
  const LINKS = "[data-item-title] [role=link]";
  keepFocusNear(
    () => list,
    () => items,
    LINKS,
  );

  // The keys are those of the links inside.
  const arrows = (el: HTMLElement) => {
    el.addEventListener("keydown", onkeydown);
    return () => el.removeEventListener("keydown", onkeydown);
  };

  function onkeydown(e: KeyboardEvent) {
    const links = [...(list?.querySelectorAll<HTMLElement>(LINKS) ?? [])];
    const at = links.indexOf(e.target as HTMLElement);
    const to = {ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: links.length - 1}[e.key];
    if (at >= 0 && to !== undefined) {
      e.preventDefault();
      links[Math.min(links.length - 1, Math.max(0, to))].focus();
    }
  }
</script>

{#if items.length > 0}
  <ul bind:this={list} class="flex flex-col divide-y divide-border/60 min-w-0 w-full" {@attach arrows}>
    {#each items as item, i (keys[i])}
      <li class="flex items-start gap-x-3 gap-y-1 flex-wrap py-1.5 min-w-0">
        <div class="flex items-start gap-2 min-w-0 flex-[1_1_8rem]">
          {#if item.icon}<Icon name={item.icon} size="s" class="text-muted mt-0.5" />{/if}
          <div class="min-w-0">
            <p dir="auto" class="text-sm break-words" data-item-title>
              {#if item.ref && !item.onClick}
                <BlockValue value={{t: "ref", ref: item.ref, text: item.title}} />
              {:else}<ActionLink action={item.onClick}>{item.title}</ActionLink>{/if}
            </p>
            {#if item.subtitle}<p dir="auto" class="text-xs text-muted break-words">{item.subtitle}</p>{/if}
          </div>
        </div>
        {#if item.accessories?.length || item.actions?.length}
          <div class="flex items-center gap-2 flex-wrap min-w-0 max-w-full text-xs">
            {#each item.accessories ?? [] as value, j (j)}<BlockValue {value} table />{/each}
            {#if item.actions}<ActionBar actions={item.actions} inline={2} small more="More actions for {item.title}" />{/if}
          </div>
        {/if}
      </li>
    {/each}
  </ul>
{:else if block.empty !== undefined}
  <Empty empty={block.empty} />
{/if}
<ShowMore k={block.k} shown={block.items?.length ?? 0} more={block.more} next={block.next} />
