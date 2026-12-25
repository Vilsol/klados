<script lang="ts">
  import {Combobox} from "@klados/ui";
  import {tick, untrack} from "svelte";
  import {hoverTooltip} from "@codemirror/view";
  import {linter} from "@codemirror/lint";
  import {yamlSchemaLinter, yamlSchemaHover} from "codemirror-json-schema/yaml";
  import {stateExtensions, handleRefresh} from "codemirror-json-schema";
  import {yamlSchemaCompletion} from "codemirror-yaml-completion";
  import {yaml as yamlLang} from "@codemirror/lang-yaml";
  import {GetAllTemplateGVRs, GetTemplates} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {GetSchema} from "$api/github.com/Vilsol/klados/internal/services/schemaservice.js";
  import {ManifestText} from "$lib/manifest/text.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {serverMessage} from "$lib/utils/errors";
  import {getLogger} from "$lib/logger";
  import {renderer} from "$lib/plugins/panels/renderer.svelte";
  import PluginMark from "$lib/plugins/PluginMark.svelte";
  import {slotRegistry} from "$lib/plugins/slots.svelte";
  import type {OpenForm} from "$lib/plugins/ui";
  import type {Draft} from "$lib/plugins/ui/model";
  import ManifestDialog from "./ManifestDialog.svelte";

  const log = getLogger("resources");

  const CHOICE =
    "inline-flex items-center gap-1 px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors aria-pressed:border-accent aria-pressed:bg-accent/10 disabled:opacity-50";

  interface TemplateItem {
    gvr: string;
    name: string;
    description: string;
    content: string;
    source: string;
  }

  let {open = $bindable(), ctxName, gvr = ""}: {open: boolean; ctxName: string; gvr?: string} = $props();

  const text = new ManifestText();
  const namespace = $derived(clusterStore.homeNamespace(ctxName));
  let selectedGvr = $derived(gvr);
  let allGvrs = $state<string[]>([]);
  let templates = $state<TemplateItem[]>([]);
  let selectedTemplateName = $state("");
  let prevSelectedTemplateName = "";
  const template = $derived(templates.find((t) => t.name === selectedTemplateName));
  let noTemplate = $state("");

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

  $effect(() => {
    void selectedGvr;
    formKey = "";
    leads = false;
    draft = undefined;
  });

  $effect(() => {
    text.lock(following);
    if (following && draft) {
      text.give(draft.yaml ?? "");
    }
  });

  /** Whether what was typed into the form may go. */
  // biome-ignore lint/suspicious/noAlert: as for a template
  const dropsForm = () => !form?.state.unsaved || confirm("Discard what you typed in the form?");

  function pickKind(to: string) {
    if (to !== selectedGvr && dropsForm()) {
      selectedGvr = to;
    }
  }

  function lead(key: string) {
    if (key === formKey ? leads : !dropsForm()) {
      return;
    }
    // biome-ignore lint/suspicious/noAlert: as for a template
    if (text.written && !confirm("Discard what you wrote in the YAML? The form makes it anew.")) {
      return;
    }
    formKey = key;
    leads = true;
  }

  $effect(() => {
    GetAllTemplateGVRs(ctxName)
      .then((gvrs: string[]) => {
        allGvrs = gvrs;
      })
      .catch((e) => log.warn("Failed to fetch template GVRs", {error: String(e)}));
  });

  $effect(() => {
    const kind = selectedGvr;
    let current = kind !== "";
    templates = [];
    selectedTemplateName = "";
    noTemplate = "";
    text.readAs();
    if (current) {
      GetTemplates(
        ctxName,
        kind,
        untrack(() => namespace),
      )
        .then((got: TemplateItem[]) => {
          if (!current) {
            return;
          }
          templates = got;
          // Not over what was written while they were on their way.
          if (got.length > 0 && !text.written && !leads) {
            use(got[0]);
          }
        })
        .catch((e) => {
          log.warn("Failed to fetch templates", {error: String(e)});
          if (current) {
            noTemplate = `There is no template: ${serverMessage(e)}`;
          }
        });
      GetSchema(ctxName, kind, "")
        .then((schema) => {
          if (current && schema && Object.keys(schema).length > 0) {
            text.readAs([
              yamlLang(),
              linter(yamlSchemaLinter(), {needsRefresh: handleRefresh}),
              hoverTooltip(yamlSchemaHover()),
              stateExtensions(schema),
              yamlSchemaCompletion(schema),
            ]);
          }
        })
        .catch((e) => log.warn("Failed to fetch schema for autocomplete", {error: String(e)}));
    }
    return () => {
      current = false;
    };
  });

  function use(of: TemplateItem) {
    selectedTemplateName = of.name;
    prevSelectedTemplateName = of.name;
    text.give(of.content);
  }

  function onTemplateValueChange(name: string) {
    const chosen = templates.find((t) => t.name === name);
    if (!chosen) {
      return;
    }
    // biome-ignore lint/suspicious/noAlert: intentional browser confirm for destructive action
    if (text.written && !confirm("Replace current YAML with selected template?")) {
      selectedTemplateName = prevSelectedTemplateName;
      return;
    }
    use(chosen);
  }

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

  // What was typed as secret is with the server only, which asks before it creates.
  async function submitForm() {
    if ((await formReady()) && (await form?.submit())) {
      open = false;
    }
  }
</script>

<ManifestDialog
  bind:open
  {ctxName}
  title="Create Resource in"
  create
  {namespace}
  {text}
  width={maker ? 1100 : 960}
  typed={() => !!form?.state.unsaved}
  ready={following ? formReady : undefined}
  off={flow ? "The last step of the form creates it" : undefined}
  submit={following && draft?.masked ? submitForm : undefined}
  note={following && draft?.error ? `No YAML yet: ${draft.error}` : undefined}
>
  {#snippet above()}
    <div class="flex items-center gap-x-3 gap-y-1 px-4 py-2 border-b border-border shrink-0 flex-wrap">
      <div class="flex items-center gap-2 min-w-0 flex-1">
        <span class="text-xs text-muted whitespace-nowrap">Resource Type</span>
        <div class="flex-1 min-w-0">
          <Combobox
            bind:value={() => selectedGvr, pickKind}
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
        {#if template?.description}<p class="basis-full text-xs text-muted break-words">{template.description}</p>{/if}
      {/if}
      {#if noTemplate}<p role="status" class="basis-full text-xs text-destructive break-words">{noTemplate}</p>{/if}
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
  {/snippet}
  {#snippet beside()}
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
              }}
            />
          {/key}
        {:else if renderer.failed}
          <p role="alert" class="text-sm text-destructive">The form could not be loaded. <button type="button" class="underline" onclick={() => renderer.retry()}>Try again</button></p>
        {/if}
      </div>
    {/if}
  {/snippet}
</ManifestDialog>
