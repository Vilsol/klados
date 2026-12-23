<script lang="ts">
  import {TONE_TEXT} from "../values";
  import type {Chart, Point, Reading, Run} from "./chart";
  import {controls} from "./controls";
  import type {Span} from "./span.svelte";
  import {color, dash} from "./state.svelte";
  import {timeTicks} from "./time";
  import {ticks} from "./unit";

  interface Props {
    chart: Chart;
    span: Span;
    height: number;
    looks: number[];
    hides: (series: string) => boolean;
    reading: Reading | undefined;
  }
  let {chart, span, height, looks, hides, reading}: Props = $props();

  // The labels of the values are as wide on every chart, so that their times line up.
  const LEFT = 68;
  const RIGHT = 6;
  const TOP = 6;
  const BOTTOM = 18;

  const id = $props.id();
  let width = $state(0);
  const w = $derived(Math.max((width || 600) - LEFT - RIGHT, 1));
  const h = $derived(height - TOP - BOTTOM);
  const shown = $derived(span.shown);
  const shapes = $derived(chart.shapes(shown, hides));
  const axis = $derived(chart.axis(shapes));
  const x = $derived((t: number) => LEFT + ((t - shown.from) / (shown.to - shown.from || 1)) * w);
  const y = $derived((v: number) => TOP + h - ((v - axis.from) / (axis.to - axis.from)) * h);
  const at = (px: number, py: number) => `${px.toFixed(1)},${py.toFixed(1)}`;

  const line = $derived((points: Point[]) => points.map((p) => at(x(p.t), y(p.v))).join(" "));
  const area = $derived(({points, base}: Run) => {
    const floor = points.map((p, i) => at(x(p.t), base ? y(base[i] ?? 0) : Math.min(y(0), TOP + h)));
    return `${line(points)} ${floor.reverse().join(" ")}`;
  });
  const bars = $derived.by(() => {
    if (chart.kind !== "bar") {
      return [];
    }
    const seen = shapes.flatMap((runs, i) => (runs.length > 0 ? [i] : []));
    const wide = Math.max(((chart.step / (shown.to - shown.from || 1)) * w * 0.8) / Math.max(seen.length, 1), 1);
    const zero = y(Math.min(Math.max(0, axis.from), axis.to));
    return seen.map((i, n) => {
      const path = (shapes[i] ?? [])
        .flatMap((run) => run.points)
        .map((p) => {
          const left = Math.max(x(p.t) + (n - seen.length / 2) * wide, LEFT);
          const right = Math.min(x(p.t) + (n + 1 - seen.length / 2) * wide - (wide > 2 ? 1 : 0), LEFT + w);
          return right > left ? `M${at(left, zero)}V${y(p.v).toFixed(1)}H${right.toFixed(1)}V${zero.toFixed(1)}Z` : "";
        });
      return {i, path: path.join("")};
    });
  });

  const summary = $derived(chart.summary(shown, hides));
  let said = $state("");
  let drag = $state<{from: number; to: number}>();
  const keys = controls({
    chart: () => chart,
    span: () => span,
    hides: (s) => hides(s),
    time: (px) => shown.from + (Math.min(Math.max(px - LEFT, 0), w) / w) * (shown.to - shown.from),
    inside: (px) => px >= LEFT && px <= LEFT + w,
    drag: (d) => (drag = d),
    say: (t) => {
      const now = chart.at(t, hides);
      said = now ? chart.says(now, span.shown, hides) : "";
    },
  });
</script>

<p id="{id}-summary" hidden>{summary}</p>
<div
  role="img"
  aria-label={chart.title}
  aria-describedby="{id}-summary"
  bind:clientWidth={width}
  class="relative select-none rounded-sm focus-visible:outline-2 focus-visible:outline-accent cursor-crosshair"
  style:height="{height}px"
  {@attach keys}
>
  <svg {width} {height} aria-hidden="true" class="absolute inset-0 text-[10px]">
    {#each ticks(chart.unit, axis.from, axis.to, Math.floor(h / 36)) as t (t.at)}
      <line x1={LEFT} x2={LEFT + w} y1={y(t.at)} y2={y(t.at)} class="stroke-border" />
      <text x={LEFT - 6} y={y(t.at)} dy="0.32em" text-anchor="end" class="fill-muted">{t.label}</text>
    {/each}
    {#each timeTicks(shown.from, shown.to, Math.floor(w / 80)) as t (t.at)}
      <line x1={x(t.at)} x2={x(t.at)} y1={TOP + h} y2={TOP + h + 4} class="stroke-border" />
      <text
        x={Math.min(Math.max(x(t.at), LEFT + 14), LEFT + w + RIGHT - t.label.length * 3)}
        y={TOP + h + 14}
        text-anchor="middle"
        class="fill-muted"
      >
        {t.label}
      </text>
    {/each}
    {#each bars as bar (bar.i)}
      <path d={bar.path} fill={color(looks[bar.i] ?? 0)} data-series={bar.i} />
    {/each}
    {#if chart.kind !== "bar"}
      {#each shapes as runs, i (i)}
        {@const slot = looks[i] ?? 0}
        {#each runs as run, j (j)}
          {#if run.points.length === 1 && run.points[0]}
            <circle cx={x(run.points[0].t)} cy={y(run.points[0].v)} r="3" fill={color(slot)} data-series={i} />
          {:else}
            {#if chart.kind !== "line"}
              <polygon points={area(run)} fill={color(slot)} fill-opacity={run.base ? 0.4 : 0.18} />
            {/if}
            <polyline
              points={line(run.points)}
              fill="none"
              stroke={color(slot)}
              stroke-width="1.5"
              stroke-linejoin="round"
              stroke-dasharray={dash(slot)}
              data-series={i}
            />
          {/if}
        {/each}
      {/each}
    {/if}
    {#each chart.markers as m, i (i)}
      {#if m.value >= axis.from && m.value <= axis.to}
        <g class={TONE_TEXT[m.tone ?? "neutral"]}>
          <line x1={LEFT} x2={LEFT + w} y1={y(m.value)} y2={y(m.value)} stroke="currentColor" stroke-dasharray="4 3" />
          <text x={LEFT + 4} y={y(m.value)} dy={y(m.value) < TOP + 14 ? "1.1em" : "-0.4em"} fill="currentColor" class="font-medium">
            {m.label}
          </text>
        </g>
      {/if}
    {/each}
    {#if drag}
      <rect
        x={Math.min(x(drag.from), x(drag.to))}
        y={TOP}
        width={Math.abs(x(drag.to) - x(drag.from))}
        height={h}
        class="fill-accent/20 stroke-accent"
      />
    {/if}
    {#if reading}
      <line x1={x(reading.t)} x2={x(reading.t)} y1={TOP} y2={TOP + h} class="stroke-muted" data-cursor />
      {#each chart.kind === "bar" || chart.kind === "stackedArea" ? [] : reading.values as v, i (i)}
        {#if v !== undefined && !hides(chart.series[i]?.name ?? "")}
          <circle cx={x(reading.t)} cy={y(v)} r="3.5" fill={color(looks[i] ?? 0)} class="stroke-bg" />
        {/if}
      {/each}
    {/if}
  </svg>
  {#if chart.extent() === undefined}
    <p aria-hidden="true" class="absolute inset-0 grid place-content-center text-xs text-muted">No values</p>
  {/if}
</div>
<p class="sr-only" aria-live="polite">{said}</p>
