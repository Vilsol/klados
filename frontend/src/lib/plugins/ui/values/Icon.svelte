<script lang="ts" module>
  import {ICONS} from "./icons";

  export type IconSize = "xs" | "s" | "m" | "l" | "xl";
  const PX: Record<IconSize, number> = {xs: 12, s: 14, m: 16, l: 20, xl: 24};
</script>

<script lang="ts">
  // One of the schema's icon names, drawn from the bundled lucide set. With a
  // label it is an image named by it; without one it is decoration, hidden
  // from assistive technology. A name this renderer lacks draws a dashed box
  // that says so, never a guess.
  let {name, label, size = "s", class: cls = ""}: {name: string; label?: string; size?: IconSize; class?: string} = $props();
  const body = $derived(ICONS[name]);
</script>

{#if body !== undefined}
  <svg
    xmlns="http://www.w3.org/2000/svg"
    viewBox="0 0 24 24"
    width={PX[size]}
    height={PX[size]}
    fill="none"
    stroke="currentColor"
    stroke-width="2"
    stroke-linecap="round"
    stroke-linejoin="round"
    class="inline-block shrink-0 align-middle {cls}"
    role={label ? "img" : undefined}
    aria-label={label || undefined}
    aria-hidden={label ? undefined : "true"}
    data-icon={name}
  >{@html body}</svg>
{:else}
  <span
    class="inline-block shrink-0 align-middle rounded-sm border border-dashed border-muted {cls}"
    style="width: {PX[size]}px; height: {PX[size]}px"
    role={label ? "img" : undefined}
    aria-label={label || undefined}
    aria-hidden={label ? undefined : "true"}
    title="Icon “{name}” is not in this renderer's set"
    data-icon-missing={name}
  ></span>
{/if}
