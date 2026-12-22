<script lang="ts">
  import {type ControlProps, controlAttrs} from "./control";
  import {FOCUS} from "./styles";

  let {field, id, labelId, describedby, invalid}: ControlProps = $props();
  const on = $derived(field.draft as boolean);
  const attrs = $derived(controlAttrs({field, id, describedby, invalid}));
  const {"aria-required": _required, ...switchAttrs} = $derived(attrs);
</script>

{#if field.input.style === "checkbox"}
  <input
    {...attrs}
    type="checkbox"
    class="w-4 h-4 my-1 shrink-0 accent-accent cursor-pointer rounded-sm {FOCUS} aria-disabled:cursor-not-allowed aria-disabled:opacity-50"
    checked={on}
    onclick={(e) => {
      if (field.disabled) {
        e.preventDefault();
      }
    }}
    onchange={(e) => field.edit(e.currentTarget.checked, "now")}
  >
{:else}
  <button
    {...switchAttrs}
    type="button"
    role="switch"
    aria-checked={on}
    aria-labelledby={labelId}
    class="relative inline-flex items-center w-10 h-6 shrink-0 rounded-full border transition-colors cursor-pointer {FOCUS} focus-visible:outline-offset-2
      {on ? 'bg-accent border-accent' : 'bg-surface-hover border-muted'} aria-disabled:cursor-not-allowed aria-disabled:opacity-50"
    onclick={() => field.edit(!on, "now")}
  >
    <span
      class="inline-block w-4 h-4 rounded-full motion-safe:transition-transform {on ? 'translate-x-5 rtl:-translate-x-5 bg-accent-fg' : 'translate-x-1 rtl:-translate-x-1 bg-muted'}"
    ></span>
  </button>
{/if}
