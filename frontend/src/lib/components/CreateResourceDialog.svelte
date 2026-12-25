<script lang="ts">
  import {Dialog} from "bits-ui";
  import {Combobox, cmYamlExtensions} from "@klados/ui";
  import {onDestroy, tick, untrack} from "svelte";
  import {Code, ConnectError} from "@connectrpc/connect";
  import {EditorView, hoverTooltip} from "@codemirror/view";
  import {Compartment, EditorState} from "@codemirror/state";
  import {linter} from "@codemirror/lint";
  import {yamlSchemaLinter, yamlSchemaHover} from "codemirror-json-schema/yaml";
  import {stateExtensions, handleRefresh} from "codemirror-json-schema";
  import {yamlSchemaCompletion} from "codemirror-yaml-completion";
  import {yaml as yamlLang} from "@codemirror/lang-yaml";
  import {parseYaml} from "@klados/ui/kube-yaml";
  import {
    GetAllTemplateGVRs,
    GetTemplates,
    CreateResource,
    TryCreateResource,
  } from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {GetSchema} from "$api/github.com/Vilsol/klados/internal/services/schemaservice.js";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {onShortcutAction} from "$lib/stores/shortcutActions";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {serverMessage} from "$lib/utils/errors";
  import {confirmKey, holdsPage, keepEscape, mayClose} from "$lib/utils/editor-dialog";
  import {getLogger} from "$lib/logger";
  import {renderer} from "$lib/plugins/panels/renderer.svelte";
  import PluginMark from "$lib/plugins/PluginMark.svelte";
  import {slotRegistry} from "$lib/plugins/slots.svelte";
  import type {OpenForm} from "$lib/plugins/ui";
  import type {Draft} from "$lib/plugins/ui/model";

  const log = getLogger("resources");

  const CHOICE =
    "inline-flex items-center gap-1 px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors aria-pressed:border-accent aria-pressed:bg-accent/10 disabled:opacity-50";
  const NAME_LINE_RE = /^( +)name:/m;
  const NAME_NS_INJECT_RE = /^( +name:[^\n]*\n)/m;

  interface TemplateItem {
    gvr: string;
    name: string;
    description: string;
    content: string;
    source: string;
  }

  let {
    open = $bindable(false),
    ctxName,
    gvr: initialGvr = "",
    onsuccess,
  }: {
    open: boolean;
    ctxName: string;
    gvr?: string;
    onsuccess?: () => void;
  } = $props();

  let container: HTMLDivElement | undefined = $state();
  let view: EditorView | undefined;
  let saving = $state(false);
  // svelte-ignore state_referenced_locally
  let selectedGvr = $state(initialGvr);
  let allGvrs = $state<string[]>([]);
  let templates = $state<TemplateItem[]>([]);
  let selectedTemplateName = $state("");
  let prevSelectedTemplateName = $state("");
  let editorDirty = $state(false);

  // A plugin may have a form for the kind. While it leads, the YAML follows it and
  // cannot be edited; once the user takes the YAML over, the form changes nothing
  // of it, and leads again only after they agree to lose what they wrote.
  const forms = $derived(slotRegistry.templates.filter((t) => t.slot === "createForm" && t.gvr === selectedGvr));
  let formKey = $state("");
  let leads = $state(false);
  const maker = $derived(forms.find((f) => f.key === formKey));
  const following = $derived(leads && maker !== undefined);
  let draft = $state.raw<Draft | undefined>();
  let form = $state.raw<OpenForm | undefined>();
  const CreatePanel = $derived(maker && renderer.use()?.CreatePanel);
  // The last step of a flow has its own button.
  const flow = $derived(following && draft !== undefined && form === undefined);
  let verdict = $state.raw<{good: boolean; text: string} | undefined>();
  const lock = new Compartment();
  const locked = (on: boolean) => (on ? [EditorState.readOnly.of(true), EditorView.editable.of(false)] : []);

  $effect(() => {
    void selectedGvr;
    void open;
    formKey = "";
    leads = false;
    draft = undefined;
  });

  $effect(() => {
    const on = following;
    view?.dispatch({effects: lock.reconfigure(locked(on))});
    if (on && draft) {
      put(draft.yaml ?? "");
    }
  });

  function put(text: string) {
    if (view && view.state.doc.toString() !== text) {
      view.dispatch({changes: {from: 0, to: view.state.doc.length, insert: text}});
    }
    editorDirty = false;
  }

  function lead(key: string) {
    if (key === formKey && leads) {
      return;
    }
    // biome-ignore lint/suspicious/noAlert: as for a template
    if (editorDirty && !confirm("Discard what you wrote in the YAML? The form makes it anew.")) {
      return;
    }
    formKey = key;
    leads = true;
  }

  const written = () => editorDirty || !!form?.state.unsaved;

  let currentSchema: Record<string, unknown> | null = null;

  function initEditor(doc: string, schema?: Record<string, unknown> | null) {
    const cursorPos = view ? Math.min(view.state.selection.main.head, doc.length) : 0;
    view?.destroy();
    view = new EditorView({
      state: EditorState.create({
        doc,
        selection: {anchor: cursorPos},
        extensions: [
          confirmKey,
          ...cmYamlExtensions({
            lang: schema ? [
              yamlLang(),
              linter(yamlSchemaLinter(), {needsRefresh: handleRefresh}),
              hoverTooltip(yamlSchemaHover()),
              stateExtensions(schema),
              yamlSchemaCompletion(schema),
            ] : undefined,
          }),
          EditorView.updateListener.of((update) => {
            if (update.docChanged) {
              editorDirty = true;
              verdict = undefined;
            }
          }),
          lock.of(locked(following)),
        ],
      }),
      parent: container as HTMLDivElement,
    });
    editorDirty = false;
  }

  onDestroy(() => view?.destroy());

  $effect(() => {
    if (open && ctxName) {
      GetAllTemplateGVRs(ctxName)
        .then((gvrs: string[]) => {
          allGvrs = gvrs;
        })
        .catch((e) => log.warn("Failed to fetch template GVRs", {error: String(e)}));
    }
  });

  $effect(() => {
    if (open) {
      selectedGvr = initialGvr;
    }
  });

  $effect(() => {
    if (selectedGvr && ctxName) {
      const gvr = selectedGvr;
      GetTemplates(ctxName, gvr)
        .then((t: TemplateItem[]) => {
          if (selectedGvr !== gvr) {
            return;
          }
          templates = t;
          selectedTemplateName = "";
          // Not over what was written while they were on their way.
          if (t.length > 0 && !editorDirty) {
            loadTemplate(t[0]);
          }
        })
        .catch((e) => log.warn("Failed to fetch templates", {error: String(e)}));
    } else {
      templates = [];
      selectedTemplateName = "";
    }
  });

  $effect(() => {
    if (open && container && !view) {
      initEditor("", currentSchema);
      // Trigger schema fetch for the initial GVR
      if (selectedGvr && ctxName) {
        fetchAndApplySchema(selectedGvr);
      }
    }
    if (!open && view) {
      view.destroy();
      view = undefined;
      lastSchemaGvr = "";
      currentSchema = null;
    }
  });

  // Fetch schema when GVR changes; rebuild editor to apply it.
  let lastSchemaGvr = "";

  function fetchAndApplySchema(gvr: string) {
    if (!gvr || !ctxName || !view) {
      return;
    }
    if (gvr === lastSchemaGvr) {
      return;
    }
    lastSchemaGvr = gvr;
    GetSchema(ctxName, gvr, "")
      .then((schema) => {
        if (view && selectedGvr === gvr && schema && Object.keys(schema).length > 0) {
          currentSchema = schema;
          const doc = view.state.doc.toString();
          const written = editorDirty;
          initEditor(doc, schema);
          editorDirty = written;
        }
      })
      .catch((e) => log.warn("Failed to fetch schema for autocomplete", {error: String(e)}));
  }

  $effect(() => {
    const gvr = selectedGvr;
    if (gvr && ctxName && view) {
      fetchAndApplySchema(gvr);
    }
  });

  function injectNamespace(content: string, ns: string): string {
    if (!ns || content.includes("namespace:")) {
      return content;
    }
    const nameMatch = content.match(NAME_LINE_RE);
    if (!nameMatch) {
      return content;
    }
    const indent = nameMatch[1];
    return content.replace(NAME_NS_INJECT_RE, `$1${indent}namespace: ${ns}\n`);
  }

  function loadTemplateContent(tmpl: TemplateItem) {
    const content = injectNamespace(tmpl.content, untrack(() => clusterStore.homeNamespace(ctxName)));
    if (view) {
      view.dispatch({changes: {from: 0, to: view.state.doc.length, insert: content}});
      editorDirty = false;
    } else if (container) {
      initEditor(content);
    }
  }

  // Used by the GVR-change $effect to auto-load the first template (also sets selectedTemplateName).
  function loadTemplate(tmpl: TemplateItem) {
    selectedTemplateName = tmpl.name;
    prevSelectedTemplateName = tmpl.name;
    loadTemplateContent(tmpl);
  }

  function onTemplateValueChange(name: string) {
    const tmpl = templates.find((t) => t.name === name);
    if (!tmpl) {
      return;
    }
    // biome-ignore lint/suspicious/noAlert: intentional browser confirm for destructive action
    if (editorDirty && !confirm("Replace current YAML with selected template?")) {
      selectedTemplateName = prevSelectedTemplateName;
      return;
    }
    prevSelectedTemplateName = name;
    loadTemplateContent(tmpl);
  }

  async function importFromClipboard() {
    try {
      const text = await navigator.clipboard.readText();
      if (text.trim()) {
        view?.dispatch({changes: {from: 0, to: view?.state.doc.length, insert: text}});
        editorDirty = true;
      }
    } catch {
      notificationStore.push("Could not read clipboard", "error");
    }
  }

  // The dialog is pinned to the context it was opened for; once that
  // context leaves the list it refuses instead of creating elsewhere.
  const gone = $derived(!clusterStore.byId(ctxName));
  // Check still works then.
  const readOnly = $derived(!clusterStore.canMutate());

  /** The form is in order, and the YAML is what it comes to. */
  async function formReady(): Promise<boolean> {
    if (!form) {
      return false;
    }
    if (form.state.attempt().length === 0 && !(await form.state.answer())) {
      notificationStore.push("The form could not be checked. Try again.", "error");
      return false;
    }
    if (form.state.errors.length > 0 || form.state.fields.some((f) => f.shown)) {
      await form.complain();
      return false;
    }
    await tick();
    if (!draft?.yaml) {
      notificationStore.push(`The form makes no object: ${draft?.error ?? "nothing came of it"}`, "error");
      return false;
    }
    return true;
  }

  async function check() {
    if (!view || gone || (following && !(await formReady()))) {
      return;
    }
    const text = view.state.doc.toString();
    saving = true;
    let found: typeof verdict;
    try {
      const parsed = parseYaml(text) as import("$lib/types").KubernetesResource | undefined;
      if (parsed) {
        await TryCreateResource(ctxName, selectedGvr, parsed.metadata?.namespace || clusterStore.homeNamespace(ctxName), parsed);
      }
      found = parsed ? {good: true, text: "The cluster would create it."} : {good: false, text: "Invalid YAML"};
    } catch (e: unknown) {
      const untried = e instanceof ConnectError && e.code === Code.FailedPrecondition;
      found = untried
        ? {good: true, text: `It was ${serverMessage(e)}. You can create it all the same.`}
        : {good: false, text: `The cluster would not create it: ${serverMessage(e)}`};
    } finally {
      saving = false;
    }
    if (view?.state.doc.toString() === text) {
      verdict = found;
    }
  }

  async function apply() {
    const seen = view?.state.doc.toString();
    if (!view || gone || flow || (following && !(await formReady()))) {
      return;
    }
    if (view.state.doc.toString() !== seen) {
      notificationStore.push("The form changed the YAML just now. Look at it, and create it then.", "warning");
      return;
    }
    saving = true;
    try {
      if (following && draft?.masked) {
        // What was typed as secret is with the server only.
        if (await form?.submit()) {
          open = false;
          onsuccess?.();
        }
        return;
      }
      const yamlText = view.state.doc.toString();
      const parsed = parseYaml(yamlText) as import("$lib/types").KubernetesResource;
      if (!parsed) {
        notificationStore.push("Invalid YAML", "error");
        return;
      }
      const ns = parsed.metadata?.namespace || clusterStore.homeNamespace(ctxName);
      const gvrToUse = selectedGvr || "";
      await CreateResource(ctxName, gvrToUse, ns, parsed);
      notificationStore.push(`Created ${parsed.metadata?.name ?? "resource"}`, "success");
      open = false;
      onsuccess?.();
    } catch (e: unknown) {
      notificationStore.push(`Create failed: ${serverMessage(e)}`, "error");
    } finally {
      saving = false;
    }
  }

  $effect(() => {
    if (!open) {
      return;
    }
    return onShortcutAction("confirmDialog", () => {
      if (!saving && !gone && !readOnly) {
        apply();
      }
    });
  });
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
      style="width: min({maker ? 1100 : 800}px, 92vw); height: min(640px, 85vh);"
    >
      <div class="flex items-center gap-2 px-4 py-3 border-b border-border shrink-0">
        <Dialog.Title class="text-sm font-semibold flex-1 truncate" data-dialog-context={ctxName}>
          Create Resource in {clusterStore.label(ctxName)}
          {#if gone}<span class="ml-2 text-xs font-normal text-destructive" data-dialog-context-gone>This cluster is no longer listed</span>{/if}
        </Dialog.Title>
        <button
          type="button"
          onclick={importFromClipboard}
          class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors"
        >
          Import from Clipboard
        </button>
        <Dialog.Close class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors"
          >Cancel</Dialog.Close
        >
        <button
          type="button"
          onclick={check}
          disabled={saving || gone || flow || (following && draft?.masked)}
          title="Asks the cluster whether it would create it, which creates nothing"
          class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors disabled:opacity-50"
        >
          Check
        </button>
        <button
          type="button"
          onclick={apply}
          disabled={saving || gone || readOnly || flow}
          title={flow ? "The last step of the form creates it" : undefined}
          class="text-xs px-2.5 py-1 rounded bg-accent text-accent-fg hover:opacity-90 transition-opacity disabled:opacity-50"
        >
          {saving ? 'Creating…' : 'Create'}
        </button>
      </div>
      {#if readOnly}
        <p role="status" class="px-4 py-2 border-b border-border shrink-0 text-xs text-muted">Read-only: nothing is created</p>
      {/if}

      <div class="flex items-center gap-3 px-4 py-2 border-b border-border shrink-0 flex-wrap">
        <div class="flex items-center gap-2 min-w-0 flex-1">
          <span class="text-xs text-muted whitespace-nowrap">Resource Type</span>
          <div class="flex-1 min-w-0">
            <Combobox
              bind:value={selectedGvr}
              options={allGvrs.map((g) => ({ value: g, label: g }))}
              placeholder="Select resource type…"
              searchPlaceholder="Search GVRs…"
              size="xs"
            />
          </div>
        </div>
        {#if templates.length > 0 && !following}
          <div class="flex items-center gap-2 min-w-0 flex-1">
            <span class="text-xs text-muted whitespace-nowrap">Template</span>
            <div class="flex-1 min-w-0">
              <Combobox
                bind:value={selectedTemplateName}
                options={templates.map((t) => ({ value: t.name, label: t.name }))}
                placeholder="Select template…"
                searchPlaceholder="Search templates…"
                size="xs"
                onValueChange={onTemplateValueChange}
              />
            </div>
          </div>
        {/if}
      </div>

      {#if forms.length > 0}
        <div class="flex items-center gap-2 px-4 py-2 border-b border-border shrink-0 flex-wrap text-xs">
          <div role="group" aria-label="How to write it" class="flex items-center gap-1 flex-wrap">
            {#each forms as f (f.key)}
              <button type="button" aria-pressed={following && formKey === f.key} onclick={() => lead(f.key)} class="{CHOICE} max-w-64">
                <span class="truncate" dir="auto">{f.label || "Form"}</span><PluginMark plugin={f.plugin} />
              </button>
            {/each}
            <button
              type="button"
              aria-pressed={!following}
              disabled={following && draft?.masked}
              title={following && draft?.masked ? "It holds a value that is not shown, so only the form can make it" : undefined}
              onclick={() => {
                leads = false;
              }}
              class={CHOICE}>YAML</button
            >
          </div>
          {#if maker}
            <p class="text-muted" role="status">
              {following ? `The YAML of the new ${selectedGvr} follows the form. Choose YAML to edit it.` : "You edit the YAML now, and the form does not change it."}
            </p>
          {/if}
        </div>
      {/if}
      {#if verdict}
        <p role="status" class="px-4 py-2 border-b border-border shrink-0 text-xs break-words {verdict.good ? 'text-fg' : 'text-destructive'}">{verdict.text}</p>
      {/if}

      <div class="flex-1 min-h-0 flex flex-col sm:flex-row">
        {#if maker}
          <div class="flex-1 min-w-0 min-h-0 overflow-auto p-4 border-b sm:border-b-0 sm:border-e border-border {following ? '' : 'hidden'}" data-create-form={maker.key}>
            <p class="flex justify-end pb-2"><PluginMark plugin={maker.plugin} named /></p>
            {#if CreatePanel}
              {#key maker.key}
                <CreatePanel
                  entry={maker}
                  context={ctxName}
                  shown={following}
                  ondraft={(d: Draft | undefined) => {
                    draft = d;
                  }}
                  onform={(f: OpenForm | undefined) => {
                    form = f;
                  }}
                  onclose={() => {
                    open = false;
                    onsuccess?.();
                  }}
                />
              {/key}
            {:else if renderer.failed}
              <p role="alert" class="text-sm text-destructive">The form could not be loaded. <button type="button" class="underline" onclick={() => renderer.retry()}>Try again</button></p>
            {/if}
          </div>
        {/if}
        <div class="flex-1 min-w-0 min-h-0 flex flex-col">
          {#if following && draft?.error}<p role="status" class="px-4 py-2 text-xs text-muted break-words">No YAML yet: {draft.error}</p>{/if}
          <div bind:this={container} use:keepEscape use:holdsPage={written} class="flex-1 min-h-0 overflow-hidden"></div>
        </div>
      </div>
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>
