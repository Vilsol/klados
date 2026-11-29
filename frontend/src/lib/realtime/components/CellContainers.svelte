<script lang="ts" module>
  import type {SquareState} from "$lib/kubernetes/containers";
  import type {ContainerCellSquare} from "../cells";

  // Same visual language as ContainerSquares, fed by the server's containers cell.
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
  const DASHED: Partial<Record<SquareState, string>> = {
    unscheduled: "text-muted",
    blocked: "text-destructive",
  };
  const DASH_ARRAY = "3.0 2.0";
  const WRAPPER = 19;
  const DIVIDER = 15;
  const PADDING = 20;

  function tooltip(sq: ContainerCellSquare): string {
    const restarted = sq.restarts > 0 ? ` · restarted ×${sq.restarts}` : "";
    return sq.message ? `${sq.name}\n${sq.message}${restarted}` : `${sq.name}\n${sq.state}${restarted}`;
  }
</script>

<script lang="ts">
  import type {ContainersCell} from "../cells";

  let {value, onopen}: {value: ContainersCell; onopen?: (container: string) => void} = $props();

  const groupCount = $derived(new Set(value.containers.map((s) => s.group)).size);
  const autofitWidth = $derived(value.containers.length * WRAPPER + Math.max(0, groupCount - 1) * DIVIDER + PADDING);
</script>

<div
  class="flex items-center h-5 px-2.5 overflow-hidden"
  style:opacity={value.terminating ? "0.6" : undefined}
  style:-webkit-mask-image="linear-gradient(to right, black calc(100% - 8px), transparent)"
  style:mask-image="linear-gradient(to right, black calc(100% - 8px), transparent)"
  data-autofit-width={autofitWidth}
>
  {#each value.containers as sq, i (sq.group + "/" + sq.name)}
    {#if i > 0 && value.containers[i - 1].group !== sq.group}
      <span data-divider aria-hidden="true" class="shrink-0 select-none mx-[3px] text-[9px] leading-none text-muted/70">→</span>
    {/if}
    <button
      type="button"
      data-container={sq.name}
      title={tooltip(sq)}
      aria-label={tooltip(sq)}
      class="flex items-center justify-center bg-transparent p-0 cursor-pointer rounded-[3px]
             focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent"
      style="flex: 0 1 {WRAPPER}px; min-width: 18px"
      onclick={(e) => { e.stopPropagation(); onopen?.(sq.name) }}
    >
      <span
        class="block w-2.5 h-2.5 rounded-[3px] shrink-0 {STATE_CLASS[sq.state]}"
        style:outline={sq.restarts > 0 ? "1.5px solid var(--color-state-creating)" : undefined}
        style:outline-offset={sq.restarts > 0 ? "2px" : undefined}
      >
        {#if DASHED[sq.state]}
          <svg viewBox="0 0 10 10" class="block w-full h-full {DASHED[sq.state]}" aria-hidden="true">
            <rect x="0.75" y="0.75" width="8.5" height="8.5" rx="2.25" fill="none" stroke="currentColor" stroke-width="1.5" stroke-dasharray={DASH_ARRAY} />
          </svg>
        {/if}
      </span>
    </button>
  {/each}
</div>
