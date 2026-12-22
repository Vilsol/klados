<script lang="ts">
  import {untrack} from "svelte";
  import {APP, type TemplateEntry} from "../template-entry";
  import {Panel} from "../ui";
  import BlockState from "../ui/blocks/BlockState.svelte";
  import type {PanelAt} from "./handlers";
  import PanelNote from "./PanelNote.svelte";
  import {usePanel} from "./use-panel.svelte";

  // A detailTab template. onheader tells the tab bar what only the panel
  // knows: whether the tab appears for this object, and its label.
  let {
    entry,
    at,
    active,
    deleted = false,
    onheader,
  }: {entry: TemplateEntry; at: PanelAt; active: boolean; /** The page says already that the object is gone. */ deleted?: boolean; onheader: (header: {present: boolean; label?: string}) => void} = $props();

  // One whose tab may come and go is evaluated behind the others too.
  const panel = usePanel(() => ({entry, at, shown: active || entry.depends || entry.ahead === true}));
  const {store} = panel;
  const model = $derived(store.model);
  // Drawn when it is first looked at: a big one would hold up the page.
  let seen = $state(false);
  $effect.pre(() => {
    seen ||= active;
  });

  $effect(() => {
    const phase = store.status.phase;
    const header = model
      ? {present: true, label: model.label}
      : phase === "live"
        ? {present: false}
        : // Its reason is in the panel, so the tab has to be there.
          phase === "error" || phase === "failed" || phase === "unavailable"
          ? {present: true}
          : undefined;
    if (header) {
      untrack(() => onheader(header));
    }
  });
</script>

<div class="h-full flex flex-col overflow-hidden" data-template-tab={entry.key}>
  {#if !deleted}<PanelNote {panel} />{/if}
  <div class="flex-1 min-h-0 overflow-auto p-4">
    {#if model?.blocks && seen}
      <svelte:boundary>
        <Panel {model} plugin={entry.plugin} scope={panel.scope} place={panel.place} {...panel.handlers} />
        {#snippet failed(_error, reset)}
          <p role="alert" class="text-sm text-destructive">
            {entry.plugin === APP ? "This view" : `This view of the plugin ${entry.plugin}`} could not be drawn.
            <button type="button" class="underline" onclick={reset}>Try again</button>
          </p>
        {/snippet}
      </svelte:boundary>
    {:else if ["connecting", "reconnecting", "loading"].includes(store.status.phase)}
      <div role="status" aria-label="Loading" class="plugin-ui"><BlockState type="fields" state="pending" /></div>
    {/if}
  </div>
</div>
