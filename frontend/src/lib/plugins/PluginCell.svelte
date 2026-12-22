<script lang="ts" module>
  import type {Cell, Row} from "../../gen/klados/v1/realtime_pb";
  import type {ObjectSource} from "./object-cache";

  export interface PluginCellStore extends ObjectSource {
    cell(row: Row, columnId: string): Cell | undefined;
  }
</script>

<script lang="ts">
  import {untrack} from "svelte";
  import {cellValue} from "./cell-value";
  import {objectCacheFor} from "./object-cache";
  import PluginMount from "./PluginMount.svelte";
  import {type RegisteredListColumn, slotRegistry} from "./slots.svelte.js";

  let {
    entry,
    cell,
    row,
    store,
    gvr,
    context,
  }: {
    entry: RegisteredListColumn;
    cell: Cell | undefined;
    row: Row;
    store: PluginCellStore;
    gvr: string;
    context: string;
  } = $props();

  let loaded = $state.raw<{uid: string; object: unknown} | undefined>(undefined);
  const key = $derived(`${row.uid}@${row.version}`);

  $effect(() => {
    if (!entry.needsObject) {
      return;
    }
    void key;
    const r = untrack(() => row);
    let live = true;
    void objectCacheFor(store)
      .get(r)
      .then((o) => {
        if (live) {
          loaded = {uid: r.uid, object: o};
        }
      });
    return () => {
      live = false;
    };
  });

  const componentProps = $derived.by(() => {
    const inputs: Record<string, unknown> = {};
    for (const name of Object.keys(entry.inputs)) {
      inputs[name] = cellValue(store.cell(row, `${entry.columnId}:${name}`));
    }
    const p: Record<string, unknown> = {
      value: cellValue(cell),
      inputs,
      ref: {context, gvr, namespace: row.namespace, name: row.name, uid: row.uid},
      ctx: slotRegistry.pluginContext(entry.pluginName, context),
    };
    if (entry.needsObject) {
      p.object = loaded?.object;
    }
    return p;
  });
</script>

{#if !entry.needsObject || (loaded?.uid === row.uid && loaded.object !== undefined)}
  <PluginMount pluginName={entry.pluginName} component={entry.component} {componentProps} />
{/if}
