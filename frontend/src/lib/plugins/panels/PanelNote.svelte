<script lang="ts">
  import type {OpenPanel} from "./use-panel.svelte";

  // Why a panel shows nothing, or not the newest: the reason, and a way on when
  // it does not recover by itself.
  let {panel, small = false}: {panel: OpenPanel; small?: boolean} = $props();
  const {phase, message} = $derived(panel.store.status);
  const failed = $derived(phase === "failed" || phase === "error" || phase === "unavailable");
</script>

{#if message && phase !== "live"}
  <div
    role={failed ? "alert" : "status"}
    class="flex items-center gap-2 flex-wrap text-xs {failed ? 'text-destructive' : 'text-muted'} {small ? '' : 'px-4 py-1.5 border-b border-border shrink-0'}"
    data-panel-note={phase}
  >
    <span dir="auto" class="min-w-0 break-words">{message}</span>
    {#if phase === "failed"}
      <button type="button" class="px-2 py-0.5 rounded border border-border text-fg hover:bg-surface-hover transition-colors" onclick={panel.reopen}>Try again</button>
    {/if}
  </div>
{/if}
