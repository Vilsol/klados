<script lang="ts">
  import {onDestroy} from "svelte";
  import {untrack} from "svelte";
  import ResourceList from "$lib/components/ResourceList.svelte";
  import ResourceDetail from "$lib/components/ResourceDetail.svelte";
  import {DetailDrawer, confirmDiscardEdits} from "@klados/ui";
  import {GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {GetListMetrics} from "$api/github.com/Vilsol/klados/internal/services/metricsservice.js";
  import {createResourceStore} from "$lib/stores/resource.svelte";
  import {createResourceStore as globalCreateStore} from "$lib/stores/createResource.svelte";
  import {descriptorRegistry} from "$lib/registry/index";
  import {registryLoaded} from "$lib/registry/loaded.svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {sessionStore} from "$lib/stores/session.svelte";
  import {columnStore} from "$lib/stores/columns.svelte";
  import {Plus} from "lucide-svelte";
  import type {MetricResult} from "$lib/components/charts/types";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import type {ControllerRef} from "$lib/utils/relationships";
  import type {KubernetesResource} from "$lib/types";
  import {selectionStore} from "$lib/stores/selection.svelte";

  let {params = {}}: {params?: Record<string, string>} = $props();

  const ctxName = $derived(params.ctx ?? "");
  const gvr = $derived(params.gvr ?? "");
  const selectedNamespaces = $derived(clusterStore.getSelectedNamespaces(ctxName));
  const descriptor = $derived(registryLoaded() ? descriptorRegistry.get(gvr) : null);
  let selectedGVR = $state("");
  const selectedDescriptor = $derived(selectedGVR && registryLoaded() ? descriptorRegistry.get(selectedGVR) : descriptor);
  const rawWatchNamespace = $derived(selectedNamespaces.length === 1 ? selectedNamespaces[0] : "");
  const watchNamespace = $derived(descriptor?.clusterScoped ? "" : rawWatchNamespace);

  // Keep activeContext in sync with the current tab's context for the header
  $effect(() => {
    if (ctxName) {
      clusterStore.setActiveContext(ctxName);
    }
  });

  // Initialize column store whenever GVR changes
  $effect(() => {
    if (gvr) {
      columnStore.loadForGVR(gvr);
    }
  });

  // Set GVR on selection store (auto-clears on GVR change)
  $effect(() => {
    if (gvr) {
      selectionStore.setGVR(gvr);
    }
  });

  // Clear selection on namespace change
  $effect(() => {
    void selectedNamespaces;
    selectionStore.deselectAll();
  });

  let listScrollContainer = $state<HTMLDivElement | undefined>();

  // Restore scroll position after items load
  $effect(() => {
    if (!listScrollContainer || store.loading) {
      return;
    }
    const tab = sessionStore.tabs[sessionStore.activeTabIndex];
    const saved = tab?.scrollPosition;
    if (saved) {
      requestAnimationFrame(() => {
        if (listScrollContainer) {
          listScrollContainer.scrollTop = saved;
        }
      });
    }
  });

  onDestroy(() => {
    if (listScrollContainer) {
      sessionStore.saveScrollPosition(sessionStore.activeTabIndex, listScrollContainer.scrollTop);
    }
  });

  const store = createResourceStore();

  $effect(() => {
    if (ctxName && gvr && descriptor) {
      store.start(ctxName, gvr, watchNamespace);
    }
    return () => store.stop();
  });

  // Close drawer when GVR changes
  $effect(() => {
    void gvr;
    select(null, gvr);
  });

  interface K8sObject {
    metadata?: {name?: string; namespace?: string; uid?: string; [k: string]: unknown};
    [k: string]: unknown;
  }

  let selectedItem = $state<K8sObject | null>(null);
  let selectedDeleted = $state(false);

  function select(item: K8sObject | null, g: string) {
    selectedItem = item;
    selectedGVR = g;
    selectedDeleted = false;
  }

  let drawerHost = $state<HTMLDivElement | undefined>();

  function choose(item: K8sObject, g: string) {
    if (selectedItem && selectedItem.metadata?.uid !== item.metadata?.uid && !confirmDiscardEdits(drawerHost)) {
      return;
    }
    select(item, g);
  }
  const selectedName = $derived<string | null>(
    selectedItem ? `${selectedItem.metadata?.name ?? ""}/${selectedItem.metadata?.namespace ?? ""}` : null,
  );

  // Keep selected item in sync with live watch updates. The list store only
  // holds the page's GVR, so drawers opened on other kinds are left alone.
  $effect(() => {
    const uid = selectedItem?.metadata?.uid;
    if (!selectedItem || !uid || selectedGVR !== gvr || store.loading || store.error) {
      return;
    }
    const fresh = store.items.find((i) => (i.metadata as K8sObject["metadata"])?.uid === uid);
    if (fresh) {
      selectedItem = fresh;
      selectedDeleted = false;
    } else if (!watchNamespace || selectedItem.metadata?.namespace === watchNamespace) {
      selectedDeleted = true;
    }
  });

  const sparklineGvrs = ["core.v1.pods", "core.v1.nodes"];
  let sparklineColumns = $state<string[]>([]);
  let sparklineData = $state<Record<string, MetricResult[]>>({});

  // Reset sparkline columns when GVR changes
  $effect(() => {
    void gvr;
    sparklineColumns = [];
    sparklineData = {};
  });

  // Sparkline polling
  $effect(() => {
    const enabled = sparklineColumns.length > 0;
    const ctx = ctxName;
    const g = gvr;
    const ns = watchNamespace;
    if (!(enabled && ctx && g && sparklineGvrs.includes(g))) {
      return;
    }

    async function poll() {
      try {
        const result = await GetListMetrics(ctx, g, ns);
        untrack(() => {
          const data: Record<string, MetricResult[]> = {};
          if (result) {
            for (const [k, v] of Object.entries(result)) {
              if (v) {
                data[k] = v as MetricResult[];
              }
            }
          }
          sparklineData = data;
        });
      } catch {
        untrack(() => {
          sparklineData = {};
        });
      }
    }

    poll();
    const id = setInterval(poll, 15_000);
    return () => clearInterval(id);
  });

  async function openResourceDrawer(g: string, namespace: string, name: string) {
    try {
      const item = await GetResource(ctxName, g, namespace, name);
      if (item) {
        choose(item as K8sObject, g);
      }
    } catch {
      notificationStore.push("Resource not found", "error");
    }
  }

  async function openOwnerDrawer(ref: ControllerRef, namespace: string) {
    const ownerGVR = clusterStore.resolveOwnerGVR(ref.apiVersion, ref.kind);
    if (!ownerGVR) {
      return;
    }
    try {
      const owner = await GetResource(ctxName, ownerGVR, namespace, ref.name);
      if (owner) {
        choose(owner as K8sObject, ownerGVR);
      }
    } catch {
      notificationStore.push("Owner resource not found", "error");
    }
  }

  async function refresh() {
    if (ctxName && gvr) {
      await store.start(ctxName, gvr, watchNamespace);
    }
  }
</script>

<div class="flex flex-col h-full" data-list-engine="classic">
  <div class="shrink-0 px-4 py-3 border-b border-border flex items-center gap-2">
    <h1 class="text-sm font-semibold">{gvr.split('.').at(-1) ?? gvr}</h1>
    {#if store.lastLoadMs != null}
      <span class="text-xs text-muted" title="API response time">{store.lastLoadMs}ms</span>
    {/if}
    {#if !descriptor?.clusterScoped}
      {#if selectedNamespaces.length === 1}
        <span class="text-xs text-muted border border-border rounded px-1.5 py-0.5">{selectedNamespaces[0]}</span>
      {:else if selectedNamespaces.length > 1}
        <span class="text-xs text-muted border border-border rounded px-1.5 py-0.5">{selectedNamespaces.length} namespaces</span>
      {/if}
    {/if}
    <div class="flex-1"></div>
    <button
      type="button"
      onclick={() => globalCreateStore.openDialog({ gvr, onsuccess: refresh })}
      class="flex items-center gap-1 text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors"
      title="Create resource"
    >
      <Plus size={12} />
      Create
    </button>
  </div>

  <div class="flex-1 overflow-hidden relative" bind:this={drawerHost}>
    {#if descriptor}
      <ResourceList
        items={store.items}
        contextName={ctxName}
        {gvr}
        {selectedNamespaces}
        loading={store.loading}
        error={store.error}
        {selectedName}
        bind:scrollContainer={listScrollContainer}
        onrefresh={refresh}
        onselect={(item) => choose(item, gvr)}
        onopenowner={openOwnerDrawer}
        {sparklineGvrs}
        {sparklineData}
        {sparklineColumns}
        onSparklineToggle={(cols) => sparklineColumns = cols}
      />

      {#if selectedItem}
        <DetailDrawer
          item={selectedItem}
          {ctxName}
          gvr={selectedGVR}
          onclose={() => select(null, gvr)}
          onFetchResource={async (ctx: string, g: string, ns: string, n: string) => {
            try { return await GetResource(ctx, g, ns, n) } catch { return null }
          }}
        >
          {#snippet children({ obj, onrefresh, onupdate }: {
            obj: Record<string, KubernetesResource>;
            onrefresh: () => void;
            onupdate: (updated: Record<string, KubernetesResource>) => void;
          })}
            <ResourceDetail
              {obj}
              {onupdate}
              deleted={selectedDeleted}
              descriptor={selectedDescriptor ?? descriptor}
              {ctxName}
              gvr={selectedGVR}
              namespace={obj.metadata?.namespace ?? ''}
              name={obj.metadata?.name ?? ''}
              {onrefresh}
              onopenowner={openOwnerDrawer}
              onopenresource={openResourceDrawer}
            />
          {/snippet}
        </DetailDrawer>
      {/if}
    {:else}
      <div class="flex-1 flex items-center justify-center text-sm text-muted">Loading...</div>
    {/if}
  </div>
</div>
