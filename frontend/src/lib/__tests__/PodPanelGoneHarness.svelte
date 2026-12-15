<script lang="ts">
  import LogsPanel from "$lib/components/panels/LogsPanel.svelte";
  import TerminalPanel from "$lib/components/panels/TerminalPanel.svelte";
  import type {KubernetesResource} from "$lib/types";

  // rerender() replaces the whole props object, so every prop read looks
  // changed; through a parent's derived values only clusterGone changes.
  let {panel, obj, clusterGone}: {panel: "logs" | "terminal"; obj: Record<string, KubernetesResource>; clusterGone: boolean} = $props();
  const current = $derived(obj);
  const gone = $derived(clusterGone);
</script>

{#if panel === "logs"}
  <LogsPanel obj={current} ctxName="ctx" namespace="default" name="mypod" clusterGone={gone} />
{:else}
  <TerminalPanel obj={current} ctxName="ctx" namespace="default" name="mypod" clusterGone={gone} />
{/if}
