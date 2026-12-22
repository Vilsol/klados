<script lang="ts">
  import {Puzzle} from "lucide-svelte";

  // klados' own word on whose the text beside it is. It stays whole however
  // long that is.
  let {plugin, named = false}: {plugin: string; /** With the name, not only in the tooltip. */ named?: boolean} = $props();
</script>

<span class="inline-flex items-center gap-1 text-xs text-muted shrink-0 max-w-48" title="From the plugin {plugin}" data-plugin-mark={plugin}>
  <Puzzle size={12} class="shrink-0" aria-hidden="true" />
  {#if named}<span class="truncate">Plugin {plugin}</span>{:else}<span class="sr-only">Plugin {plugin}</span>{/if}
</span>
