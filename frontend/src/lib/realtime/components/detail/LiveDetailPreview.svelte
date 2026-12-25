<script lang="ts">
  // What the list row knew, shown until the object watch delivers the object.
  // Same top layout as ResourceDetail (a tab strip with Overview first) so the
  // swap to the full detail moves as little as possible.
  import type {RowPreview} from "../../row-preview";
  import RowFields from "./RowFields.svelte";

  let {kind, preview, elsewhere = false}: {kind: string; preview: RowPreview; /** The object opens at another tab than its Overview. */ elsewhere?: boolean} = $props();
</script>

<div class="relative flex flex-col h-full overflow-hidden" data-detail-preview>
  <div class="absolute inset-x-0 top-0 h-0.5 overflow-hidden" aria-hidden="true">
    <div class="loading-bar h-full w-1/3 bg-accent/70"></div>
  </div>

  <div class="flex items-center border-b border-border bg-surface shrink-0 overflow-x-auto">
    <div class="flex items-center border-b-2 {elsewhere ? 'border-transparent' : 'border-accent'}">
      <span class="px-4 py-2 text-xs font-medium whitespace-nowrap {elsewhere ? 'text-muted' : 'text-accent'}">Overview</span>
    </div>
  </div>

  <div class="flex-1 overflow-auto p-4">
    {#if !elsewhere}<RowFields {kind} {preview} />{/if}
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
