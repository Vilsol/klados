<script lang="ts">
  import type {ControlProps} from "./control";
  import {StaticSource} from "./pick-source.svelte";
  import Picker from "./Picker.svelte";

  // The cluster's namespaces. A user who may not list them types the name. A
  // name the list does not have is kept: the host decides whether it is wrong.
  let {field, id, labelId, describedby, invalid, sources}: ControlProps = $props();
  const multi = $derived(field.input.multi === true);
  const keys = $derived(multi ? (field.draft as string[]) : field.draft === "" ? [] : [field.draft as string]);
  const names = $derived(sources.namespaces?.());
  const items = $derived.by(() => {
    const known = new Set(names);
    return [
      ...keys
        .filter((k) => !known.has(k))
        .map((k) => ({key: k, label: k, description: names ? "Not in the list of namespaces" : undefined})),
      ...(names ?? []).map((n) => ({key: n, label: n})),
    ];
  });
</script>

<Picker
  {id}
  fieldId={field.id}
  {labelId}
  label={field.input.label}
  {describedby}
  {invalid}
  disabled={field.disabled}
  required={field.input.required}
  {multi}
  custom={names === undefined}
  selected={keys.map((k) => ({key: k, label: k}))}
  placeholder={field.input.placeholder ?? (names ? "Choose…" : "Type a namespace…")}
  source={() => new StaticSource(() => items, multi ? keys : [], () => (names ? undefined : "The namespaces cannot be listed. Type a name."))}
  onpick={(next) => field.edit(multi ? next : (next[0] ?? ""), "now")}
/>
