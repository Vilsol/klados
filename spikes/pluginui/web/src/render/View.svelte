<script lang="ts">
  import Actions from "./Actions.svelte";
  import Block from "./Block.svelte";
  import {setNow} from "./format";
  import type {View} from "./model";
  import Value from "./Value.svelte";

  let {view, now}: {view: View; now: number} = $props();
  setNow(() => now);
</script>

{#if view.error === "pending"}
  <p class="text-sm text-muted animate-pulse">Loading…</p>
{:else if view.error}
  <div class="rounded border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
    <span class="font-medium">{view.plugin}</span> failed: {view.error}
  </div>
{:else if view.blocks}
  <div class="space-y-5">
    {#each view.blocks as b, i (i)}
      <Block block={b} />
    {/each}
  </div>
{:else if view.value}
  <Value value={view.value} />
{:else if view.action}
  <Actions actions={[view.action]} />
{/if}
