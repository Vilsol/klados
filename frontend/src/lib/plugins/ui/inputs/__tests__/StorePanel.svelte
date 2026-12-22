<script lang="ts">
  import type {PanelStore, PanelTarget} from "$lib/realtime/panel-store.svelte";
  import {Panel, panelActions, panelForms} from "../../index";

  // A panel over a store, as whoever shows one wires it.
  let {store, at}: {store: PanelStore; at: PanelTarget} = $props();
  // svelte-ignore state_referenced_locally
  const forms = {host: panelForms(store)};
  // svelte-ignore state_referenced_locally
  const actionHost = panelActions(store, at);
</script>

{#if store.model}
  <Panel model={store.model} {forms} {actionHost} />
{/if}
