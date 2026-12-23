<script lang="ts">
  import {AlertDialog} from "bits-ui";
  import {onMount} from "svelte";
  import {APP} from "../../template-entry";
  import ActionPreview from "./ActionPreview.svelte";
  import {questionTitle, questionVerb, targetText} from "./question";
  import type {Asking} from "./runner.svelte";
  import {BUTTON, DANGER_FILLED, NORMAL} from "./styles";

  // The server's question before an action (PLUGIN_UI.md 4.10.5). The title,
  // the facts, the preview and the buttons are klados' words; what the plugin
  // says of it stands in a box of its own, under its name.
  let {asking, onanswer}: {asking: Asking; onanswer: (typed: string | undefined) => void} = $props();
  const id = $props.id();
  const q = $derived(asking.question);
  const danger = $derived(q.facts.danger === true);
  // klados' own templates speak for klados.
  const own = $derived(q.facts.plugin === APP);
  const facts = $derived(
    [
      ["Change", q.facts.effect],
      ["Object", targetText(q.facts)],
      ["Cluster", q.facts.cluster],
      ["Plugin", own ? undefined : q.facts.plugin],
    ].filter(([, text]) => text),
  );
  let typed = $state("");
  // The plugin chose where the click was that brought this up. The second of a
  // double click, or a key held down, is no answer to what nobody has read.
  const READ_MS = 500;
  let read = $state(false);
  onMount(() => {
    const timer = setTimeout(() => (read = true), READ_MS);
    return () => clearTimeout(timer);
  });
  const told = $derived(!q.typeToConfirm || typed === q.typeToConfirm);
  const ready = $derived(read && told);
  let input = $state<HTMLInputElement | null>(null);
  let cancel = $state<HTMLElement | null>(null);
  let ok = $state<HTMLElement | null>(null);

  function confirm() {
    if (ready) {
      onanswer(typed);
    }
  }
</script>

<AlertDialog.Root open onOpenChange={(open) => !open && onanswer(undefined)}>
  <AlertDialog.Portal>
    <AlertDialog.Overlay class="fixed inset-0 bg-black/50 z-40" />
    <AlertDialog.Content
      class="plugin-ui fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-50 flex flex-col gap-3 bg-bg text-fg border border-border rounded-lg shadow-xl p-5 w-[32rem] max-w-[calc(100vw-1rem)] max-h-[85vh] overflow-y-auto"
      onOpenAutoFocus={(e) => {
        e.preventDefault();
        (input ?? (danger ? cancel : ok))?.focus();
      }}
    >
      <AlertDialog.Title dir="auto" class="text-base font-semibold break-words">{own ? q.title : questionTitle(q.facts)}</AlertDialog.Title>
      <AlertDialog.Description>
        <div role="group" aria-labelledby="{id}-facts" class="rounded border-s-4 bg-surface px-3 py-2 text-xs {danger ? 'border-destructive' : 'border-accent'}">
          <p id="{id}-facts" class="font-semibold mb-1">What klados will do</p>
          <dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5">
            {#each facts as [name, text] (name)}<dt class="text-muted">{name}</dt><dd dir="auto" class="break-words">{text}</dd>{/each}
          </dl>
        </div>
      </AlertDialog.Description>
      <ActionPreview {asking} />
      {#if !own}<div role="group" aria-labelledby="{id}-says" class="flex flex-col gap-0.5 rounded border-s-4 border-muted/50 bg-surface px-3 py-2 text-sm" data-plugin-says>
        <p id="{id}-says" class="text-xs text-muted">The plugin says</p>
        <p dir="auto" class="font-semibold break-words">{q.title}</p>
        {#if q.body}<p dir="auto" class="break-words whitespace-pre-line">{q.body}</p>{/if}
        <p class="text-xs text-muted break-words">It calls this “<bdi>{q.confirmLabel || q.label}</bdi>”.</p>
      </div>{/if}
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
        <button
          bind:this={ok}
          type="button"
          class="{danger ? DANGER_FILLED : BUTTON.primary} {NORMAL}"
          aria-disabled={ready ? undefined : "true"}
          aria-describedby={told ? undefined : `${id}-first`}
          onkeydown={(e) => e.repeat && e.preventDefault()}
          onclick={confirm}>{own ? q.label : questionVerb(q.facts)}</button
        >
        {#if !told}<span id="{id}-first" class="sr-only">What is asked for has to be typed first</span>{/if}
      </div>
    </AlertDialog.Content>
  </AlertDialog.Portal>
</AlertDialog.Root>
