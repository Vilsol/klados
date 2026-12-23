<script lang="ts">
  import type {ValueMeter} from "../model";
  import {percent} from "./format";
  import {TONE_FILL, type ToneKey} from "./tones";

  // A level against a capacity. The bar takes the tone of the highest
  // threshold reached, else the value's own; the label carries the numbers.
  // Markers are ticks on the bar, listed in the description.
  // In a table the bar is half as long, so that a drawer has room for the label.
  let {value, name, table = false}: {value: ValueMeter; name?: string; table?: boolean} = $props();

  const DEFAULT_THRESHOLDS = [
    {at: 0.7, tone: "warn"},
    {at: 0.9, tone: "error"},
  ] as const;

  const fraction = $derived(
    value.fraction ?? (value.value !== undefined && value.max ? (value.value - (value.min ?? 0)) / (value.max - (value.min ?? 0)) : 0),
  );
  const tone = $derived.by((): ToneKey => {
    let reached: ToneKey = value.tone ?? "";
    for (const t of [...(value.thresholds ?? DEFAULT_THRESHOLDS)].sort((a, b) => a.at - b.at)) {
      if (fraction >= t.at) {
        reached = t.tone;
      }
    }
    return reached;
  });
  const label = $derived(value.label ?? `${value.value ?? 0} / ${value.max ?? 0}`);
  const description = $derived(
    [value.tooltip, ...(value.markers ?? []).map((m) => `${m.label} at ${percent(m.at)}%`)].filter(Boolean).join("; ") || undefined,
  );
</script>

<!-- In a table the bar gives way before the column does: with a width of its own it would not. -->
<span class="{table ? 'flex w-full' : 'inline-flex max-w-full flex-wrap'} items-center gap-x-2">
  <span
    class="relative inline-block h-1.5 {table ? 'basis-16' : 'w-32 max-w-full'} min-w-8 rounded-full bg-surface-hover"
    role="meter"
    aria-label={name ?? label}
    aria-valuemin={value.min ?? 0}
    aria-valuemax={value.max ?? 1}
    aria-valuenow={value.value ?? 0}
    aria-valuetext={label}
    title={description}
  >
    <span class="block h-full rounded-full {TONE_FILL[tone]}" style="width: {percent(fraction)}%"></span>
    {#each value.markers ?? [] as m, i (i)}
      <span class="absolute -top-0.5 -bottom-0.5 w-0.5 bg-fg" style="left: {percent(m.at)}%" aria-hidden="true" data-marker={m.label}></span>
    {/each}
  </span>
  <span class="{table ? 'min-w-min' : 'min-w-0'} text-xs text-muted tabular-nums" aria-hidden="true">{label}</span>
</span>
