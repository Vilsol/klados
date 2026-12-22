<script lang="ts">
  import {AlertDialog} from "bits-ui";
  import {untrack} from "svelte";
  import {getPanel} from "../blocks/context";
  import type {Asking} from "./runner.svelte";
  import {whyOff} from "./state";
  import {BUTTON, DANGER_FILLED, NORMAL} from "./styles";

  // The question before an action. It follows the model: what is confirmed is
  // what the panel says at that moment.
  let {asking}: {asking: Asking} = $props();
  const panel = getPanel();
  const id = $props.id();
  const {confirm, action} = $derived(asking);
  const danger = $derived(action?.intent === "danger");
  const gone = $derived(action ? whyOff(action) : "This action is no longer offered");
  let typed = $state("");
  const ready = $derived(!gone && (!confirm.typeToConfirm || typed === confirm.typeToConfirm));
  const preview = untrack(() => asking.preview?.());
  let input = $state<HTMLInputElement | null>(null);
  let cancel = $state<HTMLElement | null>(null);
  let ok = $state<HTMLElement | null>(null);

  function answer(yes: boolean) {
    if (!yes || ready) {
      panel.runner.answer(yes);
    }
  }
</script>

<AlertDialog.Root open onOpenChange={(open) => !open && answer(false)}>
  <AlertDialog.Portal>
    <AlertDialog.Overlay class="fixed inset-0 bg-black/50 z-40" />
    <AlertDialog.Content
      class="plugin-ui fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-50 flex flex-col gap-3 bg-surface text-fg border border-border rounded-lg shadow-xl p-5 w-[28rem] max-w-[calc(100vw-1rem)] max-h-[85vh] overflow-y-auto"
      onOpenAutoFocus={(e) => {
        e.preventDefault();
        (input ?? (danger ? cancel : ok))?.focus();
      }}
    >
      <AlertDialog.Title dir="auto" class="text-base font-semibold break-words">{confirm.title}</AlertDialog.Title>
      <AlertDialog.Description class={confirm.body ? "text-sm text-muted break-words whitespace-pre-line" : "sr-only"} dir="auto">
        {confirm.body ?? action?.label ?? ""}
      </AlertDialog.Description>
      {#if preview}
        <section aria-label="What will change" class="text-xs">
          {#await preview}
            <div role="img" aria-label="Loading" aria-busy="true" class="h-3 w-2/3 rounded bg-surface-hover motion-safe:animate-pulse"></div>
          {:then p}
            {#if p.yaml}
              <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
              <pre tabindex="0" class="max-h-60 overflow-auto rounded border border-border bg-bg p-2 font-mono focus-visible:outline-2 focus-visible:outline-accent">{p.yaml}</pre>
            {:else if p.changes?.length}
              <ul class="flex flex-col gap-1 rounded border border-border bg-bg p-2 font-mono max-h-60 overflow-auto">
                {#each p.changes as c, i (i)}
                  <li class="break-all">
                    {c.path}: {#if c.before !== undefined}<del class="text-destructive">{c.before}</del>{:else}<span class="text-muted">not set</span>{/if}
                    <span aria-hidden="true">→</span>
                    {#if c.after !== undefined}<ins class="text-success no-underline">{c.after}</ins>{:else}<span class="text-muted">removed</span>{/if}
                  </li>
                {/each}
              </ul>
            {:else}
              <p class="text-muted">Nothing changes: the object is already so.</p>
            {/if}
          {:catch e}
            <p class="text-warning break-words">The change could not be shown: {e instanceof Error ? e.message : e}</p>
          {/await}
        </section>
      {/if}
      {#if confirm.typeToConfirm}
        <div class="flex flex-col gap-1">
          <label for="{id}-typed" class="text-xs">Type <code class="font-mono font-semibold break-all select-all">{confirm.typeToConfirm}</code> to confirm</label>
          <input
            bind:this={input}
            bind:value={typed}
            id="{id}-typed"
            autocomplete="off"
            autocapitalize="off"
            spellcheck="false"
            class="bg-bg text-fg border border-border rounded px-3 py-1.5 text-sm font-mono focus-visible:outline-2 focus-visible:outline-accent"
            onkeydown={(e) => {
              if (e.key === "Enter" && !e.isComposing) {
                e.preventDefault();
                answer(true);
              }
            }}
          />
        </div>
      {/if}
      <p role="status" class="text-xs text-warning break-words {gone ? '' : 'sr-only'}">{gone ?? ""}</p>
      <div class="flex items-center gap-2 flex-wrap">
        <p class="flex-1 text-xs text-muted min-w-0 break-words">{#if panel.plugin}Plugin {panel.plugin}{/if}</p>
        <AlertDialog.Cancel bind:ref={cancel} class="{BUTTON.default} {NORMAL}">Cancel</AlertDialog.Cancel>
        <button bind:this={ok} type="button" class="{danger ? DANGER_FILLED : BUTTON.primary} {NORMAL}" aria-disabled={ready ? undefined : "true"} onclick={() => answer(true)}
          >{confirm.confirmLabel ?? action?.label ?? "Confirm"}</button
        >
      </div>
    </AlertDialog.Content>
  </AlertDialog.Portal>
</AlertDialog.Root>
