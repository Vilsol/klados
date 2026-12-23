<script lang="ts">
  import type {ValueChips, ValueLabels} from "../model";

  // The last item of a list of chips: how many it lacks, and a click for more.
  let {value, onmore}: {value: ValueChips | ValueLabels; onmore?: (k: string, next: string) => void} = $props();
</script>

{#if value.more}
  <li class="text-xs text-muted self-center">
    {#if value.k && value.next && onmore}
      {@const {k, next} = value}
      <button
        type="button"
        class="min-h-6 px-1 text-accent rounded-sm cursor-pointer hover:underline focus-visible:outline-2 focus-visible:outline-accent"
        title="Show {next - (value.items?.length ?? 0)} more"
        onclick={(e) => {
          e.stopPropagation();
          onmore(k, String(next));
        }}>+{value.more} more</button
      >
    {:else}<span title="{value.more} more not shown">+{value.more} more</span>{/if}
  </li>
{/if}
