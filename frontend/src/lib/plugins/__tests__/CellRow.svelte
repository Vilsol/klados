<script lang="ts">
  import type {ComponentProps} from "svelte";
  import ViewCell from "$lib/realtime/components/ViewCell.svelte";

  let {cells}: {cells: ComponentProps<typeof ViewCell>[]} = $props();
</script>

{#each cells as c, i (i)}
  <div data-col={c.column.id}><ViewCell {...c} /></div>
{/each}
