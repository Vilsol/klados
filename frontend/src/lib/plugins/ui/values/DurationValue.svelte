<script lang="ts">
  import type {ValueDuration} from "../model";
  import {clockNow} from "./clock";
  import {formatDuration, liveSeconds} from "./format";
  import {TONE_TEXT} from "./tones";

  // A fixed duration arrives formatted; a live one (since, until) counts on
  // the renderer's clock.
  let {value, now}: {value: ValueDuration; now?: number} = $props();
  const live = $derived(value.since !== undefined || value.until !== undefined);
</script>

<span class="tabular-nums {TONE_TEXT[value.tone ?? '']}" title={value.tooltip}
  >{live
    ? formatDuration(liveSeconds(value.since, value.until, now ?? clockNow()) ?? 0, value.precision ?? 2)
    : (value.text ?? formatDuration(value.seconds ?? 0, value.precision ?? 2))}</span
>
