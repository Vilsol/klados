<script lang="ts">
  import type {BlockMarkdown} from "../model";
  import RichText from "./RichText.svelte";

  let {block}: {block: BlockMarkdown} = $props();
</script>

{#if block.doc}<RichText doc={block.doc} />{/if}
{#if block.truncated}<p class="text-xs text-muted">The text is longer than shown here.</p>{/if}
