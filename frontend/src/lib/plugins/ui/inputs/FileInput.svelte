<script lang="ts">
  import {type ControlProps, controlAttrs} from "./control";
  import type {FileDraft} from "./draft";
  import {readFile} from "./file";
  import {BUTTONS} from "./styles";

  // The file is read here and its content is the value; its name and size are
  // all that is drawn.
  let {field, id, labelId, describedby, invalid}: ControlProps = $props();
  const file = $derived(field.draft as FileDraft | null);
  let picker: HTMLInputElement | undefined = $state();
  let button: HTMLButtonElement | undefined = $state();
  let refused = $state<string>();
  let reading = $state(false);
  let alive = true;
  $effect(() => () => {
    alive = false;
  });

  const size = (n: number) => (n < 1024 ? `${n} B` : n < 1 << 20 ? `${(n / 1024).toFixed(1)} KiB` : `${(n / (1 << 20)).toFixed(1)} MiB`);

  async function pick(f: File | undefined) {
    if (!f || field.disabled) {
      return;
    }
    refused = undefined;
    reading = true;
    const r = await readFile(f, field.input);
    if (!alive) {
      return;
    }
    reading = false;
    if ("problem" in r) {
      refused = r.problem;
    } else {
      field.edit(r, "now");
    }
  }
</script>

<div class="flex flex-wrap items-center gap-2">
  <input
    bind:this={picker}
    type="file"
    class="hidden"
    tabindex="-1"
    aria-hidden="true"
    accept={field.input.accept?.join(",")}
    onchange={(e) => {
      const f = e.currentTarget.files?.[0];
      // Picking the same file again must count as a change.
      pick(f).finally(() => {
        if (picker) {
          picker.value = "";
        }
      });
    }}
  >
  <button
    {id}
    bind:this={button}
    type="button"
    class="{BUTTONS.default} bg-bg {invalid ? 'border-destructive' : ''}"
    aria-labelledby="{labelId} {id}"
    aria-label={file ? "Replace file" : "Choose file"}
    aria-describedby="{id}-file {describedby ?? ''}"
    aria-disabled={field.disabled || undefined}
    onclick={() => {
      if (!field.disabled) {
        picker?.click();
      }
    }}
  >
    {file ? "Replace…" : "Choose file…"}
  </button>
  <span id="{id}-file" class="text-sm min-w-0 break-all {file ? '' : 'text-muted'}">
    {#if reading}
      Reading…
    {:else if file}
      <span class="font-mono">{file.name}</span> <span class="text-muted">{size(file.size)}</span>
    {:else}
      No file{field.input.accept
        ? ` (${field.input.accept.join(", ")})`
        : ""}
    {/if}
  </span>
  {#if file && !field.disabled}
    <button
      type="button"
      class={BUTTONS.default}
      aria-label="Remove file of {field.input.label}"
      onclick={() => {
        refused = undefined;
        field.edit(null, "now");
        button?.focus();
      }}
    >
      Remove
    </button>
  {/if}
  {#if refused}
    <p class="basis-full text-xs text-fg" role="alert">{refused}{file ? " The file chosen before is kept." : ""}</p>
  {/if}
</div>
