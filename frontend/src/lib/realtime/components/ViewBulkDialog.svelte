<script lang="ts">
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {untrack} from "svelte";
  import {Dialog} from "bits-ui";
  import {KeyValuePairEditor} from "@klados/ui";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {BULK_RIGHTS, Rights} from "$lib/stores/rights.svelte";
  import {onShortcutAction} from "$lib/stores/shortcutActions";
  import {ErrorCode, type ObjectKey} from "../../../gen/klados/v1/realtime_pb";
  import {BULK_CONFIRM_THRESHOLD, type BulkOp, type BulkParams, type BulkResult, type Post, runBulk, summarize} from "../bulk";
  import {SubscriptionError} from "../client";
  import TypedConfirm from "$lib/components/TypedConfirm.svelte";
  import {visibleName} from "$lib/utils/visible";
  import {bulkDeleteConsequence, bulkDeleteNeedsTyping} from "$lib/utils/delete-impact";
  import type {ViewSelection} from "../view-selection.svelte";

  let {
    open = $bindable(false),
    op,
    selection,
    contextName,
    gvr,
    post,
  }: {
    open: boolean;
    op: BulkOp;
    selection: ViewSelection;
    contextName: string;
    gvr: string;
    post?: Post;
  } = $props();

  const titles: Record<BulkOp, string> = {delete: "Delete resources", label: "Edit labels", annotate: "Edit annotations", scale: "Scale"};
  const verbs: Record<BulkOp, string> = {delete: "Delete", label: "Apply", annotate: "Apply", scale: "Scale"};

  let keys = $state.raw<ObjectKey[] | null>(null);
  let freezeError = $state<string | null>(null);
  let results = $state.raw<BulkResult[]>([]);
  let running = $state(false);
  let finished = $state(false);
  let force = $state(false);
  let confirmedLarge = $state(false);
  let typedCount = $state("");
  let pairs = $state<[string, string][]>([]);
  let removeText = $state("");
  let replicas = $state<number | null>(1);

  // The selection is frozen when the dialog opens: what it shows is exactly what runs.
  $effect(() => {
    if (!open) {
      keys = null;
      freezeError = null;
      results = [];
      finished = false;
      force = false;
      confirmedLarge = false;
      typedCount = "";
      pairs = [];
      removeText = "";
      return;
    }
    let cancelled = false;
    untrack(() => selection.resolve()).then(
      (k) => {
        if (!cancelled) keys = k;
      },
      (e: unknown) => {
        if (cancelled) return;
        freezeError =
          e instanceof SubscriptionError && e.code === ErrorCode.RESOURCE_EXHAUSTED
            ? "Too many objects match to act on them at once; narrow the filter."
            : `Could not resolve the selection: ${e instanceof Error ? e.message : String(e)}`;
      },
    );
    return () => {
      cancelled = true;
    };
  });

  const rights = new Rights(() =>
    keys && !running && !finished ? {context: contextName, gvr, objects: keys.map(({namespace, name}) => ({namespace, name})), actions: [BULK_RIGHTS[op]], some: true} : null,
  );
  const refused = $derived(rights.why(BULK_RIGHTS[op]));

  const params = $derived.by((): BulkParams => {
    switch (op) {
      case "delete":
        return {force};
      case "scale":
        return {replicas: replicas ?? undefined};
      default:
        return {
          set: Object.fromEntries(pairs.filter(([k]) => k.trim()).map(([k, v]) => [k.trim(), v])),
          remove: removeText.split(",").map((k) => k.trim()).filter(Boolean),
        };
    }
  });
  const hasChanges = $derived(op === "delete" || (op === "scale" && Number.isInteger(replicas) && (replicas ?? -1) >= 0) || Object.keys(params.set ?? {}).length > 0 || (params.remove ?? []).length > 0);
  // A delete above a few objects, or of a kind whose deletion takes more with
  // it, asks for the count to be typed; other large operations for a tick.
  const typedDelete = $derived(op === "delete" && !!keys && bulkDeleteNeedsTyping(gvr, keys.length));
  const large = $derived(!typedDelete && (keys?.length ?? 0) > BULK_CONFIRM_THRESHOLD);
  const confirmed = $derived(typedDelete ? typedCount.trim() === String(keys?.length) : !large || confirmedLarge);
  const canRun = $derived(!!keys && keys.length > 0 && !running && !finished && hasChanges && confirmed);
  const counts = $derived(summarize(results));
  const problems = $derived(results.filter((r) => r.status === "replaced" || r.status === "error"));

  $effect(() => {
    if (!open) return;
    return onShortcutAction("confirmDialog", () => {
      if (canRun) void run();
    });
  });

  async function run() {
    const frozen = keys;
    if (!frozen) return;
    running = true;
    results = [];
    const all = await runBulk(op, contextName, gvr, frozen, params, (chunk) => {
      results = [...results, ...chunk];
    }, post);
    running = false;
    finished = true;
    const c = summarize(all);
    selection.clear();
    if (c.error === 0 && c.replaced === 0) {
      notificationStore.push(`${verbs[op]}: ${c.ok} done${c.gone ? `, ${c.gone} already gone` : ""}`, "success");
      open = false;
    } else {
      notificationStore.push(`${c.ok} done, ${c.replaced} replaced since selection, ${c.error} failed`, "error");
    }
  }
</script>

<Dialog.Root bind:open>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 bg-black/50 z-40" />
    <Dialog.Content
      class="fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-50 bg-surface border border-border rounded-lg shadow-xl p-6 w-[560px] max-w-[90vw] max-h-[80vh] flex flex-col"
      data-bulk-dialog={op}
    >
      <Dialog.Title class="text-base font-semibold mb-1" data-dialog-context={contextName}>{titles[op]} in {clusterStore.label(contextName)}</Dialog.Title>
      <Dialog.Description class="text-sm text-muted mb-4" data-bulk-count>
        {#if freezeError}
          <span class="text-destructive">{freezeError}</span>
        {:else if !keys}
          Resolving the selection…
        {:else}
          {keys.length.toLocaleString()} {keys.length === 1 ? "object" : "objects"}, exactly as selected now. Objects replaced by a same-named one before this runs are left alone.
        {/if}
      </Dialog.Description>

      <div class="flex-1 overflow-auto flex flex-col gap-4 min-h-0">
        {#if keys && keys.length > 0}
          <ul class="text-xs font-mono text-muted space-y-0.5" data-bulk-sample>
            {#each keys.slice(0, 5) as k (k.uid)}
              <li class="break-words">{visibleName(k.namespace ? `${k.namespace}/${k.name}` : k.name)}</li>
            {/each}
            {#if keys.length > 5}
              <li>… and {(keys.length - 5).toLocaleString()} more</li>
            {/if}
          </ul>
        {/if}

        {#if refused}<p role="status" class="text-sm text-destructive break-words" data-bulk-refused>{refused}.</p>{/if}

        {#if op === "delete"}
          <label class="flex items-center gap-2 text-sm">
            <input type="checkbox" bind:checked={force} disabled={running || finished} />
            Force (grace period 0)
          </label>
        {:else if op === "scale"}
          <label class="flex items-center gap-2 text-sm">
            Replicas
            <input type="number" min="0" bind:value={replicas} disabled={running || finished} class="w-24 px-2 py-1 text-sm bg-bg border border-border rounded" />
          </label>
        {:else}
          <section>
            <p class="text-xs font-medium text-muted uppercase tracking-wide mb-2">Add / Update</p>
            <KeyValuePairEditor bind:pairs addLabel={op === "label" ? "+ Add label" : "+ Add annotation"} />
          </section>
          <label class="flex flex-col gap-1 text-sm">
            <span class="text-xs font-medium text-muted uppercase tracking-wide">Remove keys (comma separated)</span>
            <input type="text" bind:value={removeText} disabled={running || finished} class="px-2 py-1 text-sm bg-bg border border-border rounded" />
          </label>
        {/if}

        {#if typedDelete && !finished}
          <p class="text-sm text-destructive font-medium" data-bulk-delete-warning>
            {bulkDeleteConsequence(gvr, keys?.length ?? 0, clusterStore.label(contextName))}
          </p>
          <TypedConfirm expected={String(keys?.length)} bind:value={typedCount} disabled={running} />
        {/if}

        {#if large && !finished}
          <label class="flex items-center gap-2 text-sm text-destructive">
            <input type="checkbox" bind:checked={confirmedLarge} disabled={running} data-bulk-confirm-large />
            I understand this acts on {keys?.length.toLocaleString()} objects
          </label>
        {/if}

        {#if running || finished}
          <section data-bulk-progress>
            <p class="text-sm">
              {results.length.toLocaleString()} / {keys?.length.toLocaleString()} · {counts.ok} done · {counts.gone} gone · {counts.replaced} replaced · {counts.error} failed
            </p>
            {#if problems.length > 0}
              <ul class="mt-2 border border-border rounded divide-y divide-border text-xs max-h-48 overflow-auto">
                {#each problems as p (p.uid)}
                  <li class="px-2 py-1 flex gap-2" data-bulk-problem={p.status}>
                    <span class="truncate flex-1">{visibleName(p.namespace ? `${p.namespace}/${p.name}` : p.name)}</span>
                    <span class="text-destructive truncate max-w-64" title={p.error}>{p.status === "replaced" ? "replaced since selection, not touched" : p.error}</span>
                  </li>
                {/each}
              </ul>
            {/if}
          </section>
        {/if}
      </div>

      <div class="flex justify-end gap-2 mt-4">
        <Dialog.Close class="px-3 py-1.5 text-sm rounded border border-border hover:bg-surface-hover transition-colors" disabled={running}>
          {finished ? "Close" : "Cancel"}
        </Dialog.Close>
        {#if !finished}
          <button
            type="button"
            onclick={run}
            disabled={!canRun}
            class="px-3 py-1.5 text-sm rounded {op === 'delete' ? 'bg-destructive text-white' : 'bg-accent text-accent-fg'} hover:opacity-90 transition-opacity disabled:opacity-50"
          >
            {running ? "Working…" : verbs[op]}
          </button>
        {/if}
      </div>
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>
