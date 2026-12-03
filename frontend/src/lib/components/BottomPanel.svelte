<script lang="ts">
  import {onMount} from "svelte";
  import {X, ChevronDown, ChevronUp, PanelTopOpen, ScrollText, TerminalSquare, Layers, FileCode} from "lucide-svelte";
  import {Events} from "@wailsio/runtime";
  import {bottomPanelStore, type PanelKind} from "$lib/stores/bottom-panel.svelte";
  import LogsPanel from "./panels/LogsPanel.svelte";
  import TerminalPanel from "./panels/TerminalPanel.svelte";
  import AggregateLogsPanel from "./panels/AggregateLogsPanel.svelte";
  import LivePodPanel from "$lib/realtime/components/detail/LivePodPanel.svelte";
  import LiveYamlEditor from "$lib/realtime/components/detail/LiveYamlEditor.svelte";
  import {experiments} from "$lib/stores/experiments.svelte";
  import {YAMLEditor, confirmDiscardEdits} from "@klados/ui";
  import {UpdateResource, GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {GetSchema} from "$api/github.com/Vilsol/klados/internal/services/schemaservice.js";
  import {OpenPanelWindow, ClosePanelWindow} from "$api/github.com/Vilsol/klados/internal/services/windowservice.js";
  import {notificationStore} from "$lib/stores/notification.svelte.js";
import {shortcutStore} from "$lib/stores/shortcuts.svelte.js";
  import {unwrapError} from "$lib/utils/async.js";
  import {isConflict} from "$lib/transport/errors";
  import {exportText} from "$lib/utils/download.js";
  import {getLogger} from "$lib/logger";

  const log = getLogger("panels");

  const kindLabel: Record<PanelKind, string> = {
    logs: "Logs",
    terminal: "Terminal",
    "terminal-pending": "Terminal",
    "aggregate-logs": "Logs",
    yaml: "YAML",
  };

  const visibleTabs = $derived(bottomPanelStore.visibleTabs);

  // Pop-in closes the panel window ourselves. The desktop shell suppresses
  // panel:closed for that close; the browser fallback can't, so swallow one
  // panel:closed per pop-in rather than tearing down the tab we just restored.
  const poppedIn = new Set<string>();

  let contentEl = $state<HTMLDivElement | undefined>();

  function confirmDiscardTab(id: string): boolean {
    const el = Array.from(contentEl?.children ?? []).find((c) => (c as HTMLElement).dataset.panelTab === id);
    return confirmDiscardEdits(el);
  }

  function closeTab(id: string) {
    if (confirmDiscardTab(id)) {
      bottomPanelStore.closeTab(id);
    }
  }

  function toggleCollapsed() {
    if (bottomPanelStore.collapsed || confirmDiscardEdits(contentEl)) {
      bottomPanelStore.toggleCollapsed();
    }
  }

  async function popOutTab(id: string) {
    const tab = bottomPanelStore.tabs.find((t) => t.id === id);
    if (!tab || !confirmDiscardTab(id)) {
      return;
    }
    const title = `${kindLabel[tab.kind]}: ${tab.resourceName}`;
    // Popping out again arms a real close for this tab.
    poppedIn.delete(id);
    bottomPanelStore.popOut(id);
    await OpenPanelWindow(id, title);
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
          <div
            class="flex items-center gap-1.5 px-2.5 py-1.5 text-xs border-r border-border whitespace-nowrap transition-colors select-none cursor-pointer
              {tab.id === bottomPanelStore.activeTabId ? 'bg-bg font-medium text-fg' : 'hover:bg-surface-hover text-muted'}"
            role="tab"
            tabindex="0"
            aria-selected={tab.id === bottomPanelStore.activeTabId}
            onclick={() => bottomPanelStore.setActive(tab.id)}
            onkeydown={(e) => { if (e.key === 'Enter') { bottomPanelStore.setActive(tab.id); } }}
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
            <button
              type="button"
              onclick={(e) => { e.stopPropagation(); popOutTab(tab.id) }}
              class="p-0.5 rounded hover:bg-border transition-colors"
              aria-label="Pop out to window"
              title="Pop out to window"
            >
              <PanelTopOpen size={11} />
            </button>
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
        onclick={toggleCollapsed}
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

    <!-- Content area -->
    {#if !bottomPanelStore.collapsed}
      <div class="flex-1 overflow-hidden relative" bind:this={contentEl}>
        {#each visibleTabs as tab (tab.id)}
          <div class="absolute inset-0 overflow-hidden" data-panel-tab={tab.id} style:display={tab.id === bottomPanelStore.activeTabId ? 'block' : 'none'}>
            {#if (tab.kind === 'logs' || tab.kind === 'terminal' || tab.kind === 'terminal-pending') && experiments.newListEngine}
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
              />
            {:else if tab.kind === 'logs'}
              <LogsPanel obj={tab.obj} ctxName={tab.ctxName} namespace={tab.namespace} name={tab.name} initialContainer={tab.container ?? ''} />
            {:else if tab.kind === 'terminal' || tab.kind === 'terminal-pending'}
              <TerminalPanel
                tabId={tab.id}
                tabKind={tab.kind}
                managedId={tab.managedId}
                obj={tab.obj}
                ctxName={tab.ctxName}
                namespace={tab.namespace}
                name={tab.name}
              />
            {:else if tab.kind === 'aggregate-logs'}
              <AggregateLogsPanel obj={tab.obj} ctxName={tab.ctxName} namespace={tab.namespace} name={tab.name} />
            {:else if tab.kind === 'yaml' && experiments.newListEngine}
              <LiveYamlEditor obj={tab.obj} ctxName={tab.ctxName} gvr={tab.gvr} namespace={tab.namespace} name={tab.name} kind={tab.resourceKind} />
            {:else if tab.kind === 'yaml'}
              <YAMLEditor
                obj={tab.obj}
                ctxName={tab.ctxName}
                gvr={tab.gvr}
                namespace={tab.namespace}
                name={tab.name}
                kind={tab.resourceKind}
                onSave={(ctx: string, g: string, ns: string, parsed: Record<string, unknown>, base: Record<string, unknown>) => UpdateResource(ctx, g, ns, parsed, base)}
                onGetResource={(ctx: string, g: string, ns: string, n: string) => GetResource(ctx, g, ns, n)}
                isConflict={isConflict}
                onGetSchema={(ctx: string, g: string, k: string) => GetSchema(ctx, g, k)}
                onSetEditorMode={(mode: string) => shortcutStore.setMode(mode as 'normal' | 'editor')}
                onExport={exportText}
                onNotify={(msg: string, type: 'info' | 'success' | 'error') => {
                  if (type === 'success') { notificationStore.success(msg); }
                  else if (type === 'error') { notificationStore.error(unwrapError(msg)); }
                  else { notificationStore.push(msg, type); }
                }}
              />
            {/if}
          </div>
        {/each}
      </div>
    {/if}
  </div>
{/if}
