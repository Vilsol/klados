<script lang="ts">
  import {tick} from "svelte";
  import {Icon} from "../values";
  import type {ControlProps} from "./control";
  import {nextRow, type PairDraft} from "./draft";
  import {BUTTONS, CONTROL, edge, ICON_BUTTON} from "./styles";

  let {field, id, labelId, describedby, invalid, masked}: ControlProps = $props();
  const PARTS: {part: "key" | "value"; name: string}[] = [
    {part: "key", name: "Key"},
    {part: "value", name: "Value"},
  ];
  const rows = $derived(field.draft as PairDraft[]);
  const max = $derived(field.input.maxEntries ?? 64);
  const at = $derived(invalid ? field.shown?.at : undefined);

  const focus = async (row: number | undefined, part: string) => {
    await tick();
    document.getElementById(row === undefined ? id : `${id}-${row}-${part}`)?.focus();
  };
  const set = (row: PairDraft, change: Partial<PairDraft>) =>
    field.edit(
      rows.map((r) => (r === row ? {...r, ...change} : r)),
      "typing",
    );

  function add(after = rows.length) {
    if (rows.length < max && !field.disabled) {
      const row = {id: nextRow(), key: "", value: ""};
      field.edit(rows.toSpliced(after, 0, row), "now");
      focus(row.id, "key");
    }
  }

  function remove(i: number) {
    const next = rows[i + 1] ?? rows[i - 1];
    field.edit(rows.toSpliced(i, 1), "now");
    focus(next?.id, "remove");
  }

  function onkeydown(e: KeyboardEvent, i: number, part: "key" | "value") {
    if (e.key !== "Enter" || e.isComposing || e.ctrlKey || e.metaKey) {
      return;
    }
    // Enter goes on, as in a spreadsheet; it does not submit half a list.
    e.preventDefault();
    if (part === "key") {
      focus(rows[i]?.id, "value");
    } else if (rows[i + 1]) {
      focus(rows[i + 1]?.id, "key");
    } else {
      add();
    }
  }

  /** Lines of key=value or "key: value" become rows. */
  function onpaste(e: ClipboardEvent, i: number) {
    const lines = (e.clipboardData?.getData("text") ?? "").split(/\r?\n/).filter((l) => l.trim() !== "");
    const pairs = lines.map((l) => /^\s*([^=:\s]+)\s*[=:]\s*(.*?)\s*$/.exec(l));
    if (lines.length < 2 || pairs.some((p) => !p) || field.disabled) {
      return;
    }
    e.preventDefault();
    const pasted = pairs.map((p) => ({id: nextRow(), key: p?.[1] ?? "", value: p?.[2] ?? ""}));
    field.edit(rows.toSpliced(i, rows[i]?.key || rows[i]?.value ? 0 : 1, ...pasted), "now");
    focus(pasted.at(-1)?.id, "value");
  }
</script>

<div role="group" aria-labelledby={labelId} class="flex flex-col gap-1.5">
  {#each rows as row, i (row.id)}
    <div class="flex items-center gap-2">
      {#each PARTS as { part, name } (part)}
        {#if part === "value"}
          <span class="text-muted text-sm" aria-hidden="true">=</span>
        {/if}
        <input
          id="{id}-{row.id}-{part}"
          type={part === "value" && masked ? "password" : "text"}
          class="{CONTROL} {edge(at === `${row.id}-${part}`)} flex-1 min-w-0 px-2 py-1 font-mono"
          aria-label="{name} {i + 1}"
          aria-describedby={describedby}
          aria-invalid={at === `${row.id}-${part}` || undefined}
          aria-disabled={field.disabled || undefined}
          placeholder={name.toLowerCase()}
          autocomplete={field.input.sensitive ? "new-password" : "off"}
          spellcheck="false"
          readonly={field.disabled}
          value={row[part]}
          oninput={(e) => set(row, {[part]: e.currentTarget.value})}
          onkeydown={(e) => onkeydown(e, i, part)}
          onpaste={part === "key" ? (e) => onpaste(e, i) : undefined}
        >
      {/each}
      {#if !field.disabled}
        <button
          id="{id}-{row.id}-remove"
          type="button"
          class={ICON_BUTTON}
          aria-label="Remove {row.key || `entry ${i + 1}`}"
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
    aria-label="Add entry to {field.input.label}"
    aria-describedby={describedby}
    aria-disabled={field.disabled || rows.length >= max || undefined}
    onclick={() => add()}
  >
    <Icon name="plus" />
    Add
  </button>
</div>
