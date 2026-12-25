<script lang="ts">
  import {onDestroy, untrack} from "svelte";
  import {push} from "svelte-spa-router";
  import {paths} from "$lib/paths";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import type {RealtimeClient} from "../../client";
  import {contextClient} from "../../index";
  import type {Row} from "../../../../gen/klados/v1/realtime_pb";
  import type {K8sObject} from "../../object-store.svelte";
  import {handOffPreview, previewKey} from "../../row-preview";
  import {ViewObjects} from "../../view-objects.svelte";
  import ViewStatusChip from "../ViewStatusChip.svelte";
  import {childKinds, ownedBy} from "./related";

  let {
    contextName,
    obj,
    onopenresource,
    client = contextClient(),
    gvr,
    level = 3,
  }: {
    contextName: string;
    obj: K8sObject;
    onopenresource?: (gvr: string, namespace: string, name: string) => void;
    client?: RealtimeClient;
    /** The object's kind; else discovery of the active cluster tells. */
    gvr?: string;
    /** Of its headings. */
    level?: number;
  } = $props();

  const uid = $derived(obj.metadata?.uid ?? "");
  const namespace = $derived(obj.metadata?.namespace ?? "");
  const ownerGvr = $derived(
    gvr ? gvr : typeof obj.apiVersion === "string" && typeof obj.kind === "string" ? (clusterStore.resolveOwnerGVR(obj.apiVersion, obj.kind) ?? "") : "",
  );
  const kinds = $derived(childKinds(ownerGvr));

  let groups = $state.raw<{gvr: string; store: ViewObjects}[]>([]);

  function closeAll() {
    for (const g of groups) {
      g.store.close();
    }
    groups = [];
  }

  $effect(() => {
    const ctx = contextName;
    const owner = uid;
    const ns = namespace;
    const wanted = kinds;
    untrack(() => {
      closeAll();
      if (!owner) {
        return;
      }
      groups = wanted.map((gvr) => {
        const store = new ViewObjects({client, objects: false});
        store.open(ownedBy(ctx, gvr, ns, owner));
        return {gvr, store};
      });
    });
  });

  onDestroy(closeAll);

  const served = $derived(groups.filter((g) => g.store.listStatus.phase !== "unsupported"));
  const found = $derived(groups.filter((g) => g.store.rows.length > 0));
  const settled = $derived(groups.every((g) => g.store.loaded || g.store.listStatus.blocking));

  function nav(gvr: string, row: Row) {
    if (onopenresource) {
      onopenresource(gvr, row.namespace, row.name);
    } else {
      handOffPreview(previewKey(contextName, gvr, row.namespace, row.name), {uid: row.uid, namespace: row.namespace, name: row.name, cells: []});
      push(paths.detail(contextName, gvr, row.namespace, row.name));
    }
  }
</script>

<div data-live-related>
  {#if kinds.length === 0}
    <div class="p-4 text-muted text-sm">No known child kinds for this resource.</div>
  {:else if found.length === 0}
    <div class="p-4 text-muted text-sm">
      {settled ? "No owned objects found." : "Looking for owned objects…"}
      {#if served.length > 0}
        <div class="text-xs mt-1">Klados looks for {served.map((g) => g.gvr.split(".").at(-1)).join(", ")} owned by this resource.</div>
      {/if}
    </div>
  {/if}
  {#if found.length > 0}
    <div class="p-4 space-y-4">
      {#each found as g (g.gvr)}
        <section>
          <svelte:element this={`h${level}`} class="text-xs font-semibold uppercase text-muted mb-2 flex items-center gap-2">
            {g.gvr} ({g.store.total})
            {#if g.store.listStatus.phase !== 'live'}
              <ViewStatusChip status={g.store.listStatus} />
            {/if}
          </svelte:element>
          <ul class="space-y-1">
            {#each g.store.rows as row (row.uid)}
              <li>
                <button class="text-accent underline hover:text-accent/80 text-sm" onclick={() => nav(g.gvr, row)}>
                  {row.namespace ? `${row.namespace}/` : ""}{row.name}
                </button>
              </li>
            {/each}
          </ul>
        </section>
      {/each}
    </div>
  {/if}
  {#each served.filter((g) => g.store.listStatus.blocking) as g (g.gvr)}
    <div class="px-4 pb-2 text-xs text-destructive">{g.gvr}: {g.store.listStatus.message || g.store.listStatus.label}</div>
  {/each}
</div>
