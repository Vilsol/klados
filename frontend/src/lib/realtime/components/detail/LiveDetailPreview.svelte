<script lang="ts">
  // What the list row knew, shown until the object watch delivers the object.
  // Same top layout as ResourceDetail (a tab strip with Overview first) so the
  // swap to the full detail moves as little as possible.
  import type {RowPreview} from "../../row-preview";
  import ViewCell from "../ViewCell.svelte";

  let {kind, preview}: {kind: string; preview: RowPreview} = $props();

  const now = Date.now();
</script>

<div class="relative flex flex-col h-full overflow-hidden" data-detail-preview>
  <div class="absolute inset-x-0 top-0 h-0.5 overflow-hidden" aria-hidden="true">
    <div class="loading-bar h-full w-1/3 bg-accent/70"></div>
  </div>

  <div class="flex items-center border-b border-border bg-surface shrink-0 overflow-x-auto">
    <div class="flex items-center border-b-2 border-accent">
      <span class="px-4 py-2 text-xs font-medium whitespace-nowrap text-accent">Overview</span>
    </div>
  </div>

  <div class="flex-1 overflow-auto p-4">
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
  </div>
</div>

<style>
  .loading-bar {
    animation: preview-loading 1.2s ease-in-out infinite;
  }

  @keyframes preview-loading {
    from {
      transform: translateX(-100%);
    }
    to {
      transform: translateX(300%);
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .loading-bar {
      animation: none;
      width: 100%;
      opacity: 0.4;
    }
  }
</style>
