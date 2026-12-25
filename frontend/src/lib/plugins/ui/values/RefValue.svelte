<script lang="ts">
  import type {Ref, ValueRef} from "../model";
  import HealthDot from "./HealthDot.svelte";

  // A link to an object. The parent opens it (the drawer, or the page by the
  // app's convention, which is why it gets the event). A kind the cluster
  // does not serve, or no parent to open it, draws plain text.
  let {value, onopen}: {value: ValueRef; onopen?: (ref: Ref, event: MouseEvent) => void} = $props();
  const ref = $derived(value.ref);
  const text = $derived(value.text ?? ref?.text ?? ref?.name ?? "");
  // A text of the host's own making can already say the kind: "Issuer/ca".
  const kind = $derived(value.showKind && ref?.kind && !text.startsWith(`${ref.kind}/`) ? ref.kind : undefined);
</script>

<HealthDot health={ref?.health} />{#if ref && ref.served !== false && onopen}
  <button
    type="button"
    role="link"
    class="text-accent hover:underline cursor-pointer text-start rounded-sm focus-visible:outline-2 focus-visible:outline-accent"
    title={value.tooltip ?? ref.kind}
    onclick={(e) => {
      e.stopPropagation();
      onopen(ref, e);
    }}
    >{#if kind}<span class="text-muted">{kind}</span>{" "}{/if}{text}</button
  >
{:else}
  <span title={ref?.served === false ? `Kind ${ref.kind ?? ref.gvr ?? ""} is not served by this cluster` : (value.tooltip ?? ref?.kind)}
    >{#if kind}<span class="text-muted">{kind}</span>{" "}{/if}{text}</span
  >
{/if}
