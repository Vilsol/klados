<script lang="ts">
  import {endedWith} from "@klados/ui/edits";
  import {Dialog as Modal} from "bits-ui";
  import {onMount, tick, untrack} from "svelte";
  import {whyOff} from "../actions/state";
  import {getPanel} from "../blocks/context";
  import Blocks from "../blocks/Blocks.svelte";
  import Fields from "../inputs/Fields.svelte";
  import {focusField, problemsText, submitKey} from "../inputs/focus";
  import FormErrors from "../inputs/FormErrors.svelte";
  import ReadOnlyNote from "../inputs/ReadOnlyNote.svelte";
  import {BUTTONS} from "../inputs/styles";
  import type {Dialog} from "../model";
  import {Icon} from "../values";
  import {DialogState} from "./state.svelte";
  import Steps from "./Steps.svelte";

  // A dialog of a template (PLUGIN_UI.md 4.9): its blocks, its form or the
  // steps of its flow, and its buttons.
  let {dialog}: {dialog: Dialog} = $props();

  const panel = getPanel();
  const frame = $derived(panel.on.frame);
  const view = untrack(() => frame?.state ?? new DialogState((u) => panel.on.forms?.host?.send?.(u)));
  $effect.pre(() => view.apply(dialog));
  $effect(() => () => {
    if (view.dirty) {
      endedWith({name: "entries", text: view.form.text(), stays: frame !== undefined});
    }
  });

  const id = $props.id();
  const formId = `${id}-form`;
  const shown = $derived(view.dialog ?? dialog);
  const {form} = view;
  const step = $derived(view.step);
  const flow = $derived(view.steps.length > 1);
  const place = $derived(flow && step ? `Step ${view.index + 1} of ${view.steps.length}: ${step.title}` : undefined);
  const only = $derived(step && new Set(step.inputs?.map((i) => i.id)));
  const submit = $derived(shown.submit);
  const reason = $derived(frame?.blocked ?? form.readOnly?.reason ?? (view.last && submit ? whyOff(submit) : undefined));
  const blocked = $derived(frame?.blocked !== undefined || form.readOnly !== undefined || (view.last && submit?.disabled === true));
  // Read-only stops the submit and not the way to it.
  const nextBlocked = $derived(frame?.blocked !== undefined);
  const busy = $derived(view.checking || view.running);
  let element = $state<HTMLFormElement>();
  let content = $state<HTMLElement>();
  let closing = $state<HTMLButtonElement>();
  let announcement = $state("");

  /** The first control of what is shown, else the place where it stands. */
  async function focusShown() {
    await tick();
    const first = (step ? view.fieldsOf(step) : form.fields)[0];
    content?.focus({preventScroll: true});
    if (first) {
      focusField(formId, first);
    }
    content?.scrollIntoView?.({block: "nearest"});
  }

  async function complain() {
    announcement = "";
    await tick();
    const bad = (step ? view.fieldsOf(step) : form.fields).filter((f) => f.shown);
    announcement = problemsText(view.errors, bad);
    if (bad[0]) {
      focusField(formId, bad[0]);
    }
  }

  async function forward(e: SubmitEvent) {
    e.preventDefault();
    if (busy || (view.last ? blocked : nextBlocked)) {
      return;
    }
    announcement = "";
    if (!view.last) {
      await ((await view.next()) ? focusShown() : complain());
      return;
    }
    if (!submit) {
      return;
    }
    if (!(await view.submit(submit, (action, values) => panel.runner.submit(action, values)))) {
      if (view.errors.length > 0 || form.fields.some((f) => f.shown)) {
        await complain();
      }
    } else if (view.result?.stay) {
      await tick();
      closing?.focus();
    } else {
      frame?.done();
    }
  }

  onMount(() => {
    if (frame) {
      focusShown();
    }
  });
</script>

<div
  class="flex flex-col gap-2 min-h-0 flex-1"
  role={frame ? undefined : "dialog"}
  aria-labelledby={frame ? undefined : `${id}-title`}
  data-plugin-dialog-view={shown.k}
>
  {#if frame}
    <Modal.Title level={2} dir="auto" class="text-base font-semibold break-words px-5">{shown.title}</Modal.Title>
  {:else}
    <h2 id="{id}-title" dir="auto" class="text-base font-semibold break-words px-5 pt-5">{shown.title}</h2>
  {/if}
  {#if flow}<Steps titles={view.steps.map((s) => s.title)} at={view.index} />{/if}
  <div class="flex flex-col gap-3 min-h-0 flex-1 overflow-y-auto px-5 py-1" {@attach submitKey(() => element)}>
    {#if form.readOnly && submit}<ReadOnlyNote reason={form.readOnly.reason} />{/if}
    {#if shown.blocks?.length}<Blocks blocks={shown.blocks} />{/if}
    {#key step?.id}
      <div
        bind:this={content}
        tabindex="-1"
        role={place ? "group" : undefined}
        aria-label={place}
        class="flex flex-col gap-4 outline-none"
      >
        {#if step?.blocks?.length}<Blocks blocks={step.blocks} />{/if}
        {#if submit || form.fields.length > 0}
          <form bind:this={element} id={formId} class="flex flex-col gap-4" novalidate autocomplete="off" aria-busy={busy || undefined} onsubmit={forward}>
            <Fields {form} {formId} {only} layout={shown.layout} sources={panel.on.forms?.sources} />
          </form>
        {/if}
      </div>
    {/key}
    <FormErrors errors={view.errors} />
    {#if view.uncertain}
      <p role="status" class="text-sm rounded border border-warning/30 bg-warning/20 text-warning px-3 py-2 break-words" data-dialog-uncertain>
        This may have taken effect. Look before you send it again. {view.uncertain}
      </p>
    {/if}
    {#if view.result?.stay}
      <p role="status" dir="auto" class="flex items-start gap-2 text-sm rounded border border-success/30 bg-success/10 px-3 py-2 break-words" data-dialog-result>
        <Icon name="check" class="mt-0.5" />{view.result.toast ?? `${submit?.label}: done`}
      </p>
    {/if}
    <p class="sr-only" role="alert">{announcement}</p>
  </div>
  <div class="flex justify-end items-center gap-2 flex-wrap px-5 pb-5 pt-1">
    {#if reason && blocked && !form.readOnly && frame?.blocked === undefined}
      <p id="{id}-reason" dir="auto" class="text-xs text-muted me-auto min-w-0 break-words">{reason}</p>
    {/if}
    <button bind:this={closing} type="button" class={BUTTONS.default} onclick={() => frame?.close()}>
      <span dir="auto">{view.result ? "Close" : (shown.cancelLabel ?? "Cancel")}</span>
    </button>
    {#if view.index > 0}
      <button
        type="button"
        class={BUTTONS.default}
        aria-disabled={view.running || undefined}
        onclick={() => {
          if (!view.running) {
            view.back();
            focusShown();
          }
        }}>Back</button
      >
    {/if}
    {#if !view.last}
      <button type="submit" form={formId} class={BUTTONS.primary} aria-disabled={nextBlocked || busy || undefined}>{view.checking ? "Checking…" : "Next"}</button>
    {:else if submit}
      <button
        type="submit"
        form={formId}
        class={BUTTONS[submit.intent === "danger" ? "danger" : "primary"]}
        aria-disabled={blocked || busy || undefined}
        aria-describedby={reason && blocked && !form.readOnly && frame?.blocked === undefined ? `${id}-reason` : undefined}
      >
        {#if submit.icon}<Icon name={submit.icon} />{/if}
        <span dir="auto">{view.running ? "Working…" : (shown.submitLabel ?? submit.label)}</span>
      </button>
    {/if}
  </div>
</div>
