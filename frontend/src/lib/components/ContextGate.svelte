<script lang="ts">
  // Routes address a context by id (/c/<id>/…, /settings/clusters/<id>). A
  // reference that is not a listed id never reaches a page: an old name URL
  // redirects when one listed context has that name, several are offered to
  // pick from, and anything else (a context whose file went away, a wrong
  // link) says so. A page of a cluster is there once the cluster is (ClusterPlace).
  import {type Snippet, untrack} from "svelte";
  import {router, replace, push} from "svelte-spa-router";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {contextOfPath, withContext} from "$lib/stores/context-refs";
  import {paths, placeName} from "$lib/paths";
  import ClusterPlace from "./ClusterPlace.svelte";

  let {children}: {children: Snippet} = $props();

  const route = $derived(contextOfPath(router.location));
  const match = $derived(route && clusterStore.contextsLoaded ? clusterStore.match(route.ref) : null);

  $effect(() => {
    if (match?.kind === "name") {
      replace(withContext(router.location, match.context.id));
    }
  });

  // The settings of a cluster are not in it: they need no connection.
  const place = $derived(route?.prefix === "/c/" && match?.kind === "id" ? match.context.id : null);
  $effect(() => {
    const id = place;
    clusterStore.place = id;
    if (id) {
      untrack(() => void clusterStore.setActiveContext(id));
    }
  });
</script>

{#if !route || match?.kind === "id"}
  <ClusterPlace context={place} what={placeName(router.location)} offline={place !== null && router.location === paths.portForwards(place)}>
    {@render children()}
  </ClusterPlace>
{:else if !clusterStore.contextsLoaded && clusterStore.contextsError}
  <div class="p-6 max-w-xl flex flex-col gap-3" data-context-gate="error">
    <h1 class="text-base font-medium">The cluster list did not load</h1>
    <p class="text-sm text-muted">{clusterStore.contextsError}</p>
    <div>
      <button type="button" class="px-3 py-1.5 text-sm rounded bg-accent text-accent-fg hover:opacity-90 transition-opacity" onclick={() => clusterStore.loadContexts()}>Retry</button>
    </div>
  </div>
{:else if !clusterStore.contextsLoaded || match?.kind === "name"}
  <div class="p-6 text-sm text-muted" data-context-gate="loading">Loading clusters…</div>
{:else if match?.kind === "ambiguous"}
  <div class="p-6 max-w-xl flex flex-col gap-3" data-context-gate="ambiguous">
    <h1 class="text-base font-medium">Several clusters are called “{route.ref}”</h1>
    <p class="text-sm text-muted">This link names the cluster by its kubeconfig context name, which more than one of your kubeconfig files uses. Pick the one you meant:</p>
    <ul class="flex flex-col gap-1">
      {#each match.candidates as c (c.id)}
        <li>
          <button
            type="button"
            class="w-full text-left px-3 py-2 rounded border border-border hover:bg-surface-hover"
            onclick={() => replace(withContext(router.location, c.id))}
          >
            <span class="text-sm font-medium">{c.displayName || c.name}</span>
            <span class="block text-xs text-muted font-mono">{c.sourcePath}</span>
          </button>
        </li>
      {/each}
    </ul>
  </div>
{:else}
  <div class="p-6 max-w-xl flex flex-col gap-3" data-context-gate="unknown">
    <h1 class="text-base font-medium">This cluster is not listed</h1>
    <p class="text-sm text-muted">No context in your kubeconfig files matches this link. Its file may have changed or been removed.</p>
    <div>
      <button type="button" class="px-3 py-1.5 text-sm rounded bg-accent text-accent-fg hover:opacity-90 transition-opacity" onclick={() => push("/clusters")}>Go to the cluster list</button>
    </div>
  </div>
{/if}
