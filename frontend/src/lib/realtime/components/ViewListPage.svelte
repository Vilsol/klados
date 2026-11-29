<script lang="ts">
  import {onDestroy, untrack} from "svelte";
  import {Plus} from "lucide-svelte";
  import {DetailDrawer, confirmDiscardEdits} from "@klados/ui";
  import {GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {GetListMetrics} from "$api/github.com/Vilsol/klados/internal/services/metricsservice.js";
  import ResourceDetail from "$lib/components/ResourceDetail.svelte";
  import type {MetricResult} from "$lib/components/charts/types";
  import {descriptorRegistry} from "$lib/registry/index";
  import {registryLoaded} from "$lib/registry/loaded.svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {createResourceStore as globalCreateStore} from "$lib/stores/createResource.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {sessionStore} from "$lib/stores/session.svelte";
  import type {KubernetesResource} from "$lib/types";
  import type {ControllerRef} from "$lib/utils/relationships";
  import ViewList from "./ViewList.svelte";

  let {params = {}}: {params?: Record<string, string>} = $props();

  interface K8sObject {
    metadata?: {name?: string; namespace?: string; uid?: string; [k: string]: unknown};
    [k: string]: unknown;
  }

  const ctxName = $derived(params.ctx ?? "");
  const gvr = $derived(params.gvr ?? "");
  const selectedNamespaces = $derived(clusterStore.getSelectedNamespaces(ctxName));
  const descriptor = $derived(registryLoaded() ? descriptorRegistry.get(gvr) : null);

  $effect(() => {
    if (ctxName) {
      clusterStore.setActiveContext(ctxName);
    }
  });

  const tabIndex = sessionStore.activeTabIndex;
  const restoreOffset = untrack(() => sessionStore.tabs[tabIndex]?.scrollPosition ?? 0);
  let offset = 0;
  onDestroy(() => sessionStore.saveScrollPosition(tabIndex, offset));

  let selectedItem = $state<K8sObject | null>(null);
  let selectedGVR = $state("");
  let drawerHost = $state<HTMLDivElement | undefined>();
  const selectedDescriptor = $derived(selectedGVR && registryLoaded() ? descriptorRegistry.get(selectedGVR) : descriptor);

  $effect(() => {
    void gvr;
    untrack(() => select(null, gvr));
  });

  function select(item: K8sObject | null, g: string) {
    selectedItem = item;
    selectedGVR = g;
  }

  function choose(item: K8sObject, g: string) {
    if (selectedItem && selectedItem.metadata?.uid !== item.metadata?.uid && !confirmDiscardEdits(drawerHost)) {
      return;
    }
    select(item, g);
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

  const sparklineGvrs = ["core.v1.pods", "core.v1.nodes"];
  let sparklineColumns = $state<string[]>([]);
  let sparklineData = $state<Record<string, MetricResult[]>>({});
  const watchNamespace = $derived(descriptor?.clusterScoped || selectedNamespaces.length !== 1 ? "" : selectedNamespaces[0]);

  $effect(() => {
    const ctx = ctxName;
    const g = gvr;
    const ns = watchNamespace;
    if (!(sparklineColumns.length > 0 && ctx && g && sparklineGvrs.includes(g))) {
      return;
    }
    async function poll() {
      try {
        const result = await GetListMetrics(ctx, g, ns);
        const data: Record<string, MetricResult[]> = {};
        for (const [k, v] of Object.entries(result ?? {})) {
          if (v) {
            data[k] = v as MetricResult[];
          }
        }
        sparklineData = data;
      } catch {
        sparklineData = {};
      }
    }
    void poll();
    const id = setInterval(poll, 15_000);
    return () => clearInterval(id);
  });
</script>

<div class="flex flex-col h-full">
  <div class="shrink-0 px-4 py-3 border-b border-border flex items-center gap-2">
    <h1 class="text-sm font-semibold">{gvr.split('.').at(-1) ?? gvr}</h1>
    {#if !descriptor?.clusterScoped}
      {#if selectedNamespaces.length === 1}
        <span class="text-xs text-muted border border-border rounded px-1.5 py-0.5">{selectedNamespaces[0]}</span>
      {:else if selectedNamespaces.length > 1}
        <span class="text-xs text-muted border border-border rounded px-1.5 py-0.5">{selectedNamespaces.length} namespaces</span>
      {/if}
    {/if}
    <span class="text-xs text-muted border border-dashed border-border rounded px-1.5 py-0.5" title="Settings → General → New list engine">new list engine</span>
    <div class="flex-1"></div>
    <button
      type="button"
      onclick={() => globalCreateStore.openDialog({gvr})}
      class="flex items-center gap-1 text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors"
      title="Create resource"
    >
      <Plus size={12} />
      Create
    </button>
  </div>

  <div class="flex-1 overflow-hidden relative" bind:this={drawerHost}>
    {#if descriptor}
      {#key `${ctxName}/${gvr}`}
        <ViewList
          contextName={ctxName}
          {gvr}
          namespaces={selectedNamespaces}
          clusterScoped={descriptor.clusterScoped ?? false}
          selectedUid={selectedGVR === gvr ? (selectedItem?.metadata?.uid ?? null) : null}
          onselect={async (_row, fetchObject) => { const obj = await fetchObject(); if (obj) choose(obj, gvr) }}
          onopenowner={openOwnerDrawer}
          {sparklineGvrs}
          {sparklineData}
          {sparklineColumns}
          onSparklineToggle={(cols) => { sparklineColumns = cols; if (cols.length === 0) sparklineData = {} }}
          {restoreOffset}
          onoffset={(v) => { offset = v }}
        />
      {/key}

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
          {#snippet children({obj, onrefresh, onupdate}: {
            obj: Record<string, KubernetesResource>;
            onrefresh: () => void;
            onupdate: (updated: Record<string, KubernetesResource>) => void;
          })}
            <ResourceDetail
              {obj}
              {onupdate}
              deleted={false}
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
