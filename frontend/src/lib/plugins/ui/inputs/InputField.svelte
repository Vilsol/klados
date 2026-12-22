<script lang="ts">
  import type {Component} from "svelte";
  import type {Input} from "../model";
  import {Icon} from "../values";
  import CodeInput from "./CodeInput.svelte";
  import type {ControlProps} from "./control";
  import DatetimeInput from "./DatetimeInput.svelte";
  import FileInput from "./FileInput.svelte";
  import type {Field} from "./form.svelte";
  import type {FormSources} from "./host";
  import KeyValueInput from "./KeyValueInput.svelte";
  import NamespacePickerInput from "./NamespacePickerInput.svelte";
  import NumberInput from "./NumberInput.svelte";
  import QuantityInput from "./QuantityInput.svelte";
  import ResourcePickerInput from "./ResourcePickerInput.svelte";
  import SelectInput from "./SelectInput.svelte";
  import StringListInput from "./StringListInput.svelte";
  import {ERROR_TEXT, ICON_BUTTON} from "./styles";
  import TextInput from "./TextInput.svelte";
  import ToggleInput from "./ToggleInput.svelte";

  // One input: its label, control, help, the reason it is disabled and its
  // error, tied together (PLUGIN_UI.md 4.8.1).
  let {field, formId, sources = {}}: {field: Field; formId: string; sources?: FormSources} = $props();

  const CONTROLS: Record<Input["type"], Component<ControlProps>> = {
    text: TextInput,
    textarea: TextInput,
    duration: TextInput,
    number: NumberInput,
    quantity: QuantityInput,
    datetime: DatetimeInput,
    select: SelectInput,
    multiSelect: SelectInput,
    toggle: ToggleInput,
    resourcePicker: ResourcePickerInput,
    namespacePicker: NamespacePickerInput,
    keyValue: KeyValueInput,
    stringList: StringListInput,
    code: CodeInput,
    file: FileInput,
  };
  const WIDE = new Set<Input["type"]>(["textarea", "code", "keyValue", "stringList"]);
  // A choice is seen in its options and a file only by its name.
  const MASKABLE = new Set<Input["type"]>(["text", "textarea", "duration", "number", "quantity", "keyValue", "stringList", "code"]);
  /** A revealed value hides again, as a Secret's does (values/SecretValue). */
  const HIDE_MS = 60_000;

  const input = $derived(field.input);
  const id = $derived(`${formId}-${field.id}`);
  const labelId = $derived(`${id}-label`);
  const Control = $derived(field.known ? CONTROLS[input.type] : undefined);
  const problem = $derived(field.shown);
  const describedby = $derived(
    [problem && `${id}-error`, field.broken && `${id}-broken`, field.disabledReason && `${id}-reason`, input.help && `${id}-help`]
      .filter(Boolean)
      .join(" ") || undefined,
  );
  // An editor, a group of controls and a switch cannot be named by <label for>.
  const labelsControl = $derived(
    !["code", "keyValue", "stringList", "file"].includes(input.type) && !(input.type === "datetime" && !input.dateOnly),
  );

  const maskable = $derived(input.sensitive === true && MASKABLE.has(input.type));
  let revealed = $state(false);
  $effect(() => {
    if (revealed) {
      const timer = setTimeout(() => (revealed = false), HIDE_MS);
      return () => clearTimeout(timer);
    }
  });

  function onfocusout(e: FocusEvent & {currentTarget: HTMLElement}) {
    if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
      field.left();
    }
  }
</script>

{#snippet label()}
  {#if labelsControl}
    <label id={labelId} for={id} class="text-sm font-medium text-fg">{@render labelText()}</label>
  {:else}
    <span id={labelId} class="text-sm font-medium text-fg">{@render labelText()}</span>
  {/if}
{/snippet}
{#snippet labelText()}
  {input.label}
  {#if input.required}
    <span class="text-muted" aria-hidden="true">*</span>
  {/if}
{/snippet}

<div
  class="relative flex flex-col gap-1 min-w-0 outline-none {WIDE.has(input.type) ? 'col-span-full' : ''}"
  data-field={field.id}
  data-input-type={input.type}
  tabindex="-1"
  role="group"
  aria-labelledby={labelId}
  {onfocusout}
>
  {#if !Control}
    {@render label()}
    <p class="text-sm text-muted border border-dashed border-border rounded px-3 py-1.5" data-unknown-input={input.type}>
      This version of klados cannot show this input (“{input.type}”). Its value is left as it is.
    </p>
  {:else if !field.resolved}
    {@render label()}
    {#if field.pending}
      <div
        class="h-8 rounded border border-border bg-surface-hover motion-safe:animate-pulse"
        role="img"
        aria-label="Loading"
        aria-busy="true"
      ></div>
    {/if}
  {:else if input.type === "toggle"}
    <div class="flex items-center gap-2 min-h-6">
      <Control {field} {id} {labelId} {describedby} invalid={!!problem} masked={false} {sources} />
      {@render label()}
    </div>
  {:else}
    <div class="flex items-center justify-between gap-2">
      {@render label()}
      {#if field.pending}
        <span class="text-xs text-muted {maskable ? 'me-7' : ''}">Updating…</span>
      {/if}
    </div>
    <Control {field} {id} {labelId} {describedby} invalid={!!problem} masked={maskable && !revealed} {sources} />
    <!-- After the control, so that Tab reaches the field first. -->
    {#if maskable}
      <button
        type="button"
        class="{ICON_BUTTON} absolute -top-0.5 end-0"
        aria-label="Show {input.label}"
        aria-pressed={revealed}
        title={revealed ? "Hide" : "Show"}
        onclick={() => (revealed = !revealed)}
      >
        <Icon name={revealed ? "eye-off" : "eye"} />
      </button>
    {/if}
  {/if}
  {#if field.broken}
    <p id="{id}-broken" class="text-xs {ERROR_TEXT}">{field.broken}</p>
  {/if}
  {#if problem}
    <p id="{id}-error" class="text-xs {ERROR_TEXT}" data-input-error>{problem.message}</p>
  {/if}
  {#if field.disabledReason}
    <!-- The callout above a read-only form says it once for the eye. -->
    <p id="{id}-reason" class={field.formReadOnly ? "sr-only" : "text-xs text-muted"}>{field.disabledReason}</p>
  {/if}
  {#if input.help}
    <p id="{id}-help" class="text-xs text-muted">{input.help}</p>
  {/if}
</div>
