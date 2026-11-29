<script lang="ts">
  let all: Record<string, unknown> = $props();
</script>

<button type="button" data-menu-item={JSON.stringify({ref: all.ref, resource: all.resource, hasClose: typeof all.onclose === "function", hasCtx: !!all.ctx})}>item</button>
