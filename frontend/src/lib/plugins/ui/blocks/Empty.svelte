<script lang="ts">
  import type {Empty} from "../model";
  import EmptyStateBlock from "./EmptyStateBlock.svelte";

  // What a collection or a repeat without items shows.
  let {empty}: {empty: Empty} = $props();
</script>

{#if typeof empty !== "string"}
  <EmptyStateBlock block={empty} />
{:else if empty}
  <p dir="auto" class="text-xs text-muted break-words">{empty}</p>
{/if}
