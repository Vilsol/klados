<script lang="ts">
  import {hasUnsavedEdits, takeTyped} from "@klados/ui";
  import {Dialog} from "bits-ui";
  import {onDestroy, type Snippet, tick, untrack} from "svelte";
  import {push} from "svelte-spa-router";
  import {type DraftMade, ManifestDraft} from "$lib/manifest/draft.svelte";
  import type {ManifestText} from "$lib/manifest/text.svelte";
  import {paths} from "$lib/paths";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {onShortcutAction} from "$lib/stores/shortcutActions";
  import {holdsPage, keepEscape, mayClose} from "$lib/utils/editor-dialog";
  import ApplyItems from "./ApplyItems.svelte";

  // A text with objects: it is written, then the cluster is asked what would become of
  // it, and only after that was shown it is sent. For one opening.
  let {
    open = $bindable(),
    ctxName,
    title,
    namespace,
    text,
    create = false,
    gvr = "",
    width = 960,
    typed,
    ready,
    off,
    submit,
    note,
    tools,
    above,
    beside,
  }: {
    open: boolean;
    ctxName: string;
    /** What it does, before the name of the cluster. */
    title: string;
    /** Where the objects go that say none. */
    namespace: string;
    text: ManifestText;
    create?: boolean;
    /** The kind of an object that does not say its own. */
    gvr?: string;
    width?: number;
    /** Something else that the user wrote would be lost with the dialog. */
    typed?: () => boolean;
    /** Has the text in order before it is checked, or says why it is not. */
    ready?: () => Promise<boolean>;
    /** Why the text cannot be checked now. */
    off?: string;
    /** What there is in place of a check, for what only the server can make. */
    submit?: () => Promise<void>;
    /** Of the text. */
    note?: string;
    tools?: Snippet;
    above?: Snippet;
    beside?: Snippet;
  } = $props();

  // What becomes of the text, once it was checked.
  let draft = $state.raw<ManifestDraft | undefined>();
  const stage = $derived(draft?.page.stage ?? "writing");
  // Why the last check came to no end.
  let trouble = $state("");
  let busy = $state(false);
  let mainButton = $state<HTMLElement>();
  let backButton = $state<HTMLElement>();
  let stopButton = $state<HTMLElement>();
  let objects = $state<HTMLElement>();

  onDestroy(() => draft?.close());

  async function paste() {
    try {
      const pasted = await navigator.clipboard.readText();
      if (pasted.trim() && stage === "writing") {
        text.replace(pasted);
      }
    } catch {
      notificationStore.push("Could not read clipboard", "error");
    }
  }

  const written = () => !draft?.page.complete && (text.written || !!typed?.());
  // What was typed into the one before, if that broke.
  const kind = untrack(() => `${create ? "create" : "apply"} ${ctxName}`);
  const before = takeTyped(kind);
  if (before) {
    untrack(() => text.replace(before.text));
  }

  // The dialog is pinned to the context it was opened for; once that
  // context leaves the list it refuses instead of acting elsewhere.
  const gone = $derived(!clusterStore.byId(ctxName));
  const readOnly = $derived(!clusterStore.canMutate());
  const stuck = $derived(busy || gone || !!off || (submit ? readOnly : !ready && text.empty));

  async function go() {
    if (stage !== "writing" || stuck) {
      return;
    }
    busy = true;
    try {
      if (submit) {
        await submit();
        return;
      }
      if (ready && !(await ready())) {
        return;
      }
    } finally {
      busy = false;
    }
    // What only the server can make has marks in the text for what is not shown.
    if (open && !stuck && !submit && !text.empty) {
      trouble = "";
      draft = new ManifestDraft({context: ctxName, namespace, text: text.value, create});
    }
  }

  $effect(() => {
    if (stage === "writing" && !gone) {
      const of = {of: "objects" as const, context: ctxName, namespace, create, ...(gvr && {gvr})};
      return untrack(() => text.helpedFor(of));
    }
  });

  /** Back to the text, at the line of the object that was looked at if something is wrong with it. */
  function back() {
    const item = draft?.items.find((i) => i.id === draft?.at);
    draft?.close();
    draft = undefined;
    if (item?.tone === "bad") {
      text.goTo(item.line);
    }
  }

  $effect(() => {
    if (draft && stage === "writing") {
      trouble = draft.page.trouble ?? "";
      back();
    }
  });

  /** Goes from the dialog to the object that was made, unless the user is somewhere else by now. */
  function opens(made: DraftMade) {
    notificationStore.push(made.says, "success");
    open = false;
    if (clusterStore.activeContext === ctxName && !hasUnsavedEdits(document.getElementById("main-content"))) {
      push(paths.detail(ctxName, made.gvr, made.namespace, made.name));
    }
  }

  $effect(() => {
    const made = draft?.made;
    if (made) {
      untrack(() => opens(made));
    }
  });

  // The keyboard goes to what there is to do now.
  const lost = $derived(draft?.lost);
  const listed = $derived(!!draft?.items.length);
  let left = false; // the text, for a check
  $effect(() => {
    const at = {
      writing: () => (text.focus() ? undefined : mainButton),
      trying: () => backButton,
      asking: () => objects,
      sending: lost ? () => backButton : () => stopButton,
      done: () => objects,
    }[stage];
    if (stage === "writing" ? left : stage === "trying" || listed) {
      tick().then(() => at()?.focus());
    }
    left = stage !== "writing";
  });

  function closes(): boolean {
    if (stage === "sending" && !lost) {
      // biome-ignore lint/suspicious/noAlert: as for unsaved YAML edits
      return confirm(`Objects are on their way to ${clusterStore.label(ctxName)}. What was sent may take effect, and the rest is not sent. Leave now?`);
    }
    return mayClose(written());
  }

  // Never sends anything that klados did not show, or does not ask about.
  $effect(() => onShortcutAction("confirmDialog", go));

  const BUTTON = "text-xs px-2.5 py-1 rounded transition-colors disabled:opacity-50";
  const PLAIN = `${BUTTON} border border-border hover:bg-surface-hover`;
  const MAIN = `${BUTTON} bg-accent text-accent-fg hover:opacity-90`;
</script>

<Dialog.Root
  bind:open={() => open, (to) => {
    if (to || closes()) {
      open = to;
      draft?.close();
    }
  }}
>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 bg-black/50 z-40" />
    <Dialog.Content
      onOpenAutoFocus={(e) => {
        if (!create) {
          e.preventDefault();
          text.focus();
        }
      }}
      class="fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-50 bg-surface border border-border rounded-lg shadow-xl flex flex-col"
      style="width: min({width}px, 94vw); height: min(720px, 92vh);"
    >
      <div class="flex flex-wrap items-center justify-end gap-2 px-4 py-3 border-b border-border shrink-0">
        <Dialog.Title class="text-sm font-semibold flex-1 basis-80 break-words" data-dialog-context={ctxName}>
          {title} {clusterStore.label(ctxName)}
          {#if gone}<span class="ml-2 text-xs font-normal text-destructive" data-dialog-context-gone>This cluster is no longer listed</span>{/if}
        </Dialog.Title>
        {#if stage === "writing"}
          {@render tools?.()}
          {#if !ready}<button type="button" onclick={paste} class={PLAIN}>Paste from Clipboard</button>{/if}
        {/if}
        {#if stage === "sending" && !lost}
          <button type="button" bind:this={stopButton} onclick={() => draft?.stop()} title="Sends no more of them" class={PLAIN}>Stop</button>
        {:else}
          <Dialog.Close class={PLAIN}>{stage === "done" || lost ? "Close" : "Cancel"}</Dialog.Close>
          {#if stage === "writing"}
            <button
              type="button"
              bind:this={mainButton}
              onclick={go}
              disabled={stuck}
              title={off ?? (submit ? "Asks you once more, as not all of it can be shown here" : "Asks the cluster what would change, which changes nothing")}
              class={MAIN}
            >
              {submit ? "Create" : "Check"}
            </button>
          {:else if !draft?.page.complete}
            <button type="button" bind:this={backButton} onclick={back} class={PLAIN}>Back to the text</button>
          {/if}
          {#if stage === "asking" && draft?.page.send && !lost}
            <button
              type="button"
              onclick={() => draft?.send()}
              disabled={!!draft.page.off || draft.choosing || gone}
              title={draft.page.off || (draft.choosing ? "What you chose is on its way to klados" : undefined)}
              class={MAIN}>{draft.page.send}</button
            >
          {/if}
        {/if}
      </div>
      {#if stage === "writing"}
        {@render above?.()}
        {#if readOnly || trouble}
          <div class="px-4 py-2 border-b border-border shrink-0 text-xs text-muted flex flex-col gap-1">
            {#if readOnly}<p role="status">Read-only: {submit || off ? "" : "it can be checked, and "}nothing is {create ? "created" : "applied"}</p>{/if}
            {#if trouble}<p role="alert" class="text-destructive break-words">{trouble}</p>{/if}
          </div>
        {/if}
      {/if}

      <div hidden={stage !== "writing"} class="flex-1 min-h-0 flex flex-col sm:flex-row">
        {@render beside?.()}
        <div class="flex-1 min-w-0 min-h-0 flex flex-col">
          {#if note}<p role="status" class="px-4 py-2 text-xs text-muted break-words">{note}</p>{/if}
          <div {@attach text.editor} use:keepEscape use:holdsPage={{written, typed: () => ({of: kind, name: "manifest", text: text.value, again: !!before})}} class="flex-1 min-h-0 overflow-hidden"></div>
        </div>
      </div>

      {#if draft && stage !== "writing"}<ApplyItems {draft} bind:list={objects} />{/if}
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>
