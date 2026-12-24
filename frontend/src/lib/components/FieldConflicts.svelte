<script lang="ts">
  import type {FieldConflict} from "$lib/utils/manifest";
  import {visibleName} from "$lib/utils/visible";

  let {conflicts, label}: {conflicts: FieldConflict[]; label: string} = $props();
</script>

{#snippet value(json: string | undefined)}
  {#if json}<code class="font-mono break-words">{visibleName(json)}</code>{:else}<span class="text-muted">not set</span>{/if}
{/snippet}

<table class="w-full table-fixed text-xs text-start" aria-label={label}>
  <thead>
    <tr class="text-muted">
      {#each ["Field", "Managed by", "Now", "Would become"] as head}<th scope="col" class="text-start font-medium pe-3 py-1">{head}</th>{/each}
    </tr>
  </thead>
  <tbody>
    {#each conflicts as c}
      <tr class="align-top border-t border-border">
        <th scope="row" class="text-start font-mono font-normal break-words pe-3 py-1">{visibleName(c.field)}</th>
        <td class="break-words pe-3 py-1">{visibleName(c.manager)}</td>
        {#if c.hidden}
          <td colspan="2" class="text-muted py-1">They differ. {c.unnamed ? "Only another version of the kind has this field, so it can be taken over, and not left out. To leave it as it is, cancel, and remove what stands for it from the text." : "The values are not shown."}</td>
        {:else}
          <td class="pe-3 py-1">{@render value(c.from)}</td>
          <td class="py-1">{@render value(c.to)}</td>
        {/if}
      </tr>
    {/each}
  </tbody>
</table>
