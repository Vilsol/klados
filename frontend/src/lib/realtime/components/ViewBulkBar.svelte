<script lang="ts">
  import {onMount} from "svelte";
  import {Scale, StickyNote, Tag, Trash2, X} from "lucide-svelte";
  import {inSelected, Rights} from "$lib/stores/rights.svelte";
  import {onShortcutAction} from "$lib/stores/shortcutActions";
  import type {BulkOp, Post} from "../bulk";
  import type {ViewSelection} from "../view-selection.svelte";
  import ViewBulkDialog from "./ViewBulkDialog.svelte";

  let {
    selection,
    contextName,
    gvr,
    canMutate,
    post,
  }: {
    selection: ViewSelection;
    contextName: string;
    gvr: string;
    canMutate: boolean;
    post?: Post;
  } = $props();

  const SCALABLE_GVRS = new Set(["apps.v1.deployments", "apps.v1.statefulsets"]);

  // services.AppService.Refusal has another name for how Bulk scales.
  const SCALE = "bulk-scale";
  const ACTIONS = ["delete", "label", "annotate", SCALE];
  const BUTTON = "flex items-center gap-1.5 rounded px-2 py-1 hover:bg-surface-hover disabled:opacity-40 disabled:cursor-not-allowed";

  let op = $state<BulkOp>("delete");
  let open = $state(false);

  // Of all that match only their namespaces are known, if some are selected.
  const rights = new Rights(() => {
    if (!canMutate || selection.empty) {
      return null;
    }
    const s = selection.state;
    const objects = s.mode === "explicit" ? [...s.keys.values()].map(({namespace, name}) => ({namespace, name})) : inSelected(contextName);
    return {context: contextName, gvr, objects, actions: ACTIONS};
  });

  function start(next: BulkOp) {
    if (rights.why(next === "scale" ? SCALE : next)) {
      return;
    }
    op = next;
    open = true;
  }

  onMount(() =>
    onShortcutAction("deleteSelected", () => {
      if (canMutate && !selection.empty) start("delete");
    }),
  );
</script>

{#if !selection.empty}
  <div
    class="absolute bottom-3 left-1/2 -translate-x-1/2 z-40 flex items-center gap-2 px-3 py-1.5 rounded-lg border border-border bg-surface shadow-lg text-sm"
    role="status"
    data-bulk-bar
    data-select-all-banner={selection.allMatching ? "" : undefined}
  >
    <span class="whitespace-nowrap font-medium">
      {#if selection.allMatching}
        All {selection.count.toLocaleString()} matching rows selected
      {:else}
        {selection.count.toLocaleString()} selected
      {/if}
    </span>
    <button type="button" class="p-1 rounded hover:bg-surface-hover text-muted" onclick={() => selection.clear()} title="Clear selection" aria-label="Clear selection">
      <X size={14} />
    </button>
    {#if canMutate}
      <div class="w-px h-5 bg-border mx-1"></div>
      <button type="button" class="{BUTTON} text-destructive" disabled={!!rights.why("delete")} title={rights.why("delete")} onclick={() => start("delete")}>
        <Trash2 size={14} />Delete
      </button>
      <button type="button" class={BUTTON} disabled={!!rights.why("label")} title={rights.why("label")} onclick={() => start("label")}>
        <Tag size={14} />Labels
      </button>
      <button type="button" class={BUTTON} disabled={!!rights.why("annotate")} title={rights.why("annotate")} onclick={() => start("annotate")}>
        <StickyNote size={14} />Annotations
      </button>
      {#if SCALABLE_GVRS.has(gvr)}
        <button type="button" class={BUTTON} disabled={!!rights.why(SCALE)} title={rights.why(SCALE)} onclick={() => start("scale")}>
          <Scale size={14} />Scale
        </button>
      {/if}
    {/if}
  </div>
{/if}

<ViewBulkDialog bind:open {op} {selection} {contextName} {gvr} {post} />
