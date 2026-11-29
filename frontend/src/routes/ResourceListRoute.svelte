<script lang="ts">
  import ViewListPage from "$lib/realtime/components/ViewListPage.svelte";
  import {experiments} from "$lib/stores/experiments.svelte";
  import ResourceListPage from "./ResourceListPage.svelte";

  let {params = {}}: {params?: Record<string, string>} = $props();
</script>

{#if experiments.newListEngine}
  <ViewListPage {params} />
{:else}
  <ResourceListPage {params} />
{/if}
