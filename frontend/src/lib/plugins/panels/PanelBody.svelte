<script lang="ts">
  import Part from "$lib/components/Part.svelte";
  import {APP} from "../template-entry";
  import {Panel} from "../ui";
  import BlockState from "../ui/blocks/BlockState.svelte";
  import type {OpenPanel} from "./use-panel.svelte";

  // The blocks of a panel, and what stands there before they come or when
  // they cannot be drawn.
  let {panel, plugin, level, onclose}: {panel: OpenPanel; plugin: string; level?: number; onclose?: () => void} = $props();
  const store = $derived(panel.store);
</script>

{#if store.model?.blocks || store.model?.dialog}
  <Part name={plugin === APP ? "this view" : `this view of the plugin ${plugin}`} line class="border">
    <Panel model={store.model} {plugin} {level} scope={panel.scope} place={panel.place} {...panel.handlers} {onclose} />
  </Part>
{:else if panel.loading}
  <div role="status" aria-label="Loading" class="plugin-ui"><BlockState type="fields" state="pending" /></div>
{/if}
