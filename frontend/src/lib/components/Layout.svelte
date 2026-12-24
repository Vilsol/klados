<script lang="ts">
  import Header from "./Header.svelte";
  import Sidebar from "./Sidebar.svelte";
  import ConnectionProblemBar from "./ConnectionProblemBar.svelte";
  import TLSNoticeBar from "./TLSNoticeBar.svelte";
  import {TabBar} from "@klados/ui";
  import type {Snippet} from "svelte";
  import {slotRegistry} from "$lib/plugins/slots.svelte.js";
  import PluginWidgets from "$lib/plugins/PluginWidgets.svelte";
  import BottomPanel from "./BottomPanel.svelte";
  import BottomPanelResizeHandle from "./BottomPanelResizeHandle.svelte";
  import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";

  let {children}: {children: Snippet} = $props();
</script>

<a
  href="#main-content"
  class="sr-only focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:z-50 focus:px-3 focus:py-1.5 focus:bg-bg focus:border focus:border-border focus:rounded focus:text-sm"
>
  Skip to main content
</a>
<div class="flex flex-col h-full" data-contexts-settled={clusterStore.settled} data-contexts-loading={clusterStore.loading}>
  <Header />
  <TLSNoticeBar />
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
  {#if slotRegistry.getStatusBarWidgets().length > 0 || (clusterStore.activeContext && slotRegistry.getTemplates("statusBar").length > 0)}
    <footer class="border-t border-border bg-surface flex items-center px-3 shrink-0" aria-label="From plugins" data-plugin-status-bar>
      <PluginWidgets slot="statusBar" />
    </footer>
  {/if}
</div>
