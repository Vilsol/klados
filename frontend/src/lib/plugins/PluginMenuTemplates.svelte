<script lang="ts">
  import Part from "$lib/components/Part.svelte";
  import type {RealtimeClient} from "$lib/realtime/client";
  import type {PanelAt} from "./panels/handlers";
  import {MENU_ROW} from "./panels/menu-row";
  import {renderer} from "./panels/renderer.svelte";
  import {slotRegistry} from "./slots.svelte.js";

  // The contextMenu templates of a row's kind. They stand last in the menu, so
  // that an entry that turns out not to apply moves none of the app's own.
  let {at, client, onclose}: {at: PanelAt; client?: RealtimeClient; onclose: () => void} = $props();

  const entries = $derived(slotRegistry.getTemplates("contextMenu", at.gvr));
  const groups = $derived([...new Set(entries.map((t) => t.group ?? ""))]);
</script>

{#each groups as group (group)}
  {@const r = renderer.use()}
  <div role="group" aria-label={group || undefined} class="hidden has-[[role=menuitem]]:block border-t border-border mt-1 pt-1">
    {#if group}<div dir="auto" class="px-3 py-0.5 text-xs text-muted">{group}</div>{/if}
    {#each entries.filter((t) => (t.group ?? "") === group) as entry (entry.key)}
      {#if r}
        <Part name="what the plugin {entry.plugin} has here" line class="max-w-64 border-b-0"><r.MenuPanel {entry} {at} {client} {onclose} /></Part>
      {:else}
        <div role="menuitem" aria-disabled="true" tabindex="-1" class="{MENU_ROW} text-muted">{entry.label || "…"}{renderer.failed ? ": could not be loaded" : ""}</div>
      {/if}
    {/each}
  </div>
{/each}
