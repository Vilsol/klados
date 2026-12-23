<script lang="ts">
  import {MediaQuery} from "svelte/reactivity";
  import {getTheme} from "$lib/theme.svelte";
  import {keepFocusNear} from "../actions/focus.svelte";
  import {whyOff} from "../actions/state";
  import {getPanel} from "../blocks/context";
  import type {Action, BlockPicture} from "../model";
  import {narrowest, next, source, widest} from "./picture";
  import {PictureState} from "./state.svelte";

  // klados wrote the SVG, from what it understood of the plugin's. Even so it is
  // an image, never markup of the page (PLUGIN_UI.md 4.4.9).
  let {block}: {block: BlockPicture} = $props();
  const panel = getPanel();
  const uid = $props.id();

  const picture = $derived(block.picture);
  const regions = $derived((picture?.regions ?? []).filter((r) => panel.runner.can(r.action)));
  const chosen = $derived(panel.kept(block.k, () => new PictureState()));
  const at = $derived(
    Math.max(
      0,
      regions.findIndex((r) => r.k === chosen.region),
    ),
  );
  let root = $state<HTMLElement>();
  keepFocusNear(
    () => root,
    () => regions,
  );

  const dark = new MediaQuery("(prefers-color-scheme: dark)");
  let ink = $state("currentColor");
  $effect(() => {
    void [getTheme(), dark.current];
    if (root) {
      ink = getComputedStyle(root).color;
    }
  });

  const LINKS: Action["kind"][] = ["open", "navigate", "external"];
  const share = (part: number, of: number) => `${(part / of) * 100}%`;

  function onkeydown(e: KeyboardEvent, i: number) {
    const to = next(regions.length, i, e.key);
    if (to !== undefined) {
      e.preventDefault();
      root?.querySelectorAll("button")[to]?.focus();
    }
  }
</script>

{#if picture}
  <div class="max-w-full overflow-x-auto" dir="ltr">
    <div
      bind:this={root}
      class="relative w-full"
      style="max-width: {widest(picture)}px; min-width: {narrowest(picture)}px; aspect-ratio: {picture.width} / {picture.height}"
    >
      <img src={source(picture.svg, ink)} alt={picture.alt} draggable="false" class="block size-full" />
      {#if regions.length > 0}
        <div role="group" aria-label="In the picture">
          {#each regions as region, i (region.k)}
            {@const off = whyOff(region.action)}
            <button
              type="button"
              role={LINKS.includes(region.action.kind) ? "link" : undefined}
              aria-label={region.label}
              aria-describedby="{uid}-{i}"
              aria-disabled={off ? "true" : undefined}
              title="{region.label}: {off ?? region.action.label}"
              tabindex={i === at ? 0 : -1}
              data-region
              class="absolute rounded-sm outline-offset-0 focus-visible:outline-2 focus-visible:outline-accent {off ? 'cursor-not-allowed' : 'cursor-pointer hover:outline-2 hover:outline-accent/60'}"
              style="left: {share(region.x, picture.width)}; top: {share(region.y, picture.height)}; width: {share(region.w, picture.width)}; height: {share(region.h, picture.height)}"
              onfocus={() => (chosen.region = region.k)}
              onclick={() => off || panel.runner.run(region.action)}
              onkeydown={(e) => onkeydown(e, i)}
            >
              <span id="{uid}-{i}" hidden>{off ?? region.action.label}</span>
            </button>
          {/each}
        </div>
      {/if}
    </div>
  </div>
{/if}
