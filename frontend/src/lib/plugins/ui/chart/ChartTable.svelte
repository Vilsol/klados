<script lang="ts">
  import {scrollable} from "../blocks/scrollable";
  import type {Chart} from "./chart";
  import type {Span} from "./span.svelte";
  import {full} from "./time";
  import {format} from "./unit";

  let {chart, span, height, hides}: {chart: Chart; span: Span; height: number; hides: (series: string) => boolean} = $props();
  const id = $props.id();
  const shown = $derived(chart.series.flatMap((s, i) => (hides(s.name) ? [] : [{name: s.name, i}])));
  const rows = $derived(
    chart
      .times(span.shown, hides)
      .reverse()
      .flatMap((t) => chart.at(t, hides) ?? []),
  );
</script>

<div
  role="group"
  aria-label="Values of {chart.title}"
  class="overflow-auto focus-visible:outline-2 focus-visible:outline-accent"
  style:height="{height}px"
  {@attach scrollable}
>
  <p id="{id}-rows" hidden>{rows.length} rows, the newest first</p>
  <table class="w-full text-xs tabular-nums" aria-label={chart.title} aria-describedby="{id}-rows">
    <thead class="sticky top-0 bg-bg text-muted">
      <tr>
        <th scope="col" class="px-2 py-1 text-start font-medium">Time</th>
        {#each shown as s (s.name)}
          <th scope="col" class="px-2 py-1 text-end font-medium">{s.name}</th>
        {/each}
      </tr>
    </thead>
    <tbody>
      {#each rows as row (row.t)}
        <tr class="border-t border-border">
          <td class="px-2 py-0.5 text-muted whitespace-nowrap">{full(row.t)}</td>
          {#each shown as s (s.name)}
            <td class="px-2 py-0.5 text-end whitespace-nowrap">{format(chart.unit, row.values[s.i])}</td>
          {/each}
        </tr>
      {/each}
    </tbody>
  </table>
</div>
