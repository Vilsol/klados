<script module lang="ts">
  export const pageLifecycle: string[] = [];
</script>

<script lang="ts">
  import {onMount} from "svelte";

  let {params = {}}: {params?: Record<string, string>} = $props();

  onMount(() => {
    pageLifecycle.push(`mount ${params.ctx}`);
    return () => pageLifecycle.push("destroy");
  });
</script>

<div data-testid="page-stub">{params.ctx}/{params.gvr}</div>
