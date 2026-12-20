<script lang="ts">
  import type {ValueText} from "../model";
  import {TONE_TEXT} from "./tones";

  // maxLines 1 (the default) truncates with an ellipsis and keeps the whole
  // text as the tooltip; the accessible name is always the whole text.
  let {value}: {value: ValueText} = $props();
  const lines = $derived(value.maxLines ?? 1);
</script>

<span
  class="{TONE_TEXT[value.tone ?? '']} {value.mono ? 'font-mono' : ''} {lines === 1 ? 'inline-block max-w-full truncate align-bottom' : lines === 0 ? 'whitespace-pre-wrap break-words' : 'clamp'}"
  style={lines > 1 ? `-webkit-line-clamp: ${lines}` : undefined}
  title={value.tooltip ?? (lines === 0 ? undefined : value.text)}
>{value.text}</span>

<style>
  .clamp {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    overflow: hidden;
    overflow-wrap: anywhere;
  }
</style>
