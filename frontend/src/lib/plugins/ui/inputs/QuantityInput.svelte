<script lang="ts">
  import {type ControlProps, controlAttrs} from "./control";
  import type {QuantityDraft} from "./draft";
  import {joinQuantity, type QuantityUnit, splitQuantity, UNITS} from "./quantity";
  import {CONTROL, edge} from "./styles";

  // The number and its unit. A unit typed or pasted with the number ("512Mi")
  // counts at once and moves to the select when the focus leaves, not under
  // the user's fingers.
  let {field, id, describedby, invalid, masked}: ControlProps = $props();
  const draft = $derived(field.draft as QuantityDraft);
  const kind = $derived((field.input.unit ?? "any") as QuantityUnit);
  const units = $derived(UNITS[kind].includes(draft.unit) ? UNITS[kind] : [draft.unit, ...UNITS[kind]]);
  const NAMES: Record<string, string> = {
    m: "m (thousandths)",
    u: "u (millionths)",
    n: "n (billionths)",
    k: "k (1000)",
    M: "M (1000²)",
    G: "G (1000³)",
    T: "T (1000⁴)",
    P: "P (1000⁵)",
    E: "E (1000⁶)",
    Ki: "Ki (1024)",
    Mi: "Mi (1024²)",
    Gi: "Gi (1024³)",
    Ti: "Ti (1024⁴)",
    Pi: "Pi (1024⁵)",
    Ei: "Ei (1024⁶)",
  };
  const plain = $derived(kind === "cpu" ? "cores" : kind === "bytes" ? "bytes" : "no unit");

  function settle() {
    const q = splitQuantity(joinQuantity(draft.n, draft.unit));
    if (!field.disabled && draft.n.trim() !== "" && (q.n !== draft.n || q.unit !== draft.unit) && units.includes(q.unit)) {
      field.edit(q, "typing");
    }
  }
</script>

<div class="flex gap-2">
  <input
    {...controlAttrs({field, id, describedby, invalid})}
    type={masked ? "password" : "text"}
    inputmode="decimal"
    class="{CONTROL} {edge(invalid)} w-28 min-w-0 tabular-nums"
    placeholder={field.input.placeholder}
    autocomplete={field.input.sensitive ? "new-password" : "off"}
    readonly={field.disabled}
    value={draft.n}
    oninput={(e) => field.edit({...draft, n: e.currentTarget.value}, "typing")}
    onblur={settle}
  >
  <select
    aria-label="Unit of {field.input.label}"
    aria-describedby={field.disabled ? describedby : undefined}
    aria-disabled={field.disabled || undefined}
    disabled={field.disabled}
    class="{CONTROL} {edge(false)} disabled:bg-surface-hover/50 disabled:text-muted disabled:cursor-not-allowed"
    value={draft.unit}
    onchange={(e) => field.edit({...draft, unit: e.currentTarget.value}, "now")}
  >
    {#each units as u (u)}
      <option value={u}>{NAMES[u] ?? (u || plain)}</option>
    {/each}
  </select>
</div>
