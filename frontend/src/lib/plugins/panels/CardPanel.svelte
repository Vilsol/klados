<script lang="ts">
  import PluginMark from "../PluginMark.svelte";
  import type {TemplateEntry} from "../template-entry";
  import {Icon} from "../ui/values";
  import type {PanelAt} from "./handlers";
  import PanelBody from "./PanelBody.svelte";
  import PanelNote from "./PanelNote.svelte";
  import {usePanel} from "./use-panel.svelte";

  // An overviewCard template: as tall as its content, up to a bound.
  let {entry, at}: {entry: TemplateEntry; at: PanelAt} = $props();
  const panel = usePanel(() => ({entry, at, shown: true}));
  const {store} = panel;
  const phase = $derived(store.status.phase);
  const absent = $derived(store.model ? !store.model.blocks?.length : (phase === "live" || (entry.depends && phase !== "error" && phase !== "failed")));
</script>

{#if !absent}
  <section class="border border-border rounded bg-surface min-w-0 flex flex-col" aria-label={store.model?.label || entry.label || entry.id} data-plugin-card={entry.key}>
    <header class="flex items-center gap-2 px-3 py-2 border-b border-border min-w-0">
      {#if entry.icon}<Icon name={entry.icon} size="s" class="shrink-0" />{/if}
      <h3 dir="auto" class="text-sm font-medium truncate">{store.model?.label || entry.label || entry.id}</h3>
      <span class="flex-1"></span>
      <PluginMark plugin={entry.plugin} named />
    </header>
    <PanelNote {panel} />
    <div class="p-3 max-h-96 overflow-auto">
      <PanelBody {panel} plugin={entry.plugin} level={4} />
    </div>
  </section>
{/if}
