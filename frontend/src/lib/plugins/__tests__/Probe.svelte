<script lang="ts">
  let all: Record<string, unknown> = $props();
  const ctx = $derived(all.ctx as {cluster?: {name?: string}} | undefined);
</script>

<span data-probe={JSON.stringify({value: all.value, inputs: all.inputs, ref: all.ref, cluster: ctx?.cluster?.name, object: all.object, hasObject: "object" in all})}>probe</span>
