<script lang="ts">
  import {untrack} from "svelte";
  import BlockState from "../blocks/BlockState.svelte";
  import {getPanel} from "../blocks/context";
  import type {BlockChart} from "../model";
  import {Chart} from "./chart";
  import ChartView from "./ChartView.svelte";
  import {Span} from "./span.svelte";

  // The host asks for the metrics; here is only what the model has. Charts with
  // the same rangeKey show the same time (PLUGIN_UI.md 4.7.3).
  let {block}: {block: BlockChart} = $props();
  const RANGES = ["15m", "1h", "6h", "24h", "7d"];

  const panel = getPanel();
  // Every update is another block: what depends on its key alone is not to begin anew.
  const k = $derived(block.k);
  const key = $derived(block.rangeKey ?? `span:${block.k}`);
  const span = $derived(panel.kept(`chart ${key}`, () => new Span()));
  const chart = $derived(new Chart(block));
  const extent = $derived(chart.extent());
  $effect.pre(() => {
    const [of, at, r] = [span, k, extent ?? {from: 0, to: -1}];
    untrack(() => of.set(at, r));
  });
  $effect.pre(() => {
    const [of, at] = [span, k];
    return () => untrack(() => of.leave(at));
  });

  const chosen = $derived((block.rangeKey && panel.memory.tab(block.rangeKey)) || block.range);
  const chooses = $derived(block.rangeKey !== undefined && span.first === k);
  const unread = $derived(chooses && chosen !== block.range ? chosen : undefined);
  $effect(() => {
    const range = unread;
    if (range) {
      untrack(() => block.rangeKey && panel.on.onselecttab?.(block.rangeKey, range));
    }
  });
  function choose(range: string) {
    if (block.rangeKey) {
      span.reset();
      panel.memory.setTab(block.rangeKey, range);
    }
  }

  const NOTES = {stale: "not up to date", error: "not available", unavailable: "not available"} as const;
  const notes = $derived(
    (block.series ?? []).flatMap((s) =>
      s.state === "stale" || s.state === "error" || s.state === "unavailable"
        ? [`${s.label}: ${NOTES[s.state]}${s.error ? `: ${s.error}` : ""}`]
        : [],
    ),
  );
  const pending = $derived((block.series ?? []).filter((s) => s.state === "pending"));
  const waits = $derived(pending.length > 0);
  /** What is drawn is of another range, until that one was read. */
  const reads = $derived(pending.some((s) => (s.points ?? []).length > 0) ? block.range : undefined);
</script>

<div class="flex flex-col gap-1.5 min-w-0">
  {#if chooses}
    <div class="flex flex-wrap gap-1.5">
      {#each RANGES as range (range)}
        <button
          type="button"
          aria-label="Show the last {range}"
          aria-pressed={range === chosen}
          class="min-h-6 rounded border px-2 py-0.5 text-xs focus-visible:outline-2 focus-visible:outline-accent {range === chosen
            ? 'border-accent bg-accent/10 text-accent'
            : 'border-border hover:bg-surface-hover'}"
          onclick={() => choose(range)}
        >
          {range}
        </button>
      {/each}
    </div>
  {/if}
  {#if extent || !(waits || notes.length > 0)}
    <ChartView {k} {chart} {span} {reads} height={{s: 120, m: 200, l: 320}[block.height ?? "m"]} />
  {:else if waits}
    <BlockState type="chart" state="pending" />
  {/if}
  {#each notes as note (note)}
    <p class="text-xs text-muted break-words">{note}</p>
  {/each}
</div>
