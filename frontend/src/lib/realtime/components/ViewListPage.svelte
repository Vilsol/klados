<script lang="ts">
  import {onDestroy, untrack} from "svelte";
  import {Plus} from "lucide-svelte";
  import {DetailDrawer, confirmDiscardEdits} from "@klados/ui";
  import {GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {GetListMetrics} from "$api/github.com/Vilsol/klados/internal/services/metricsservice.js";
  import type {MetricResult} from "$lib/components/charts/types";
  import {descriptorRegistry} from "$lib/registry/index";
  import {registryLoaded} from "$lib/registry/loaded.svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {createResourceStore as globalCreateStore} from "$lib/stores/createResource.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {sessionStore} from "$lib/stores/session.svelte";
  import type {KubernetesResource} from "$lib/types";
  import type {ControllerRef} from "$lib/utils/relationships";
  import type {RealtimeClient} from "../client";
  import {contextClient, provideClient} from "../index";
  import {detailCellIds} from "../live-detail";
  import {type K8sObject, ObjectStore} from "../object-store.svelte";
  import LiveResourceDetail from "./detail/LiveResourceDetail.svelte";
  import ViewList from "./ViewList.svelte";

  let {params = {}, client = contextClient()}: {params?: Record<string, string>; client?: RealtimeClient} = $props();
  // svelte-ignore state_referenced_locally
  provideClient(client);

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

  interface Selection {
    gvr: string;
    namespace: string;
    name: string;
  }

  const objectStore = untrack(() => new ObjectStore({
    client,
    fallback: async (t) => ((await GetResource(t.context, t.gvr, t.namespace, t.name)) as K8sObject | null) ?? undefined,
  }));
  onDestroy(() => objectStore.close());

  let selected = $state<Selection | null>(null);
  let drawerHost = $state<HTMLDivElement | undefined>();
  const selectedDescriptor = $derived(selected && registryLoaded() ? descriptorRegistry.get(selected.gvr) : descriptor);

  $effect(() => {
    void gvr;
    untrack(() => select(null));
  });

  function select(target: Selection | null) {
    selected = target;
    if (!target) {
      objectStore.close();
      return;
    }
    objectStore.open({
      context: ctxName,
      gvr: target.gvr,
      namespace: target.namespace,
      name: target.name,
      cellIds: detailCellIds(registryLoaded() ? descriptorRegistry.get(target.gvr) : null),
    });
  }

  function choose(target: Selection) {
    const s = selected;
    const same = s && s.gvr === target.gvr && s.namespace === target.namespace && s.name === target.name;
    if (s && !same && !confirmDiscardEdits(drawerHost)) {
      return;
    }
    select(target);
  }

  // A drawer that never found its object closes with a notice instead of waiting forever.
  $effect(() => {
    const phase = objectStore.status.phase;
    if (selected && !objectStore.object && (phase === "missing" || phase === "forbidden" || phase === "failed" || phase === "unsupported")) {
      notificationStore.push(phase === "missing" ? "Resource not found" : objectStore.status.message, "error");
      untrack(() => select(null));
    }
  });

  function openOwnerDrawer(ref: ControllerRef, namespace: string) {
    const ownerGVR = clusterStore.resolveOwnerGVR(ref.apiVersion, ref.kind);
    if (ownerGVR) {
      choose({gvr: ownerGVR, namespace, name: ref.name});
    }
  }

  function openResourceDrawer(g: string, namespace: string, name: string) {
    choose({gvr: g, namespace, name});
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
          {client}
          contextName={ctxName}
          {gvr}
          namespaces={selectedNamespaces}
          clusterScoped={descriptor.clusterScoped ?? false}
          selectedUid={selected?.gvr === gvr ? (objectStore.uid || null) : null}
          onselect={(row) => choose({gvr, namespace: row.namespace, name: row.name})}
          onopenowner={openOwnerDrawer}
          {sparklineGvrs}
          {sparklineData}
          {sparklineColumns}
          onSparklineToggle={(cols) => { sparklineColumns = cols; if (cols.length === 0) sparklineData = {} }}
          {restoreOffset}
          onoffset={(v) => { offset = v }}
        />
      {/key}

      {#if selected && objectStore.object}
        <DetailDrawer
          item={objectStore.object}
          {ctxName}
          gvr={selected.gvr}
          onclose={() => select(null)}
          onFetchResource={async () => objectStore.object ?? null}
        >
          {#snippet children({obj}: {obj: Record<string, KubernetesResource>})}
            {#if selected}
              <LiveResourceDetail
                store={objectStore}
                {obj}
                descriptor={selectedDescriptor ?? descriptor}
                {ctxName}
                gvr={selected.gvr}
                onopenowner={openOwnerDrawer}
                onopenresource={openResourceDrawer}
              />
            {/if}
          {/snippet}
        </DetailDrawer>
      {/if}
    {:else}
      <div class="flex-1 flex items-center justify-center text-sm text-muted">Loading...</div>
    {/if}
  </div>
</div>
