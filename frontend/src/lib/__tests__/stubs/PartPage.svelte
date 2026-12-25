<script lang="ts">
  import type {Typed} from "@klados/ui";
  import Part from "$lib/components/Part.svelte";
  import Breaks from "./Breaks.svelte";
  import TypedStub from "./TypedStub.svelte";

  let {n = 0, of, shown = true, dialog = false, typed = [], onclose = () => undefined}: {n?: number; of?: unknown; shown?: boolean; dialog?: boolean; typed?: Typed[]; onclose?: () => void} = $props();
</script>

<p data-testid="before">{n}</p>
{#if shown}
  <Part name="the list" {of} onclose={dialog ? onclose : undefined}>
    <Breaks {n} />
    {#each typed as t (t.name)}<TypedStub {t} />{/each}
  </Part>
{/if}
<p data-testid="after">{n}</p>
<input aria-label="beside">
