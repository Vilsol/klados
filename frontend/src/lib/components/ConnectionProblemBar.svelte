<script lang="ts">
  import {push} from "svelte-spa-router";
  import {paths} from "$lib/paths";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {connectionLabel} from "$lib/utils/connection";

  // What is wrong with the cluster on screen, for as long as it is.
  const ctx = $derived(clusterStore.activeContext);
  const status = $derived((ctx && clusterStore.connectionStatus[ctx]) || "disconnected");
  const problem = $derived(ctx && status !== "disconnected" ? clusterStore.connectionProblem[ctx] : null);
  const usable = $derived(status === "connected");
</script>

{#if ctx && problem}
  <div
    role="status"
    data-connection-problem={problem.kind}
    class="flex items-center gap-3 px-4 py-1.5 text-xs border-b border-border shrink-0 {usable ? 'bg-amber-500/15 text-amber-500' : 'bg-destructive/15 text-destructive'}"
  >
    <span class="min-w-0 break-words">
      <span class="font-semibold">{clusterStore.label(ctx)}: {connectionLabel(status, problem)}.</span>
      {problem.message}{#if status === "error" && (problem.kind === "unreachable" || problem.kind === "certificate")}. Klados keeps trying.{:else if problem.kind === "unauthorized"}. Log in again as you do for kubectl: Klados takes the new credentials by itself.{/if}
    </span>
    {#if status === "error" && problem.kind === "certificate"}
      <button type="button" class="ml-auto shrink-0 px-2 py-0.5 rounded border border-current hover:opacity-80" onclick={() => push(paths.clusterSettings(ctx, "tls"))}>About TLS verification</button>
    {/if}
    {#if status === "error"}
      <button type="button" class="{problem.kind === 'certificate' ? '' : 'ml-auto'} shrink-0 px-2 py-0.5 rounded border border-current hover:opacity-80" onclick={() => clusterStore.connect(ctx)}>Retry now</button>
    {/if}
  </div>
{/if}
