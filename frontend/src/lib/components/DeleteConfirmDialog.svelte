<script lang="ts">
  import {clusterStore} from "$lib/stores/cluster.svelte";
  // The confirmation for deleting one object. Objects whose deletion takes
  // much more with it (a namespace, a CRD, a node, a PV) say what goes and
  // ask for the name to be typed; others get a plain confirmation.
  import {Dialog} from "bits-ui";
  import {deleteConsequence} from "$lib/utils/delete-impact";
  import {Rights} from "$lib/stores/rights.svelte";
  import {visibleName} from "$lib/utils/visible";
  import TypedConfirm from "./TypedConfirm.svelte";

  let {
    open = $bindable(false),
    gvr,
    contextName,
    namespace = "",
    name,
    onconfirm,
  }: {
    open: boolean;
    gvr: string;
    contextName: string;
    namespace?: string;
    name: string;
    onconfirm: () => void;
  } = $props();

  const consequence = $derived(deleteConsequence(gvr, name));
  let typed = $state("");
  const rights = new Rights(() => (open ? {context: contextName, gvr, objects: [{namespace, name}], actions: ["delete"]} : null));
  const refused = $derived(rights.why("delete"));
  const canConfirm = $derived(!refused && (consequence === null || typed === name));

  $effect(() => {
    if (!open) {
      typed = "";
    }
  });

  function confirm(e: SubmitEvent) {
    e.preventDefault();
    if (!canConfirm) {
      return;
    }
    open = false;
    onconfirm();
  }
</script>

<Dialog.Root bind:open>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 bg-black/50 z-40" />
    <Dialog.Content
      class="fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-50 bg-surface border border-border rounded-lg shadow-xl p-6 w-[28rem] max-w-[90vw]"
      data-delete-confirm={consequence ? "typed" : "plain"}
    >
      <form onsubmit={confirm} class="flex flex-col gap-4">
        <Dialog.Title class="text-base font-semibold break-words">Delete {visibleName(name)}</Dialog.Title>
        <Dialog.Description class="text-sm text-muted flex flex-col gap-2 break-words">
          {#if consequence}
            <span class="text-destructive font-medium">{consequence}</span>
          {/if}
          <span>
            Deletes {visibleName(namespace ? `${namespace}/${name}` : name)} in cluster {clusterStore.label(contextName)}. This cannot be undone.
          </span>
        </Dialog.Description>
        {#if consequence}
          <TypedConfirm expected={name} bind:value={typed} />
        {/if}
        <div class="flex justify-end items-center gap-2">
          {#if refused}<p role="status" class="mr-auto text-xs text-muted" data-refused>{refused}</p>{/if}
          <Dialog.Close
            type="button"
            class="px-3 py-1.5 text-sm rounded border border-border hover:bg-surface-hover transition-colors"
          >
            Cancel
          </Dialog.Close>
          <button
            type="submit"
            disabled={!canConfirm}
            title={refused}
            class="px-3 py-1.5 text-sm rounded bg-destructive text-destructive-fg hover:opacity-90 transition-opacity disabled:opacity-50 disabled:cursor-not-allowed"
          >
            Delete
          </button>
        </div>
      </form>
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>
