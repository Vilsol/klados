<script lang="ts">
  import type {ValueBadge} from "../model";
  import {TONE_BADGE, TONE_FILL} from "./tones";

  // The list's badge: ViewCell draws its badge column through this component,
  // so a change here changes every list (ViewCell.dom.svelte.test.ts).
  let {value}: {value: ValueBadge} = $props();
</script>

{#if value.variant === "dot"}
  <span class="inline-flex items-center gap-1.5" title={value.tooltip}
    ><span class="inline-block w-2.5 h-2.5 rounded-full shrink-0 {TONE_FILL[value.tone ?? '']}" aria-hidden="true"></span>{value.text}</span
  >
{:else}
  <span class="px-1.5 py-0.5 text-xs rounded border {TONE_BADGE[value.tone ?? '']}" title={value.tooltip}>{value.text}</span>
{/if}
