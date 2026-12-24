<script lang="ts">
  import {clusterStore} from "$lib/stores/cluster.svelte";

  // What became of the setting that skipped TLS verification for all clusters at
  // once, until somebody has read it.
  const text = $derived(clusterStore.kubeconfigIssues.tlsNotice);
</script>

{#if text}
  <div role="status" data-tls-notice class="flex items-center gap-3 px-4 py-1.5 text-xs border-b border-border shrink-0 bg-amber-500/15 text-fg">
    <span class="min-w-0 break-words">{text}</span>
    <button type="button" class="ml-auto shrink-0 px-2 py-0.5 rounded border border-current hover:opacity-80" onclick={() => clusterStore.dismissTLSNotice()}>Understood</button>
  </div>
{/if}
