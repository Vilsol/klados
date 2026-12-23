<script lang="ts">
  import {Dialog as Modal} from "bits-ui";
  import {untrack} from "svelte";
  import {provideClient} from "$lib/realtime";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {APP} from "../template-entry";
  import {Panel} from "../ui";
  import BlockState from "../ui/blocks/BlockState.svelte";
  import type {DialogFrame, PanelHandlers} from "../ui/blocks/context";
  import {DialogState} from "../ui/dialog/state.svelte";
  import {problemsText} from "../ui/inputs/focus";
  import {BUTTONS} from "../ui/inputs/styles";
  import type {PanelModel} from "../ui/model";
  import DiscardChanges from "./DiscardChanges.svelte";
  import type {DialogRequest} from "./open-dialog";
  import PanelNote from "./PanelNote.svelte";
  import {usePanel} from "./use-panel.svelte";

  // The window of a template's dialog (PLUGIN_UI.md 4.9): a panel of its own
  // over the page, whose own panels go on below it. What was typed is kept here
  // whatever becomes of the object, the cluster and the plugin.
  let {request, onclosed}: {request: DialogRequest; onclosed: () => void} = $props();

  const {entry, id, params, client, label} = untrack(() => request);
  provideClient(client);
  /** The page it was opened from is gone, and what that did for links with it. */
  let moved = $state(false);
  const at = $derived(moved ? {...request.at, onopenresource: undefined, ontab: undefined} : request.at);
  let uid = $state(untrack(() => request.uid));
  const panel = usePanel(() => ({entry, at, shown: true, client, dialog: {id, params, uid}}));
  const {store} = panel;
  $effect.pre(() => {
    uid ??= store.state?.targetUid || undefined;
  });
  const replaced = $derived(uid !== undefined && !!store.state?.targetUid && store.state.targetUid !== uid);

  const view = new DialogState((update) => panel.handlers.forms?.host?.send?.(update));
  $effect(() => store.onReopened(() => view.form.resend()));

  /** The newest model of the object it was opened for. */
  let drawn = $state.raw<PanelModel>();
  $effect.pre(() => {
    if (store.model?.dialog && !replaced) {
      drawn = store.model;
    }
  });
  const phase = $derived(store.status.phase);
  /** The server took the model back: the user may not see the object any more. */
  const withdrawn = $derived(phase === "error" && !store.model);
  const subject = $derived(at.name || "this");
  const lost = $derived(
    replaced
      ? `${subject} was deleted, and another object has its name now. What you entered stays here, and is not sent to the new one.`
      : phase === "live" && store.state && !store.model
        ? `The plugin does not offer this for ${subject} any more.`
        : undefined,
  );
  const blocked = $derived(lost ?? (["error", "failed", "unavailable"].includes(phase) ? store.status.message : undefined));
  $effect(() => {
    if (blocked) {
      view.stop();
    }
  });

  let content = $state<HTMLElement | null>(null);
  let asked = $state.raw<(discard: boolean) => void>();
  /** Closed by the user while its submit runs: the end is told in a toast. */
  let hidden = $state(false);
  let gone = false;

  function finish() {
    if (!gone) {
      gone = true;
      view.close();
      onclosed();
    }
  }

  /** Closes it, after a question when something would be lost, and does then what the user left it for. */
  export async function leave(then?: () => void): Promise<boolean> {
    if (asked) {
      return false;
    }
    if (!view.running && view.dirty) {
      const discard = await new Promise<boolean>((answer) => (asked = answer));
      asked = undefined;
      if (!discard) {
        return false;
      }
    }
    then?.();
    if (view.running) {
      hidden = true;
    } else {
      finish();
    }
    return true;
  }

  $effect(() => {
    if (hidden && !view.running) {
      const why = problemsText(
        view.form.errors,
        view.form.fields.filter((f) => f.shown),
      );
      if (why && !view.uncertain) {
        notificationStore.push(`${label}: ${why}`, "warning", {duration: 10_000});
      }
      finish();
    }
  });

  const frame: DialogFrame = {
    state: view,
    get blocked() {
      return blocked;
    },
    close: () => void leave(),
    done: finish,
  };
  /** What leads elsewhere closes it first. */
  const leaving = <A extends unknown[]>(fn: ((...args: A) => void) | undefined) => fn && ((...args: A) => void leave(() => fn(...args)));
  const handlers = $derived.by((): PanelHandlers => {
    const {onaction, onopen, onfilter, ...rest} = panel.handlers;
    const away = leaving(onaction);
    return {
      ...rest,
      frame,
      onopen: leaving(onopen),
      onfilter: leaving(onfilter),
      onclose: finish,
      onaction: (action) => (["open", "navigate", "openPanel"].includes(action.kind) ? away : onaction)?.(action),
    };
  });
  const SIZE = {s: "w-[26rem]", m: "w-[36rem]", l: "w-[60rem]"};
</script>

<svelte:window
  onhashchange={() => {
    moved = true;
    if (!view.dirty && !view.running) {
      finish();
    }
  }}
/>

<Modal.Root bind:open={() => !hidden, (open) => !open && void leave()}>
  <Modal.Portal>
    {#if !hidden}
      <Modal.Overlay class="fixed inset-0 bg-black/50 z-40" onclick={() => leave()} />
    {/if}
    <Modal.Content
      forceMount
      bind:ref={content}
      tabindex={-1}
      {hidden}
      class="plugin-ui fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-40 flex flex-col bg-bg text-fg border border-border rounded-lg shadow-xl max-w-[calc(100vw-1rem)] max-h-[85vh] outline-none {SIZE[
        drawn?.dialog?.size ?? 'm'
      ]}"
      data-plugin-dialog="{entry.key}#{id}"
      onInteractOutside={(e) => e.preventDefault()}
      onOpenAutoFocus={(e) => {
        e.preventDefault();
        if (!content?.contains(document.activeElement)) {
          content?.focus();
        }
      }}
    >
      {#if lost}
        <p role="alert" dir="auto" class="px-5 py-2 border-b border-border text-xs text-destructive break-words" data-dialog-lost>{lost}</p>
      {:else}
        <div class="shrink-0 *:px-5"><PanelNote {panel} /></div>
      {/if}
      <!-- What follows is the plugin's, whatever it says it is. -->
      <p class="px-5 pt-4 pb-0.5 text-xs text-muted">{#if entry.plugin !== APP}Plugin {entry.plugin}{/if}</p>
      {#if drawn && !withdrawn}
        <svelte:boundary>
          <Panel model={drawn} plugin={entry.plugin} place={panel.place} {...handlers} />
          {#snippet failed()}
            <p role="alert" class="px-5 pb-5 text-sm text-destructive">This dialog of the plugin {entry.plugin} could not be drawn.</p>
          {/snippet}
        </svelte:boundary>
      {:else}
        <div class="flex flex-col gap-3 px-5 pb-5">
          <Modal.Title level={2} dir="auto" class="text-base font-semibold break-words">{label}</Modal.Title>
          {#if !blocked}<div role="status" aria-label="Loading"><BlockState type="fields" state="pending" /></div>{/if}
          <div class="flex justify-end"><button type="button" class={BUTTONS.default} onclick={() => leave()}>Close</button></div>
        </div>
      {/if}
    </Modal.Content>
  </Modal.Portal>
</Modal.Root>
{#if asked}<DiscardChanges title={drawn?.dialog?.title || label} onanswer={asked} />{/if}
