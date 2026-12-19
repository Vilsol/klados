<script lang="ts">
  import type {ValueTime} from "../model";
  import {clockNow} from "./clock";
  import {absoluteTime, dateOnly, relativeTime, relativeWords} from "./format";
  import {TONE_TEXT} from "./tones";

  // ViewCell draws its age column through this component (table mode), so a
  // change here changes every list. now comes from the parent when it has a
  // clock of its own, as the list does; otherwise from the shared clock.
  let {value, now, table = false}: {value: ValueTime; now?: number; table?: boolean} = $props();
</script>

{#if value.format === "absolute" || value.format === "date"}
  <time
    class={TONE_TEXT[value.tone ?? ""]}
    datetime={value.at}
    title={value.tooltip ?? relativeWords(value.at ?? "", now ?? clockNow())}
  >{value.format === "date" ? dateOnly(value.at ?? "") : absoluteTime(value.at ?? "")}</time>
{:else if value.format === "both"}
  <time
    class={TONE_TEXT[value.tone ?? ""]}
    datetime={value.at}
    title={value.tooltip}
    aria-label="{relativeWords(value.at ?? '', now ?? clockNow())}, {absoluteTime(value.at ?? '')}"
  >{relativeTime(value.at ?? "", now ?? clockNow(), table)} <span class="text-muted">({absoluteTime(value.at ?? "")})</span></time>
{:else}
  <time
    class={value.tone ? TONE_TEXT[value.tone] : table ? "text-muted" : ""}
    datetime={value.at}
    title={value.tooltip ?? absoluteTime(value.at ?? "")}
    aria-label={relativeWords(value.at ?? "", now ?? clockNow())}
  >{relativeTime(value.at ?? "", now ?? clockNow(), table)}</time>
{/if}
