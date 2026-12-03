<script lang="ts">
  import LogsPanel from "$lib/components/panels/LogsPanel.svelte";
  import type {KubernetesResource} from "$lib/types";

  // rerender() replaces the whole props object, so every prop read looks
  // changed; a parent's derived values change only when their value does.
  let {obj, name}: {obj: Record<string, KubernetesResource>; name: string} = $props();
  const current = $derived(obj);
  const podName = $derived(name);
</script>

<LogsPanel obj={current} ctxName="ctx" namespace="default" name={podName} />
