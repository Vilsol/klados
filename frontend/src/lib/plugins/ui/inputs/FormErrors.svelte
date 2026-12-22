<script lang="ts">
  import {ERROR_TEXT} from "./styles";

  let {errors}: {errors: string[]} = $props();
</script>

{#if errors.length > 0}
  <ul class="flex flex-col gap-1 text-sm rounded border border-destructive/30 bg-destructive/10 px-3 py-2 {ERROR_TEXT}" data-form-errors>
    {#each errors as error, i (i)}
      <li dir="auto" class="break-words whitespace-pre-line">{error}</li>
    {/each}
  </ul>
{/if}
