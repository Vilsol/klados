<script lang="ts">
  import {Dialog} from "bits-ui";
  import {cmYamlExtensions} from "@klados/ui";
  import {onDestroy} from "svelte";
  import {EditorView, keymap} from "@codemirror/view";
  import {EditorState, Prec} from "@codemirror/state";
  import {ApplyManifest, TryManifest} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {BrowseManifestFile} from "$api/github.com/Vilsol/klados/internal/services/appservice.js";
  import {capabilitiesStore} from "$lib/stores/capabilities.svelte.js";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {onShortcutAction} from "$lib/stores/shortcutActions";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {serverMessage} from "$lib/utils/errors";
  import {holdsPage, keepEscape, mayClose} from "$lib/utils/editor-dialog";
  import {answered, outcomeText, summary, type ApplyResult, type ManifestAnswer, type Outcome} from "$lib/utils/manifest";
  import ApplyConflicts from "./ApplyConflicts.svelte";
  import FieldConflicts from "./FieldConflicts.svelte";

  let {
    open = $bindable(false),
    ctxName,
  }: {
    open: boolean;
    ctxName: string;
  } = $props();

  let container: HTMLDivElement | undefined = $state();
  let view: EditorView | undefined;
  let applying = $state(false);
  let results = $state.raw<Outcome[]>([]);
  // What the results come to, "" for none.
  let said = $state("");
  // The text that the user is asked about, with what they said of it before.
  let asking = $state.raw<{yaml: string; answers: ManifestAnswer[]} | undefined>();
  // Which opening of the dialog an answer is for.
  let opening = 0;
  let editorContent = $state("");
  let appliedContent = $state("");

  function initEditor(doc = "") {
    view?.destroy();
    view = new EditorView({
      state: EditorState.create({
        doc,
        extensions: [
          // Ctrl+Enter applies, and adds no line to what is applied.
          Prec.highest(keymap.of([{key: "Mod-Enter", run: () => true}])),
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

  onDestroy(() => view?.destroy());

  $effect(() => {
    if (open && container && !view) {
      initEditor();
    }
    if (!open) {
      view?.destroy();
      view = undefined;
      results = [];
      said = "";
      asking = undefined;
      applying = false;
      opening++;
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

  const docCount = $derived(
    editorContent.split(/^---.*$/m).filter((doc) => doc.split("\n").some((line) => line.trim() && !line.trim().startsWith("#"))).length,
  );

  const editorEmpty = $derived(!editorContent.trim());
  const written = () => !editorEmpty && editorContent !== appliedContent;

  // The dialog is pinned to the context it was opened for; once that
  // context leaves the list it refuses instead of applying elsewhere.
  const gone = $derived(!clusterStore.byId(ctxName));
  const readOnly = $derived(!clusterStore.canMutate());

  async function ask(verb: string, rpc: () => Promise<void>) {
    applying = true;
    const now = opening;
    try {
      await rpc();
    } catch (e: unknown) {
      notificationStore.push(`${verb} failed: ${serverMessage(e)}`, "error");
    } finally {
      if (now === opening) {
        applying = false;
      }
    }
  }

  async function check() {
    if (!view || gone) {
      return;
    }
    const now = opening;
    const yaml = view.state.doc.toString();
    await ask("Check", async () => {
      const res = await TryManifest(ctxName, yaml);
      if (now === opening) {
        results = ((res?.objects ?? []) as ApplyResult[]).map((o) => ({...o, sent: false}));
        said = "This is what would happen. Nothing was applied.";
      }
    });
  }

  function applyManifest() {
    if (!view || gone) {
      return;
    }
    results = [];
    said = "";
    send(view.state.doc.toString(), []);
  }

  async function send(yaml: string, answers: ManifestAnswer[]) {
    const now = opening;
    const before = results;
    const label = clusterStore.label(ctxName);
    await ask("Apply", async () => {
      const res = await ApplyManifest(ctxName, yaml, answers);
      const got = ((res?.objects ?? []) as ApplyResult[]).map((o) => ({...o, sent: !!res.sent && !o.conflicts}));
      const all = [...before.filter((o) => o.sent), ...got].sort((a, b) => a.object - b.object);
      if (now !== opening) {
        notificationStore.push(`Apply to ${label}: ${summary(all)}`, "info");
        return;
      }
      results = all;
      said = summary(all);
      if (all.some((o) => o.conflicts)) {
        asking = {yaml, answers};
      } else if (!all.some((o) => o.error)) {
        appliedContent = yaml;
      }
    });
  }

  function answer(what: "take" | "leave" | undefined) {
    const about = asking;
    asking = undefined;
    if (about && what) {
      send(about.yaml, answered(about.answers, results, what === "take"));
    }
  }

  $effect(() => {
    if (!open) {
      return;
    }
    return onShortcutAction("confirmDialog", () => {
      if (!applying && !asking && !editorEmpty && !gone && !readOnly) {
        applyManifest();
      }
    });
  });

  function outcomeClass(o: Outcome): string {
    if (o.error || o.conflicts) {
      return "text-destructive";
    }
    if (o.action === "created") {
      return "text-green-400";
    }
    if (o.action === "configured") {
      return "text-blue-400";
    }
    return "text-muted";
  }
</script>

<Dialog.Root
  bind:open={() => open, (to) => {
    if (to || mayClose(written())) {
      open = to;
    }
  }}
>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 bg-black/50 z-40" />
    <Dialog.Content
      class="fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-50 bg-surface border border-border rounded-lg shadow-xl flex flex-col"
      style="width: min(800px, 92vw); height: min(700px, 90vh);"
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
        <button
          type="button"
          onclick={openFile}
          class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors"
        >
          Open File…
        </button>
        <button
          type="button"
          onclick={pasteFromClipboard}
          class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors"
        >
          Paste from Clipboard
        </button>
        <Dialog.Close class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors"
          >Cancel</Dialog.Close
        >
        <button
          type="button"
          onclick={check}
          disabled={applying || editorEmpty || gone}
          title="Asks the cluster what would change, which changes nothing"
          class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors disabled:opacity-50"
        >
          Check
        </button>
        <button
          type="button"
          onclick={applyManifest}
          disabled={applying || editorEmpty || gone || readOnly}
          class="text-xs px-2.5 py-1 rounded bg-accent text-accent-fg hover:opacity-90 transition-opacity disabled:opacity-50"
        >
          {#if applying}
            Applying…
          {:else if docCount > 0}
            Apply ({docCount}
            resource{docCount === 1 ? '' : 's'})
          {:else}
            Apply
          {/if}
        </button>
      </div>
      {#if readOnly}
        <p role="status" class="px-4 py-2 border-b border-border shrink-0 text-xs text-muted">Read-only: nothing is applied</p>
      {/if}

      <div bind:this={container} use:keepEscape use:holdsPage={written} class="flex-1 overflow-hidden min-h-0"></div>

      {#if said}
        <div class="border-t border-border shrink-0 max-h-48 overflow-y-auto px-4 py-2 flex flex-col gap-1">
          <p role="status" class="text-xs">{said}</p>
          {#each results as r (r.object)}
            <div class="flex items-start gap-2 text-xs font-mono">
              <span class="text-muted shrink-0">{r.gvr}/{r.namespace || '—'}/{r.name || '—'}</span>
              <span class="{outcomeClass(r)} break-words min-w-0">{outcomeText(r)}</span>
            </div>
            {#if r.conflicts && !asking}<FieldConflicts conflicts={r.conflicts} label="Fields of {r.kind} {r.name} that others manage" />{/if}
          {/each}
        </div>
      {/if}
      {#if asking}
        <ApplyConflicts
          outcomes={results}
          cluster={clusterStore.label(ctxName)}
          locked={gone ? "This cluster is no longer listed" : readOnly ? "Read-only: nothing is applied" : ""}
          onanswer={answer}
          onclosed={() => view?.focus()}
        />
      {/if}
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>
