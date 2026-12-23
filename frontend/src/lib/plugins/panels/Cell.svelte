<script lang="ts">
  import type {Cell} from "../../../gen/klados/v1/realtime_pb";
  import {columnValue} from "../ui/collections/column-cell";
  import type {TableColumn, Value as ModelValue} from "../ui/model";
  import {Value, type ValueHandlers} from "../ui/values";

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
</script>

{#if value?.state === "pending" && notLoaded}
  <span class="text-xs text-muted" title="Details not loaded" aria-label="Details not loaded" data-cell-state="not-loaded">–</span>
{:else if value}
  <Value {value} {now} name={column.label} table {...on} />
{/if}
