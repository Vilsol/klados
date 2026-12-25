<script lang="ts">
  import {CodeBlock, CopyableValue} from "@klados/ui";
  import EventTypeBadge from "$lib/event/EventTypeBadge.svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {formatAge} from "$lib/utils/age";
  import type {EventItem, InvolvedObjectRef, SeenEvent} from "$lib/event/event-types";
  import {stringify as yamlStringify} from "yaml";

  let {
    seen,
    event,
    gone = false,
    now,
    onOpenInvolvedObject,
  }: {
    seen: SeenEvent;
    /** The event itself, once it has been read; of a group its last one. */
    event?: EventItem;
    /** The cluster has the event no more. */
    gone?: boolean;
    now: number;
    onOpenInvolvedObject?: (ref: InvolvedObjectRef, gvr: string) => void;
  } = $props();

  const io = $derived({apiVersion: "", uid: "", ...event?.involvedObject, kind: seen.kind, name: seen.name, namespace: event?.involvedObject?.namespace ?? ""});
  const resolvedGVR = $derived(event && io.kind ? clusterStore.resolveOwnerGVR(io.apiVersion, io.kind) : null);
  const canNavigate = $derived(Boolean(resolvedGVR && onOpenInvolvedObject));
  const yaml = $derived(event ? yamlStringify(event) : "");
  const ago = (at: number | undefined) => (at === undefined ? "—" : `${formatAge(new Date(at).toISOString(), now)} ago`);

  type Tab = "details" | "yaml";
  let activeTab = $state<Tab>("details");
  const tabs: {id: Tab; label: string}[] = [
    {id: "details", label: "Details"},
    {id: "yaml", label: "YAML"},
  ];
</script>

<div class="flex flex-col h-full overflow-hidden">
  <!-- Tab bar -->
  <div class="flex items-center border-b border-border bg-surface shrink-0 overflow-x-auto">
    {#each tabs as tab}
      <div class="flex items-center border-b-2 {activeTab === tab.id ? 'border-accent' : 'border-transparent'}">
        <button
          type="button"
          onclick={() => activeTab = tab.id}
          class="px-4 py-2 text-xs font-medium whitespace-nowrap transition-colors
            {activeTab === tab.id ? 'text-accent' : 'text-muted hover:text-fg hover:bg-surface-hover'}"
        >
          {tab.label}
        </button>
      </div>
    {/each}
  </div>

  <!-- Active panel -->
  <div class="flex-1 overflow-auto">
    {#if activeTab === "details"}
      <div class="flex items-center gap-2 px-4 py-3 border-b border-border shrink-0">
        <EventTypeBadge severity={seen.severity} />
        <span class="font-mono text-sm">{seen.reason}</span>
        <span class="text-xs text-muted ml-auto">{ago(seen.last)}</span>
      </div>

      {#if gone}
        <div class="px-4 py-1.5 text-xs text-muted border-b border-border">The cluster has forgotten this event.</div>
      {/if}
      {#if seen.grouped}
        <div class="px-4 py-1.5 text-xs text-muted border-b border-border">
          Grouped: {seen.count} occurrences
        </div>
      {/if}

      <button
        type="button"
        disabled={!canNavigate}
        onclick={() => { if (canNavigate && resolvedGVR) onOpenInvolvedObject?.(io, resolvedGVR) }}
        class="mx-4 mt-3 text-left border border-border rounded p-3 flex items-center gap-3 transition-colors
          {canNavigate ? 'hover:bg-surface-hover cursor-pointer' : 'opacity-70 cursor-not-allowed'}"
        title={canNavigate ? 'Open involved object' : event ? `No descriptor registered for Kind ${io.kind}` : undefined}
        data-testid="involved-object-card"
      >
        <span class="text-xs text-muted">{io.kind}</span>
        <span class="text-sm font-medium">{io.name}</span>
        {#if io.namespace}
          <span class="text-xs text-muted ml-auto">{io.namespace}</span>
        {/if}
      </button>

      <div class="px-4 py-3 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1.5 text-xs">
        <span class="text-muted">Count</span><span>{seen.count}</span>
        <span class="text-muted">First seen</span><span>{ago(seen.first)}</span>
        <span class="text-muted">Last seen</span><span>{ago(seen.last)}</span>
        <span class="text-muted">Source</span>
        <span>{(event?.source?.component ?? '') + (event?.source?.host ? ' @ ' + event.source.host : '') || '—'}</span>
        <span class="text-muted">Reporting ctrl</span>
        <span>{event?.reportingController || event?.reportingComponent || '—'}</span>
      </div>

      <div class="px-4 py-3 border-t border-border">
        <div class="text-xs text-muted mb-1">Message</div>
        <CopyableValue value={seen.message} class="font-mono text-xs text-left [&>span]:whitespace-pre-wrap [&>span]:break-words" />
      </div>
    {:else if activeTab === "yaml"}
      <div class="h-full overflow-auto">
        <CodeBlock lang="yaml" value={yaml} />
      </div>
    {/if}
  </div>
</div>
