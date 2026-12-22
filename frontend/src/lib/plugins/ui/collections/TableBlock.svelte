<script lang="ts">
  import type {BlockTable} from "../model";
  import RowsTable from "./RowsTable.svelte";
  import ViewTableBlock from "./ViewTableBlock.svelte";

  let {block}: {block: BlockTable} = $props();
</script>

{#if block.source === "view"}<ViewTableBlock {block} />{:else}<RowsTable {block} />{/if}
