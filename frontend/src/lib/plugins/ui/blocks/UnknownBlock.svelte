<script lang="ts">
  import {logUnknown} from "./registry";

  // A type this renderer has no component for. The host replaces what a
  // renderer says it lacks (PLUGIN_UI.md 9.2), so this shows a mistake; it is
  // visible, because a part missing without a word reads as "nothing there".
  let {type}: {type: string} = $props();
  $effect(() => logUnknown(type));
</script>

<p class="text-xs text-muted border border-dashed border-border rounded px-3 py-2 break-words" data-missing-element={type}>
  This part needs a newer version of this klados window ({type})
</p>
