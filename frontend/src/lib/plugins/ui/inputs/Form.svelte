<script lang="ts">
  import {endedWith, takeTyped} from "@klados/ui/edits";
  import {tick, untrack} from "svelte";
  import type {BlockForm} from "../model";
  import {Icon} from "../values";
  import Fields from "./Fields.svelte";
  import {focusField, problemsText, submitKey} from "./focus";
  import FormErrors from "./FormErrors.svelte";
  import {FormState} from "./form.svelte";
  import type {FormHandlers} from "./host";
  import ReadOnlyNote from "./ReadOnlyNote.svelte";
  import {BUTTONS, ERROR_TEXT} from "./styles";

  // The form block (PLUGIN_UI.md 4.8.1). Draw one instance per block key.
  let {block, host, sources}: {block: BlockForm} & FormHandlers = $props();

  const uid = $props.id();
  const formId = $derived(`${uid}-${block.id ?? "form"}`);
  // The panel around it goes first when the page changes: what the form says on its way out goes to the host it had.
  let last = untrack(() => host);
  $effect.pre(() => {
    last = host;
  });
  const key = untrack(() => `form ${block.k}`);
  const before = takeTyped(key); // of the one that broke here
  const form = untrack(() => new FormState(block, {id: block.id, send: host?.send && ((u) => last?.send?.(u)), kept: before?.state}));
  let sends = false; // what is in it is to be sent, and is lost with it
  $effect.pre(() => {
    // In a state it has no fields: those that were there stay.
    if (!block.state || block.inputs) {
      form.apply(block);
      sends = host?.bare === true || (!block.live && block.submit !== undefined);
    }
  });
  $effect(() => host?.onreopen?.(() => form.resend()));
  const id = untrack(() => block.id);
  $effect(() => () => {
    if (sends && form.unsaved) {
      endedWith({of: key, name: "entries", text: form.text(), state: form.kept(), again: before !== undefined});
    }
    form.close();
    last?.closed?.(id);
  });

  $effect(() => untrack(() => host?.opened?.({state: form, complain, submit: send})));

  const submit = $derived(block.live ? undefined : block.submit);
  const blocked = $derived(submit?.disabled === true || form.readOnly !== undefined);
  const reason = $derived(form.readOnly?.reason ?? submit?.disabledReason);
  const look = $derived(BUTTONS[submit?.intent === "danger" ? "danger" : "primary"]);
  let element = $state<HTMLFormElement>();
  let busy = $state(false);
  let announcement = $state("");
  let alive = true;
  $effect(() => () => {
    alive = false;
  });

  /** Shows what is wrong: the focus goes to the first field, and a screen reader hears the list. */
  async function complain() {
    announcement = "";
    await tick();
    const bad = form.fields.filter((f) => f.shown);
    announcement = problemsText(form.errors, bad);
    if (bad[0]) {
      focusField(formId, bad[0]);
    }
  }

  function onsubmit(e: SubmitEvent) {
    e.preventDefault();
    if (!host?.bare) {
      void send();
    }
  }

  async function send(): Promise<boolean> {
    if (!submit || blocked || busy) {
      return false;
    }
    if (form.attempt().length > 0) {
      await complain();
      return false;
    }
    busy = true;
    try {
      const refusal = await host?.submit?.({form: block.id, action: submit, values: form.shownValues()});
      if (!alive) {
        return !refusal;
      }
      if (refusal) {
        form.refuse(refusal);
        await complain();
      } else {
        form.saved();
        announcement = "";
        return true;
      }
    } catch (err) {
      if (alive) {
        form.refuse({message: err instanceof Error ? err.message : String(err)});
        await complain();
      }
    } finally {
      busy = false;
    }
    return false;
  }
</script>

{#if block.state === "pending" && form.fields.length === 0}
  <div class="flex flex-col gap-4" role="img" aria-label="Loading" aria-busy="true">
    {#each [1, 2, 3] as n (n)}
      <div class="flex flex-col gap-1.5">
        <div class="h-3 w-24 rounded bg-surface-hover motion-safe:animate-pulse"></div>
        <div class="h-8 rounded bg-surface-hover motion-safe:animate-pulse"></div>
      </div>
    {/each}
  </div>
{:else}
  <form
    bind:this={element}
    class="flex flex-col gap-4 text-fg"
    novalidate
    autocomplete="off"
    aria-busy={busy || undefined}
    {onsubmit}
    {@attach submitKey(() => element)}
    data-plugin-form={block.id}
  >
    {#if form.readOnly}
      <ReadOnlyNote reason={form.readOnly.reason} />
    {/if}
    {#if block.state && block.state !== "pending"}
      <p class="text-sm {ERROR_TEXT}">{block.error ?? "This form could not be loaded."}</p>
    {/if}
    <Fields {form} {formId} {sources} layout={block.layout} />
    <FormErrors errors={form.errors} />
    {#if submit && !host?.bare}
      <div class="flex justify-end items-center gap-3">
        {#if reason && blocked && !form.readOnly}
          <p id="{formId}-submit-reason" class="text-xs text-muted">{reason}</p>
        {/if}
        <button
          type="submit"
          class={look}
          aria-disabled={blocked || busy || undefined}
          aria-describedby={reason && blocked && !form.readOnly ? `${formId}-submit-reason` : undefined}
        >
          {#if submit.icon}
            <Icon name={submit.icon} />
          {/if}
          {busy ? "Working…" : submit.label}
        </button>
      </div>
    {/if}
    <p class="sr-only" role="alert">{announcement}</p>
  </form>
{/if}
