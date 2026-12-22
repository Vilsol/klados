<script lang="ts">
  import type {BlockActions} from "../model";
  import ActionBar from "./ActionBar.svelte";

  let {block}: {block: BlockActions} = $props();
</script>

<ActionBar actions={block.actions ?? []} align={block.align} />
