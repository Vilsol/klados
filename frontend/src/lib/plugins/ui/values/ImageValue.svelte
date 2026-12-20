<script lang="ts">
  import type {ValueImage} from "../model";

  // Only the plugin's own assets, same origin (PLUGIN_UI.md 4.3.15); the host
  // guarantees the path, and anything else draws the alt text rather than
  // asking a third party for the image.
  let {value}: {value: ValueImage} = $props();
  const SIZE = {s: "h-4", m: "h-8", l: "h-16"} as const;
  const src = $derived(value.src ?? "");
  const local = $derived(src.startsWith("/plugins/") && !src.includes(".."));
</script>

{#if local}
  <img {src} alt={value.alt ?? ""} title={value.tooltip} loading="lazy" class="inline-block w-auto align-middle {SIZE[value.size ?? 'm']}" />
{:else}
  <span class="text-muted" title="Image not from the plugin's assets">{value.alt ?? ""}</span>
{/if}
