<script lang="ts">
  import PluginMark from "../PluginMark.svelte";
  import type {TemplateEntry} from "../template-entry";
  import {Icon} from "../ui/values";
  import type {PanelAt} from "./handlers";
  import PanelBody from "./PanelBody.svelte";
  import PanelNote from "./PanelNote.svelte";
  import {usePanel} from "./use-panel.svelte";

  // A page template. The title is the plugin's word, so the mark stands by it.
  let {entry, at, params}: {entry: TemplateEntry; at: PanelAt; params: Record<string, unknown>} = $props();
  const panel = usePanel(() => ({entry, at, params, shown: true}));
  const {store} = panel;
  const absent = $derived(store.status.phase === "live" && !store.model);
</script>

<div class="h-full flex flex-col overflow-hidden" data-plugin-page={entry.key}>
  <header class="shrink-0 px-4 py-3 border-b border-border flex items-center gap-2 min-w-0">
    {#if entry.icon}<Icon name={entry.icon} size="s" class="shrink-0" />{/if}
    <h1 dir="auto" class="text-sm font-semibold truncate">{store.model?.label || entry.label || entry.id}</h1>
    <span class="flex-1"></span>
    <PluginMark plugin={entry.plugin} named />
  </header>
  <PanelNote {panel} />
  <div class="flex-1 min-h-0 overflow-auto p-4">
    {#if panel.offline}
      <p class="text-sm text-muted">The cluster is not connected.</p>
    {:else if absent}
      <p class="text-sm text-muted">The plugin does not show this page for this cluster.</p>
    {:else}
      <PanelBody {panel} plugin={entry.plugin} level={2} />
    {/if}
  </div>
</div>
