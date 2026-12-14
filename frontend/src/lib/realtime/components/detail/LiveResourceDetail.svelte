<script lang="ts">
  import ResourceDetail from "$lib/components/ResourceDetail.svelte";
  import type {DescriptorDef} from "$lib/registry/index";
  import type {KubernetesResource} from "$lib/types";
  import type {ControllerRef} from "$lib/utils/relationships";
  import {createLiveDetail, setLiveDetail} from "../../live-detail";
  import type {ObjectStore} from "../../object-store.svelte";

  let {
    store,
    obj,
    descriptor,
    ctxName,
    gvr,
    onopenowner,
    onopenresource,
  }: {
    store: ObjectStore;
    obj: Record<string, KubernetesResource>;
    descriptor: DescriptorDef;
    ctxName: string;
    gvr: string;
    onopenowner?: (ref: ControllerRef, namespace: string) => void;
    onopenresource?: (gvr: string, namespace: string, name: string) => void;
  } = $props();

  // svelte-ignore state_referenced_locally
  setLiveDetail(createLiveDetail(store, () => ({context: ctxName, gvr})));
</script>

<div class="flex flex-col h-full overflow-hidden" data-live-detail>
  {#if store.status.phase !== "live" && store.status.phase !== "deleted" && store.status.message}
    <div role="status" class="shrink-0 px-4 py-1.5 text-xs border-b border-border text-muted">{store.status.message}</div>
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
      {onopenowner}
      {onopenresource}
    />
  </div>
</div>
