<script lang="ts">
  import {AlertDialog} from "bits-ui";
  import {getPanel} from "../blocks/context";
  import {changeText, targetText} from "./question";
  import type {Asking} from "./runner.svelte";
  import {BUTTON, DANGER_FILLED, NORMAL} from "./styles";

  // The server's question before an action. What the host knows stands in a box
  // of its own, apart from the words of the plugin, and it alone says whether
  // this is dangerous.
  let {asking}: {asking: Asking} = $props();
  const {runner} = getPanel();
  const id = $props.id();
  const q = $derived(asking.question);
  const danger = $derived(q.facts.danger === true);
  const facts = $derived(
    [
      ["Change", changeText(q.facts)],
      ["Object", targetText(q.facts)],
      ["Cluster", q.facts.cluster],
      ["Plugin", q.facts.plugin],
    ].filter(([, text]) => text),
  );
  let typed = $state("");
  const ready = $derived(!q.typeToConfirm || typed === q.typeToConfirm);
  let input = $state<HTMLInputElement | null>(null);
  let cancel = $state<HTMLElement | null>(null);
  let ok = $state<HTMLElement | null>(null);

  function confirm() {
    if (ready) {
      runner.answer(typed);
    }
  }
</script>

<AlertDialog.Root open onOpenChange={(open) => !open && runner.answer(undefined)}>
  <AlertDialog.Portal>
    <AlertDialog.Overlay class="fixed inset-0 bg-black/50 z-40" />
    <AlertDialog.Content
      class="plugin-ui fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-50 flex flex-col gap-3 bg-bg text-fg border border-border rounded-lg shadow-xl p-5 w-[28rem] max-w-[calc(100vw-1rem)] max-h-[85vh] overflow-y-auto"
      onOpenAutoFocus={(e) => {
        e.preventDefault();
        (input ?? (danger ? cancel : ok))?.focus();
      }}
    >
      <AlertDialog.Title dir="auto" class="text-base font-semibold break-words">{q.title}</AlertDialog.Title>
      <AlertDialog.Description class="flex flex-col gap-3 text-sm">
        {#if q.body}<span dir="auto" class="break-words whitespace-pre-line">{q.body}</span>{/if}
        <div role="group" aria-labelledby="{id}-facts" class="rounded border-s-4 bg-surface px-3 py-2 text-xs {danger ? 'border-destructive' : 'border-accent'}">
          <p id="{id}-facts" class="font-semibold mb-1">What klados will do</p>
          <dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5">
            {#each facts as [name, text] (name)}<dt class="text-muted">{name}</dt><dd dir="auto" class="break-words">{text}</dd>{/each}
          </dl>
        </div>
      </AlertDialog.Description>
      {#if q.typeToConfirm}
        <div class="flex flex-col gap-1">
          <label for="{id}-typed" class="text-xs">Type <code class="font-mono font-semibold break-all select-all">{q.typeToConfirm}</code> to confirm</label>
          <input
            bind:this={input}
            bind:value={typed}
            id="{id}-typed"
            autocomplete="off"
            autocapitalize="off"
            spellcheck="false"
            aria-invalid={asking.problem ? "true" : undefined}
            aria-describedby={asking.problem ? `${id}-problem` : undefined}
            class="bg-bg text-fg border border-border rounded px-3 py-1.5 text-sm font-mono focus-visible:outline-2 focus-visible:outline-accent"
            onkeydown={(e) => {
              if (e.key === "Enter" && !e.isComposing) {
                e.preventDefault();
                confirm();
              }
            }}
          />
        </div>
      {/if}
      {#if asking.problem}<p id="{id}-problem" role="alert" class="text-xs text-destructive break-words">{asking.problem}</p>{/if}
      <div class="flex justify-end gap-2 flex-wrap">
        <AlertDialog.Cancel bind:ref={cancel} class="{BUTTON.default} {NORMAL}">Cancel</AlertDialog.Cancel>
        <button bind:this={ok} type="button" class="{danger ? DANGER_FILLED : BUTTON.primary} {NORMAL}" aria-disabled={ready ? undefined : "true"} onclick={confirm}
          ><span dir="auto" class="min-w-0 break-words">{q.confirmLabel || q.label}</span></button
        >
      </div>
    </AlertDialog.Content>
  </AlertDialog.Portal>
</AlertDialog.Root>
