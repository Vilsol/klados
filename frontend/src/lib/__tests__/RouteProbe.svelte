<script lang="ts">
  let {params = {}}: {params?: Record<string, string>} = $props();
</script>

<pre data-testid="route-params">{JSON.stringify(params)}</pre>
