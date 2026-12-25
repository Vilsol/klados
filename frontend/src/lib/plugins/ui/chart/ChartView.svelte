<script lang="ts">
  import {getPanel} from "../blocks/context";
  import {TONE_TEXT} from "../values";
  import type {Chart} from "./chart";
  import ChartPlot from "./ChartPlot.svelte";
  import ChartTable from "./ChartTable.svelte";
  import type {Span} from "./span.svelte";
  import {ChartState, color, dash} from "./state.svelte";
  import {clock} from "./time";
  import {format} from "./unit";

  let {
    k,
    chart,
    span,
    height,
    reads,
  }: {
    k: string;
    chart: Chart;
    span: Span;
    height: number;
    /** The range that is being read, which these samples are not of. */
    reads?: string;
  } = $props();
  const MOST = 12;

  const id = $props.id();
  const panel = getPanel();
  const view = $derived(panel.kept(`chart of ${k}`, () => new ChartState()));
  const looks = $derived(view.looks(chart.series.map((s) => s.name)));
  const cursor = $derived(
    span.cursor !== undefined && span.cursor >= span.shown.from && span.cursor <= span.shown.to ? span.cursor : undefined,
  );
  const reading = $derived(cursor === undefined ? undefined : chart.at(cursor, view.hides));
  const ends = $derived(chart.at(span.shown.to, view.hides));
  const values = $derived((view.table ? ends : (reading ?? ends))?.values);
  let all = $state(false);
  const keys = $derived(all || chart.series.length <= MOST + 1 ? chart.series : chart.series.slice(0, MOST));
  const button = "min-h-6 rounded px-1.5 text-xs text-accent hover:underline focus-visible:outline-2 focus-visible:outline-accent";
</script>

<div role="group" aria-label={chart.title} class="flex flex-col gap-0.5 min-w-0">
  <div class="flex items-center gap-2 min-h-6">
    <p class="text-sm font-medium truncate min-w-0" title={chart.title}>{chart.title}</p>
    {#if reads}
      <p role="status" class="text-xs text-muted truncate min-w-0" data-chart-reads>As before; reading the last {reads}…</p>
    {:else if reading && !view.table}
      <p class="text-xs text-muted whitespace-nowrap" aria-hidden="true">{clock(reading.t, span.shown.from, span.shown.to)}</p>
    {/if}
    <span class="grow"></span>
    {#if span.zoomed}
      <button type="button" class={button} aria-label="Reset zoom of {chart.title}" onclick={() => span.reset()}>Reset zoom</button>
    {/if}
    <button
      type="button"
      class={button}
      aria-label={view.table ? `Show ${chart.title} as a chart` : `Show ${chart.title} as a table`}
      onclick={() => (view.table = !view.table)}
    >
      {view.table ? "Chart" : "Table"}
    </button>
  </div>
  <div class={reads ? "opacity-60" : ""}>
    {#if view.table}
      <ChartTable {chart} {span} {height} hides={view.hides} />
    {:else}
      <ChartPlot {chart} {span} {height} {looks} hides={view.hides} {reading} />
    {/if}
  </div>
  <div class="flex flex-wrap gap-x-1 gap-y-0.5 text-xs">
    {#each keys as s, i (s.name)}
      {@const off = view.hides(s.name)}
      {@const slot = looks[i] ?? 0}
      <button
        type="button"
        role="checkbox"
        aria-checked={!off}
        aria-label={s.name}
        aria-describedby="{id}-{i}"
        class="flex items-center gap-1.5 min-h-6 min-w-0 rounded px-1 hover:bg-surface-hover focus-visible:outline-2 focus-visible:outline-accent {off
          ? 'text-muted'
          : ''}"
        onclick={() => view.toggle(s.name)}
      >
        <svg aria-hidden="true" width="22" height="8" class="shrink-0">
          <line x1="0" x2="22" y1="4" y2="4" stroke={off ? "currentColor" : color(slot)} stroke-width="2" stroke-dasharray={dash(slot)} />
        </svg>
        <span aria-hidden="true" class="truncate max-w-50">{s.name}</span>
        <span aria-hidden="true" id="{id}-{i}" class="font-medium tabular-nums min-w-14 text-start"
          >{off ? "hidden" : format(chart.unit, values?.[i])}</span
        >
      </button>
    {/each}
    {#if keys.length < chart.series.length}
      <button
        type="button"
        class={button}
        aria-label="Show {chart.series.length - keys.length} more series of {chart.title}"
        onclick={() => (all = true)}
      >
        {chart.series.length - keys.length}
        more
      </button>
    {/if}
    {#each chart.markers as m, i (i)}
      <span class="flex items-center gap-1.5 min-h-6 px-1 text-muted">
        <svg aria-hidden="true" width="22" height="8" class="shrink-0 {TONE_TEXT[m.tone ?? 'neutral']}">
          <line x1="0" x2="22" y1="4" y2="4" stroke="currentColor" stroke-dasharray="4 3" />
        </svg>
        {m.label} <span class="font-medium tabular-nums">{format(chart.unit, m.value)}</span>
      </span>
    {/each}
  </div>
</div>
