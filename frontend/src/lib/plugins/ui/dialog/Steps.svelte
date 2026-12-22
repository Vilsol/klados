<script lang="ts">
  import {Icon} from "../values";

  // Where a flow stands. Not a control: Back and Next move.
  let {titles, at}: {titles: string[]; at: number} = $props();
</script>

<ol class="flex flex-wrap gap-x-4 gap-y-1 px-5 text-xs" aria-label="Steps">
  {#each titles as title, i (i)}
    <li class="flex items-center gap-1.5 min-w-0 {i === at ? 'font-semibold' : 'text-muted'}" aria-current={i === at ? "step" : undefined}>
      <span
        aria-hidden="true"
        class="inline-flex items-center justify-center shrink-0 w-5 h-5 rounded-full border {i === at ? 'border-accent text-fg' : 'border-border'}"
        >{#if i < at}<Icon name="check" size="s" />{:else}{i + 1}{/if}</span
      >
      <span dir="auto" class="min-w-0 break-words">{title}</span>{#if i < at}<span class="sr-only">done</span>{/if}
    </li>
  {/each}
</ol>
