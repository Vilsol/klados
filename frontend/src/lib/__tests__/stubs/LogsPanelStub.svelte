<script module lang="ts">
  export const logsLifecycle: string[] = [];
</script>

<script lang="ts">
  import {onMount} from "svelte";

  onMount(() => {
    logsLifecycle.push("mount");
    return () => logsLifecycle.push("destroy");
  });
</script>

<div data-testid="logs-stub">logs</div>
