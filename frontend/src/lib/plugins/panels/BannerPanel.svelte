<script lang="ts">
  import {X} from "lucide-svelte";
  import PluginMark from "../PluginMark.svelte";
  import type {TemplateEntry} from "../template-entry";
  import type {PanelAt} from "./handlers";
  import PanelBody from "./PanelBody.svelte";
  import PanelNote from "./PanelNote.svelte";
  import {usePanel} from "./use-panel.svelte";

  // A listBanner template. It stands there once there is something in it, so
  // that the list below is moved at most once.
  let {entry, at, onclose}: {entry: TemplateEntry; at: PanelAt; onclose: () => void} = $props();
  const panel = usePanel(() => ({entry, at, shown: true}));
  const {store} = panel;
  const filled = $derived((store.model?.blocks?.length ?? 0) > 0);
  const failed = $derived(["error", "failed", "unavailable"].includes(store.status.phase));
</script>

{#if filled || failed}
  <aside
    class="shrink-0 border-b border-border px-4 py-2 flex items-center gap-3 max-h-32 overflow-auto"
    aria-label={store.model?.label || entry.label || entry.id}
    data-plugin-banner={entry.key}
  >
    <PluginMark plugin={entry.plugin} />
    <div class="flex-1 min-w-0">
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
