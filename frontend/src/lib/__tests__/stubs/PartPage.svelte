<script lang="ts">
  import type {Typed} from "@klados/ui";
  import type {Component} from "svelte";
  import Part from "$lib/components/Part.svelte";
  import Breaks from "./Breaks.svelte";
  import TypedStub from "./TypedStub.svelte";

  let {n = 0, of, shown = true, dialog = false, typed = [], inside: Inside, given = {}, onclose = () => undefined}: {n?: number; of?: unknown; shown?: boolean; dialog?: boolean; typed?: Typed[]; inside?: Component<any>; given?: object; onclose?: () => void} = $props();
</script>

<p data-testid="before">{n}</p>
{#if shown}
  <Part name="the list" {of} onclose={dialog ? onclose : undefined}>
    <Breaks {n} />
    {#each typed as t (t.name)}<TypedStub {t} />{/each}
    {#if Inside}<Inside {...given} />{/if}
  </Part>
{/if}
<p data-testid="after">{n}</p>
<input aria-label="beside">
