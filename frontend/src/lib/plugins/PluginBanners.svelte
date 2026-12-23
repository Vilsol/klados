<script module lang="ts">
  import {SvelteSet} from "svelte/reactivity";

  /** What the user put away, by cluster, kind and template, for as long as the window lives. */
  const away = new SvelteSet<string>();
</script>

<script lang="ts">
  import {renderer} from "./panels/renderer.svelte";
  import {windowAt} from "./panels/window-at";
  import {slotRegistry} from "./slots.svelte.js";

  // The listBanner templates of a kind, above its list.
  let {context, gvr, aimed = false}: {context: string; gvr: string; /** Somebody is about to click on a row (Pointing). */ aimed?: boolean} = $props();
  const key = (template: string) => JSON.stringify([context, gvr, template]);
  const entries = $derived(slotRegistry.getTemplates("listBanner", gvr).filter((t) => !away.has(key(t.key))));
</script>

{#each entries as entry (entry.key)}
  {@const r = renderer.use()}
  {#if r}<r.BannerPanel {entry} at={windowAt(context, gvr)} {aimed} onclose={() => away.add(key(entry.key))} />{/if}
{/each}
