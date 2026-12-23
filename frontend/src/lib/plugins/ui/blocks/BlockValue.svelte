<script lang="ts">
  import type {Value as ValueModel} from "../model";
  import {Value} from "../values";
  import {getPanel} from "./context";

  // A value inside a block: with the panel's clock and handlers, and, when it
  // is plain text with something more to say (a tooltip, why it failed), a
  // place for the keyboard to stop and read it (FocusTooltip).
  let {value, name, table, inView}: {value: ValueModel; name?: string; table?: boolean; /** Of a view's row, which the server knows nothing of: it would reveal no Secret there. */ inView?: boolean} = $props();
  const panel = getPanel();
  const control = $derived(
    !value.state && (value.onClick !== undefined || value.t === "ref" || value.t === "link" || value.t === "secret" || value.t === "labels"),
  );
  const failed = $derived(value.state === "error" || value.state === "unavailable");
  const more = $derived(failed ? value.error : !value.state && value.tooltip);
  const stop = $derived(more && !control ? {tabindex: 0, "data-more": ""} : {});
</script>

<span
  {...stop}
  class={more && !control ? "inline-block max-w-full rounded-sm focus-visible:outline-2 focus-visible:outline-accent" : "contents"}
  ><Value {...panel.on} reveal={inView ? undefined : panel.on.reveal} onmore={panel.on.onselecttab} {value} {name} {table} now={panel.now} /></span
>
