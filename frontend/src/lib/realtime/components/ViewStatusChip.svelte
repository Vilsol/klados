<script lang="ts" module>
  import type {ListPhase} from "../list-status";

  const TONE: Record<ListPhase, string> = {
    connecting: "text-muted border-border",
    reconnecting: "text-amber-500 border-amber-500/40",
    syncing: "text-muted border-border",
    computing: "text-muted border-border",
    live: "text-accent border-accent/40",
    relisting: "text-amber-500 border-amber-500/40",
    partial: "text-amber-500 border-amber-500/40",
    polling: "text-muted border-border",
    forbidden: "text-destructive border-destructive/40",
    unsupported: "text-destructive border-destructive/40",
    disconnected: "text-amber-500 border-amber-500/40",
    "too-large": "text-destructive border-destructive/40",
    error: "text-destructive border-destructive/40",
    "invalid-query": "text-destructive border-destructive/40",
    failed: "text-destructive border-destructive/40",
  };
  const BUSY = new Set<ListPhase>(["connecting", "reconnecting", "syncing", "computing", "relisting"]);
</script>

<script lang="ts">
  import type {ListStatus} from "../list-status";

  let {status}: {status: ListStatus} = $props();
</script>

<span
  class="relative inline-flex items-center gap-1 px-1.5 py-0.5 text-xs rounded border overflow-hidden tabular-nums
    {status.phase !== 'live' || !status.details ? TONE[status.phase] : status.details === 'trouble' ? 'text-amber-500 border-amber-500/40' : 'text-muted border-border'}"
  title={status.message || status.label}
  data-phase={status.phase}
  data-details-status={status.details}
>
  <span
    class="inline-block w-1.5 h-1.5 rounded-full bg-current {BUSY.has(status.phase) || status.details === 'loading' ? 'animate-pulse' : ''}"
    aria-hidden="true"
  ></span>
  {status.label}
  {#if status.progress !== undefined}
    <span
      class="absolute left-0 bottom-0 h-0.5 bg-current opacity-50 transition-[width] duration-700"
      style="width: {Math.round(status.progress * 100)}%"
      data-progress={status.progress}
      aria-hidden="true"
    ></span>
  {/if}
</span>
