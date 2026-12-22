<script lang="ts">
  import {untrack} from "svelte";
  import type {TemplateEntry} from "../template-entry";
  import {Value} from "../ui/values";
  import type {PanelAt} from "./handlers";
  import {usePanel} from "./use-panel.svelte";

  // What of a sidebarEntry only its panel knows: the badge, drawn here, and
  // for onheader whether the entry appears, and its label.
  let {entry, at, shown, onheader}: {entry: TemplateEntry; at: PanelAt; shown: boolean; onheader: (header: {present: boolean; label?: string}) => void} = $props();
  const panel = usePanel(() => ({entry, at, shown}));
  const model = $derived(panel.store.model);
  const phase = $derived(panel.store.status.phase);
  $effect(() => {
    const header = model?.entry ? {present: true, label: model.entry.label || undefined} : {present: phase !== "live" && !entry.depends};
    untrack(() => onheader(header));
  });
</script>

{#if model?.entry?.badge && !panel.offline}
  <span class="ms-auto shrink-0 max-w-20 h-5 flex items-center overflow-hidden whitespace-nowrap text-xs text-muted" data-plugin-badge={entry.key}>
    <Value value={{...model.entry.badge, onClick: undefined}} name={entry.label} />
  </span>
{/if}
