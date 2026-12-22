<script lang="ts">
  import type {BlockText} from "../model";
  import {TONE_TEXT} from "../values";

  let {block}: {block: BlockText} = $props();
</script>

<p dir="auto" class="text-sm whitespace-pre-line break-words {TONE_TEXT[block.tone ?? '']}">{block.text}</p>
