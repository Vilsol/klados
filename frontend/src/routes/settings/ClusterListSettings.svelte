<script lang="ts">
  import {push} from "svelte-spa-router";
  import {paths} from "$lib/paths";
  import UnverifiedBadge from "$lib/components/UnverifiedBadge.svelte";
  import {contextLabel, kubeconfigName} from "$lib/stores/context-refs";
  import {clusterStore} from "$lib/stores/cluster.svelte";
</script>

<div class="max-w-2xl space-y-6">
  <h2 class="text-base font-medium text-fg mb-4">Clusters</h2>

  {#if clusterStore.contexts.length === 0}
    <p class="text-sm text-muted-foreground">No clusters found. Add kubeconfig paths to discover clusters.</p>
  {:else}
    <div class="border border-border rounded overflow-hidden divide-y divide-border">
      {#each clusterStore.contexts as ctx (ctx.id)}
        <button
          type="button"
          class="w-full flex items-center justify-between px-4 py-3 text-left hover:bg-surface-hover transition-colors"
          onclick={() => push(paths.clusterSettings(ctx.id))}
        >
          <span class="flex items-center gap-2 text-sm text-fg">
            {contextLabel(ctx)}
            {#if kubeconfigName(ctx)}<span class="text-xs text-muted">{kubeconfigName(ctx)}</span>{/if}
            <UnverifiedBadge context={ctx} />
          </span>
          <svg aria-hidden="true" class="w-4 h-4 text-muted-foreground" fill="none" stroke="currentColor" viewBox="0 0 24 24">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7" />
          </svg>
        </button>
      {/each}
    </div>
  {/if}
</div>
