<script lang="ts">
  import {untrack} from "svelte";
  import type {BlockTabs} from "../model";
  import Blocks from "./Blocks.svelte";
  import BlockState from "./BlockState.svelte";
  import BlockValue from "./BlockValue.svelte";
  import {getPanel} from "./context";

  let {block}: {block: BlockTabs} = $props();
  const id = $props.id();
  const panel = getPanel();
  const tabs = $derived(block.tabs ?? []);
  // The user's choice while that tab exists, else the first, as the host does.
  const active = $derived(tabs.find((t) => t.id === panel.memory.tab(block.k)) ?? tabs[0]);

  $effect(() => {
    const wanted = panel.memory.wantedTab();
    if (wanted && tabs.some((t) => t.id === wanted)) {
      untrack(() => {
        panel.memory.setTab(block.k, wanted);
        panel.memory.tookTab();
      });
    }
  });

  const unevaluated = $derived(active && !active.blocks ? active.id : undefined);
  $effect(() => {
    const tab = unevaluated;
    if (tab !== undefined) {
      untrack(() => panel.on.onselecttab?.(block.k, tab));
    }
  });

  const buttons: Record<string, HTMLButtonElement | undefined> = {};

  function onkeydown(e: KeyboardEvent) {
    const at = tabs.findIndex((t) => t.id === active?.id);
    const rtl = getComputedStyle(e.currentTarget as Element).direction === "rtl";
    const step: Record<string, number> = {
      ArrowRight: rtl ? at - 1 : at + 1,
      ArrowLeft: rtl ? at + 1 : at - 1,
      Home: 0,
      End: tabs.length - 1,
    };
    const to = step[e.key];
    if (to === undefined) {
      return;
    }
    e.preventDefault();
    const next = tabs[(to + tabs.length) % tabs.length];
    if (next) {
      panel.memory.setTab(block.k, next.id);
      buttons[next.id]?.focus();
    }
  }
</script>

<div class="w-full min-w-0">
  <div role="tablist" tabindex="-1" class="flex flex-wrap border-b border-border" {onkeydown}>
    {#each tabs as tab (tab.id)}
      {@const selected = tab.id === active?.id}
      <button
        type="button"
        role="tab"
        id="{id}-tab-{tab.id}"
        aria-selected={selected}
        aria-controls={selected ? `${id}-panel` : undefined}
        tabindex={selected ? 0 : -1}
        bind:this={buttons[tab.id]}
        class="inline-flex shrink-0 items-center gap-1.5 px-3 py-1.5 text-sm whitespace-nowrap cursor-pointer border-b-2 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent
          {selected ? 'border-accent font-medium' : 'border-transparent text-muted hover:text-fg'}"
        onclick={() => panel.memory.setTab(block.k, tab.id)}
        ><span dir="auto">{tab.label}</span>{#if tab.badge}{" "}<BlockValue value={tab.badge} name={tab.label} />{/if}</button
      >
    {/each}
  </div>
  {#if active}
    {#key active.id}
      <div
        role="tabpanel"
        id="{id}-panel"
        aria-labelledby="{id}-tab-{active.id}"
        tabindex="0"
        class="flex flex-col gap-4 pt-4 min-w-0 rounded-sm focus-visible:outline-2 focus-visible:outline-accent"
      >
        {#if active.blocks}
          <Blocks blocks={active.blocks} />
        {:else}
          <BlockState type="tabs" state="pending" />
        {/if}
      </div>
    {/key}
  {/if}
</div>
