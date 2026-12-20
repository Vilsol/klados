<script lang="ts">
  import type {ValueSparkline} from "../model";
  import {formatUnit} from "./format";
  import {TONE_TEXT} from "./tones";

  // A trend as a line. points come from the model, or, for usage, from the
  // parent (the leaf fetches nothing). The accessible name summarises it.
  let {value, name, points: supplied}: {value: ValueSparkline; name?: string; points?: number[]} = $props();

  const W = 100;
  const H = 24;
  const pts = $derived(value.points ?? supplied ?? []);
  const unit = $derived(value.unit ?? (value.usage === "cpu" ? "cpu" : value.usage === "memory" ? "bytes" : "auto"));
  const line = $derived.by(() => {
    if (pts.length === 0) {
      return "";
    }
    const lo = Math.min(...pts);
    const span = Math.max(...pts) - lo || 1;
    const step = pts.length > 1 ? W / (pts.length - 1) : 0;
    return pts.map((p, i) => `${(i * step).toFixed(2)},${(H - 1 - ((p - lo) / span) * (H - 2)).toFixed(2)}`).join(" ");
  });
  const summary = $derived.by(() => {
    const what = name ?? (value.usage === "cpu" ? "CPU" : value.usage === "memory" ? "Memory" : "Trend");
    if (pts.length === 0) {
      return `${what}, no data`;
    }
    const f = (v: number) => formatUnit(v, unit);
    return `${what}, min ${f(Math.min(...pts))}, max ${f(Math.max(...pts))}, latest ${f(pts[pts.length - 1] ?? 0)}`;
  });
</script>

{#if pts.length === 0 && value.usage}
  <span
    class="inline-block align-middle h-3 w-12 rounded bg-surface-hover motion-safe:animate-pulse"
    role="img"
    aria-label="Loading"
    aria-busy="true"
    data-value-state="pending"
  ></span>
{:else}
  <svg
    viewBox="0 0 {W} {H}"
    preserveAspectRatio="none"
    class="inline-block h-5 w-24 align-middle {TONE_TEXT[value.tone ?? ''] || 'text-accent'}"
    role="img"
    aria-label={summary}
  >
    {#if value.tooltip}<title>{value.tooltip}</title>{/if}
    {#if pts.length === 1}
      <line x1="0" x2={W} y1={H / 2} y2={H / 2} stroke="currentColor" stroke-width="1.5" vector-effect="non-scaling-stroke" />
    {:else}
      <polyline points={line} fill="none" stroke="currentColor" stroke-width="1.5" vector-effect="non-scaling-stroke" />
    {/if}
  </svg>
{/if}
