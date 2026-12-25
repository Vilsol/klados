<script lang="ts">
  import {log} from "$lib/caught";
  import PluginMark from "../PluginMark.svelte";
  import type {TemplateEntry} from "../template-entry";
  import {Panel} from "../ui";
  import {StateMark} from "../ui/values";
  import type {PanelAt} from "./handlers";
  import {usePanel} from "./use-panel.svelte";

  // A headerWidget or statusBar template: one line in a box that klados
  // measures, beside klados' own word on whose it is.
  let {entry, at}: {entry: TemplateEntry; at: PanelAt} = $props();
  const panel = usePanel(() => ({entry, at, shown: true}));
  const model = $derived.by(() => {
    const m = panel.store.model;
    return m?.value && m.onClick ? {...m, value: {...m.value, onClick: m.onClick}} : m;
  });
  const failed = $derived(["error", "failed", "unavailable"].includes(panel.store.status.phase));
</script>

{#if !panel.offline && (model?.value || failed)}
  <div class="plugin-widget flex items-center gap-1.5 h-6 max-w-56 min-w-0 overflow-hidden text-xs text-muted" role="group" aria-label={model?.label || entry.label || entry.id} data-plugin-widget={entry.key}>
    <PluginMark plugin={entry.plugin} />
    {#if model?.value}
      <svelte:boundary onerror={(e) => void log(`a value of the plugin ${entry.plugin}`, e)}>
        <Panel {model} plugin={entry.plugin} scope={panel.scope} place={panel.place} {...panel.handlers} />
        {#snippet failed()}<StateMark state="error" error="The value could not be drawn" />{/snippet}
      </svelte:boundary>
    {:else}
      <StateMark state="error" error={panel.store.status.message} />
    {/if}
  </div>
{/if}

<style>
  /* Whatever the value is, it is one line of the box's. */
  .plugin-widget :global([data-plugin-ui]) {
    min-height: 0;
    width: auto;
    /* A container query's root is as wide as it is told to be, not as its text. */
    container-type: normal;
  }
  .plugin-widget :global([data-plugin-ui] > div:first-child),
  .plugin-widget :global([data-plugin-ui] > div:first-child *) {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
