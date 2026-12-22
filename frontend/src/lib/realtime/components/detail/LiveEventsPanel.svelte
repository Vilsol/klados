<script lang="ts">
  import {onDestroy, untrack} from "svelte";
  import {formatAge} from "$lib/utils/age";
  import EventTypeBadge from "$lib/event/EventTypeBadge.svelte";
  import {classifySeverity, eventTimestamp, eventFirstTimestamp} from "$lib/event/event-columns";
  import {extractMessageRefs, type MessageRef} from "$lib/event/event-refs";
  import type {EventItem, InvolvedObjectRef} from "$lib/event/event-types";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import type {RealtimeClient} from "../../client";
  import {contextClient} from "../../index";
  import {ViewObjects} from "../../view-objects.svelte";
  import ViewStatusChip from "../ViewStatusChip.svelte";
  import {involvedObjectEvents, newestFirst} from "./events-query";

  let {
    ctxName,
    namespace,
    uid,
    onopenresource,
    client = contextClient(),
    types,
    limit,
    compact = false,
    now,
  }: {
    ctxName: string;
    namespace: string;
    uid: string;
    onopenresource?: (gvr: string, namespace: string, name: string) => void;
    client?: RealtimeClient;
    /** Only events of these types. */
    types?: ("Normal" | "Warning")[];
    /** The newest so many. */
    limit?: number;
    /** A short list instead of the table. */
    compact?: boolean;
    /** A clock for the ages; else the time they are drawn at. */
    now?: number;
  } = $props();

  const store = untrack(() => new ViewObjects<EventItem>({client}));
  onDestroy(() => store.close());

  $effect(() => {
    const q = involvedObjectEvents(ctxName, namespace, uid);
    if (uid) {
      untrack(() => store.open(q));
    }
  });

  let warningsOnly = $state(false);

  const status = $derived(store.listStatus);
  const events = $derived(types ? store.items.filter((e) => types.includes(classifySeverity(e))) : store.items);
  const sorted = $derived(newestFirst(events));
  const warningCount = $derived(events.filter((e) => classifySeverity(e) === "Warning").length);
  const chosen = $derived(warningsOnly ? sorted.filter((e) => classifySeverity(e) === "Warning") : sorted);
  const visible = $derived(chosen.slice(0, limit ?? chosen.length));

  function messageSegments(message: string): Array<{text: string; ref?: MessageRef}> {
    const refs = extractMessageRefs(message);
    if (refs.length === 0) return [{text: message}];
    const out: Array<{text: string; ref?: MessageRef}> = [];
    let pos = 0;
    for (const ref of refs) {
      if (ref.start > pos) out.push({text: message.slice(pos, ref.start)});
      out.push({text: ref.name, ref});
      pos = ref.end;
    }
    if (pos < message.length) out.push({text: message.slice(pos)});
    return out;
  }

  function openMessageRef(ref: MessageRef, ev: EventItem) {
    const ns = ref.clusterScoped ? "" : (ev.metadata?.namespace ?? namespace);
    onopenresource?.(ref.gvr, ns, ref.name);
  }

  function relatedGVR(related: Partial<InvolvedObjectRef>): string | undefined {
    if (!related.kind || !related.name) return undefined;
    return clusterStore.resolveOwnerGVR(related.apiVersion ?? "", related.kind);
  }

  function absoluteTime(ts: string): string {
    return ts ? new Date(ts).toLocaleString() : "";
  }
</script>

<div class="flex flex-col h-full overflow-auto" data-live-events>
  {#if status.blocking}
    <div class="p-4 text-sm text-destructive">{status.message || status.label}</div>
  {:else if !store.loaded && events.length === 0}
    <div class="p-4 text-sm text-muted">Loading events...</div>
  {:else if events.length === 0}
    <div class="p-4 text-sm text-muted">No events found.</div>
  {:else if compact}
    <ul class="flex flex-col gap-1.5 text-xs {status.stale ? 'opacity-60' : ''}">
      {#each visible as ev (ev.metadata?.uid ?? `${ev.reason}/${ev.metadata?.name}`)}
        {@const ts = eventTimestamp(ev)}
        <li class="flex flex-wrap items-baseline gap-x-2 min-w-0">
          <EventTypeBadge severity={classifySeverity(ev)} />
          <span class="font-mono">{ev.reason ?? ''}</span>
          <span class="min-w-0 text-muted break-words">{ev.message ?? ''}</span>
          {#if ts}<time class="text-muted whitespace-nowrap" datetime={ts} title={absoluteTime(ts)}>{formatAge(ts, now)}</time>{/if}
        </li>
      {/each}
    </ul>
    {#if events.length > visible.length}<p class="text-xs text-muted">{events.length - visible.length} older not shown</p>{/if}
  {:else}
    <div class="flex items-center gap-2 px-3 py-1.5 border-b border-border text-xs">
      <span class="text-muted">{types ? events.length : store.total} event{(types ? events.length : store.total) === 1 ? '' : 's'}{visible.length < chosen.length ? `, the newest ${visible.length} shown` : ''}</span>
      {#if warningCount > 0}
        <button
          class="px-2 py-0.5 rounded border transition-colors {warningsOnly ? 'border-amber-500 bg-amber-500/10 text-amber-500' : 'border-border text-muted hover:bg-surface-hover'}"
          aria-pressed={warningsOnly}
          onclick={() => (warningsOnly = !warningsOnly)}
        >
          Warnings {warningCount}
        </button>
      {/if}
      <div class="flex-1"></div>
      {#if status.phase !== 'live'}
        <ViewStatusChip {status} />
      {/if}
    </div>
    <table class="w-full text-xs {status.stale ? 'opacity-60' : ''}">
      <thead class="sticky top-0 bg-surface border-b border-border">
        <tr>
          <th class="text-left px-3 py-2 font-medium text-muted w-16">Type</th>
          <th class="text-left px-3 py-2 font-medium text-muted w-32">Reason</th>
          <th class="text-left px-3 py-2 font-medium text-muted">Message</th>
          <th class="text-left px-3 py-2 font-medium text-muted w-12">Count</th>
          <th class="text-left px-3 py-2 font-medium text-muted w-20">First seen</th>
          <th class="text-left px-3 py-2 font-medium text-muted w-20">Last seen</th>
          <th class="text-left px-3 py-2 font-medium text-muted w-28">Source</th>
        </tr>
      </thead>
      <tbody>
        {#each visible as ev (ev.metadata?.uid ?? `${ev.reason}/${ev.metadata?.name}`)}
          {@const message = ev.message ?? ''}
          {@const count = ev.count ?? 1}
          {@const firstTs = eventFirstTimestamp(ev)}
          {@const lastTs = eventTimestamp(ev)}
          {@const source = ev.source?.component ?? ev.reportingController ?? ''}
          {@const isWarning = classifySeverity(ev) === 'Warning'}
          {@const relGvr = ev.related ? relatedGVR(ev.related) : undefined}
          <tr class="border-b border-border hover:bg-surface-hover {isWarning ? 'bg-amber-500/5' : ''}" data-event-uid={ev.metadata?.uid}>
            <td class="px-3 py-1.5">
              <EventTypeBadge severity={classifySeverity(ev)} />
            </td>
            <td class="px-3 py-1.5 font-mono {isWarning ? 'text-amber-500' : 'text-muted'}">{ev.reason ?? ''}</td>
            <td class="px-3 py-1.5 text-muted break-words">
              {#each messageSegments(message) as seg}
                {#if seg.ref}
                  {@const ref = seg.ref}
                  <button class="text-accent hover:underline" onclick={() => openMessageRef(ref, ev)}>{seg.text}</button>
                {:else}{seg.text}{/if}
              {/each}
              {#if ev.related?.name && relGvr}
                <button
                  class="ml-1 text-accent hover:underline"
                  onclick={() => onopenresource?.(relGvr, ev.related?.namespace ?? namespace, ev.related?.name ?? '')}
                >{ev.related.kind}/{ev.related.name}</button>
              {/if}
            </td>
            <td class="px-3 py-1.5 text-muted">{count}</td>
            <td class="px-3 py-1.5 text-muted whitespace-nowrap" >{#if firstTs}<time datetime={firstTs} title={absoluteTime(firstTs)}>{formatAge(firstTs, now)}</time>{:else}—{/if}</td>
            <td class="px-3 py-1.5 text-muted whitespace-nowrap" >{#if lastTs}<time datetime={lastTs} title={absoluteTime(lastTs)}>{formatAge(lastTs, now)}</time>{:else}—{/if}</td>
            <td class="px-3 py-1.5 text-muted">{source}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</div>
