<script lang="ts">
  import type {ControlProps} from "./control";
  import type {ObjectRef} from "./draft";
  import type {PickItem} from "./host";
  import {parseRefKey, refKey} from "./ref-key";
  import {StaticSource} from "./pick-source.svelte";
  import Picker from "./Picker.svelte";

  // Objects of one kind, from a host View that is open only while the menu is.
  let {field, id, labelId, describedby, invalid, sources}: ControlProps = $props();
  const multi = $derived(field.input.multi === true);
  const refs = $derived(field.draft as ObjectRef[]);
  const selected = $derived<PickItem[]>(refs.map((r) => ({key: refKey(r), label: refKey(r)})));

  function open() {
    const view = field.input.view;
    return view && sources.objects
      ? sources.objects(view)
      : new StaticSource(
          () => [],
          [],
          () => "The objects cannot be listed here.",
        );
  }

  function pick(keys: string[]) {
    const held = new Map(refs.map((r) => [refKey(r), r]));
    field.edit(
      keys.map((k) => held.get(k) ?? {gvr: field.input.gvr, ...parseRefKey(k)}),
      "now",
    );
  }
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
  busy={field.pending}
  {multi}
  {selected}
  placeholder={field.input.placeholder}
  source={open}
  onpick={pick}
/>
