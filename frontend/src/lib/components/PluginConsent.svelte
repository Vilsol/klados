<script lang="ts">
  import {Dialog} from "bits-ui";
  import type {PluginQuestion} from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
  import PluginGrants from "./PluginGrants.svelte";

  // klados asks before a plugin may do what it asks for. All words are klados'
  // but those under "The plugin says".
  let {
    question,
    busy = false,
    onagree,
    ondecline,
  }: {question: PluginQuestion; busy?: boolean; onagree: (components: boolean) => void; ondecline: () => void} = $props();

  // The second of a double click, or a key held down, is no answer to what
  // nobody has read (ConfirmAction).
  const READ_MS = 500;
  let read = $state(false);
  $effect(() => {
    void question.id; // klados may ask another one next
    read = false;
    const timer = setTimeout(() => (read = true), READ_MS);
    return () => clearTimeout(timer);
  });

  let components = $state(false);
  let cancel = $state<HTMLButtonElement>();
  $effect(() => {
    components = question.kind === "review" && question.components?.trusted === true;
  });

  const texts = $derived(
    {
      install: {title: `Install the plugin ${question.name} ${question.version}?`, yes: "Agree and install"},
      upgrade: {title: `Upgrade the plugin ${question.name} from ${question.from} to ${question.version}?`, yes: "Agree and upgrade"},
      downgrade: {title: `Replace the plugin ${question.name} ${question.from} with ${question.version}?`, yes: "Agree and replace"},
      review: {title: `May the plugin ${question.name} ${question.version} do this?`, yes: "Agree"},
    }[question.kind],
  );
</script>

<Dialog.Root open onOpenChange={(open) => !open && !busy && ondecline()}>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 bg-black/50 z-40" />
    <Dialog.Content
      class="fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-50 flex max-h-[85vh] w-[34rem] max-w-[92vw] flex-col rounded-lg border border-border bg-surface shadow-xl"
      data-plugin-question={question.kind}
      onOpenAutoFocus={(e) => {
        e.preventDefault();
        cancel?.focus();
      }}
    >
      <div class="flex min-h-0 flex-col gap-4 overflow-y-auto p-6">
        <Dialog.Title class="text-base font-semibold break-words">{texts.title}</Dialog.Title>
        {#if question.reasons?.length}
          <Dialog.Description class="flex flex-col gap-1 text-sm">
            {#each question.reasons as reason}<span class="block break-words">{reason}</span>{/each}
          </Dialog.Description>
        {/if}
        <div>
          <p class="mb-2 text-xs text-muted">{question.scope}</p>
          <PluginGrants grants={question.grants ?? []} marksNew={question.from !== undefined || question.kind === "review"} />
        </div>
        {#if question.components}
          <div class="rounded border border-destructive/50 p-3 text-sm">
            <label class="flex items-start gap-2 font-medium">
              <input type="checkbox" class="mt-1" bind:checked={components} disabled={busy}>
              Trust its JavaScript with the whole of klados
            </label>
            <p class="mt-1 text-xs text-muted">{question.components.text}</p>
          </div>
        {/if}
        <div class="border-t border-border pt-3 text-xs text-muted">
          <p>The plugin says:</p>
          <p dir="auto" class="mt-0.5 break-words">“{question.displayName}”{question.description ? `: ${question.description}` : ""}</p>
          {#if question.source}<p class="mt-1 break-all">It comes from {question.source}</p>{/if}
        </div>
      </div>
      <div class="flex justify-end gap-2 border-t border-border px-6 py-3">
        <button
          type="button"
          bind:this={cancel}
          onclick={ondecline}
          disabled={busy}
          class="px-3 py-1.5 text-sm rounded border border-border hover:bg-surface-hover transition-colors"
        >
          Cancel
        </button>
        <button
          type="button"
          onkeydown={(e) => e.repeat && e.preventDefault()}
          onclick={() => read && onagree(components)}
          aria-disabled={read ? undefined : "true"}
          disabled={busy}
          class="px-3 py-1.5 text-sm rounded border border-border bg-surface-hover font-medium hover:opacity-90 transition-opacity disabled:opacity-50"
        >
          {texts.yes}
        </button>
      </div>
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>
