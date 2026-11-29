<script lang="ts">
  let {params = {}}: {params?: Record<string, string>} = $props();
</script>

<div data-page="windowed">{params.gvr}</div>
