<script lang="ts">
  import {UseKladosColumns} from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
  import type {DescriptorDef} from "$lib/registry/index";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {serverMessage} from "$lib/utils/errors";
  import PluginMark from "./PluginMark.svelte";

  // klados' word on a list whose columns are a plugin's.
  let {descriptor}: {descriptor: DescriptorDef} = $props();
  const of = $derived(descriptor.columnsOf);

  async function useOwn() {
    try {
      await UseKladosColumns(descriptor.gvr, true);
      notificationStore.push("This list has klados' own columns now. Settings, Columns brings the plugin's back.");
    } catch (e) {
      notificationStore.error("The columns were not changed", serverMessage(e));
    }
  }
</script>

{#if of && !of.kladosInstead}
  <div class="flex items-center gap-1.5 border-b border-border px-4 py-1 text-xs text-muted" data-columns-of={of.plugin}>
    <PluginMark plugin={of.plugin} named />
    <span class="min-w-0 truncate">chose the columns of this list, but not Name and Namespace.</span>
    <button type="button" class="shrink-0 underline hover:text-fg" onclick={useOwn}>Show klados' own</button>
  </div>
{/if}
