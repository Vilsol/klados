<script lang="ts">
  import type {ValueQuantity} from "../model";
  import {TONE_TEXT} from "./tones";

  // The host formats the text ("1.5 / 4 GiB"); the tooltip shows the raw quantities.
  let {value}: {value: ValueQuantity} = $props();
</script>

<span dir="auto" class="tabular-nums {TONE_TEXT[value.tone ?? '']}" title={value.tooltip ?? (value.of ? `${value.raw} / ${value.of}` : value.raw)}>{value.text ?? value.raw}</span>
