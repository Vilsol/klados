<script lang="ts" module>
  /** How often each probe did work: drawn, and re-evaluated for a new model. */
  export const work: Record<string, number> = {};
</script>

<script lang="ts">
  import type {Block} from "../../model";

  let {block}: {block: Block} = $props();
  const text = $derived.by(() => {
    work[block.k] = (work[block.k] ?? 0) + 1;
    return JSON.stringify(block);
  });
</script>

<output data-probe={block.k}>{text}</output>
