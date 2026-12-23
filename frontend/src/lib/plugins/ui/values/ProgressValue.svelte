<script lang="ts">
  import type {ValueProgress} from "../model";
  import {clockNow} from "./clock";
  import {elapsedFraction, percent} from "./format";
  import {TONE_FILL} from "./tones";

  // A fraction, or the elapsed part of a time range on the renderer's clock.
  // The label (or the percentage) is drawn as text: the tone is never the
  // only signal. name is the accessible name, from the parent's field label.
  let {value, now, name}: {value: ValueProgress; now?: number; name?: string} = $props();
  const pct = $derived(
    percent(value.timeRange ? elapsedFraction(value.timeRange.start, value.timeRange.end, now ?? clockNow()) : (value.fraction ?? 0)),
  );
</script>

<span class="inline-flex max-w-full flex-wrap items-center gap-x-2" title={value.tooltip}>
  <span
    class="relative inline-block h-1.5 w-32 max-w-full rounded-full bg-surface-hover overflow-hidden"
    role="progressbar"
    aria-label={name ?? "Progress"}
    aria-valuemin={0}
    aria-valuemax={100}
    aria-valuenow={value.indeterminate ? undefined : pct}
    aria-valuetext={value.indeterminate ? (value.label ?? "In progress") : (value.label ?? `${pct}%`)}
  >
    {#if value.indeterminate}
      <span class="absolute inset-y-0 left-0 w-1/3 rounded-full {TONE_FILL[value.tone ?? '']} motion-safe:animate-pulse"></span>
    {:else}
      <span class="block h-full rounded-full {TONE_FILL[value.tone ?? '']}" style="width: {pct}%"></span>
    {/if}
  </span>
  <span class="min-w-0 text-xs text-muted tabular-nums" aria-hidden="true">{value.label ?? (value.indeterminate ? "" : `${pct}%`)}</span>
</span>
