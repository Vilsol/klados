<script lang="ts">
  import {onDestroy, untrack} from "svelte";
  import {formatAge} from "$lib/utils/age";
  import {classifySeverity, eventTimestamp} from "$lib/event/event-columns";
  import type {EventItem} from "$lib/event/event-types";
  import {podDiagnosis} from "$lib/kubernetes/containers";
  import type {KubernetesResource} from "$lib/types";
  import type {RealtimeClient} from "../../client";
  import {contextClient} from "../../index";
  import {ViewObjects} from "../../view-objects.svelte";
  import {involvedObjectEvents, newestFirst} from "./events-query";

  let {
    obj,
    ctxName,
    namespace,
    uid,
    setActivePanel,
    client = contextClient(),
  }: {
    obj: KubernetesResource;
    ctxName: string;
    namespace: string;
    uid: string;
    setActivePanel: (panel: string) => void;
    client?: RealtimeClient;
  } = $props();

  const diag = $derived(podDiagnosis(obj));

  const store = untrack(() => new ViewObjects<EventItem>({client}));
  onDestroy(() => store.close());

  // Only an unhealthy pod shows the banner, so only then does it hold an events view.
  $effect(() => {
    const q = involvedObjectEvents(ctxName, namespace, uid);
    if (uid && diag.show) {
      untrack(() => store.open(q));
    } else {
      untrack(() => store.close());
    }
  });

  const warnings = $derived(newestFirst(store.items.filter((e) => classifySeverity(e) === "Warning")).slice(0, 5));

  function absoluteTime(ts: string): string {
    return ts ? new Date(ts).toLocaleString() : "";
  }
</script>

{#if diag.show}
  <div class="shrink-0 border-b border-destructive/40 bg-destructive/5 px-4 py-2.5 text-sm" data-live-diagnosis>
    <div class="flex items-center gap-2">
      <span class="font-medium text-destructive">Pod unhealthy</span>
      {#if diag.reason}
        <span class="px-2 py-0.5 rounded-full bg-destructive/15 text-destructive text-xs font-medium">{diag.reason}</span>
      {/if}
    </div>

    {#if diag.message}
      <p class="mt-1 text-xs text-fg/80 break-words">{diag.message}</p>
    {/if}

    {#if diag.unhealthy > 0}
      <button type="button" onclick={() => setActivePanel('overview')} class="mt-1 text-xs text-accent hover:underline">
        {diag.unhealthy} of {diag.total} containers unhealthy — view details
      </button>
    {/if}

    {#if warnings.length > 0}
      <div class="mt-2 rounded-md border border-border divide-y divide-border/60 overflow-hidden">
        {#each warnings as ev (ev.metadata?.uid)}
          {@const ts = eventTimestamp(ev)}
          <div class="grid grid-cols-[auto_1fr_auto] gap-x-3 px-2.5 py-1 items-baseline">
            <span class="text-xs font-mono text-amber-500">{ev.reason ?? ''}</span>
            <span class="text-xs text-muted break-words">{ev.message ?? ''}</span>
            <span class="text-xs text-muted whitespace-nowrap tabular-nums" title={absoluteTime(ts)}>
              {ts ? formatAge(ts) : '—'}
            </span>
          </div>
        {/each}
        <button
          type="button"
          onclick={() => setActivePanel('events')}
          class="w-full text-left px-2.5 py-1 text-xs text-accent hover:underline hover:bg-surface-hover"
        >
          View all events
        </button>
      </div>
    {/if}
  </div>
{/if}
