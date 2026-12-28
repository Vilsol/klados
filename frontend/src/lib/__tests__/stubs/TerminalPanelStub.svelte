<script module lang="ts">
  export const terminalLifecycle: string[] = [];
  /** The containers that the user asked for a shell in. */
  export const terminalAsks: string[] = [];
</script>

<script lang="ts">
  import {onMount} from "svelte";

  let {ask}: {ask?: {container: string}} = $props();
  $effect(() => {
    if (ask) {
      terminalAsks.push(ask.container);
    }
  });

  onMount(() => {
    terminalLifecycle.push("mount");
    return () => terminalLifecycle.push("destroy");
  });
</script>

<div data-testid="terminal-stub">terminal</div>
