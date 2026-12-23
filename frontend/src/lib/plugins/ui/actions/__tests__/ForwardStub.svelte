<script lang="ts">
  let {onclose, ...prefills}: {onclose: () => void; [prefill: string]: unknown} = $props();
</script>

<div data-testid="dialog">{JSON.stringify(prefills)}</div>
<button onclick={onclose}>Cancel</button>
