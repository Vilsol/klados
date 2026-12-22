<script lang="ts">
  import type {Ref, ValueChips} from "../model";
  import MoreEntries from "./MoreEntries.svelte";
  import {TONE_BADGE, TONE_FILL} from "./tones";

  // A list of short items. square draws the pod list's container marks, named
  // by their tooltips. A chip with a ref opens it through the parent.
  let {value, onopen, onmore}: {value: ValueChips; onopen?: (ref: Ref, event: MouseEvent) => void; onmore?: (k: string, next: string) => void} = $props();
</script>

<ul role="list" class="inline-flex flex-wrap items-center gap-1 align-middle max-w-full" title={value.tooltip}>
  {#each value.items ?? [] as chip, i (i)}
    {#if value.variant === "square"}
      <li
        class="inline-block w-2.5 h-2.5 rounded-sm {TONE_FILL[chip.tone ?? '']}"
        title={chip.tooltip ?? chip.text}
        aria-label={chip.tooltip ?? chip.text}
      ></li>
    {:else}
      <li class="inline-flex min-w-0 max-w-full">
        {#if chip.ref && chip.ref.served !== false && onopen}
          {@const ref = chip.ref}
          <button
            type="button"
            role="link"
            class="min-w-0 break-words text-start px-1.5 py-0.5 text-xs rounded border cursor-pointer hover:underline focus-visible:outline-2 focus-visible:outline-accent {TONE_BADGE[chip.tone ?? '']}"
            title={chip.tooltip ?? ref.kind}
            onclick={(e) => {
              e.stopPropagation();
              onopen(ref, e);
            }}>{chip.text}</button
          >
        {:else}
          <span class="min-w-0 break-words px-1.5 py-0.5 text-xs rounded border {TONE_BADGE[chip.tone ?? '']}" title={chip.tooltip}>{chip.text}</span>
        {/if}
      </li>
    {/if}
  {/each}
  {#if value.more}
    <MoreEntries {value} {onmore} />
  {/if}
</ul>
