<script lang="ts">
  import {AlertDialog} from "bits-ui";
  import type {Outcome} from "$lib/utils/manifest";
  import {summary} from "$lib/utils/manifest";
  import {visibleName} from "$lib/utils/visible";
  import FieldConflicts from "./FieldConflicts.svelte";

  // The question before fields that others manage are taken over.
  let {
    outcomes,
    cluster,
    locked,
    onanswer,
    onclosed,
  }: {
    outcomes: Outcome[];
    cluster: string;
    /** Why nothing can be applied, "" if it can. */
    locked: string;
    /** Take them over, leave them out, or neither: nothing more is applied. */
    onanswer: (answer: "take" | "leave" | undefined) => void;
    onclosed: () => void;
  } = $props();

  const asked = $derived(outcomes.filter((o) => o.conflicts));
  const fields = $derived(asked.reduce((n, o) => n + new Set(o.conflicts?.map((c) => c.field)).size, 0));
  const some = (n: number, what: string) => `${n} ${what}${n === 1 ? "" : "s"}`;
  let cancel = $state<HTMLElement | null>(null);

  const BUTTON = "text-xs px-2.5 py-1 rounded transition-colors disabled:opacity-50";
</script>

<AlertDialog.Root bind:open={() => true, (to) => !to && onanswer(undefined)}>
  <AlertDialog.Portal>
    <AlertDialog.Overlay class="fixed inset-0 bg-black/50 z-50" />
    <AlertDialog.Content
      class="fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-50 bg-surface border border-border rounded-lg shadow-xl flex flex-col"
      style="width: min(720px, 92vw); max-height: 85vh;"
      onOpenAutoFocus={(e) => {
        e.preventDefault();
        cancel?.focus();
      }}
      onCloseAutoFocus={(e) => {
        e.preventDefault();
        onclosed();
      }}
      onkeydowncapture={(e: KeyboardEvent) => {
        // Pressed for the text, and no answer to what nobody has read.
        if (e.key === "Enter" && (e.ctrlKey || e.metaKey || e.repeat)) {
          e.preventDefault();
          e.stopPropagation();
        }
      }}
    >
      <div class="px-4 py-3 border-b border-border shrink-0">
        <AlertDialog.Title class="text-sm font-semibold">Take over fields that others manage?</AlertDialog.Title>
        <AlertDialog.Description class="mt-1 text-xs text-muted">
          Applying this to {cluster} would change {some(fields, "field")} of {some(asked.length, "object")} that others manage, such as an autoscaler or another tool. {outcomes.some((o) => o.sent) ? `So far: ${summary(outcomes)}` : "Nothing was applied yet."}
        </AlertDialog.Description>
      </div>
      <div class="flex-1 min-h-0 overflow-y-auto px-4 py-2 flex flex-col gap-4">
        {#each asked as o (o.object)}
          {@const title = visibleName(`${o.kind} ${o.namespace ? `${o.namespace}/` : ""}${o.name}`)}
          <section>
            <h3 class="text-xs font-semibold break-words">{title}</h3>
            <FieldConflicts conflicts={o.conflicts ?? []} label="Fields of {title} that others manage" />
          </section>
        {/each}
      </div>
      <div class="px-4 py-3 border-t border-border shrink-0 flex flex-col gap-3">
        <p class="text-xs text-muted">Left out, these fields stay as they are and the rest is applied. Taken over, they are klados' own, and who managed them may still change them back.</p>
        {#if locked}<p role="status" class="text-xs text-destructive">{locked}</p>{/if}
        <div class="flex justify-end gap-2 flex-wrap">
          <AlertDialog.Cancel bind:ref={cancel} class="{BUTTON} border border-border hover:bg-surface-hover">Cancel</AlertDialog.Cancel>
          <button type="button" disabled={!!locked} onclick={() => onanswer("leave")} class="{BUTTON} border border-border hover:bg-surface-hover">Leave those fields out</button>
          <button type="button" disabled={!!locked} onclick={() => onanswer("take")} class="{BUTTON} bg-accent text-accent-fg hover:opacity-90">Take them over</button>
        </div>
      </div>
    </AlertDialog.Content>
  </AlertDialog.Portal>
</AlertDialog.Root>
