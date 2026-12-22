<script lang="ts">
  import type {BlockDiff} from "../model";
  import {getPanel} from "./context";
  import DiffSide from "./DiffSide.svelte";
  import {diffRows} from "./diff";
  import {highlight, withoutLastBreak} from "./highlight";

  let {block}: {block: BlockDiff} = $props();
  const panel = getPanel();
  const id = $props.id();
  const left = $derived(withoutLastBreak(block.left));
  const right = $derived(withoutLastBreak(block.right));
  const all = $derived(panel.memory.showAll(block.k));
  const rows = $derived(diffRows(highlight(left, block.language), highlight(right, block.language), left, right, all));
  const gaps = $derived(rows.some((r) => r.kind === "gap"));

  // Side by side only where both sides have room.
  let width = $state(0);
  const split = $derived(block.mode !== "unified" && width >= 640);
  const leftLabel = $derived(block.leftLabel ?? "Before");
  const rightLabel = $derived(block.rightLabel ?? "After");
</script>

<div class="w-full flex flex-col items-start gap-1 min-w-0" bind:clientWidth={width}>
  {#if left === right}
    <p class="text-xs text-muted">No differences between “{leftLabel}” and “{rightLabel}”.</p>
  {:else}
    <div class="w-full grid gap-3 {split ? 'grid-cols-2' : 'grid-cols-1'}">
      {#if split}
        <DiffSide {rows} side="left" labels={[leftLabel]} id="{id}-left" />
        <DiffSide {rows} side="right" labels={[rightLabel]} id="{id}-right" />
      {:else}
        <DiffSide {rows} side="both" labels={[leftLabel, rightLabel]} id="{id}-both" />
      {/if}
    </div>
    {#if gaps || all}
      <button
        type="button"
        class="text-xs text-accent min-h-6 px-1 cursor-pointer hover:underline rounded-sm focus-visible:outline-2 focus-visible:outline-accent"
        onclick={() => panel.memory.setShowAll(block.k, !all)}>{all ? "Show only changes" : "Show unchanged lines"}</button
      >
    {/if}
  {/if}
  {#if block.truncated}<p class="text-xs text-muted">The texts are longer than shown here.</p>{/if}
</div>
