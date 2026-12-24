<script lang="ts">
  import {ShieldOff} from "lucide-svelte";
  import type {KubeContext} from "$lib/stores/cluster.svelte";

  // narrow: only the icon while the container around has no room for more.
  let {context, narrow = false}: {context: KubeContext | undefined; narrow?: boolean} = $props();

  const by = $derived(context?.unverified === "kubeconfig" ? "its kubeconfig" : "its settings");
</script>

{#if context?.unverified}
  <span
    data-unverified={context.unverified}
    title="Nobody checks the certificate of this cluster's API server: TLS verification is skipped by {by}"
    class="inline-flex items-center gap-1 shrink-0 px-1.5 py-0.5 text-xs rounded border border-amber-500/40 bg-amber-500/15 text-amber-600 dark:text-amber-400"
  >
    <ShieldOff size={11} aria-hidden="true" /><span class={narrow ? "sr-only @[11rem]:not-sr-only" : ""}>unverified</span>
  </span>
{/if}
