<script lang="ts">
  import {Dialog} from "bits-ui";
  import {cmYamlExtensions} from "@klados/ui";
  import {onDestroy, tick} from "svelte";
  import {EditorView} from "@codemirror/view";
  import {EditorState} from "@codemirror/state";
  import {BrowseManifestFile} from "$api/github.com/Vilsol/klados/internal/services/appservice.js";
  import {capabilitiesStore} from "$lib/stores/capabilities.svelte.js";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {onShortcutAction} from "$lib/stores/shortcutActions";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {confirmKey, holdsPage, keepEscape, mayClose} from "$lib/utils/editor-dialog";
  import {ManifestDraft} from "$lib/manifest/draft.svelte";
  import ApplyItems from "./ApplyItems.svelte";

  let {
    open = $bindable(false),
    ctxName,
  }: {
    open: boolean;
    ctxName: string;
  } = $props();

  let container: HTMLDivElement | undefined = $state();
  let view: EditorView | undefined;
  // What becomes of the text, once it was checked.
  let draft = $state.raw<ManifestDraft | undefined>();
  const stage = $derived(draft?.page.stage ?? "writing");
  // Why the last check came to no end.
  let trouble = $state("");
  let editorContent = $state("");
  let appliedContent = $state("");
  let backButton = $state<HTMLElement>();
  let stopButton = $state<HTMLElement>();
  let objects = $state<HTMLElement>();

  function initEditor(doc = "") {
    view?.destroy();
    view = new EditorView({
      state: EditorState.create({
        doc,
        extensions: [
          confirmKey,
          ...cmYamlExtensions(),
          EditorView.updateListener.of((update) => {
            if (update.docChanged) {
              editorContent = update.state.doc.toString();
            }
          }),
        ],
      }),
      parent: container as HTMLDivElement,
    });
  }

  onDestroy(() => {
    view?.destroy();
    draft?.close();
  });

  $effect(() => {
    if (open && container && !view) {
      initEditor();
    }
    if (!open) {
      view?.destroy();
      view = undefined;
      draft?.close();
      draft = undefined;
      trouble = "";
      editorContent = "";
      appliedContent = "";
    }
  });

  function loadContent(text: string) {
    editorContent = text;
    if (view) {
      view.dispatch({changes: {from: 0, to: view.state.doc.length, insert: text}});
    } else if (container) {
      initEditor(text);
    }
  }

  let manifestFileInput = $state<HTMLInputElement>();

  // Desktop: native open dialog (returns the file's content, like
  // pre-split). Web: hidden file input.
  async function openFile() {
    if (!capabilitiesStore.nativeDialogs) {
      manifestFileInput?.click();
      return;
    }
    try {
      const content = await BrowseManifestFile();
      if (content) {
        loadContent(content);
      }
    } catch (e: unknown) {
      notificationStore.push((e as {message?: string})?.message ?? "Could not open file", "error");
    }
  }

  async function onManifestFileChosen(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) {
      return;
    }
    try {
      const content = await file.text();
      if (content) {
        loadContent(content);
      }
    } catch (err: unknown) {
      notificationStore.push((err as {message?: string})?.message ?? "Could not open file", "error");
    } finally {
      input.value = "";
    }
  }

  async function pasteFromClipboard() {
    try {
      const text = await navigator.clipboard.readText();
      if (text.trim()) {
        loadContent(text);
      }
    } catch {
      notificationStore.push("Could not read clipboard", "error");
    }
  }

  const editorEmpty = $derived(!editorContent.trim());
  const written = () => !editorEmpty && editorContent !== appliedContent;

  // The dialog is pinned to the context it was opened for; once that
  // context leaves the list it refuses instead of applying elsewhere.
  const gone = $derived(!clusterStore.byId(ctxName));
  const readOnly = $derived(!clusterStore.canMutate());

  // As in the native client (App.namespaceNow).
  const chosen = $derived(clusterStore.getSelectedNamespaces(ctxName));
  const namespace = $derived(chosen.length === 1 ? chosen[0] : "default");

  function check() {
    if (stage !== "writing" || editorEmpty || gone) {
      return;
    }
    trouble = "";
    draft = new ManifestDraft({context: ctxName, namespace, text: editorContent});
  }

  /** Back to the text, at the line of the object that was looked at if something is wrong with it. */
  function back() {
    const item = draft?.items.find((i) => i.id === draft?.at);
    draft?.close();
    draft = undefined;
    if (view && item?.tone === "bad" && item.line <= view.state.doc.lines) {
      view.dispatch({selection: {anchor: view.state.doc.line(item.line).from}, scrollIntoView: true});
    }
  }

  $effect(() => {
    if (draft && stage === "writing") {
      trouble = draft.page.trouble ?? "";
      back();
    } else if (draft?.page.complete) {
      appliedContent = editorContent;
    }
  });

  // The keyboard goes to what there is to do now.
  const lost = $derived(draft?.lost);
  const listed = $derived(!!draft?.items.length);
  $effect(() => {
    if (!open || (!draft && !view)) {
      return;
    }
    const at = {writing: undefined, trying: () => backButton, asking: () => objects, sending: () => (lost ? backButton : stopButton), done: () => objects}[stage];
    if (at === undefined || listed || stage === "trying") {
      tick().then(() => (at ? at()?.focus() : view?.focus()));
    }
  });

  function closes(): boolean {
    if (stage === "sending" && !lost) {
      // biome-ignore lint/suspicious/noAlert: as for unsaved YAML edits
      return confirm(`Objects are on their way to ${clusterStore.label(ctxName)}. What was sent may take effect, and the rest is not sent. Leave now?`);
    }
    return mayClose(written());
  }

  // Never sends anything: that is asked after it was shown.
  $effect(() => (open ? onShortcutAction("confirmDialog", check) : undefined));

  const BUTTON = "text-xs px-2.5 py-1 rounded transition-colors disabled:opacity-50";
</script>

<Dialog.Root
  bind:open={() => open, (to) => {
    if (to || closes()) {
      open = to;
    }
  }}
>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 bg-black/50 z-40" />
    <Dialog.Content
      class="fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-50 bg-surface border border-border rounded-lg shadow-xl flex flex-col"
      style="width: min(960px, 94vw); height: min(720px, 92vh);"
    >
      <div class="flex flex-wrap items-center justify-end gap-2 px-4 py-3 border-b border-border shrink-0">
        <Dialog.Title class="text-sm font-semibold flex-1 basis-80 truncate" data-dialog-context={ctxName}>
          Apply Manifest to {clusterStore.label(ctxName)}
          {#if gone}<span class="ml-2 text-xs font-normal text-destructive" data-dialog-context-gone>This cluster is no longer listed</span>{/if}
        </Dialog.Title>
        <input
          type="file"
          accept=".yaml,.yml,application/yaml"
          class="hidden"
          bind:this={manifestFileInput}
          onchange={onManifestFileChosen}
        >
        {#if stage === "writing"}
          <button type="button" onclick={openFile} class="{BUTTON} border border-border hover:bg-surface-hover">Open File…</button>
          <button type="button" onclick={pasteFromClipboard} class="{BUTTON} border border-border hover:bg-surface-hover">Paste from Clipboard</button>
        {/if}
        {#if stage === "sending" && !lost}
          <button type="button" bind:this={stopButton} onclick={() => draft?.stop()} title="Sends no more of them" class="{BUTTON} border border-border hover:bg-surface-hover">Stop</button>
        {:else}
          <Dialog.Close class="{BUTTON} border border-border hover:bg-surface-hover">{stage === "done" || lost ? "Close" : "Cancel"}</Dialog.Close>
          {#if stage === "writing"}
            <button
              type="button"
              onclick={check}
              disabled={editorEmpty || gone}
              title="Asks the cluster what would change, which changes nothing"
              class="{BUTTON} bg-accent text-accent-fg hover:opacity-90"
            >
              Check
            </button>
          {:else if !draft?.page.complete}
            <button type="button" bind:this={backButton} onclick={back} class="{BUTTON} border border-border hover:bg-surface-hover">Back to the text</button>
          {/if}
          {#if stage === "asking" && draft?.page.send && !lost}
            <button type="button" onclick={() => draft?.send()} disabled={!!draft.page.off || gone} title={draft.page.off} class="{BUTTON} bg-accent text-accent-fg hover:opacity-90">{draft.page.send}</button>
          {/if}
        {/if}
      </div>
      {#if stage === "writing"}
        <div class="px-4 py-2 border-b border-border shrink-0 text-xs text-muted flex flex-col gap-1">
          <p>Objects without a namespace go to <span class="text-fg">{namespace}</span>. Nothing is sent before you have seen what would change.</p>
          {#if readOnly}<p role="status">Read-only: it can be checked, and nothing is applied</p>{/if}
          {#if trouble}<p role="alert" class="text-destructive break-words">{trouble}</p>{/if}
        </div>
      {/if}

      <div bind:this={container} use:keepEscape use:holdsPage={written} hidden={stage !== "writing"} class="flex-1 overflow-hidden min-h-0"></div>

      {#if draft && stage !== "writing"}<ApplyItems {draft} bind:list={objects} />{/if}
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>
