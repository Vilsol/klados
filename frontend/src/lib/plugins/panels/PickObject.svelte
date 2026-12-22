<script lang="ts">
  import {untrack} from "svelte";
  import {contextClient} from "$lib/realtime";
  import {ObjectSource} from "../ui/inputs/app-sources.svelte";

  // The objects that a command may be about, for the palette to list.
  let {
    context,
    gvr,
    namespaces,
    query,
    onobjects,
  }: {context: string; gvr: string; namespaces: string[]; query: string; onobjects: (objects: {namespace: string; name: string}[]) => void} = $props();

  const SHOWN = 20;
  const client = contextClient();
  const source = untrack(() => new ObjectSource(client, {context, gvr, namespaces}));
  source.viewport(0, SHOWN);
  $effect(() => () => source.close());
  $effect(() => {
    const text = query;
    untrack(() => source.search(text));
  });
  const objects = $derived(
    Array.from({length: Math.min(source.total, SHOWN)}, (_, i) => source.at(i)).flatMap((o) => (o ? [{namespace: o.description ?? "", name: o.label}] : [])),
  );
  $effect(() => {
    const now = objects;
    untrack(() => onobjects(now));
  });
</script>

{#if objects.length === 0}
  <p role="status" class="text-sm text-muted text-center py-8">{source.status}</p>
{/if}
