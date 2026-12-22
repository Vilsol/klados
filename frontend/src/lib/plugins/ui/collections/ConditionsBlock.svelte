<script lang="ts" module>
  import type {BlockConditions, BlockTable, Value} from "../model";

  type Condition = NonNullable<BlockConditions["rows"]>[number];
  type Column = NonNullable<BlockConditions["columns"]>[number];

  const LABELS: Record<Column, string> = {
    type: "Type",
    status: "Status",
    reason: "Reason",
    message: "Message",
    lastTransitionTime: "Last transition",
    lastUpdateTime: "Last update",
    observedGeneration: "Generation",
  };

  function cell(c: Condition, column: Column): Value {
    const text = c[column];
    if (text === undefined || text === "") {
      return {t: "text", state: "empty", empty: "—", sort: null};
    }
    if (column === "status") {
      return {t: "badge", text: c.status, tone: c.tone, sort: c.status};
    }
    return column === "lastTransitionTime" || column === "lastUpdateTime"
      ? {t: "time", at: String(text), format: "relative", sort: text}
      : // The message is what one reads conditions for: it wraps.
        {t: "text", text: String(text), sort: text, maxLines: column === "message" ? 0 : undefined};
  }

  /** Conditions are a table, in the order the object has them. */
  function table(block: BlockConditions): BlockTable {
    const columns = block.columns ?? ["type", "status", "reason", "message", "lastTransitionTime"];
    return {
      t: "table",
      k: block.k,
      source: "rows",
      columns: columns.map((c) => ({id: c, label: LABELS[c], align: c === "observedGeneration" ? "end" : "start"})),
      rows: (block.rows ?? []).map((c) => ({k: c.type, cells: columns.map((column) => cell(c, column))})),
      empty: "No conditions",
    };
  }
</script>

<script lang="ts">
  import RowsTable from "./RowsTable.svelte";

  let {block}: {block: BlockConditions} = $props();
</script>

<RowsTable block={table(block)} name="Conditions" />
