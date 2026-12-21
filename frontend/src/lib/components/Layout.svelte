<script lang="ts">
  import Header from "./Header.svelte";
  import Sidebar from "./Sidebar.svelte";
  import ConnectionProblemBar from "./ConnectionProblemBar.svelte";
  import {TabBar} from "@klados/ui";
  import type {Snippet} from "svelte";
  import {slotRegistry} from "$lib/plugins/slots.svelte.js";
  import {loadPluginComponent} from "$lib/plugins/loader.js";
  import {streamingStore} from "$lib/stores/streaming.svelte.js";
  import BottomPanel from "./BottomPanel.svelte";
  import BottomPanelResizeHandle from "./BottomPanelResizeHandle.svelte";
  import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";

  let {children}: {children: Snippet} = $props();

  const basePluginURL = $derived(streamingStore.config ? streamingStore.pluginsBaseUrl() : null);
</script>

<a
  href="#main-content"
  class="sr-only focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:z-50 focus:px-3 focus:py-1.5 focus:bg-bg focus:border focus:border-border focus:rounded focus:text-sm"
>
  Skip to main content
</a>
<div class="flex flex-col h-full" data-contexts-settled={clusterStore.settled} data-contexts-loading={clusterStore.loading}>
  <Header />
  <ConnectionProblemBar />
  <div class="flex flex-1 overflow-hidden relative">
    <Sidebar />
    <div class="flex flex-col flex-1 overflow-hidden">
      <main id="main-content" class="flex flex-col flex-1 overflow-hidden min-h-[100px]" tabindex="-1">
        <TabBar />
        <div class="flex-1 overflow-hidden">{@render children()}</div>
      </main>
      {#if bottomPanelStore.hasVisibleTabs && !bottomPanelStore.collapsed}
        <BottomPanelResizeHandle />
      {/if}
      <BottomPanel />
    </div>
  </div>
  {#if basePluginURL && slotRegistry.getStatusBarWidgets().length > 0}
    <div class="border-t border-border bg-surface flex items-center gap-2 px-3 py-1">
      {#each slotRegistry.getStatusBarWidgets() as widget (widget.id)}
        {#await loadPluginComponent(widget.pluginName, widget.component, basePluginURL) then Cmp}
          {#if Cmp}
            <Cmp />
          {/if}
        {/await}
      {/each}
    </div>
  {/if}
</div>
