<script lang="ts">
  import {tick, untrack} from "svelte";
  import type {BlockForm} from "../model";
  import {Icon} from "../values";
  import Fields from "./Fields.svelte";
  import {focusField, problemsText} from "./focus";
  import {FormState} from "./form.svelte";
  import type {FormHandlers} from "./host";
  import {BUTTONS, ERROR_TEXT} from "./styles";

  // The form block (PLUGIN_UI.md 4.8.1). Draw one instance per block key.
  let {block, host, sources}: {block: BlockForm} & FormHandlers = $props();

  const uid = $props.id();
  const formId = $derived(`${uid}-${block.id ?? "form"}`);
  const form = untrack(() => new FormState(block, {id: block.id, send: host?.send && ((u) => host?.send?.(u))}));
  $effect.pre(() => form.apply(block));
  $effect(() => host?.onreopen?.(() => form.resend()));
  $effect(() => () => {
    form.close();
    host?.closed?.(block.id);
  });

  const submit = $derived(block.live ? undefined : block.submit);
  const blocked = $derived(submit?.disabled === true || form.readOnly !== undefined);
  const reason = $derived(form.readOnly?.reason ?? submit?.disabledReason);
  const look = $derived(BUTTONS[submit?.intent === "danger" ? "danger" : "primary"]);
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

  async function onsubmit(e: SubmitEvent) {
    e.preventDefault();
    if (!submit || blocked || busy) {
      return;
    }
    if (form.attempt().length > 0) {
      await complain();
      return;
    }
    busy = true;
    try {
      const refusal = await host?.submit?.({form: block.id, action: submit, values: form.shownValues()});
      if (!alive) {
        return;
      }
      if (refusal) {
        form.refuse(refusal);
        await complain();
      } else {
        form.attempted = false;
        announcement = "";
      }
    } catch (err) {
      if (alive) {
        form.refuse({message: err instanceof Error ? err.message : String(err)});
        await complain();
      }
    } finally {
      busy = false;
    }
  }

  /** Ctrl+Enter submits from anywhere, also where Enter alone means something else. */
  function submitKey(node: HTMLFormElement) {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && !e.isComposing) {
        e.preventDefault();
        node.requestSubmit();
      }
    };
    node.addEventListener("keydown", onKey, true);
    return () => node.removeEventListener("keydown", onKey, true);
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
    class="flex flex-col gap-4 text-fg"
    novalidate
    autocomplete="off"
    aria-busy={busy || undefined}
    {onsubmit}
    {@attach submitKey}
    data-plugin-form={block.id}
  >
    {#if form.readOnly}
      <p class="flex items-start gap-2 text-sm rounded border border-warning/30 bg-warning/20 text-warning px-3 py-2" role="note">
        <Icon name="lock" class="mt-0.5" />{form.readOnly.reason}
      </p>
    {/if}
    {#if block.state && block.state !== "pending"}
      <p class="text-sm {ERROR_TEXT}">{block.error ?? "This form could not be loaded."}</p>
    {/if}
    <Fields {form} {formId} {sources} layout={block.layout} />
    {#if form.errors.length > 0}
      <ul
        class="flex flex-col gap-1 text-sm rounded border border-destructive/30 bg-destructive/10 px-3 py-2 {ERROR_TEXT}"
        data-form-errors
      >
        {#each form.errors as error, i (i)}
          <li>{error}</li>
        {/each}
      </ul>
    {/if}
    {#if submit}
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
