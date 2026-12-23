<script lang="ts">
  import type {RowPreview} from "../../row-preview";
  import ViewCell from "../ViewCell.svelte";

  // What the list row knew of an object, until there is more.
  let {kind, preview}: {kind: string; preview: RowPreview} = $props();
  const now = Date.now();
</script>

<dl class="grid grid-cols-[minmax(6rem,max-content)_1fr] gap-x-4 gap-y-2 text-xs">
  {#if kind}
    <dt class="text-muted">Kind</dt>
    <dd class="min-w-0 truncate">{kind}</dd>
  {/if}
  {#each preview.cells as {column, cell, health} (column.id)}
    <dt class="text-muted truncate">{column.name}</dt>
    <dd class="min-w-0 truncate">
      <ViewCell {cell} {column} {now} {health} />
    </dd>
  {/each}
</dl>
<p role="status" class="mt-4 text-xs text-muted">Loading details…</p>
