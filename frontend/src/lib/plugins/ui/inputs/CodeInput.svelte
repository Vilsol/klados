<script lang="ts">
  import {untrack} from "svelte";
  import {getResolved} from "$lib/theme.svelte";
  import type {CodeEditor, EditorOptions} from "./code-editor";
  import {type ControlProps, controlAttrs} from "./control";
  import {CONTROL, edge, MASK} from "./styles";

  // The text goes into the editor once; from then on it comes out of it.
  let {field, id, labelId, describedby, invalid, masked, sources}: ControlProps = $props();
  let host: HTMLDivElement | undefined = $state();
  let editor: CodeEditor | undefined;
  let failed = $state(false);
  let kindSchema = $state.raw<Record<string, unknown>>();

  const lang = $derived(field.input.language ?? "yaml");
  const schema = $derived(
    typeof field.input.schema === "string" ? kindSchema : (field.input.schema as Record<string, unknown> | undefined),
  );

  const options = $derived<EditorOptions>({
    language: lang,
    schema,
    dark: getResolved() === "dark",
    readonly: field.disabled,
    attrs: Object.fromEntries(
      Object.entries({
        ...controlAttrs({field, id, describedby, invalid}),
        "aria-labelledby": labelId,
        "aria-multiline": "true",
        spellcheck: "false",
      })
        .filter(([, v]) => v !== undefined)
        .map(([k, v]) => [k, String(v)]),
    ),
  });
  // Compared as text: a new model with the same constraints must not touch the editor.
  const optionsKey = $derived(JSON.stringify(options));

  $effect(() => {
    const gvr = field.input.schema as unknown;
    if (typeof gvr === "string") {
      sources.schema?.(gvr).then(
        (s) => (kindSchema = s),
        () => (kindSchema = undefined),
      );
    }
  });

  $effect(() => {
    const parent = host;
    if (!parent) {
      return;
    }
    let gone = false;
    import("./code-editor").then(
      ({createEditor}) => {
        if (!gone) {
          editor = createEditor(
            parent,
            untrack(() => field.draft as string),
            untrack(() => options),
            (text) => field.edit(text, "typing"),
          );
        }
      },
      () => (failed = true),
    );
    return () => {
      gone = true;
      editor?.destroy();
      editor = undefined;
    };
  });

  $effect(() => {
    void optionsKey;
    editor?.set(untrack(() => options));
  });
</script>

{#if failed}
  <textarea
    {...controlAttrs({field, id, describedby, invalid})}
    class="{CONTROL} {edge(invalid)} w-full h-48 font-mono {masked ? MASK : ''}"
    spellcheck="false"
    readonly={field.disabled}
    value={field.draft as string}
    oninput={(e) => field.edit(e.currentTarget.value, "typing")}
  ></textarea>
{:else}
  <div
    bind:this={host}
    class="h-48 min-h-24 resize-y overflow-hidden rounded border bg-bg {edge(invalid)} focus-within:outline-2 focus-within:outline-accent {masked ? MASK : ''}"
  ></div>
  {#if !field.disabled}
    <p class="text-xs text-muted">Tab indents. Press Esc, then Tab to leave the editor.</p>
  {/if}
{/if}
