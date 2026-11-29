<script lang="ts">
  import LiveResourceDetailPage from "$lib/realtime/components/detail/LiveResourceDetailPage.svelte";
  import {experiments} from "$lib/stores/experiments.svelte";
  import ResourceDetailPage from "./ResourceDetailPage.svelte";

  let {params = {}}: {params?: Record<string, string>} = $props();
</script>

{#if experiments.newListEngine}
  <LiveResourceDetailPage {params} />
{:else}
  <ResourceDetailPage {params} />
{/if}
