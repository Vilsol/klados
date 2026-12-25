<script lang="ts">
  // The YAML tab (drawer, detail page, bottom panel, pop-out).
  // It shows, edits, copies and saves the object read with GetResourceRaw,
  // never the cache's copy it is handed (Secret values and binaryData blanked,
  // last-applied dropped) nor GetResource's (klados' computed fields injected):
  // a save is a full replace. The handed object only says when a newer version
  // exists; the editor ignores updates while editing, where a conflict and its
  // Refresh stay the mechanism.
  import {untrack} from "svelte";
  import {YAMLEditor} from "@klados/ui";
  import {GetResourceRaw, UpdateResourceRaw} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {GetSchema} from "$api/github.com/Vilsol/klados/internal/services/schemaservice.js";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {Rights} from "$lib/stores/rights.svelte";
  import {shortcutStore} from "$lib/stores/shortcuts.svelte";
  import {isConflict} from "$lib/transport/errors";
  import {unwrapError} from "$lib/utils/async";
  import {exportText} from "$lib/utils/download";
  import {CONTEXT_GONE_MESSAGE} from "$lib/utils/errors";

  type Obj = Record<string, unknown> & {metadata?: {resourceVersion?: string}};

  let {
    obj,
    ctxName,
    gvr,
    namespace,
    name,
    kind = "",
    clusterGone = false,
    saveDisabledReason = "",
  }: {
    obj?: Obj;
    ctxName: string;
    gvr: string;
    namespace: string;
    name: string;
    kind?: string;
    /** The context left the list: saves are refused. */
    clusterGone?: boolean;
    /** Why saves are refused now. */
    saveDisabledReason?: string;
  } = $props();

  const rights = new Rights(() => ({context: ctxName, gvr, objects: [{namespace, name}], actions: ["edit"]}));

  let full = $state.raw<Obj | undefined>(undefined);
  let failure = $state<string | undefined>(undefined);
  let reading = false;
  let readAgain = false;

  const handedVersion = $derived(obj?.metadata?.resourceVersion ?? "");

  async function read(): Promise<void> {
    if (reading) {
      readAgain = true;
      return;
    }
    reading = true;
    try {
      const got = (await GetResourceRaw(ctxName, gvr, namespace, name)) as Obj | null;
      if (got) {
        full = got;
        failure = undefined;
      } else {
        failure = `${name} was not found`;
      }
    } catch (e) {
      failure = unwrapError(e, "The read failed");
    } finally {
      reading = false;
    }
    if (readAgain) {
      readAgain = false;
      if (full?.metadata?.resourceVersion !== handedVersion) {
        await read();
      }
    }
  }

  $effect(() => {
    const v = handedVersion;
    untrack(() => {
      if (!full || full.metadata?.resourceVersion !== v) {
        void read();
      }
    });
  });

  // What was in the way of a read is over.
  $effect(() => {
    if (clusterStore.connectionStatus[ctxName] === "connected") {
      untrack(() => {
        if (failure) {
          void read();
        }
      });
    }
  });

  async function save(c: string, g: string, ns: string, parsed: Record<string, unknown>, base: Record<string, unknown>) {
    const result = (await UpdateResourceRaw(c, g, ns, parsed, base)) as Obj | null;
    if (result) {
      full = result;
    }
    return result;
  }
</script>

{#if full}
  <div class="flex flex-col h-full">
    {#if failure}
      <div role="status" class="shrink-0 px-3 py-1 text-xs border-b border-border text-destructive" data-yaml-error>
        Could not read the latest version: {failure}
      </div>
    {/if}
    <div class="flex-1 overflow-hidden">
      <YAMLEditor
        obj={full}
        {ctxName}
        {gvr}
        {namespace}
        {name}
        {kind}
        onSave={save}
        onGetResource={(c: string, g: string, ns: string, n: string) => GetResourceRaw(c, g, ns, n)}
        {isConflict}
        onGetSchema={(c: string, g: string, k: string) => GetSchema(c, g, k)}
        onSetEditorMode={(mode: string) => shortcutStore.setMode(mode as "normal" | "editor")}
        onExport={exportText}
        saveDisabledReason={clusterGone ? `${CONTEXT_GONE_MESSAGE}: changes cannot be saved` : saveDisabledReason || (rights.why("edit") ?? "")}
        onNotify={(msg: string, type: "info" | "success" | "error") => {
          if (type === "success") {
            notificationStore.success(msg);
          } else if (type === "error") {
            notificationStore.error(unwrapError(msg));
          } else {
            notificationStore.push(msg, type);
          }
        }}
      />
    </div>
  </div>
{:else if failure}
  <div class="p-4 flex flex-col items-start gap-2 text-sm" data-yaml-error>
    <span class="text-destructive">Could not read {name} from the cluster: {failure}</span>
    <button type="button" onclick={() => read()} class="text-xs px-2.5 py-1 rounded border border-border hover:bg-surface-hover transition-colors">Retry</button>
  </div>
{:else}
  <div class="p-4 text-sm text-muted" data-yaml-loading>Reading {name} from the cluster…</div>
{/if}
