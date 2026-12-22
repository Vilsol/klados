<script lang="ts">
  import {type ControlProps, controlAttrs} from "./control";
  import {CONTROL, edge, MASK} from "./styles";

  // text, duration and textarea: the user's text, and nothing done to it.
  let {field, id, describedby, invalid, masked}: ControlProps = $props();
  const attrs = $derived(controlAttrs({field, id, describedby, invalid}));
  const text = $derived(field.draft as string);
  const mono = $derived(field.input.format !== undefined || field.input.type === "duration");
</script>

{#if field.input.type === "textarea"}
  <textarea
    {...attrs}
    class="{CONTROL} {edge(invalid)} w-full resize-y block {masked ? MASK : ''}"
    rows={field.input.rows ?? 4}
    placeholder={field.input.placeholder}
    autocomplete="off"
    spellcheck="false"
    readonly={field.disabled}
    value={text}
    oninput={(e) => field.edit(e.currentTarget.value, "typing")}
  ></textarea>
{:else}
  <input
    {...attrs}
    type={masked ? "password" : "text"}
    class="{CONTROL} {edge(invalid)} {field.input.type === 'duration' ? 'w-40 max-w-full' : 'w-full'} {mono ? 'font-mono' : ''}"
    placeholder={field.input.placeholder ?? (field.input.type === "duration" ? "1h30m" : undefined)}
    autocomplete={field.input.sensitive ? "new-password" : "off"}
    spellcheck="false"
    readonly={field.disabled}
    value={text}
    oninput={(e) => field.edit(e.currentTarget.value, "typing")}
  >
{/if}
