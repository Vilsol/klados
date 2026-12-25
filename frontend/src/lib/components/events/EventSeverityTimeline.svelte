<script lang="ts">
  import {type Brush, brushOf, rangeOf, rangeSaid, type Timeline, type TimeRange} from "$lib/event/event-timeline";
  import {X} from "lucide-svelte";

  let {
    timeline,
    now,
    selectedWindow,
    since,
    onBrush,
    onlabels,
    ondone,
  }: {
    timeline: Timeline;
    now: number;
    selectedWindow: TimeRange | null;
    /** How far back the events go, in words, for a line above the bars. */
    since?: string;
    onBrush?: (window: TimeRange | null) => void;
    /** How many times have room below the bars. */
    onlabels?: (n: number) => void;
    /** Enter: the user is done here with the keyboard. */
    ondone?: () => void;
  } = $props();

  const H = 40;
  const BAR_W = 4;
  /** So close to an end of the range, a press takes hold of it. */
  const NEAR_PX = 5;

  // The bars stay as they are while the mouse chooses among them.
  let held = $state.raw<Timeline | undefined>();
  const tl = $derived(held ?? timeline);
  const last = $derived(tl.bins.length - 1);
  let drawing = $state.raw<Brush | undefined>();
  let chosen = $state.raw<Brush | undefined>();
  const brush = $derived.by(() => {
    const own = chosen && rangeOf(tl, chosen);
    return drawing ?? (own && own.from === selectedWindow?.from && own.to === selectedWindow.to ? chosen : brushOf(tl, selectedWindow));
  });
  const lo = $derived(brush ? Math.min(brush.from, brush.at) : 0);
  const hi = $derived(brush ? Math.max(brush.from, brush.at) : last);

  let bars = $state<HTMLDivElement | undefined>();
  let width = $state(0);
  let over = $state<number | null>(null);
  $effect(() => {
    if (width > 0) onlabels?.(Math.max(1, Math.floor(width / 90)));
  });

  const words = $derived(brush ? rangeSaid(tl, drawing || !selectedWindow ? rangeOf(tl, brush) : selectedWindow, now) : (since ?? ""));
  const barH = (count: number) => (count === 0 ? 0 : Math.max(1, (count / Math.max(tl.most, 1)) * (H - 4)));
  const unknown = $derived(tl.oldest > 0 ? Math.max(0, (100 * (tl.oldest - tl.from)) / (tl.bins.length * tl.step)) : 0);

  function choose(b: Brush | undefined) {
    chosen = b;
    onBrush?.(b ? rangeOf(tl, b) : null);
  }

  function press(e: MouseEvent) {
    const rect = bars?.getBoundingClientRect();
    if (e.button !== 0 || !rect?.width) return;
    const x = (ev: MouseEvent) => ev.clientX - rect.left;
    const step = (ev: MouseEvent) => Math.min(Math.max(Math.floor((x(ev) / rect.width) * (last + 1)), 0), last);
    const edge = (i: number) => (rect.width * i) / (last + 1);
    const [start, first, end] = [step(e), lo, hi];
    const left = x(e) - edge(first);
    const right = edge(end + 1) - x(e);
    let whole = false;
    let moved = false;
    held = timeline;
    if (brush && Math.abs(left) < NEAR_PX && left < right) {
      drawing = {from: end, at: first};
    } else if (brush && Math.abs(right) < NEAR_PX) {
      drawing = {from: first, at: end};
    } else if (brush && left > 0 && right > 0 && end > first) {
      whole = true;
      drawing = brush;
    } else {
      drawing = {from: start, at: start};
    }
    const move = (ev: MouseEvent) => {
      const at = step(ev);
      moved ||= at !== start;
      if (whole) {
        const by = Math.min(Math.max(at - start, -first), last - end);
        drawing = {from: first + by, at: end + by};
      } else if (drawing) {
        drawing = {from: drawing.from, at};
      }
    };
    const up = () => {
      window.removeEventListener("mousemove", move);
      window.removeEventListener("mouseup", up);
      choose(whole && !moved ? {from: start, at: start} : drawing);
      drawing = undefined;
      held = undefined;
    };
    window.addEventListener("mousemove", move);
    window.addEventListener("mouseup", up);
    over = null;
  }

  /** The arrows choose a step, with Shift they take in one more or one less; Escape has all of the time again. */
  function onkeydown(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey || drawing) return;
    const by = {ArrowLeft: -1, ArrowRight: 1, Home: -last, End: last}[e.key];
    if (e.key === "Escape" && selectedWindow) {
      choose(undefined);
    } else if (e.key === "Enter" && ondone) {
      ondone();
    } else if (by !== undefined) {
      // The first one chosen is what happens now.
      const from = brush ?? {from: last, at: last};
      const at = Math.min(Math.max(from.at + (brush || Math.abs(by) !== 1 ? by : 0), 0), last);
      choose({from: e.shiftKey ? from.from : at, at});
    } else {
      return;
    }
    e.preventDefault();
    e.stopPropagation();
  }
</script>

<div class="border-b border-border shrink-0">
  {#if since !== undefined}
    <div class="flex items-center gap-1.5 px-3 pt-1 text-xs text-muted" data-timeline-words>
      <span class="truncate flex-1">{words}</span>
      <span class="w-2 h-2 rounded-full bg-destructive"></span>Warning
      <span class="w-2 h-2 rounded-full bg-muted opacity-60"></span>Normal
    </div>
  {/if}
  <div class={since === undefined ? "" : "px-3"}>
    <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
    <div
      bind:this={bars}
      bind:clientWidth={width}
      class="relative select-none cursor-crosshair focus-visible:outline focus-visible:outline-accent"
      style="height: {H}px;"
      role="slider"
      tabindex="0"
      aria-label="When the events were"
      aria-valuemin={0}
      aria-valuemax={last}
      aria-valuenow={brush?.at ?? last}
      aria-valuetext={words || "All of the time"}
      onmousedown={press}
      onmousemove={(e) => {
        const rect = bars?.getBoundingClientRect();
        if (rect?.width && !drawing) over = Math.min(Math.max(Math.floor(((e.clientX - rect.left) / rect.width) * (last + 1)), 0), last);
      }}
      onmouseleave={() => { over = null; }}
      {onkeydown}
    >
      {#if unknown > 0}
        <div class="absolute inset-y-0 left-0 border-r border-border opacity-60" style="width: {unknown}%; background: repeating-linear-gradient(135deg, var(--color-border) 0 1px, transparent 1px 7px)" data-unknown></div>
      {/if}
      <svg class="absolute inset-0 w-full h-full" viewBox="0 0 {(last + 1) * BAR_W} {H}" preserveAspectRatio="none" aria-hidden="true">
        {#if brush}
          <rect x={lo * BAR_W} y="0" width={(hi - lo + 1) * BAR_W} height={H} class="fill-accent" opacity={drawing ? 0.3 : 0.2} data-range />
        {/if}
        {#each tl.bins as b, i (i)}
          {#if b.all > 0}
            {@const warnH = barH(b.warnings)}
            {@const normalH = barH(b.normal)}
            <g data-bucket={i} opacity={i < lo || i > hi ? 0.4 : 1}>
              <rect x={i * BAR_W} y={H - barH(b.all)} width={BAR_W - 1} height={barH(b.all)} class="fill-border/40" />
              <rect x={i * BAR_W} y={H - warnH} width={BAR_W - 1} height={warnH} class="fill-destructive" />
              <rect x={i * BAR_W} y={H - warnH - normalH} width={BAR_W - 1} height={normalH} class="fill-muted" opacity="0.6" />
            </g>
          {/if}
        {/each}
        {#if over !== null}
          <rect x={over * BAR_W} y="0" width={BAR_W} height={H} class="fill-fg" opacity="0.08" />
        {/if}
      </svg>
      {#if selectedWindow}
        <button
          type="button"
          class="absolute top-0.5 right-0.5 p-0.5 rounded hover:bg-surface-hover text-muted"
          onmousedown={(e) => e.stopPropagation()}
          onclick={() => choose(undefined)}
          aria-label="Clear time window"
          data-testid="clear-window"
        >
          <X size={10} />
        </button>
      {/if}
      {#if over !== null}
        <div
          class="absolute pointer-events-none whitespace-nowrap bg-surface border border-border rounded text-xs px-1.5 py-0.5 shadow z-30"
          style="top: {H + 4}px; {over < last / 2 ? 'left' : 'right'}: {(100 * (over < last / 2 ? over + 1 : last + 1 - over)) / (last + 1)}%"
          role="tooltip"
        >
          {rangeSaid(tl, rangeOf(tl, {from: over, at: over}), now)}
        </div>
      {/if}
    </div>
    {#if since !== undefined}
      <div class="relative h-4 text-[11px] text-muted overflow-hidden" aria-hidden="true">
        {#each tl.ticks as tick (tick.at)}
          {@const at = (100 * tick.at) / (last + 1)}
          <span class="absolute whitespace-nowrap {at < 3 ? '' : at > 97 ? '-translate-x-full' : '-translate-x-1/2'}" style="left: {at}%">{tick.label}</span>
        {/each}
      </div>
    {/if}
  </div>
</div>
