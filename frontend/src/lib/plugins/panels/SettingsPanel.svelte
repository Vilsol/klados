<script lang="ts">
  import {guardLeaving} from "$lib/utils/leave-guard";
  import type {TemplateEntry} from "../template-entry";
  import type {OpenForm} from "../ui";
  import DiscardChanges from "./DiscardChanges.svelte";
  import PanelBody from "./PanelBody.svelte";
  import PanelNote from "./PanelNote.svelte";
  import {usePanel} from "./use-panel.svelte";

  // The settings of a plugin as its template asks for them. They are about no cluster.
  let {entry}: {entry: TemplateEntry} = $props();
  let forms = $state.raw<OpenForm[]>([]);
  const panel = usePanel(() => ({
    entry,
    at: {context: "", gvr: "", namespace: "", name: ""},
    shown: true,
    onform: (form) => {
      forms = [...forms, form];
      return () => {
        forms = forms.filter((f) => f !== form);
      };
    },
  }));

  let leave = $state.raw<(() => void) | undefined>();
  const unsaved = $derived(forms.some((f) => f.state.unsaved));
  $effect(() => {
    if (unsaved) {
      return guardLeaving((go) => {
        leave = go;
      });
    }
  });
</script>

<div class="flex flex-col gap-3" data-plugin-settings={entry.plugin}>
  <PanelNote {panel} />
  <PanelBody {panel} plugin={entry.plugin} level={3} />
</div>
{#if leave}
  <DiscardChanges
    title={`Settings of ${entry.plugin}`}
    onanswer={(discard) => {
      const go = leave;
      leave = undefined;
      if (discard) {
        go?.();
      }
    }}
  />
{/if}
