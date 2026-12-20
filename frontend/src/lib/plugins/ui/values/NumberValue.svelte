<script lang="ts">
  import type {ValueNumber} from "../model";
  import {TONE_TEXT} from "./tones";

  let {value}: {value: ValueNumber} = $props();
</script>

<span class="tabular-nums {TONE_TEXT[value.tone ?? '']}" title={value.tooltip}>{value.text ?? String(value.value ?? "")}</span>
