<script lang="ts">
  import {TriangleAlert} from "lucide-svelte";
  import type {KubeconfigIssues} from "$lib/stores/cluster.svelte";

  let {issues}: {issues: KubeconfigIssues} = $props();

  // Every context is listed since contexts have ids, so a context of the same
  // name as an earlier file's is not hidden: issues.shadowed is not shown
  // (task 9 of docs/KUBECONFIG_IDENTITY.md removes it).

  let open = $state(false);
  let root = $state<HTMLElement>();
  const count = $derived(issues.errors.length);

  $effect(() => {
    if (!open) {
      return;
    }
    const close = (e: MouseEvent) => {
      if (!root?.contains(e.target as Node)) {
        open = false;
      }
    };
    window.addEventListener("click", close);
    return () => window.removeEventListener("click", close);
  });
</script>

{#if count > 0}
  <div class="relative" bind:this={root}>
    <button
      type="button"
      onclick={() => open = !open}
      aria-expanded={open}
      class="flex items-center gap-1 px-2 py-0.5 text-xs rounded border border-yellow-500/30 bg-yellow-500/10 text-yellow-500 hover:bg-yellow-500/20 transition-colors"
    >
      <TriangleAlert size={12} />
      {count} kubeconfig {count === 1 ? "problem" : "problems"}
    </button>
    {#if open}
      <div class="absolute left-0 top-full mt-1 z-30 w-[480px] max-w-[90vw] max-h-80 overflow-auto bg-surface border border-border rounded shadow-lg p-3 text-xs space-y-3">
        {#each issues.errors as e (`${e.path}\0${e.context ?? ""}`)}
          <div>
            <div class="font-medium text-destructive break-all">{e.path}</div>
            <div class="text-muted">{e.context ? `Context "${e.context}": ` : ""}{e.error}</div>
          </div>
        {/each}
      </div>
    {/if}
  </div>
{/if}
