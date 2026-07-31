<script lang="ts" module>
  import {containerSquares, squareTooltip, type SquareState} from "$lib/kubernetes/containers";

  // Hoisted out of the instance script: one pod list renders thousands of these,
  // and none of it varies per row.
  //
  // Fill = a live process is expected right now; hollow = it is not.
  // Solid border = settled; dashed = still waiting on something external.
  const STATE_CLASS: Record<SquareState, string> = {
    unscheduled: "border border-dashed border-muted",
    creating: "bg-state-creating",
    starting: "bg-state-starting",
    healthy: "bg-state-healthy",
    crashloop: "bg-destructive",
    failed: "border border-solid border-destructive",
    completed: "border border-solid border-state-healthy",
    blocked: "border border-dashed border-destructive",
  };

  const WRAPPER = 14;
  const DIVIDER = 5;
</script>

<script lang="ts">
  import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
  import type {KubernetesResource} from "$lib/types";

  let {obj, ctxName, gvr}: {obj: KubernetesResource; ctxName: string; gvr: string} = $props();

  const result = $derived(containerSquares(obj));

  const groupCount = $derived(new Set(result.squares.map((s) => s.group)).size);
  const autofitWidth = $derived(result.squares.length * WRAPPER + Math.max(0, groupCount - 1) * DIVIDER + 10);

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
  class="flex items-center h-4 px-px overflow-hidden"
  style:opacity={result.terminating ? "0.6" : undefined}
  style:-webkit-mask-image="linear-gradient(to right, black calc(100% - 8px), transparent)"
  style:mask-image="linear-gradient(to right, black calc(100% - 8px), transparent)"
  data-autofit-width={autofitWidth}
>
  {#each result.squares as sq, i (sq.group + "/" + sq.name)}
    {#if i > 0 && result.squares[i - 1].group !== sq.group}
      <span data-divider class="self-stretch border-l border-border mx-0.5 shrink-0"></span>
    {/if}
    <button
      type="button"
      data-container={sq.name}
      title={squareTooltip(sq)}
      aria-label={squareTooltip(sq)}
      class="flex items-center justify-start bg-transparent p-0 cursor-pointer rounded-[3px]
             focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent"
      style="flex: 0 1 {WRAPPER}px; min-width: 13px"
      onclick={(e) => openLogs(sq.name, e)}
    >
      <span
        class="block w-2.5 h-2.5 rounded-[3px] shrink-0 {STATE_CLASS[sq.state]}"
        style:box-shadow={sq.restarted ? "0 0 0 1px var(--color-state-creating)" : undefined}
      ></span>
    </button>
  {/each}
</div>
