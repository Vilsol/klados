<script lang="ts">
  import {onDestroy, onMount, untrack} from "svelte";
  import {Plus} from "lucide-svelte";
  import {DetailDrawer, confirmDiscardEdits} from "@klados/ui";
  import {GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {GetListMetrics} from "$api/github.com/Vilsol/klados/internal/services/metricsservice.js";
  import type {MetricResult} from "$lib/components/charts/types";
  import {descriptorRegistry} from "$lib/registry/index";
  import {registryLoaded} from "$lib/registry/loaded.svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import Part from "$lib/components/Part.svelte";
  import PluginBanners from "$lib/plugins/PluginBanners.svelte";
  import {Pointing} from "$lib/plugins/pointing.svelte";
  import ColumnsOfPlugin from "$lib/plugins/ColumnsOfPlugin.svelte";
  import {renderer} from "$lib/plugins/panels/renderer.svelte";
  import {createResourceStore as globalCreateStore} from "$lib/stores/createResource.svelte";
  import {inSelected, Rights} from "$lib/stores/rights.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import type {ControllerRef} from "$lib/utils/relationships";
  import type {RealtimeClient} from "../client";
  import {contextClient, provideClient} from "../index";
  import {DetailDiag, type DetailEnd, type DetailFrom} from "../diag";
  import {detailCellIds} from "../live-detail";
  import {fidelityName, type K8sObject, ObjectStore} from "../object-store.svelte";
  import {linkPreview, type RowPreview} from "../row-preview";
  import LiveDetailPreview from "./detail/LiveDetailPreview.svelte";
  import LiveResourceDetail from "./detail/LiveResourceDetail.svelte";
  import ViewList from "./ViewList.svelte";

  let {params = {}, client = contextClient()}: {params?: Record<string, string>; client?: RealtimeClient} = $props();
  // svelte-ignore state_referenced_locally
  provideClient(client);

  const ctxName = $derived(params.ctx ?? "");
  const gvr = $derived(params.gvr ?? "");
  const selectedNamespaces = $derived(clusterStore.getSelectedNamespaces(ctxName));
  const rights = new Rights(() => (descriptor && !descriptor.isVirtual ? {context: ctxName, gvr, objects: inSelected(ctxName), actions: ["create"]} : null));
  const descriptor = $derived(registryLoaded() ? descriptorRegistry.get(gvr) : null);

  $effect(() => {
    if (ctxName) {
      clusterStore.setActiveContext(ctxName);
    }
  });

  // The Overview of an object is a template: a click on a row does not wait for the chunk.
  onMount(() => void renderer.use());

  interface Selection {
    gvr: string;
    namespace: string;
    name: string;
    preview: RowPreview;
    diag: DetailDiag | undefined;
  }

  const objectStore = untrack(() => new ObjectStore({
    client,
    fallback: (t) => GetResource(t.context, t.gvr, t.namespace, t.name),
  }));
  onDestroy(() => {
    selected?.diag?.end("destroyed");
    objectStore.close();
  });

  let selected = $state.raw<Selection | null>(null);
  let drawerHost = $state<HTMLDivElement | undefined>();
  let drawerWidth = $state(0);
  const pointing = new Pointing();
  // The tab that the user chose in the drawer, by kind: the next object of it opens there, too.
  let tabs = $state<Record<string, string>>({});
  const selectedDescriptor = $derived(selected && registryLoaded() ? descriptorRegistry.get(selected.gvr) : descriptor);

  // The watched object, only while it is the selected one: a late state of an earlier selection never shows.
  const shown = $derived.by(() => {
    const s = selected;
    const o = objectStore.object;
    const t = objectStore.target;
    if (!s || !o || !t || t.context !== ctxName || t.gvr !== s.gvr || t.namespace !== s.namespace || t.name !== s.name) {
      return undefined;
    }
    if ((o.metadata?.name ?? "") !== s.name || (o.metadata?.namespace ?? "") !== s.namespace) {
      return undefined;
    }
    const kind = selectedDescriptor?.kind;
    return kind && o.kind && o.kind !== kind ? undefined : o;
  });

  // Until the object arrives the drawer header reads from what the row knew, so it does not change on arrival.
  const placeholder = $derived.by((): K8sObject | undefined => {
    const s = selected;
    if (!s) {
      return undefined;
    }
    const d = selectedDescriptor;
    const metadata = {name: s.name, namespace: s.namespace, uid: s.preview.uid};
    if (!d?.version) {
      return {kind: d?.kind ?? "", metadata};
    }
    return {apiVersion: d.group ? `${d.group}/${d.version}` : d.version, kind: d.kind ?? "", metadata};
  });

  $effect(() => {
    void gvr;
    untrack(() => select(null, "destroyed"));
  });

  function select(target: Selection | null, reason: DetailEnd = "closed") {
    if (selected && selected !== target) {
      selected.diag?.end(reason);
    }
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

  function choose(g: string, preview: RowPreview, from: DetailFrom) {
    const s = selected;
    const {namespace, name} = preview;
    if (s && s.gvr === g && s.namespace === namespace && s.name === name) {
      select(s);
      return;
    }
    if (s && !confirmDiscardEdits(drawerHost)) {
      return;
    }
    const context = ctxName;
    const diag = client.debugLog ? new DetailDiag(() => ({session: client.sessionId, context, gvr: g, namespace, name}), from) : undefined;
    select({gvr: g, namespace, name, preview, diag}, "replaced");
  }

  // First paint of the drawer after the click.
  $effect(() => {
    const d = selected?.diag;
    if (!d) {
      return;
    }
    const id = requestAnimationFrame(() => d.shown(!shown));
    return () => cancelAnimationFrame(id);
  });

  // First paint of the selected object.
  $effect(() => {
    const d = selected?.diag;
    if (!d || !shown) {
      return;
    }
    const id = requestAnimationFrame(() => d.complete(fidelityName(objectStore.fidelity), objectStore.redactedFields, objectStore.status.phase));
    return () => cancelAnimationFrame(id);
  });

  // A drawer that never found its object closes with a notice instead of waiting forever.
  $effect(() => {
    const phase = objectStore.status.phase;
    if (selected && !objectStore.object && (phase === "missing" || phase === "forbidden" || phase === "failed" || phase === "unsupported")) {
      notificationStore.push(phase === "missing" ? "Resource not found" : objectStore.status.message, "error");
      untrack(() => select(null, phase === "missing" ? "missing" : "failed"));
    }
  });

  function openOwnerDrawer(ref: ControllerRef, namespace: string) {
    const ownerGVR = clusterStore.resolveOwnerGVR(ref.apiVersion, ref.kind);
    if (ownerGVR) {
      choose(ownerGVR, linkPreview(namespace, ref.name), "link");
    }
  }

  function openResourceDrawer(g: string, namespace: string, name: string) {
    choose(g, linkPreview(namespace, name), "link");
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

<div class="flex flex-col h-full" data-list-engine="realtime">
  <div class="shrink-0 px-4 py-3 border-b border-border flex items-center gap-2">
    <h1 class="text-sm font-semibold">{gvr.split('.').at(-1) ?? gvr}</h1>
    {#if !descriptor?.clusterScoped}
      {#if selectedNamespaces.length === 1}
        <span class="text-xs text-muted border border-border rounded px-1.5 py-0.5">{selectedNamespaces[0]}</span>
      {:else if selectedNamespaces.length > 1}
        <span class="text-xs text-muted border border-border rounded px-1.5 py-0.5">{selectedNamespaces.length} namespaces</span>
      {/if}
    {/if}
    <div class="flex-1"></div>
    {#if !descriptor?.isVirtual}
      <button
        type="button"
        onclick={() => globalCreateStore.openDialog({context: ctxName, gvr})}
        class="flex items-center gap-1 text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors disabled:opacity-40 disabled:cursor-not-allowed"
        disabled={!!rights.why("create")}
        title={rights.why("create") ?? "Create resource"}
      >
        <Plus size={12} />
        Create
      </button>
    {/if}
  </div>

  <Part name="what plugins say of the list" line of={gvr}><PluginBanners context={ctxName} {gvr} aimed={pointing.aimed} /></Part>
  {#if descriptor}<ColumnsOfPlugin {descriptor} />{/if}
  <div class="flex-1 overflow-hidden relative" bind:this={drawerHost} {@attach pointing.over}>
    {#if descriptor}
      <!-- The list ends where the drawer begins, so that its columns can use what room there is. -->
      <div class="h-full min-w-md" style:width={selected && drawerWidth ? `calc(100% - ${drawerWidth}px)` : undefined}>
        <Part name="the list" of={`${ctxName}/${gvr}`}>
          {#key `${ctxName}/${gvr}`}
            <ViewList
              {client}
              contextName={ctxName}
              {gvr}
              namespaces={selectedNamespaces}
              clusterScoped={descriptor.clusterScoped ?? false}
              selectedUid={selected?.gvr === gvr ? (objectStore.uid || null) : null}
              onselect={(_row, _fetchObject, preview) => choose(gvr, preview, "row")}
              onopenowner={openOwnerDrawer}
              onopenresource={openResourceDrawer}
              {sparklineGvrs}
              {sparklineData}
              {sparklineColumns}
              onSparklineToggle={(cols) => { sparklineColumns = cols; if (cols.length === 0) sparklineData = {} }}
            />
          {/key}
        </Part>
      </div>

      {#if selected && placeholder}
        <DetailDrawer
          item={shown ?? placeholder}
          {ctxName}
          gvr={selected.gvr}
          onwidth={(px) => { drawerWidth = px }}
          onclose={() => select(null)}
          onFetchResource={async () => shown ?? null}
        >
          {#snippet children()}
            <Part name="the object" of={JSON.stringify([selected?.gvr, selected?.namespace, selected?.name])}>
              {#if selected && shown}
                <LiveResourceDetail
                  store={objectStore}
                  obj={shown}
                  descriptor={selectedDescriptor ?? descriptor}
                  {ctxName}
                  gvr={selected.gvr}
                  onopenresource={openResourceDrawer}
                  preview={selected.preview}
                  bind:tab={() => tabs[selected?.gvr ?? ""], (tab) => { if (selected) tabs[selected.gvr] = tab ?? "" }}
                />
              {:else if selected}
                <LiveDetailPreview kind={selectedDescriptor?.kind ?? ""} preview={selected.preview} elsewhere={(tabs[selected.gvr] ?? "overview") !== "overview"} />
              {/if}
            </Part>
          {/snippet}
        </DetailDrawer>
      {/if}
    {:else}
      <div class="flex-1 flex items-center justify-center text-sm text-muted">Loading...</div>
    {/if}
  </div>
</div>
