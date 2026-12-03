<script module lang="ts">
  export const terminalLifecycle: string[] = [];
</script>

<script lang="ts">
  import {onMount} from "svelte";

  onMount(() => {
    terminalLifecycle.push("mount");
    return () => terminalLifecycle.push("destroy");
  });
</script>

<div data-testid="terminal-stub">terminal</div>
