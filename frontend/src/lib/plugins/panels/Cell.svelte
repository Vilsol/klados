<script lang="ts">
  import {untrack} from "svelte";
  import {log} from "$lib/caught";
  import type {Cell} from "../../../gen/klados/v1/realtime_pb";
  import {columnValue} from "../ui/collections/column-cell";
  import type {TableColumn, Value as ModelValue} from "../ui/model";
  import {StateMark, Value, type ValueHandlers} from "../ui/values";

  // A cell of a listColumn template.
  let {
    column,
    cell,
    now,
    notLoaded = false,
    ...on
  }: {column: TableColumn; cell: (id: string) => Cell | undefined; now: number; notLoaded?: boolean} & ValueHandlers = $props();

  const value = $derived.by((): ModelValue | undefined => {
    const v = column.cell && columnValue(column.cell, cell);
    if (v?.t === "sparkline" && !v.state && !v.points) {
      return {t: "sparkline", state: "unavailable", error: "lists do not draw usage yet"};
    }
    return v && column.onClick ? {...v, onClick: column.onClick} : v;
  });

  // One that cannot be drawn is tried again with the next value: the row may be another one then.
  let broken = $state.raw<{value: unknown; reset: () => void}>();
  $effect(() => {
    if (broken && value !== broken.value) {
      untrack(() => {
        const {reset} = broken as {reset: () => void};
        broken = undefined;
        reset();
      });
    }
  });
</script>

{#if value?.state === "pending" && notLoaded}
  <span class="text-xs text-muted" title="Details not loaded" aria-label="Details not loaded" data-cell-state="not-loaded">–</span>
{:else if value}
  <svelte:boundary
    onerror={(e, reset) => {
      broken = {value, reset};
      void log("a cell of a plugin's column", e);
    }}
  >
    <Value {value} {now} name={column.label} table {...on} />
    {#snippet failed()}<StateMark state="error" error="The value could not be drawn" />{/snippet}
  </svelte:boundary>
{/if}
