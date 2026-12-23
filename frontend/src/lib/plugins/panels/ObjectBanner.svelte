<script lang="ts">
  import type {TemplateEntry} from "../template-entry";
  import type {PanelAt} from "./handlers";
  import PanelBody from "./PanelBody.svelte";
  import {usePanel} from "./use-panel.svelte";

  // A detailBanner template: above the tabs of an object for as long as there is
  // something in it. One that fails is no reason to tell the user anything.
  let {entry, at}: {entry: TemplateEntry; at: PanelAt} = $props();
  const panel = usePanel(() => ({entry, at, shown: true}));
  const filled = $derived((panel.store.model?.blocks?.length ?? 0) > 0);
</script>

{#if filled}
  <div class="shrink-0 max-h-[40%] overflow-auto border-b border-border px-4 py-2.5" data-object-banner={entry.id}>
    <PanelBody {panel} plugin={entry.plugin} level={2} />
  </div>
{/if}
