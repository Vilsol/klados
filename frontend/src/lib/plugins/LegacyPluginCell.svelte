<script lang="ts">
  import {evalExpr} from "$lib/registry/index";
  import {objectRef} from "./object-ref";
  import PluginMount from "./PluginMount.svelte";
  import {type RegisteredListColumn, slotRegistry} from "./slots.svelte.js";

  let {entry, item, gvr, context}: {entry: RegisteredListColumn; item: Record<string, unknown>; gvr: string; context: string} = $props();

  const props = $derived.by(() => {
    const inputs: Record<string, unknown> = {};
    for (const [name, expr] of Object.entries(entry.inputs)) {
      inputs[name] = evalExpr(expr, item);
    }
    const p: Record<string, unknown> = {
      value: evalExpr(entry.expr, item),
      inputs,
      ref: objectRef(context, gvr, item),
      ctx: slotRegistry.pluginContext(entry.pluginName, context),
    };
    if (entry.needsObject) {
      p.object = item;
    }
    return p;
  });
</script>

<PluginMount pluginName={entry.pluginName} component={entry.component} componentProps={props} />
