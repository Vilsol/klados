<script lang="ts">
  import {onMount} from "svelte";
  import {Events} from "@wailsio/runtime";
  import {ArrowDownToLine} from "lucide-svelte";
  import AggregateLogsPanel from "./panels/AggregateLogsPanel.svelte";
  import Part from "./Part.svelte";
  import ClusterPlace from "./ClusterPlace.svelte";
  import LivePodPanel from "$lib/realtime/components/detail/LivePodPanel.svelte";
  import LiveYamlEditor from "$lib/realtime/components/detail/LiveYamlEditor.svelte";
  import {confirmDiscardEdits} from "@klados/ui";
  import {closeUnasked} from "$lib/utils/leave-guard";
  import {type PanelKind, PART_NAME} from "$lib/stores/bottom-panel.svelte";
  import {CLUSTER_GONE_TEXT, panelClusterGone, panelClusterLabel} from "$lib/stores/panel-cluster";

  let {panelId}: {panelId: string} = $props();

  interface PanelData {
    kind: PanelKind;
    resourceKind: string;
    resourceName: string;
    ctxName: string;
    /** The cluster's display name when the tab was handed over. */
    ctxLabel?: string;
    gvr: string;
    namespace: string;
    name: string;
    container?: string;
    obj: Record<string, unknown>;
  }

  let panelData = $state<PanelData | null>(null);

  const clusterGone = $derived(panelData ? panelClusterGone(panelData.ctxName) : false);

  // The window's own title names the cluster: a browser pop-out loads
  // index.html, whose title replaces the one its opener set.
  $effect(() => {
    if (panelData) {
      document.title = `${panelData.resourceKind}: ${panelData.resourceName} on ${panelClusterLabel(panelData.ctxName, panelData.ctxLabel)}`;
    }
  });

  onMount(() => {
    const unsub = Events.On(`panel:init:${panelId}`, (event: {data: PanelData}) => {
      panelData = event.data;
    });

    // The parent replies to panel:ready with panel:init, but our subscription
    // above only goes live after the transport registers it (a network round
    // trip). A single ready ping can race ahead of that and the reply is lost,
    // leaving us stuck on "Loading panel…". Re-announce until the data lands.
    announce();

    return () => {
      unsub();
      clearInterval(retry);
    };
  });

  let unanswered = $state(false);
  let retry: ReturnType<typeof setInterval> | undefined;
  function announce() {
    unanswered = false;
    let attempts = 0;
    Events.Emit("panel:ready", panelId);
    retry = setInterval(() => {
      if (panelData || attempts >= 40) {
        clearInterval(retry);
        unanswered = !panelData;
        return;
      }
      attempts++;
      Events.Emit("panel:ready", panelId);
    }, 150);
  }

  let contentEl = $state<HTMLDivElement | undefined>();

  function popIn() {
    if (confirmDiscardEdits(contentEl)) {
      closeUnasked();
      Events.Emit("panel:pop-in", panelId);
    }
  }
</script>

<div
  class="flex flex-col h-screen bg-bg text-fg"
  data-panel-context={panelData?.ctxName}
  data-panel-cluster-gone={clusterGone ? "" : undefined}
>
  <!-- Mini toolbar -->
  <div class="flex items-center gap-2 px-2 py-1 border-b border-border bg-surface shrink-0">
    <button
      type="button"
      onclick={popIn}
      class="flex items-center gap-1 px-2 py-1 text-xs rounded hover:bg-surface-hover text-muted hover:text-fg transition-colors"
      title="Return to bottom panel"
    >
      <ArrowDownToLine size={12} />
      <span>Pop in</span>
    </button>
    {#if panelData}
      <span class="text-xs text-muted truncate">
        {panelData.resourceKind}: {panelData.resourceName} on <span class="text-fg" data-panel-cluster-label>{panelClusterLabel(panelData.ctxName, panelData.ctxLabel)}</span>
        {#if clusterGone}
          <span class="text-destructive">· <span data-panel-cluster-gone-text>{CLUSTER_GONE_TEXT}</span></span>
        {/if}
      </span>
    {/if}
  </div>

  <!-- Panel content -->
  <div class="flex-1 overflow-hidden" bind:this={contentEl}>
    {#if panelData}
      <Part name={PART_NAME[panelData.kind]}>
        <ClusterPlace context={panelData.ctxName} what={panelData.resourceName}>
          {#if panelData.kind === 'logs' || panelData.kind === 'terminal' || panelData.kind === 'terminal-pending'}
            <LivePodPanel panel={panelData.kind === 'logs' ? 'logs' : 'terminal'} obj={panelData.obj} ctxName={panelData.ctxName} namespace={panelData.namespace} name={panelData.name} initialContainer={panelData.container ?? ''} {clusterGone} />
          {:else if panelData.kind === 'aggregate-logs'}
            <AggregateLogsPanel ctxName={panelData.ctxName} gvr={panelData.gvr} namespace={panelData.namespace} name={panelData.name} {clusterGone} />
          {:else if panelData.kind === 'yaml'}
            <LiveYamlEditor obj={panelData.obj} ctxName={panelData.ctxName} gvr={panelData.gvr} namespace={panelData.namespace} name={panelData.name} kind={panelData.resourceKind} {clusterGone} />
          {/if}
        </ClusterPlace>
      </Part>
    {:else if unanswered}
      <div role="alert" class="flex flex-col items-center justify-center gap-2 h-full text-sm text-muted">
        klados' main window did not answer. Its tab may be closed.
        <button type="button" class="px-2.5 py-1 text-xs text-fg rounded border border-border hover:bg-surface-hover" onclick={announce}>Try again</button>
      </div>
    {:else}
      <div class="flex items-center justify-center h-full text-sm text-muted">Loading panel...</div>
    {/if}
  </div>
</div>
