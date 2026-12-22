<script lang="ts">
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {renderer} from "./panels/renderer.svelte";
  import {windowAt} from "./panels/window-at";
  import PluginMount from "./PluginMount.svelte";
  import {slotRegistry} from "./slots.svelte.js";

  // The plugins' part of the header or the status bar. It takes the room that
  // is left over: one that does not fit is not shown, and nothing moves.
  let {slot}: {slot: "headerWidget" | "statusBar"} = $props();
  const ctx = $derived(clusterStore.activeContext);
  const templates = $derived(ctx ? slotRegistry.getTemplates(slot) : []);
  const components = $derived(slot === "statusBar" ? slotRegistry.getStatusBarWidgets() : slotRegistry.getHeaderWidgets());
</script>

<div class="flex flex-wrap items-center gap-x-4 h-6 flex-1 min-w-0 overflow-hidden" data-plugin-widgets={slot}>
  {#each components as widget (`${widget.pluginName}/${widget.id}`)}
    <PluginMount pluginName={widget.pluginName} component={widget.component} componentProps={{}} />
  {/each}
  {#each templates as entry (entry.key)}
    {@const r = renderer.use()}
    {#if r && ctx}<r.WidgetPanel {entry} at={windowAt(ctx)} />{/if}
  {/each}
</div>
