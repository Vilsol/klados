<script lang="ts">
  import {onMount} from "svelte";
  import {operationsStore} from "$lib/stores/operations.svelte";
  import PluginOperation from "./PluginOperation.svelte";

  onMount(() => operationsStore.watch());
</script>

<!-- Its beginning and end only: how it goes would be read out every second. -->
<div aria-live="polite" class="sr-only">
  {#each operationsStore.shown as op (op.id)}
    <p>{op.label}: {op.status === "running" ? "it is running" : op.result}</p>
  {/each}
</div>
{#if operationsStore.shown.length > 0}
  <section aria-label="Operations of plugins" class="flex flex-col gap-2 w-96 max-w-full max-h-[50vh] overflow-y-auto pointer-events-auto rounded shadow-lg">
    {#each operationsStore.shown as op (op.id)}
      <PluginOperation {op} ondismiss={() => operationsStore.dismiss(op.id)} />
    {/each}
  </section>
{/if}
