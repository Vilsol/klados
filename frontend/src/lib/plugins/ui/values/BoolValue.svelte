<script lang="ts">
  import type {ValueBool} from "../model";
  import Icon from "./Icon.svelte";
  import {TONE_TEXT} from "./tones";

  // The word carries the meaning; the check or cross is decoration.
  let {value}: {value: ValueBool} = $props();
</script>

<span class="inline-flex items-center gap-1 {TONE_TEXT[value.tone ?? '']}" title={value.tooltip}
  ><Icon name={value.value ? "check" : "x"} />{value.text ?? (value.value ? "Yes" : "No")}</span
>
