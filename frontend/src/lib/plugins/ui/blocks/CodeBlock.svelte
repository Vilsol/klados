<script lang="ts">
  import type {BlockCode} from "../model";
  import CodeLines from "./CodeLines.svelte";
  import {getPanel} from "./context";
  import {highlight, withoutLastBreak} from "./highlight";

  let {block}: {block: BlockCode} = $props();
  const panel = getPanel();
  const text = $derived(withoutLastBreak(block.text));
  const lines = $derived(highlight(text, block.language));
  const max = $derived(block.maxLines ?? 30);
  const long = $derived(lines.length > max);
  const all = $derived(long && panel.memory.showAll(block.k));
</script>

<div class="w-full flex flex-col items-start gap-1 min-w-0">
  <CodeLines
    lines={long && !all ? lines.slice(0, max) : lines}
    wrap={block.wrap}
    tall={all}
    label={block.language && block.language !== "text" ? `Code (${block.language})` : "Code"}
  />
  {#if long}
    <button
      type="button"
      class="text-xs text-accent min-h-6 px-1 cursor-pointer hover:underline rounded-sm focus-visible:outline-2 focus-visible:outline-accent"
      onclick={() => panel.memory.setShowAll(block.k, !all)}>{all ? `Show the first ${max} lines` : `Show all ${lines.length} lines`}</button
    >
  {/if}
  {#if block.truncated}<p class="text-xs text-muted">The text is longer than shown here.</p>{/if}
</div>
