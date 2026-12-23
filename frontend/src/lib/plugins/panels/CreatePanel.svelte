<script lang="ts">
  import {untrack} from "svelte";
  import type {TemplateEntry} from "../template-entry";
  import type {OpenForm} from "../ui";
  import type {Draft} from "../ui/model";
  import PanelBody from "./PanelBody.svelte";
  import PanelNote from "./PanelNote.svelte";
  import {usePanel} from "./use-panel.svelte";

  // A plugin's form for a new object, inside klados' create dialog, which has the
  // button, says what is created, and creates it.
  let {
    entry,
    context,
    shown,
    ondraft,
    onform,
    onclose,
  }: {
    entry: TemplateEntry;
    context: string;
    shown: boolean;
    /** The object that the inputs come to now. */
    ondraft: (draft: Draft | undefined) => void;
    onform: (form: OpenForm | undefined) => void;
    /** A flow of steps created the object by itself. */
    onclose: () => void;
  } = $props();

  const panel = usePanel(() => ({
    entry,
    at: {context, gvr: entry.gvr, namespace: "", name: ""},
    shown,
    bare: true,
    onform: (form) => {
      onform(form);
      return () => onform(undefined);
    },
  }));
  const draft = $derived(panel.store.model?.draft);
  $effect(() => {
    const now = draft;
    untrack(() => ondraft(now));
  });
</script>

<PanelNote {panel} />
{#if panel.offline}<p class="text-sm text-muted">The cluster is not connected.</p>{/if}
<PanelBody {panel} {onclose} plugin={entry.plugin} level={3} />
