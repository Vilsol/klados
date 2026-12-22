<script lang="ts">
  import {untrack} from "svelte";
  import type {Block} from "../model";
  import BlockState from "./BlockState.svelte";

  // A component threw. The block's next model gets a fresh try.
  let {block, error, reset}: {block: Block; error: unknown; reset: () => void} = $props();
  const failed = untrack(() => block);
  $effect(() => {
    if (block !== failed) {
      untrack(reset);
    }
  });
</script>

<BlockState type={block.t} state="error" error={error instanceof Error ? error.message : String(error)} />
