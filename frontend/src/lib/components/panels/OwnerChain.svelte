<script lang="ts">
  import {ChevronRight, Link2} from "lucide-svelte";
  import {getOwnerReferences, gvrFromAPIVersion} from "$lib/kubernetes/owners";
  import {GetResource} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {push} from "svelte-spa-router";
  import {paths} from "$lib/paths";

  interface ChainNode {
    gvr: string;
    namespace: string;
    name: string;
    kind: string;
    /** false when the cluster does not serve the kind. */
    served?: boolean;
  }
  /** The owner of obj, or the first one itself. */
  interface Props {
    contextName: string;
    obj?: Record<string, unknown>;
    first?: {gvr?: string; namespace?: string; name: string; kind?: string; served?: boolean};
    onopenresource?: (gvr: string, namespace: string, name: string) => void;
  }
  let {contextName, obj, first, onopenresource}: Props = $props();

  function ownerOf(of: Record<string, unknown> | null | undefined): ChainNode | undefined {
    const refs = getOwnerReferences(of);
    const owner = refs.find((r) => r.controller) ?? refs[0];
    if (!owner) return undefined;
    const kind = clusterStore.resolveOwnerGVR(owner.apiVersion, owner.kind);
    const gvr = kind ?? gvrFromAPIVersion(owner.apiVersion, owner.kind);
    const namespace = (of as {metadata?: {namespace?: string}}).metadata?.namespace ?? "";
    return {gvr, namespace, name: owner.name, kind: owner.kind};
  }

  // The first owner stands there at once, its own owners follow as they are read:
  // again when it changes or when a read failed, not with every version of the
  // object.
  const start = $derived(first ? {gvr: first.gvr ?? "", namespace: first.namespace ?? "", name: first.name, kind: first.kind ?? "", served: first.served} : ownerOf(obj));
  let further = $state<ChainNode[]>([]);
  const chain = $derived(start ? [start, ...further] : []);

  let readFor = "";
  let seq = 0;

  $effect(() => {
    const from = start;
    const ctx = contextName;
    const key = JSON.stringify([ctx, from]);
    if (!ctx || key === readFor) return;
    readFor = key;
    further = [];
    const mine = ++seq;
    (async () => {
      const result: ChainNode[] = [];
      let current = from;
      while (current?.gvr && current.served !== false && result.length < 4) {
        try {
          const owner = (await GetResource(ctx, current.gvr, current.namespace, current.name)) as Record<string, unknown>;
          current = ownerOf(owner);
        } catch {
          if (mine === seq) readFor = "";
          break;
        }
        if (current) result.push(current);
      }
      if (mine === seq) further = result;
    })();
  });

  function navigate(n: ChainNode) {
    if (onopenresource) {
      onopenresource(n.gvr, n.namespace, n.name);
    } else {
      push(paths.detail(contextName, n.gvr, n.namespace, n.name));
    }
  }
</script>

{#if chain.length > 0}
  <div class="flex items-center gap-1 mb-3 text-xs min-w-0 overflow-hidden">
    <Link2 size={11} class="text-muted shrink-0" />
    <span class="text-muted shrink-0 mr-1">Owners</span>
    <div class="flex flex-wrap items-center gap-1 min-w-0 overflow-hidden">
      {#each chain as n, i}
        {#if i > 0}
          <ChevronRight size={11} class="text-muted shrink-0" />
        {/if}
        <button
          type="button"
          disabled={n.served === false}
          class="group flex items-center gap-1.5 min-h-6 px-1.5 py-0.5 rounded border border-border bg-bg hover:border-accent hover:bg-surface-hover transition-colors min-w-0 max-w-[180px]"
          onclick={() => navigate(n)}
          title="{n.kind}/{n.namespace ? `${n.namespace}/` : ''}{n.name}"
        >
          <span class="text-[10px] uppercase tracking-wide text-muted group-hover:text-accent shrink-0">{n.kind}</span>
          <span class="font-mono truncate">{n.name}</span>
        </button>
      {/each}
    </div>
  </div>
{/if}
