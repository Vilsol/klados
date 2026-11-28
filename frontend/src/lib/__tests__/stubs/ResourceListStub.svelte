<script lang="ts">
  import type {KubernetesResource} from "$lib/types";

  let {items = [], onselect}: {items?: KubernetesResource[]; onselect?: (item: KubernetesResource) => void} = $props();
</script>

{#each items as item (item.metadata?.uid)}
  <button type="button" onclick={() => onselect?.(item)}>select {item.kind}/{item.metadata?.name}</button>
{/each}
