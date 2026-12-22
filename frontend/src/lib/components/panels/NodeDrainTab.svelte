<script lang="ts">
  import {Events} from "@wailsio/runtime";
  import {GetReport, CancelDrain} from "$api/github.com/Vilsol/klados/internal/services/drainservice.js";
  import type {DrainOutcome, DrainReport} from "$api/github.com/Vilsol/klados/internal/services/drainservice.js";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {getLogger} from "$lib/logger";
  import type {KubernetesResource} from "$lib/types";
  import {serverMessage} from "$lib/utils/errors";

  const log = getLogger("drain");

  const badges: Record<DrainOutcome, {label: string; class: string}> = {
    succeeded: {label: "Completed", class: "bg-green-500/20 text-green-400"},
    failed: {label: "Failed", class: "bg-red-500/20 text-red-400"},
    cancelled: {label: "Cancelled", class: "bg-muted/30 text-muted"},
    "read-only": {label: "Stopped: read-only", class: "bg-amber-500/20 text-amber-400"},
    disconnected: {label: "Stopped: disconnected", class: "bg-amber-500/20 text-amber-400"},
  };

  let {
    ctxName,
    name,
  }: {
    ctxName: string;
    name: string;
    namespace: string;
    obj: Record<string, KubernetesResource>;
  } = $props();

  // The server keeps the log and the result; events only say to read them.
  let report = $state.raw<DrainReport | null>(null);
  const badge = $derived(report?.outcome ? badges[report.outcome] : null);
  let logEl = $state<HTMLPreElement | null>(null);

  $effect(() => {
    const ctx = ctxName;
    const node = name;
    report = null;
    let closed = false;
    let loading = false;
    let again = false;

    async function load() {
      if (loading) {
        again = true;
        return;
      }
      loading = true;
      do {
        again = false;
        try {
          const next = await GetReport(ctx, node);
          if (!closed) {
            report = next;
          }
        } catch (e: unknown) {
          // It says nothing about the drain: the last report stays.
          log.warn("GetReport failed", {ctxName: ctx, name: node, error: String(e)});
        }
      } while (again && !closed);
      loading = false;
    }

    const unsub = Events.On(`drain:${ctx}:${node}`, load);
    const unsubUpdated = Events.On(`drain:${ctx}:updated`, load);
    void load();

    return () => {
      closed = true;
      unsub();
      unsubUpdated();
    };
  });

  $effect(() => {
    if (report?.log.length && logEl) {
      logEl.scrollTop = logEl.scrollHeight;
    }
  });

  async function cancelDrain() {
    try {
      await CancelDrain(ctxName, name);
    } catch (e: unknown) {
      notificationStore.push(e instanceof Error ? serverMessage(e) : "Cancel failed", "error");
    }
  }
</script>

<div class="flex flex-col h-full overflow-hidden p-4 gap-3">
  <div class="flex items-center justify-between">
    <h3 class="text-sm font-medium text-fg">Drain Log</h3>
    {#if report?.active}
      <button
        type="button"
        onclick={cancelDrain}
        class="text-xs px-2.5 py-1 rounded border border-destructive text-destructive hover:bg-destructive/10 transition-colors"
      >
        Cancel Drain
      </button>
    {:else if badge}
      <span class="text-xs px-2 py-0.5 rounded font-medium {badge.class}">{badge.label}</span>
    {/if}
  </div>

  {#if !report}
    <p class="text-xs text-muted">No drain activity. Use the Drain action to start draining this node.</p>
  {:else}
    {#if report.message}
      <p class="text-xs text-fg">{report.message}</p>
    {/if}
    {#if report.podsLeft.length > 0}
      <ul aria-label="Pods left" class="text-xs max-h-40 overflow-auto shrink-0 flex flex-col gap-1">
        {#each report.podsLeft as pod (`${pod.namespace}/${pod.name}`)}
          <li><span class="font-mono text-fg">{pod.namespace}/{pod.name}</span> <span class="text-muted">{pod.reason}</span></li>
        {/each}
      </ul>
    {/if}
    <pre
      bind:this={logEl}
      class="flex-1 overflow-auto text-xs font-mono bg-bg border border-border rounded p-3 whitespace-pre-wrap"
    >{#if report.droppedLines > 0}({report.droppedLines} older lines are not kept)
{/if}{report.log.join('\n')}</pre>
  {/if}
</div>
