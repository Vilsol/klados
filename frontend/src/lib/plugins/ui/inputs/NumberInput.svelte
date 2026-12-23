<script lang="ts">
  import {Icon} from "../values";
  import {type ControlProps, controlAttrs} from "./control";
  import {parseNumber} from "./draft";
  import {CONTROL, edge} from "./styles";

  // A text control, not type=number: that one reports "" for what it cannot
  // read, changes with the mouse wheel and hides what the user typed.
  let {field, id, describedby, invalid, masked}: ControlProps = $props();
  const STEPPERS = [
    {dir: -1, turn: ""},
    {dir: 1, turn: "rotate-180"},
  ];
  const text = $derived(field.draft as string);
  const now = $derived(parseNumber(text));
  const min = $derived(typeof field.input.min === "number" ? field.input.min : undefined);
  const max = $derived(typeof field.input.max === "number" ? field.input.max : undefined);
  const step = $derived(field.input.step ?? 1);

  function bump(steps: number) {
    const digits = (String(step).split(".")[1] ?? "").length;
    const from = now ?? min ?? 0;
    const next = now === undefined && steps > 0 && min !== undefined ? min : from + steps * step;
    const clamped = Math.min(max ?? next, Math.max(min ?? next, next));
    field.edit(String(Number(clamped.toFixed(Math.max(digits, (String(from).split(".")[1] ?? "").length)))), "typing");
  }

  function onkeydown(e: KeyboardEvent) {
    const steps = {ArrowUp: 1, ArrowDown: -1, PageUp: 10, PageDown: -10}[e.key];
    if (steps) {
      e.preventDefault();
      bump(steps);
    }
  }
</script>

<div class="relative w-40 max-w-full">
  <input
    {...controlAttrs({field, id, describedby, invalid})}
    type={masked ? "password" : "text"}
    role="spinbutton"
    inputmode={field.input.integer && (min ?? -1) >= 0 ? "numeric" : "decimal"}
    aria-valuenow={masked ? undefined : now}
    aria-valuemin={min}
    aria-valuemax={max}
    class="{CONTROL} {edge(invalid)} w-full pe-16 tabular-nums"
    placeholder={field.input.placeholder}
    autocomplete={field.input.sensitive ? "new-password" : "off"}
    readonly={field.disabled}
    value={text}
    oninput={(e) => field.edit(e.currentTarget.value, "typing")}
    {onkeydown}
  >
  {#if !field.disabled}
    <!-- The arrow keys do the same, so these are for the pointer only. -->
    <div class="absolute end-px inset-y-px w-14 flex border-s border-border divide-x divide-border rtl:divide-x-reverse" aria-hidden="true">
      {#each STEPPERS as { dir, turn } (dir)}
        <button
          type="button"
          tabindex="-1"
          class="flex-1 flex items-center justify-center text-muted hover:text-fg hover:bg-surface-hover cursor-pointer"
          onpointerdown={(e) => e.preventDefault()}
          onclick={() => bump(dir)}
        >
          <Icon name="chevron-down" size="xs" class={turn} />
        </button>
      {/each}
    </div>
  {/if}
</div>
