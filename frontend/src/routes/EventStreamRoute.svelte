<script lang="ts">
  import ViewEventStreamPage from "$lib/realtime/components/ViewEventStreamPage.svelte";
  import {experiments} from "$lib/stores/experiments.svelte";
  import EventStreamPage from "./EventStreamPage.svelte";

  let {params = {}}: {params?: Record<string, string>} = $props();
</script>

{#if experiments.newListEngine}
  <ViewEventStreamPage {params} />
{:else}
  <EventStreamPage {params} />
{/if}
