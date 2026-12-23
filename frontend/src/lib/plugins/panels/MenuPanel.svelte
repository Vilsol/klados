<script lang="ts">
  import {ChevronDown, ChevronRight} from "lucide-svelte";
  import type {RealtimeClient} from "$lib/realtime/client";
  import PluginMark from "../PluginMark.svelte";
  import type {TemplateEntry} from "../template-entry";
  import {ActionRunner} from "../ui/actions/runner.svelte";
  import {changesAtOnce, whyOff} from "../ui/actions/state";
  import type {Action} from "../ui/model";
  import {Icon} from "../ui/values";
  import type {PanelAt} from "./handlers";
  import {MENU_ROW} from "./menu-row";
  import {runDetached} from "./run-detached";
  import {usePanel} from "./use-panel.svelte";

  // A contextMenu template: one entry, or several under a heading that opens.
  // klados' mark stands beside it: an entry may be called "Restart", too.
  let {entry, at, client, onclose}: {entry: TemplateEntry; at: PanelAt; client?: RealtimeClient; onclose: () => void} = $props();
  const panel = usePanel(() => ({entry, at, shown: true, client}));
  const {store} = panel;
  const id = $props.id();
  const runner = new ActionRunner(() => panel.handlers);
  const model = $derived(store.model);
  const actions = $derived([...(model?.action ? [model.action] : []), ...(model?.actions ?? [])].filter((a) => runner.can(a)));
  const phase = $derived(store.status.phase);
  const waiting = $derived(!model && (phase === "loading" || phase === "connecting" || phase === "reconnecting"));
  const trouble = $derived(!model && !waiting && phase !== "live" ? store.status.message : "");
  const submenu = $derived((model?.actions?.length ?? 0) > 0);
  let open = $state(false);

  function run(action: Action) {
    runDetached(panel, entry.plugin, action);
    onclose();
  }
</script>

{#snippet item(action: Action)}
  {@const off = whyOff(action)}
  <button
    type="button"
    role="menuitem"
    class="{MENU_ROW} {off ? 'text-muted cursor-not-allowed' : `hover:bg-surface-hover ${action.intent === 'danger' ? 'text-destructive' : ''}`}"
    aria-disabled={off ? "true" : undefined}
    aria-describedby={off ? `${id}-${action.k}` : undefined}
    title={changesAtOnce(action)}
    onclick={() => !off && run(action)}
  >
    {#if action.icon}<Icon name={action.icon} size="s" class="mt-0.5" />{/if}
    <span class="min-w-0">
      <span dir="auto" class="block break-words">{action.label}</span>
      {#if off}<span id="{id}-{action.k}" dir="auto" class="block text-xs text-muted break-words max-w-64">{off}</span>{/if}
    </span>
  </button>
{/snippet}

{#if waiting || trouble}
  <div role="menuitem" aria-disabled="true" aria-busy={waiting ? "true" : undefined} tabindex="-1" class="{MENU_ROW} text-muted" title={trouble || undefined}>
    <span class="min-w-0">
      <span dir="auto" class="block break-words">{entry.label || "…"}</span>
      {#if trouble}<span class="block text-xs break-words max-w-64">{trouble}</span>{/if}
    </span>
  </div>
{:else if submenu && actions.length > 0}
  <div class="flex items-center pe-2">
    <button type="button" role="menuitem" class="{MENU_ROW} hover:bg-surface-hover" aria-expanded={open} aria-controls="{id}-more" onclick={() => (open = !open)}>
      {#if entry.icon}<Icon name={entry.icon} size="s" class="mt-0.5" />{/if}
      <span dir="auto" class="min-w-0 flex-1 break-words">{model?.label || entry.label}</span>
      {#if open}<ChevronDown size={14} class="mt-1 shrink-0" />{:else}<ChevronRight size={14} class="mt-1 shrink-0" />{/if}
    </button>
    <PluginMark plugin={entry.plugin} />
  </div>
  {#if open}
    <div id="{id}-more" role="group" aria-label={model?.label || entry.label} class="ps-3">
      {#each actions as action (action.k)}{@render item(action)}{/each}
    </div>
  {/if}
{:else}
  {#each actions as action (action.k)}
    <div class="flex items-center pe-2">{@render item(action)}<PluginMark plugin={entry.plugin} /></div>
  {/each}
{/if}
