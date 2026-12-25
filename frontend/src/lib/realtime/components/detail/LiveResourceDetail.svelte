<script lang="ts">
  import ResourceDetail from "$lib/components/ResourceDetail.svelte";
  import type {DescriptorDef} from "$lib/registry/index";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import type {KubernetesResource} from "$lib/types";
  import {outage} from "$lib/utils/connection";
  import {createLiveDetail, setLiveDetail} from "../../live-detail";
  import type {ObjectStore} from "../../object-store.svelte";
  import type {RowPreview} from "../../row-preview";
  import RowFields from "./RowFields.svelte";

  let {
    store,
    obj,
    descriptor,
    ctxName,
    gvr,
    onopenresource,
    preview,
    tab = $bindable(),
  }: {
    store: ObjectStore;
    obj: Record<string, KubernetesResource>;
    descriptor: DescriptorDef;
    ctxName: string;
    gvr: string;
    onopenresource?: (gvr: string, namespace: string, name: string) => void;
    /** What a row knew of the object, for as long as its Overview is on its way. */
    preview?: RowPreview;
    /** The tab that the user chose. */
    tab?: string;
  } = $props();

  const {phase, message} = $derived(store.status);
  const notice = $derived(outage(clusterStore.connectionStatus[ctxName], phase, "state")?.message ?? (phase === "live" || phase === "deleted" ? "" : message));

  // svelte-ignore state_referenced_locally
  setLiveDetail(createLiveDetail(store, () => ({context: ctxName, gvr})));
</script>

{#snippet row()}{#if preview}<RowFields kind={descriptor.kind ?? ""} {preview} />{/if}{/snippet}

<div class="flex flex-col h-full overflow-hidden" data-live-detail>
  {#if notice}
    <div role="status" class="shrink-0 px-4 py-1.5 text-xs border-b border-border text-muted">{notice}</div>
  {/if}
  <div class="flex-1 overflow-hidden {store.status.stale && !store.deleted ? 'opacity-70' : ''}">
    <ResourceDetail
      {obj}
      {descriptor}
      {ctxName}
      {gvr}
      namespace={obj.metadata?.namespace ?? ''}
      name={obj.metadata?.name ?? ''}
      deleted={store.deleted}
      {onopenresource}
      waiting={preview && row}
      bind:tab
    />
  </div>
</div>
