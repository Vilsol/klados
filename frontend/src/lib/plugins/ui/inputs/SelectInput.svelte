<script lang="ts" module>
  // Past this many, a list of buttons is slower to use than a searchable menu.
  const MAX_INLINE = 20;
</script>

<script lang="ts">
  import Choices from "./Choices.svelte";
  import type {ControlProps} from "./control";
  import {missingChoices} from "./draft";
  import type {PickItem} from "./host";
  import {StaticSource} from "./pick-source.svelte";
  import Picker from "./Picker.svelte";

  // select and multiSelect.
  let props: ControlProps = $props();
  const field = $derived(props.field);
  const multi = $derived(field.input.type === "multiSelect");
  const options = $derived<PickItem[]>(
    (field.input.options ?? []).map((o) => ({key: o.value, label: o.label ?? o.value, description: o.description})),
  );
  const keys = $derived(
    multi ? (field.draft as string[]) : field.draft === "" && !options.some((o) => o.key === "") ? [] : [field.draft as string],
  );
  const missing = $derived(new Set(missingChoices(field.input, field.draft)));
  /** What is held but not offered comes first: it can still be seen and taken out. */
  const held = $derived.by<PickItem[]>(() => {
    const known = new Set(options.map((o) => o.key));
    return keys.filter((k) => !known.has(k)).map((k) => ({key: k, label: k, gone: missing.has(k)}));
  });
  const items = $derived([...held, ...options]);
  const byKey = $derived(new Map(items.map((i) => [i.key, i])));
  const inline = $derived(
    (field.input.style === "radio" || field.input.style === "segmented" || field.input.style === "checkboxes") &&
      items.length <= MAX_INLINE &&
      !field.input.allowCustom,
  );

  function pick(next: string[]) {
    field.edit(multi ? next : (next[0] ?? ""), "now");
  }
</script>

{#if inline}
  <Choices {...props} {items} selected={keys} {multi} segmented={field.input.style === "segmented"} onpick={pick} />
{:else}
  <Picker
    id={props.id}
    fieldId={field.id}
    labelId={props.labelId}
    label={field.input.label}
    describedby={props.describedby}
    invalid={props.invalid}
    disabled={field.disabled}
    required={field.input.required}
    busy={field.pending}
    {multi}
    custom={field.input.allowCustom}
    selected={keys.map((k) => byKey.get(k) ?? {key: k, label: k})}
    placeholder={field.input.placeholder}
    source={() => new StaticSource(() => items, multi ? keys : [], () => (field.pending ? "Loading…" : undefined))}
    onpick={pick}
  />
{/if}
