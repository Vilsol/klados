<script lang="ts">
  import PluginMark from "../PluginMark.svelte";
  import type {TemplateEntry} from "../template-entry";
  import ActionButton from "../ui/actions/ActionButton.svelte";
  import ActionScope from "./ActionScope.svelte";
  import type {PanelAt} from "./handlers";
  import {TOOLBAR_BUTTON, TOOLBAR_SIZE} from "./toolbar-button";
  import {usePanel} from "./use-panel.svelte";

  // An objectAction template, among the buttons of the detail page.
  let {entry, at}: {entry: TemplateEntry; at: PanelAt} = $props();
  const panel = usePanel(() => ({entry, at, shown: true}));
  const {store} = panel;
  const action = $derived(store.model?.action);
  const phase = $derived(store.status.phase);
  // Until there is a model to act on, the button says so.
  const blocked = $derived(phase === "live" || phase === "stale" ? undefined : store.status.message || "Not available now");
  const absent = $derived(store.model ? !action : phase === "live" || (entry.depends && phase !== "error"));
</script>

{#if !absent}
  <span class="plugin-ui inline-flex items-center gap-1" data-template-action={entry.key}>
    <PluginMark plugin={entry.plugin} />
    {#if action}
      <ActionScope {panel} plugin={entry.plugin}>
        {#snippet children(runner)}{#if runner.can(action)}<ActionButton {action} {blocked} small size={TOOLBAR_SIZE} />{/if}{/snippet}
      </ActionScope>
    {:else}
      <button type="button" class={TOOLBAR_BUTTON} disabled title={store.status.message || undefined} aria-busy={phase === "loading" ? "true" : undefined}>{entry.label || entry.id}</button>
    {/if}
  </span>
{/if}
