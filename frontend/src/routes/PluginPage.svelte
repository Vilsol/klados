<script lang="ts">
  import {push, router} from "svelte-spa-router";
  import {isPagePath, pageParams, paths} from "$lib/paths";
  import {renderer} from "$lib/plugins/panels/renderer.svelte";
  import {windowAt} from "$lib/plugins/panels/window-at";
  import {slotRegistry} from "$lib/plugins/slots.svelte.js";
  import {clusterStore} from "$lib/stores/cluster.svelte";

  // A page of a plugin (docs/PLUGIN_UI.md 4.11), for as long as the plugin has it.
  let {params = {}}: {params?: Record<string, string>} = $props();
  const ctx = $derived(params.ctx ?? "");
  const plugin = $derived(params.plugin ?? "");
  const entry = $derived(slotRegistry.getTemplates("page").find((t) => t.plugin === plugin && t.id === params.page));
  const installed = $derived(slotRegistry.statuses?.[plugin]);
  const gone = $derived.by(() => {
    if (!installed) {
      return `The plugin ${plugin} is not installed.`;
    }
    if (installed.status === "disabled") {
      return `The plugin ${plugin} is turned off.`;
    }
    return installed.status === "active" ? `The plugin ${plugin} has no page “${params.page}”.` : `The plugin ${plugin} does not run now: ${installed.error || installed.status}`;
  });

  // On the way to another route the address is that one's already.
  let query = "";
  const given = $derived.by(() => {
    if (isPagePath(router.location, plugin, params.page ?? "")) {
      query = router.querystring ?? "";
    }
    return pageParams(query);
  });

  $effect(() => {
    if (ctx) {
      clusterStore.setActiveContext(ctx);
    }
  });
</script>

{#if entry}
  {@const r = renderer.use()}
  {#if r}
    {#key entry.key}<r.PagePanel {entry} at={windowAt(ctx)} params={given} />{/key}
  {:else if renderer.failed}
    <p role="alert" class="p-6 text-sm text-destructive">
      The page could not be loaded. <button type="button" class="underline" onclick={() => renderer.retry()}>Try again</button>
    </p>
  {/if}
{:else if !slotRegistry.statuses}
  <div role="status" class="p-6 text-sm text-muted">Loading plugins…</div>
{:else}
  <div class="p-6 max-w-xl flex flex-col gap-3" data-plugin-page="gone">
    <h1 class="text-base font-medium">This page is not there</h1>
    <p class="text-sm text-muted break-words">{gone}</p>
    <div class="flex gap-2">
      <button type="button" class="px-3 py-1.5 text-sm rounded bg-accent text-accent-fg hover:opacity-90 transition-opacity" onclick={() => push(paths.cluster(ctx))}>Cluster overview</button>
      <button type="button" class="px-3 py-1.5 text-sm rounded border border-border hover:bg-surface-hover transition-colors" onclick={() => push("/plugins")}>Plugins</button>
    </div>
  </div>
{/if}
