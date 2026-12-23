<script lang="ts">
  import {ChevronFirst, ChevronLast, ChevronLeft, ChevronRight} from "lucide-svelte";

  // Which rows of a paged table these are, and the way to the others.
  let {name, offset, count, found, size, ongo}: {name: string; offset: number; count: number; found: number; size: number; ongo?: (offset: number) => void} = $props();
  const last = $derived(Math.max(0, Math.ceil(found / size) - 1) * size);
  const atStart = $derived(offset <= 0);
  const atEnd = $derived(offset + count >= found);
  const steps = $derived([
    {says: "First rows", icon: ChevronFirst, to: 0, off: atStart},
    {says: "Previous rows", icon: ChevronLeft, to: Math.max(0, offset - size), off: atStart},
    {says: "Next rows", icon: ChevronRight, to: offset + count, off: atEnd},
    {says: "Last rows", icon: ChevronLast, to: last, off: atEnd},
  ]);
</script>

<div role="group" aria-label="Pages of {name}" class="flex items-center gap-1 text-xs text-muted">
  <p role="status">Rows {(offset + 1).toLocaleString()} to {(offset + count).toLocaleString()} of {found.toLocaleString()}</p>
  {#if ongo}
    {#each steps as { says, icon: Icon, to, off } (says)}
      <button
        type="button"
        aria-label={says}
        title={says}
        aria-disabled={off || undefined}
        class="inline-flex items-center justify-center min-w-6 min-h-6 rounded cursor-pointer hover:text-fg hover:bg-surface-hover focus-visible:outline-2 focus-visible:outline-accent aria-disabled:opacity-40 aria-disabled:cursor-default rtl:rotate-180"
        onclick={() => off || ongo(to)}><Icon size={14} aria-hidden="true" /></button
      >
    {/each}
  {/if}
</div>
