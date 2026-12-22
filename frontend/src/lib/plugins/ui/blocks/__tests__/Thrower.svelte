<script lang="ts">
  import type {BlockTree} from "../../model";

  let {block}: {block: BlockTree} = $props();
  const depth = $derived.by(() => {
    if (block.expandDepth === 13) {
      throw new Error("thirteen");
    }
    return block.expandDepth;
  });
</script>

<p>depth {depth}</p>
