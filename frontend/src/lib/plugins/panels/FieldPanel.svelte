<script lang="ts">
  import {log} from "$lib/caught";
  import type {TemplateEntry} from "../template-entry";
  import {Panel} from "../ui";
  import {StateMark} from "../ui/values";
  import type {PanelAt} from "./handlers";
  import PanelNote from "./PanelNote.svelte";
  import {usePanel} from "./use-panel.svelte";

  // An overviewField template, in the place of one of the app's own fields.
  let {entry, at}: {entry: TemplateEntry; at: PanelAt} = $props();
  const panel = usePanel(() => ({entry, at, shown: true}));
  const model = $derived(panel.store.model);
  const phase = $derived(panel.store.status.phase);
  const absent = $derived(model ? !model.value : phase === "live");
</script>

{#if !absent}
  <div class="min-w-0" data-template-field={entry.key} aria-busy={model ? undefined : "true"}>
    <div dir="auto" class="text-xs text-muted mb-0.5">{model?.label || entry.label || " "}</div>
    <div class="text-xs min-h-6 flex items-center">
      {#if model}
        <svelte:boundary onerror={(e) => void log(`a value of the plugin ${entry.plugin}`, e)}>
          <Panel {model} plugin={entry.plugin} scope={panel.scope} place={panel.place} {...panel.handlers} />
          {#snippet failed()}<StateMark state="error" error="The value could not be drawn" />{/snippet}
        </svelte:boundary>
      {:else if phase === "error" || phase === "failed" || phase === "unavailable"}
        <PanelNote {panel} small />
      {:else}
        <StateMark state="pending" />
      {/if}
    </div>
  </div>
{/if}
