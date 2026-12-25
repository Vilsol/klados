<script lang="ts">
  import {push} from "svelte-spa-router";
  import {paths} from "$lib/paths";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {BY_HAND, connectionLabel, problemText} from "$lib/utils/connection";

  // What is wrong with the cluster on screen, for as long as it is, unless the
  // page is not there for it and says so itself.
  const ctx = $derived(clusterStore.waiting ? null : clusterStore.activeContext);
  const status = $derived((ctx && clusterStore.connectionStatus[ctx]) || "disconnected");
  const problem = $derived(ctx && status !== "disconnected" ? clusterStore.connectionProblem[ctx] : null);
  const usable = $derived(status === "connected");
  const action = "shrink-0 px-2 py-0.5 rounded border border-current hover:opacity-80";
</script>

{#if ctx && problem}
  <div
    role="status"
    data-connection-problem={problem.kind}
    class="flex items-center gap-3 px-4 py-1.5 text-xs border-b border-border shrink-0 {usable ? 'bg-amber-500/15 text-amber-500' : 'bg-destructive/15 text-destructive'}"
  >
    <span class="min-w-0 break-words">
      <span class="font-semibold">{clusterStore.label(ctx)}: {connectionLabel(status, problem)}.</span>
      {problemText(status, problem)}
    </span>
    {#if status === "error" && problem.kind === "certificate"}
      <button type="button" class="ml-auto {action}" onclick={() => push(paths.clusterSettings(ctx, "tls"))}>About TLS verification</button>
    {/if}
    {#if status === "error"}
      <button type="button" class="{problem.kind === 'certificate' ? '' : 'ml-auto'} {action}" onclick={() => clusterStore.connect(ctx)}>Retry now</button>
    {/if}
  </div>
{:else if ctx && ctx === clusterStore.place && status === "disconnected"}
  <div role="status" data-disconnected class="flex items-center gap-3 px-4 py-1.5 text-xs border-b border-border shrink-0 bg-surface text-muted">
    <span class="min-w-0 break-words">
      <span class="font-semibold text-fg">{clusterStore.label(ctx)} is not connected.</span>
      {clusterStore.byId(ctx)?.byHand ? BY_HAND : ""}
    </span>
    <button type="button" class="ml-auto {action}" onclick={() => clusterStore.connect(ctx)}>Connect</button>
  </div>
{/if}
