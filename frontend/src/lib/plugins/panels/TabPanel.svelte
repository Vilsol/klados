<script lang="ts">
  import {type Snippet, untrack} from "svelte";
  import type {TemplateEntry} from "../template-entry";
  import type {PanelAt} from "./handlers";
  import PanelBody from "./PanelBody.svelte";
  import PanelNote from "./PanelNote.svelte";
  import {usePanel} from "./use-panel.svelte";

  // A detailTab template. onheader tells the tab bar what only the panel
  // knows: whether the tab appears for this object, and its label.
  let {
    entry,
    at,
    active,
    deleted = false,
    waiting,
    onheader,
  }: {entry: TemplateEntry; at: PanelAt; active: boolean; /** The page says already that the object is gone. */ deleted?: boolean; /** Stands there until there is something. */ waiting?: Snippet; onheader: (header: {present: boolean; label?: string}) => void} = $props();

  // One whose tab may come and go is evaluated behind the others too.
  const panel = usePanel(() => ({entry, at, shown: active || entry.depends || entry.ahead === true, visible: active}));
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
    {#if waiting && !model && panel.loading}{@render waiting()}{:else if seen || !model}<PanelBody {panel} plugin={entry.plugin} />{/if}
  </div>
</div>
