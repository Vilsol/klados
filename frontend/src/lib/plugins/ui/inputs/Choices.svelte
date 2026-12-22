<script lang="ts">
  import type {ControlProps} from "./control";
  import type {PickItem} from "./host";

  // Radio buttons, checkboxes, or one segmented bar: the platform's own
  // controls, so arrow keys and Space work as everywhere.
  let {
    field,
    id,
    labelId,
    describedby,
    invalid,
    items,
    selected,
    multi,
    segmented,
    onpick,
  }: ControlProps & {items: PickItem[]; selected: string[]; multi: boolean; segmented: boolean; onpick: (keys: string[]) => void} =
    $props();
  /** Who focuses the field gets the choice that is on: arrows go on from there. */
  const first = $derived(
    multi
      ? 0
      : Math.max(
          0,
          items.findIndex((item) => selected.includes(item.key)),
        ),
  );
</script>

<div
  role={multi ? "group" : "radiogroup"}
  aria-labelledby={labelId}
  aria-describedby={describedby}
  aria-disabled={field.disabled || undefined}
  aria-invalid={!multi && invalid ? true : undefined}
  aria-required={!multi && field.input.required ? true : undefined}
  class={segmented ? `inline-flex flex-wrap self-start max-w-full rounded border ${invalid ? "border-destructive" : "border-border"} bg-bg overflow-hidden` : "flex flex-col gap-1 items-start"}
>
  {#each items as item, i (item.key)}
    {@const on = selected.includes(item.key)}
    <label
      class="flex text-sm cursor-pointer has-aria-disabled:cursor-not-allowed has-aria-disabled:text-muted
        {segmented
        ? `relative px-3 py-1.5 has-focus-visible:outline-2 has-focus-visible:-outline-offset-2 has-focus-visible:outline-accent ${i > 0 ? 'border-s border-border' : ''} ${on ? 'bg-accent/20 font-medium' : 'hover:bg-surface-hover'}`
        : 'items-start gap-2 min-h-6'}"
      title={segmented ? item.description : undefined}
    >
      <input
        id={i === first ? id : undefined}
        type={multi ? "checkbox" : "radio"}
        name={multi ? undefined : id}
        checked={on}
        aria-disabled={field.disabled || undefined}
        aria-describedby={item.description && !segmented ? `${id}-d${i}` : undefined}
        class={segmented ? "sr-only" : "mt-0.5 w-4 h-4 shrink-0 accent-accent cursor-pointer aria-disabled:cursor-not-allowed focus-visible:outline-2 focus-visible:outline-accent"}
        onclick={(e) => {
          if (field.disabled) {
            e.preventDefault();
          }
        }}
        onchange={(e) => onpick(multi ? (e.currentTarget.checked ? [...selected, item.key] : selected.filter((k) => k !== item.key)) : [item.key])}
      >
      <span>
        {item.label}
        {#if item.gone}
          <span class="text-xs text-muted">(no longer available)</span>
        {/if}
        {#if item.description && !segmented}
          <span id="{id}-d{i}" class="block text-xs text-muted">{item.description}</span>
        {/if}
      </span>
    </label>
  {:else}
    <span class="text-sm text-muted px-1">{field.pending ? "Loading…" : "Nothing to choose from."}</span>
  {/each}
</div>
