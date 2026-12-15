<script lang="ts">
  // The list's ViewCell, minus its guesses: tone instead of a badge colour
  // read from the text, a tooltip, future ages. Classes copied from ViewCell.
  import {openRef} from "./actions.svelte";
  import {getNow, relAge, TONE_BADGE, TONE_BAR, TONE_TEXT} from "./format";
  import type {VValue} from "./model";
  import Value from "./Value.svelte";

  let {value: v}: {value: VValue} = $props();
  const now = getNow();
  const tone = $derived(v.tone ? TONE_TEXT[v.tone] : "");
  const STATE_LABEL = {pending: "Computing…", unavailable: "Not available", error: "Evaluation failed"};
</script>

{#if v.state}
  <span
    class="text-xs {v.state === 'error' ? 'text-destructive' : 'text-muted'} {v.state === 'pending' ? 'animate-pulse' : ''}"
    title={v.error || STATE_LABEL[v.state]}
    data-cell-state={v.state}
  >{v.state === "error" ? "!" : v.state === "pending" ? "…" : "—"}</span>
{:else if v.kind === "badge"}
  <span class="px-1.5 py-0.5 text-xs rounded border whitespace-nowrap {TONE_BADGE[v.tone ?? '']}" title={v.tooltip}>{v.text}</span>
{:else if v.kind === "age"}
  <span class={tone || "text-muted"} title={v.tooltip ?? v.time}>{relAge(v.time ?? "", now())}</span>
{:else if v.kind === "progress"}
  <span class="inline-flex items-center gap-2" title={v.tooltip}>
    <span class="inline-block h-1.5 w-32 rounded-full bg-surface-hover overflow-hidden">
      <span class="block h-full rounded-full {TONE_BAR[v.tone ?? '']}" style="width: {Math.round((v.fraction ?? 0) * 100)}%"></span>
    </span>
    {#if v.text}<span class="text-xs text-muted">{v.text}</span>{/if}
  </span>
{:else if v.kind === "ref" && v.ref}
  {@const ref = v.ref}
  <button type="button" class="text-accent hover:underline cursor-pointer text-left" title={v.tooltip} onclick={() => openRef(ref)}>
    {v.text || ref.name}
  </button>
{:else if v.kind === "chips"}
  <span class="inline-flex flex-wrap gap-1" title={v.tooltip}>
    {#each v.chips ?? [] as chip, i (i)}
      <Value value={chip} />
    {/each}
  </span>
{:else}
  <span class={tone} title={v.tooltip}>{v.text}</span>
{/if}
