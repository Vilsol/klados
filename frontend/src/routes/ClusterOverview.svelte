<script lang="ts">
  import Broken from "$lib/components/Broken.svelte";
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
    <Broken name="this page" error={renderer.failed} again={() => renderer.retry()} />
  {/if}
{/if}
