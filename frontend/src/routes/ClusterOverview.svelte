<script lang="ts">
  import {renderer} from "$lib/plugins/panels/renderer.svelte";
  import {windowAt} from "$lib/plugins/panels/window-at";
  import PluginCards from "$lib/plugins/PluginCards.svelte";
  import {ownPage} from "$lib/plugins/template-entry";
  import {clusterStore} from "$lib/stores/cluster.svelte";

  // The first page of a cluster: klados' own template (docs/BUILTIN_PANELS.md)
  // with the cards of plugins below it.
  let {params = {}}: {params?: Record<string, string>} = $props();
  const ctx = $derived(params.ctx ?? "");

  $effect(() => {
    if (ctx) {
      clusterStore.setActiveContext(ctx);
    }
  });
</script>

{#if ctx}
  {@const r = renderer.use()}
  {#if r}
    {#key ctx}
      <r.PagePanel entry={ownPage("cluster", clusterStore.label(ctx))} at={windowAt(ctx)} params={{}}><PluginCards context={ctx} /></r.PagePanel>
    {/key}
  {:else if renderer.failed}
    <p role="alert" class="p-6 text-sm text-destructive">
      The page could not be loaded. <button type="button" class="underline" onclick={() => renderer.retry()}>Try again</button>
    </p>
  {/if}
{/if}
