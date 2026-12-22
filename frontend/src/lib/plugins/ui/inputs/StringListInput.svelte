<script lang="ts">
  import {tick} from "svelte";
  import {Icon} from "../values";
  import type {ControlProps} from "./control";
  import {type ItemDraft, nextRow} from "./draft";
  import {BUTTONS, CONTROL, edge, ICON_BUTTON} from "./styles";

  let {field, id, labelId, describedby, invalid, masked}: ControlProps = $props();
  const rows = $derived(field.draft as ItemDraft[]);
  const max = $derived(field.input.maxItems ?? 64);
  const at = $derived(invalid ? field.shown?.at : undefined);

  const focus = async (row: number | undefined, part: string) => {
    await tick();
    document.getElementById(row === undefined ? id : `${id}-${row}-${part}`)?.focus();
  };

  function add() {
    if (rows.length < max && !field.disabled) {
      const row = {id: nextRow(), value: ""};
      field.edit([...rows, row], "now");
      focus(row.id, "value");
    }
  }

  function remove(i: number) {
    const next = rows[i + 1] ?? rows[i - 1];
    field.edit(rows.toSpliced(i, 1), "now");
    focus(next?.id, "remove");
  }

  function onkeydown(e: KeyboardEvent, i: number) {
    if (e.key !== "Enter" || e.isComposing || e.ctrlKey || e.metaKey) {
      return;
    }
    e.preventDefault();
    if (rows[i + 1]) {
      focus(rows[i + 1]?.id, "value");
    } else if (rows[i]?.value) {
      add();
    }
  }

  function onpaste(e: ClipboardEvent, i: number) {
    const lines = (e.clipboardData?.getData("text") ?? "")
      .split(/\r?\n/)
      .map((l) => l.trim())
      .filter((l) => l !== "");
    if (lines.length < 2 || field.disabled) {
      return;
    }
    e.preventDefault();
    const pasted = lines.map((value) => ({id: nextRow(), value}));
    field.edit(rows.toSpliced(i, rows[i]?.value ? 0 : 1, ...pasted), "now");
    focus(pasted.at(-1)?.id, "value");
  }
</script>

<div role="group" aria-labelledby={labelId} class="flex flex-col gap-1.5">
  {#each rows as row, i (row.id)}
    <div class="flex items-center gap-2">
      <input
        id="{id}-{row.id}-value"
        type={masked ? "password" : "text"}
        class="{CONTROL} {edge(at === `${row.id}-value`)} flex-1 min-w-0 px-2 py-1 font-mono"
        aria-label="{field.input.label} {i + 1}"
        aria-describedby={describedby}
        aria-invalid={at === `${row.id}-value` || undefined}
        aria-disabled={field.disabled || undefined}
        placeholder={field.input.placeholder}
        autocomplete={field.input.sensitive ? "new-password" : "off"}
        spellcheck="false"
        readonly={field.disabled}
        value={row.value}
        oninput={(e) => field.edit(rows.map((r) => (r === row ? {...r, value: e.currentTarget.value} : r)), "typing")}
        onkeydown={(e) => onkeydown(e, i)}
        onpaste={(e) => onpaste(e, i)}
      >
      {#if !field.disabled}
        <button
          id="{id}-{row.id}-remove"
          type="button"
          class={ICON_BUTTON}
          aria-label="Remove item {i + 1}"
          title="Remove"
          onclick={() => remove(i)}
        >
          <Icon name="x" />
        </button>
      {/if}
    </div>
  {/each}
  <button
    {id}
    type="button"
    class="{BUTTONS.default} bg-bg self-start px-2 py-1 {invalid && !at ? 'border-destructive' : ''}"
    aria-label="Add item to {field.input.label}"
    aria-describedby={describedby}
    aria-disabled={field.disabled || rows.length >= max || undefined}
    onclick={add}
  >
    <Icon name="plus" />
    Add
  </button>
</div>
