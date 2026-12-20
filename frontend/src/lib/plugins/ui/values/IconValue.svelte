<script lang="ts">
  import type {ValueIcon} from "../model";
  import Icon from "./Icon.svelte";
  import {TONE_TEXT} from "./tones";

  let {value}: {value: ValueIcon} = $props();
</script>

<span class="inline-flex {TONE_TEXT[value.tone ?? '']}" title={value.tooltip}><Icon name={value.icon ?? ""} label={value.label ?? value.icon} size="m" /></span>
