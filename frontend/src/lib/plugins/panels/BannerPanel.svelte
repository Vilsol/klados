<script lang="ts">
  import {X} from "lucide-svelte";
  import PluginMark from "../PluginMark.svelte";
  import type {TemplateEntry} from "../template-entry";
  import type {PanelAt} from "./handlers";
  import PanelBody from "./PanelBody.svelte";
  import PanelNote from "./PanelNote.svelte";
  import {usePanel} from "./use-panel.svelte";

  // A listBanner template. It stands there once there is something in it. That
  // moves the list below, so it comes and goes only while nobody aims at a row.
  let {entry, at, aimed = false, onclose}: {entry: TemplateEntry; at: PanelAt; aimed?: boolean; onclose: () => void} = $props();
  const panel = usePanel(() => ({entry, at, shown: true}));
  const {store} = panel;
  const filled = $derived((store.model?.blocks?.length ?? 0) > 0);
  const failed = $derived(["error", "failed", "unavailable"].includes(store.status.phase));
  let room = $state(false);
  let height = $state(0);
  $effect.pre(() => {
    if (!aimed) {
      room = filled || failed;
    }
  });
</script>

{#if room && !(filled || failed)}
  <div class="shrink-0" style:height="{height}px"></div>
{:else if room}
  <aside
    class="shrink-0 border-b border-border px-4 py-2 flex items-center gap-3"
    aria-label={store.model?.label || entry.label || entry.id}
    data-plugin-banner={entry.key}
    bind:offsetHeight={height}
  >
    <PluginMark plugin={entry.plugin} />
    <div class="flex-1 min-w-0 max-h-28 overflow-auto">
      {#if !store.model}<PanelNote {panel} small />{/if}
      <PanelBody {panel} plugin={entry.plugin} level={2} />
    </div>
    <button
      type="button"
      class="shrink-0 p-1.5 rounded text-muted hover:text-fg hover:bg-surface-hover transition-colors"
      aria-label="Put away the notice of the plugin {entry.plugin}"
      title="Put away until klados is opened again"
      onclick={onclose}
    >
      <X size={12} />
    </button>
  </aside>
{/if}
