<script lang="ts">
  // svelte-spa-router keeps a route's component when only its params change;
  // a page must not carry one cluster's state over to the next.
  import type {Component} from "svelte";

  let {page, params = {}}: {page: Component<{params?: Record<string, string>}>; params?: Record<string, string>} = $props();

  const Page = $derived(page);
</script>

{#key params.ctx}
  <Page {params} />
{/key}
