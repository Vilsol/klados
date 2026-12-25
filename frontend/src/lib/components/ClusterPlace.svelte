<script lang="ts">
  // A place in a cluster. Going there connects the cluster, and the page is not
  // there before the cluster is: until then this says how it stands. A page that
  // was shown stays, whatever becomes of the connection: it may hold what the
  // user typed, and says by itself that it is behind.
  import {type Snippet, untrack} from "svelte";
  import {push} from "svelte-spa-router";
  import {paths} from "$lib/paths";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {BY_HAND, connectionLabel, problemText} from "$lib/utils/connection";

  // offline: the place has something to show without the cluster.
  let {context, what, offline = false, children}: {context: string | null; what: string; offline?: boolean; children: Snippet} = $props();

  const listed = $derived(clusterStore.byId(context));
  const status = $derived((context && clusterStore.connectionStatus[context]) || "disconnected");
  const problem = $derived(context ? clusterStore.connectionProblem[context] : null);
  const label = $derived(clusterStore.label(context));

  let shown = $state<string | null>(null);
  const waits = $derived(!!listed && !offline && status !== "connected" && shown !== context);

  $effect.pre(() => {
    if (status === "connected") {
      shown = context;
    } else if (shown !== context) {
      shown = null;
    }
  });

  $effect.pre(() => {
    clusterStore.waiting = waits;
    return () => {
      clusterStore.waiting = false;
    };
  });

  const id = $derived(listed?.id);
  $effect(() => {
    if (id) {
      untrack(() => void clusterStore.visit(id));
    }
  });

  const main = "px-3 py-1.5 text-sm rounded bg-accent text-accent-fg hover:opacity-90 transition-opacity";
  const other = "px-3 py-1.5 text-sm rounded border border-border hover:bg-surface-hover transition-colors";
</script>

{#if !waits || !context}
  {@render children()}
{:else}
  <div class="p-6 max-w-xl flex flex-col gap-3" role="status" data-context-gate={status} data-connection-problem={status === "error" ? problem?.kind : undefined}>
    {#if status === "connecting"}
      <h1 class="text-base font-medium">Connecting to {label}…</h1>
      <p class="text-sm text-muted break-words">{problem ? problem.message : `You will see ${what} as soon as the cluster answers.`}</p>
      <div>
        <button type="button" class={other} onclick={() => clusterStore.disconnect(context)}>Cancel</button>
      </div>
    {:else if status === "error"}
      {@const none = !problem || problem.kind === "kubeconfig"}
      <h1 class="text-base font-medium">{none ? `Klados cannot connect to ${label}` : `${label}: ${connectionLabel(status, problem)}`}</h1>
      {#if problem}
        <p class="text-sm text-muted break-words">{problemText(status, problem)}</p>
      {/if}
      <div class="flex gap-2">
        <button type="button" class={main} onclick={() => clusterStore.connect(context)}>{none ? "Try again" : "Retry now"}</button>
        {#if problem?.kind === "certificate"}
          <button type="button" class={other} onclick={() => push(paths.clusterSettings(context, "tls"))}>About TLS verification</button>
        {/if}
      </div>
    {:else}
      <h1 class="text-base font-medium">{label} is not connected</h1>
      <p class="text-sm text-muted">{listed?.byHand ? BY_HAND : "Connect to see what is in the cluster."}</p>
      <div>
        <button type="button" class={main} onclick={() => clusterStore.connect(context)}>Connect</button>
      </div>
    {/if}
  </div>
{/if}
