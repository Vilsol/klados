<script lang="ts" module>
  import {containerSquares, squareTooltip, type SquareState} from "$lib/kubernetes/containers";

  // Hoisted out of the instance script: one pod list renders thousands of these,
  // and none of it varies per row.
  //
  // Fill = a live process is expected right now; hollow = it is not.
  // Solid border = settled; dashed = still waiting on something external.
  const STATE_CLASS: Record<SquareState, string> = {
    unscheduled: "",
    creating: "bg-state-creating",
    starting: "bg-state-starting",
    healthy: "bg-state-healthy",
    crashloop: "bg-destructive",
    failed: "border border-solid border-destructive",
    completed: "border border-solid border-state-healthy",
    blocked: "",
  };

  // 10px square + slack. The restart ring reaches 3.5px beyond the square
  // (2px offset + 1.5px stroke), so the slack has to clear 7px between two
  // adjacent restarted squares or their rings merge into one smear.
  // The two "waiting on something external" states. CSS `border-style: dashed`
  // derives its dash length from the border width, so a stroke thick enough to
  // read at 10px yields about four long dashes -- it stops looking dashed. SVG
  // decouples the two: stroke-dasharray sets the pattern outright, and renders
  // the same across engines instead of leaving rounded-rect stroking to each.
  const DASHED: Partial<Record<SquareState, string>> = {
    unscheduled: "text-muted",
    blocked: "text-destructive",
  };

  // Perimeter of the 8.5-unit rounded rect is ~30.1, so a 5-unit period draws 6
  // dashes. Dash length must clear the 1.5 stroke width by a good margin or each
  // segment renders about as long as it is thick and reads as a dot: 3.0 is
  // twice the stroke, which is about where it starts looking like a line again.
  // Keep dash + gap summing to 5 when retuning, or the pattern no longer divides
  // the perimeter evenly and one segment comes out visibly short.
  const DASH_ARRAY = "3.0 2.0";

  const WRAPPER = 19;
  // 9px arrow glyph + mx-[3px] either side.
  const DIVIDER = 15;
  // px-2.5 either end.
  const PADDING = 20;
</script>

<script lang="ts">
  import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
  import type {KubernetesResource} from "$lib/types";

  let {obj, ctxName, gvr}: {obj: KubernetesResource; ctxName: string; gvr: string} = $props();

  const result = $derived(containerSquares(obj));

  const groupCount = $derived(new Set(result.squares.map((s) => s.group)).size);
  const autofitWidth = $derived(result.squares.length * WRAPPER + Math.max(0, groupCount - 1) * DIVIDER + PADDING);

  function openLogs(container: string, e: MouseEvent) {
    e.stopPropagation();
    bottomPanelStore.addTab({
      kind: "logs",
      container,
      resourceKind: "Pod",
      resourceName: String(obj?.metadata?.name ?? ""),
      ctxName,
      gvr,
      namespace: String(obj?.metadata?.namespace ?? ""),
      name: String(obj?.metadata?.name ?? ""),
      obj: obj as Record<string, unknown>,
    });
  }
</script>

<div
  class="flex items-center h-5 px-2.5 overflow-hidden"
  style:opacity={result.terminating ? "0.6" : undefined}
  style:-webkit-mask-image="linear-gradient(to right, black calc(100% - 8px), transparent)"
  style:mask-image="linear-gradient(to right, black calc(100% - 8px), transparent)"
  data-autofit-width={autofitWidth}
>
  {#each result.squares as sq, i (sq.group + "/" + sq.name)}
    {#if i > 0 && result.squares[i - 1].group !== sq.group}
      <!-- An arrow rather than a rule: init containers genuinely run before the
           main ones, so the separator may as well say so. A text glyph, not an
           icon component -- this renders once per group boundary per visible row. -->
      <span
        data-divider
        aria-hidden="true"
        class="shrink-0 select-none mx-[3px] text-[9px] leading-none text-muted/70"
      >→</span>
    {/if}
    <button
      type="button"
      data-container={sq.name}
      title={squareTooltip(sq)}
      aria-label={squareTooltip(sq)}
      class="flex items-center justify-center bg-transparent p-0 cursor-pointer rounded-[3px]
             focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent"
      style="flex: 0 1 {WRAPPER}px; min-width: 18px"
      onclick={(e) => openLogs(sq.name, e)}
    >
      <span
        class="block w-2.5 h-2.5 rounded-[3px] shrink-0 {STATE_CLASS[sq.state]}"
        style:outline={sq.restarted ? "1.5px solid var(--color-state-creating)" : undefined}
        style:outline-offset={sq.restarted ? "2px" : undefined}
      >
        {#if DASHED[sq.state]}
          <svg viewBox="0 0 10 10" class="block w-full h-full {DASHED[sq.state]}" aria-hidden="true">
            <rect
              x="0.75" y="0.75" width="8.5" height="8.5" rx="2.25"
              fill="none" stroke="currentColor" stroke-width="1.5"
              stroke-dasharray={DASH_ARRAY}
            />
          </svg>
        {/if}
      </span>
    </button>
  {/each}
</div>
