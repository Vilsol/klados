<script lang="ts">
  import {APP} from "../template-entry";
  import {Panel} from "../ui";
  import BlockState from "../ui/blocks/BlockState.svelte";
  import type {OpenPanel} from "./use-panel.svelte";

  // The blocks of a panel, and what stands there before they come or when
  // they cannot be drawn.
  let {panel, plugin, level, onclose}: {panel: OpenPanel; plugin: string; level?: number; onclose?: () => void} = $props();
  const store = $derived(panel.store);
  const waiting = $derived(!panel.offline && ["connecting", "reconnecting", "loading"].includes(store.status.phase));
</script>

{#if store.model?.blocks || store.model?.dialog}
  <svelte:boundary>
    <Panel model={store.model} {plugin} {level} scope={panel.scope} place={panel.place} {...panel.handlers} {onclose} />
    {#snippet failed(_error, reset)}
      <p role="alert" class="text-sm text-destructive">
        {plugin === APP ? "This view" : `This view of the plugin ${plugin}`} could not be drawn.
        <button type="button" class="underline" onclick={reset}>Try again</button>
      </p>
    {/snippet}
  </svelte:boundary>
{:else if waiting}
  <div role="status" aria-label="Loading" class="plugin-ui"><BlockState type="fields" state="pending" /></div>
{/if}
