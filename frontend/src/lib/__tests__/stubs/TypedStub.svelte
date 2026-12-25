<script module lang="ts">
  export const got: string[] = [];
</script>

<script lang="ts">
  import {takeTyped, trackUnsavedEdits, type Typed} from "@klados/ui";
  import {untrack} from "svelte";

  let {t}: {t: Typed} = $props();
  const before = untrack(() => (t.of ? takeTyped(t.of) : undefined));
  got.push(before?.text ?? "");
</script>

<div {@attach (el) => trackUnsavedEdits(el, () => true, () => ({...t, again: !!before}))}>editor</div>
