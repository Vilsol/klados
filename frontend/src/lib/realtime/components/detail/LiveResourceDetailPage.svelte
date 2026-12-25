<script lang="ts">
  import {onDestroy, untrack} from "svelte";
  import {push, replace, router} from "svelte-spa-router";
  import {GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {paths, namespaceFromParam, parseDetailPath} from "$lib/paths";
  import {descriptorRegistry} from "$lib/registry/index";
  import {registryLoaded} from "$lib/registry/loaded.svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import type {RealtimeClient} from "../../client";
  import {contextClient, provideClient} from "../../index";
  import {DetailDiag} from "../../diag";
  import {detailCellIds} from "../../live-detail";
  import {fidelityName, type K8sObject, ObjectStore} from "../../object-store.svelte";
  import {previewKey, takePreview} from "../../row-preview";
  import Part from "$lib/components/Part.svelte";
  import LiveDetailPreview from "./LiveDetailPreview.svelte";
  import LiveResourceDetail from "./LiveResourceDetail.svelte";

  let {params = {}, client = contextClient()}: {params?: Record<string, string>; client?: RealtimeClient} = $props();
  // svelte-ignore state_referenced_locally
  provideClient(client);

  const ctxName = $derived(params.ctx ?? "");
  const gvr = $derived(params.gvr ?? "");
  const ns = $derived(namespaceFromParam(params.ns));
  const name = $derived(params.name ?? "");
  const resourceLabel = $derived(gvr.split(".").at(-1) ?? gvr);
  const descriptor = $derived(registryLoaded() ? descriptorRegistry.get(gvr) : null);

  $effect(() => {
    if (ctxName) {
      clusterStore.setActiveContext(ctxName);
    }
  });

  const store = untrack(
    () =>
      new ObjectStore({
        client,
        fallback: (t) => GetResource(t.context, t.gvr, t.namespace, t.name),
      }),
  );
  onDestroy(() => store.close());

  $effect(() => {
    const target = {context: ctxName, gvr, namespace: ns, name, cellIds: detailCellIds(descriptor)};
    if (target.context && target.gvr && target.name) {
      untrack(() => store.open(target));
    }
  });

  // The tab is in the address, in place of the one before: back leads to the page
  // before and not to a tab, and back, forward, a reload and a link come to this one.
  // On the way to another page the address is that one's already.
  let last: string | undefined;
  let tab = $derived.by(() => {
    const at = parseDetailPath(router.location);
    if (at?.ctx === ctxName && at.gvr === gvr && at.namespace === ns && at.name === name) {
      last = new URLSearchParams(router.querystring).get("tab") ?? undefined;
    }
    return last;
  });
  function choose(to: string | undefined) {
    tab = to; // with the click: the address follows a moment later
    void replace(paths.detail(ctxName, gvr, ns, name, to));
  }

  const status = $derived(store.status);

  // A row that opened this page handed over what it knew; shown until the object arrives.
  const key = $derived(previewKey(ctxName, gvr, ns, name));
  const handedKey = untrack(() => key);
  const handed = takePreview(handedKey);
  const preview = $derived(handed && key === handedKey ? handed.preview : undefined);

  let diag = $state.raw<DetailDiag | undefined>(undefined);
  onDestroy(() => diag?.end("destroyed"));

  $effect(() => {
    const [context, g, namespace, n] = [ctxName, gvr, ns, name];
    const fromRow = !!handed && key === handedKey;
    untrack(() => {
      diag?.end("replaced");
      diag = context && g && n && client.debugLog
        ? new DetailDiag(() => ({session: client.sessionId, context, gvr: g, namespace, name: n}), fromRow ? "row" : "link", fromRow ? handed?.at : undefined)
        : undefined;
    });
  });

  $effect(() => {
    const d = diag;
    if (!d) {
      return;
    }
    const id = requestAnimationFrame(() => d.shown(!store.object && !!preview));
    return () => cancelAnimationFrame(id);
  });

  $effect(() => {
    const d = diag;
    if (!d) {
      return;
    }
    if (store.object) {
      const id = requestAnimationFrame(() => d.complete(fidelityName(store.fidelity), store.redactedFields, store.status.phase));
      return () => cancelAnimationFrame(id);
    }
    const phase = status.phase;
    if (phase === "missing") {
      d.end("missing");
    } else if (phase === "forbidden" || phase === "failed" || phase === "unsupported") {
      d.end("failed");
    }
  });
</script>

<div class="flex flex-col h-full overflow-hidden">
  <div class="shrink-0 px-4 py-2 border-b border-border flex items-center gap-1.5 text-xs text-muted overflow-x-auto">
    <button type="button" onclick={() => push(paths.cluster(ctxName))} class="hover:text-fg transition-colors whitespace-nowrap" data-breadcrumb-context={ctxName}>{clusterStore.label(ctxName)}</button>
    <span>/</span>
    <button type="button" onclick={() => push(paths.list(ctxName, gvr))} class="hover:text-fg transition-colors whitespace-nowrap">
      {resourceLabel}
    </button>
    {#if ns}
      <span>/</span>
      <span class="whitespace-nowrap">{ns}</span>
    {/if}
    <span>/</span>
    <span class="text-fg font-medium whitespace-nowrap">{name}</span>
  </div>

  <Part name="the object" of={`${gvr}/${ns}/${name}`}>
    {#if !store.object}
      {#if status.phase === "missing"}
        <div class="p-4 text-sm text-destructive" data-detail-missing>{resourceLabel} "{name}" not found</div>
      {:else if status.phase === "connecting" || status.phase === "syncing" || status.phase === "reconnecting"}
        {#if preview}
          <div class="flex-1 overflow-hidden">
            <LiveDetailPreview kind={descriptor?.kind ?? ""} {preview} elsewhere={(tab ?? "overview") !== "overview"} />
          </div>
        {:else}
          <div class="p-4 text-sm text-muted">Loading...</div>
        {/if}
      {:else}
        <div class="p-4 text-sm text-destructive" data-detail-error>{status.message}</div>
      {/if}
    {:else if descriptor}
      <div class="flex-1 overflow-hidden">
        <LiveResourceDetail
          {store}
          obj={store.object}
          {descriptor}
          {ctxName}
          {gvr}
          onopenresource={(g, n2, nm) => push(paths.detail(ctxName, g, n2, nm, g === gvr ? tab : undefined))}
          bind:tab={() => tab, choose}
          {preview}
        />
      </div>
    {:else}
      <pre class="flex-1 overflow-auto text-xs font-mono bg-surface rounded border border-border m-4 p-3 whitespace-pre-wrap">{JSON.stringify(store.object, null, 2)}</pre>
    {/if}
  </Part>
</div>
