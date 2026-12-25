<script lang="ts">
  import {onMount, untrack} from "svelte";
  import {X, ChevronDown, ChevronUp, PanelTopOpen, ScrollText, TerminalSquare, Layers, FileCode} from "lucide-svelte";
  import {Events} from "@wailsio/runtime";
  import {bottomPanelStore, type PanelKind, PART_NAME, type PanelTab} from "$lib/stores/bottom-panel.svelte";
  import AggregateLogsPanel from "./panels/AggregateLogsPanel.svelte";
  import Part from "./Part.svelte";
  import LivePodPanel from "$lib/realtime/components/detail/LivePodPanel.svelte";
  import LiveYamlEditor from "$lib/realtime/components/detail/LiveYamlEditor.svelte";
  import {confirmDiscardEdits} from "@klados/ui";
  import {OpenPanelWindow, ClosePanelWindow} from "$api/github.com/Vilsol/klados/internal/services/windowservice.js";
  import {unwrapError} from "$lib/utils/async.js";
  import {serverMessage} from "$lib/utils/errors";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {getLogger} from "$lib/logger";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {CLUSTER_GONE_TEXT, panelClusterGone, panelClusterLabel, panelNamesCluster, panelTitle} from "$lib/stores/panel-cluster";

  const log = getLogger("panels");

  const kindLabel: Record<PanelKind, string> = {
    logs: "Logs",
    terminal: "Terminal",
    "terminal-pending": "Terminal",
    "aggregate-logs": "Logs",
    yaml: "YAML",
  };

  const visibleTabs = $derived(bottomPanelStore.visibleTabs);

  // The display name each tab's cluster had while listed, so a tab whose
  // context left the list still says which cluster it was.
  const lastLabels = new Map<string, string>();
  $effect(() => {
    const ids = new Set<string>();
    for (const t of bottomPanelStore.tabs) {
      ids.add(t.id);
      if (clusterStore.byId(t.ctxName)) {
        lastLabels.set(t.id, clusterStore.label(t.ctxName));
      }
    }
    for (const id of lastLabels.keys()) {
      if (!ids.has(id)) {
        lastLabels.delete(id);
      }
    }
  });

  // Going to a tab is going to a place in its cluster.
  const tabContext = $derived(bottomPanelStore.collapsed ? undefined : visibleTabs.find((t) => t.id === bottomPanelStore.activeTabId)?.ctxName);
  $effect(() => {
    const id = tabContext;
    if (id) {
      untrack(() => void clusterStore.visit(id));
    }
  });

  function tabTitle(tab: PanelTab): string {
    return panelTitle(`${kindLabel[tab.kind]}: ${tab.resourceName}`, tab.ctxName, lastLabels.get(tab.id));
  }

  // Pop-in closes the panel window ourselves. The desktop shell suppresses
  // panel:closed for that close; the browser fallback can't, so swallow one
  // panel:closed per pop-in rather than tearing down the tab we just restored.
  const poppedIn = new Set<string>();

  let contentEl = $state<HTMLDivElement | undefined>();

  function tabContent(id: string): Element | undefined {
    return Array.from(contentEl?.children ?? []).find((c) => (c as HTMLElement).dataset.panelTab === id);
  }

  function confirmDiscardTab(id: string): boolean {
    return confirmDiscardEdits(tabContent(id));
  }

  function closeTab(id: string) {
    if (confirmDiscardTab(id)) {
      bottomPanelStore.closeTab(id);
    }
  }

  async function popOutTab(id: string) {
    const tab = bottomPanelStore.tabs.find((t) => t.id === id);
    if (!tab || !confirmDiscardTab(id)) {
      return;
    }
    if (tabContent(id)?.querySelector(".xterm") && !confirm("The shells of this tab end when it moves to a window of its own. Move it?")) {
      return;
    }
    const title = tabTitle(tab);
    // Popping out again arms a real close for this tab.
    poppedIn.delete(id);
    bottomPanelStore.popOut(id);
    try {
      await OpenPanelWindow(id, title);
    } catch (e: unknown) {
      bottomPanelStore.popIn(id);
      notificationStore.error("The window could not be opened", serverMessage(e));
    }
  }

  onMount(() => {
    const unsubClosed = Events.On("panel:closed", (event: {data: string}) => {
      if (poppedIn.delete(event.data)) {
        return;
      }
      bottomPanelStore.closeTab(event.data);
    });

    const unsubReady = Events.On("panel:ready", (event: {data: string}) => {
      const id = event.data;
      const tab = bottomPanelStore.tabs.find((t) => t.id === id);
      if (!tab) {
        return;
      }
      Events.Emit(`panel:init:${id}`, {
        kind: tab.kind,
        resourceKind: tab.resourceKind,
        resourceName: tab.resourceName,
        ctxName: tab.ctxName,
        ctxLabel: panelClusterLabel(tab.ctxName, lastLabels.get(id)),
        gvr: tab.gvr,
        namespace: tab.namespace,
        name: tab.name,
        container: tab.container,
        obj: tab.obj,
      });
    });

    const unsubPopIn = Events.On("panel:pop-in", (event: {data: string}) => {
      const id = event.data;
      poppedIn.add(id);
      bottomPanelStore.popIn(id);
      ClosePanelWindow(id).catch((e: unknown) => {
        poppedIn.delete(id);
        log.warn("Failed to close panel window", {error: unwrapError(e)});
      });
    });

    return () => {
      unsubClosed();
      unsubReady();
      unsubPopIn();
    };
  });
</script>

{#if bottomPanelStore.hasVisibleTabs}
  <div
    class="flex flex-col shrink-0 border-t border-border bg-bg"
    style:height={bottomPanelStore.collapsed ? 'auto' : `${bottomPanelStore.height}px`}
  >
    <!-- Tab bar -->
    <div class="flex items-center shrink-0 border-b border-border bg-surface">
      <div class="flex items-center overflow-x-auto flex-1" role="tablist">
        {#each visibleTabs as tab (tab.id)}
          {@const gone = panelClusterGone(tab.ctxName)}
          <div
            data-panel-context={tab.ctxName}
            data-panel-cluster-gone={gone ? "" : undefined}
            title={tabTitle(tab)}
            class="flex items-center gap-1.5 px-2.5 py-1.5 text-xs border-r border-border whitespace-nowrap transition-colors select-none cursor-pointer
              {tab.id === bottomPanelStore.activeTabId ? 'bg-bg font-medium text-fg' : 'hover:bg-surface-hover text-muted'}"
            role="tab"
            tabindex="0"
            aria-selected={tab.id === bottomPanelStore.activeTabId}
            onclick={() => bottomPanelStore.setActive(tab.id)}
            onkeydown={(e) => {
              if (e.target === e.currentTarget && (e.key === 'Enter' || e.key === ' ')) {
                e.preventDefault();
                bottomPanelStore.setActive(tab.id);
              }
            }}
          >
            {#if tab.kind === 'logs'}
              <ScrollText size={13} />
            {:else if tab.kind === 'terminal' || tab.kind === 'terminal-pending'}
              <TerminalSquare size={13} />
            {:else if tab.kind === 'aggregate-logs'}
              <Layers size={13} />
            {:else}
              <FileCode size={13} />
            {/if}
            <span class="truncate max-w-32">{kindLabel[tab.kind]}: {tab.resourceName}</span>
            {#if gone}
              <span class="text-destructive">· <span data-panel-cluster-gone-text>{CLUSTER_GONE_TEXT}</span></span>
            {:else if panelNamesCluster(tab.ctxName)}
              <span class="text-muted truncate max-w-40">· <span data-panel-cluster-label>{panelClusterLabel(tab.ctxName)}</span></span>
            {/if}
            {#if tab.kind !== 'terminal-pending'}
              <button
                type="button"
                onclick={(e) => { e.stopPropagation(); popOutTab(tab.id) }}
                class="p-0.5 rounded hover:bg-border transition-colors"
                aria-label="Pop out to window"
                title="Pop out to window"
              >
                <PanelTopOpen size={11} />
              </button>
            {/if}
            <button
              type="button"
              onclick={(e) => { e.stopPropagation(); closeTab(tab.id) }}
              class="p-0.5 rounded hover:bg-border transition-colors"
              aria-label="Close tab"
            >
              <X size={11} />
            </button>
          </div>
        {/each}
      </div>
      <button
        type="button"
        onclick={() => bottomPanelStore.toggleCollapsed()}
        class="p-1.5 mx-1 rounded hover:bg-surface-hover text-muted hover:text-fg transition-colors shrink-0"
        aria-label={bottomPanelStore.collapsed ? 'Expand panel' : 'Collapse panel'}
      >
        {#if bottomPanelStore.collapsed}
          <ChevronUp size={14} />
        {:else}
          <ChevronDown size={14} />
        {/if}
      </button>
    </div>

    <!-- Content area: stays when collapsed, with its shells and logs -->
    <div class="flex-1 overflow-hidden relative" style:display={bottomPanelStore.collapsed ? 'none' : undefined} bind:this={contentEl}>
      {#each visibleTabs as tab (tab.id)}
        {@const clusterGone = panelClusterGone(tab.ctxName)}
        <div class="absolute inset-0 overflow-hidden" data-panel-tab={tab.id} style:display={tab.id === bottomPanelStore.activeTabId ? 'block' : 'none'}>
          <Part name={PART_NAME[tab.kind]}>
            {#if tab.kind === 'logs' || tab.kind === 'terminal' || tab.kind === 'terminal-pending'}
              <LivePodPanel
                panel={tab.kind === 'logs' ? 'logs' : 'terminal'}
                tabId={tab.id}
                tabKind={tab.kind}
                managedId={tab.managedId}
                obj={tab.obj}
                ctxName={tab.ctxName}
                namespace={tab.namespace}
                name={tab.name}
                initialContainer={tab.container ?? ''}
                {clusterGone}
              />
            {:else if tab.kind === 'aggregate-logs'}
              <AggregateLogsPanel ctxName={tab.ctxName} gvr={tab.gvr} namespace={tab.namespace} name={tab.name} {clusterGone} />
            {:else if tab.kind === 'yaml'}
              <LiveYamlEditor obj={tab.obj} ctxName={tab.ctxName} gvr={tab.gvr} namespace={tab.namespace} name={tab.name} kind={tab.resourceKind} {clusterGone} />
            {/if}
          </Part>
        </div>
      {/each}
    </div>
  </div>
{/if}
