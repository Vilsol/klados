<script lang="ts">
  import {tick} from "svelte";
  import {getTheme} from "$lib/theme.svelte";
  import type {Field, FormState} from "./form.svelte";
  import type {FormSources} from "./host";
  import InputField from "./InputField.svelte";

  // The inputs of a form, or of one step of a flow (only).
  let {
    form,
    formId,
    only,
    layout = "stack",
    sources,
  }: {form: FormState; formId: string; only?: ReadonlySet<string>; layout?: "stack" | "grid"; sources?: FormSources} = $props();

  const fields = $derived(only ? form.fields.filter((f) => only.has(f.id)) : form.fields);
  let root: HTMLDivElement | undefined = $state();
  let before: Field[] = [];

  // A field that goes away while it has the focus hands it to the place where
  // it was: the wrapper of the next field, which takes no keystrokes, so Tab
  // goes on from there and typing goes nowhere.
  $effect.pre(() => {
    const now = fields;
    const was = before;
    before = now;
    const id = document.activeElement?.closest<HTMLElement>("[data-field]")?.dataset.field;
    const i = was.findIndex((f) => f.id === id);
    if (!root || i < 0 || now.includes(was[i] as Field)) {
      return;
    }
    const next = was.slice(i + 1).find((f) => now.includes(f)) ?? was.slice(0, i).findLast((f) => now.includes(f));
    // Without a look at where the focus is now: a dialog's focus trap has
    // already put it on the first field.
    tick().then(() => {
      const place = [...(root?.children ?? [])].find((el) => (el as HTMLElement).dataset.field === next?.id) ?? root;
      (place as HTMLElement | undefined)?.focus();
    });
  });
</script>

<!-- color-scheme: the platform's own parts (radio buttons, selects, date pickers) follow the theme. -->
<div
  bind:this={root}
  tabindex="-1"
  style:color-scheme={getTheme() === "system" ? "light dark" : getTheme()}
  class="outline-none gap-4 {layout === 'grid' ? 'grid grid-cols-[repeat(auto-fit,minmax(min(16rem,100%),1fr))] items-start' : 'flex flex-col'}"
>
  {#each fields as field (field)}
    <InputField {field} {formId} {sources} />
  {/each}
</div>
