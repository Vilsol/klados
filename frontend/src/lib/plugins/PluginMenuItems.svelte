<script lang="ts">
  import {untrack} from "svelte";
  import type {PluginObjectRef} from "./object-ref";
  import PluginMount from "./PluginMount.svelte";
  import {slotRegistry} from "./slots.svelte.js";

  let {
    gvr,
    ref,
    onclose,
    fetchObject,
    divider = false,
  }: {
    gvr: string;
    ref: PluginObjectRef;
    onclose: () => void;
    fetchObject: () => Promise<unknown>;
    divider?: boolean;
  } = $props();

  const items = $derived(slotRegistry.getContextMenuItems(gvr));
  const wanted = $derived(items.length > 0);
  let resource = $state.raw<unknown>(undefined);

  $effect(() => {
    if (!wanted) {
      return;
    }
    let live = true;
    void untrack(() => fetchObject()).then((obj) => {
      if (live) {
        resource = obj;
      }
    });
    return () => {
      live = false;
    };
  });
</script>

{#if wanted && resource !== undefined}
  {#if divider}
    <div class="border-t border-border my-1"></div>
  {/if}
  {#each items as mi (`${mi.pluginName}/${mi.id}`)}
    <PluginMount
      pluginName={mi.pluginName}
      component={mi.component}
      componentProps={{ref, ctx: slotRegistry.pluginContext(mi.pluginName, ref.context), onclose, resource}}
    />
  {/each}
{/if}
