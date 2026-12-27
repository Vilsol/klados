<script lang="ts">
  import {onDestroy, untrack} from "svelte";
  import LogsPanel from "$lib/components/panels/LogsPanel.svelte";
  import TerminalPanel from "$lib/components/panels/TerminalPanel.svelte";
  import {bottomPanelStore, type PanelKind} from "$lib/stores/bottom-panel.svelte";
  import type {KubernetesResource} from "$lib/types";
  import type {RealtimeClient} from "../../client";
  import {contextClient} from "../../index";
  import {ObjectStore} from "../../object-store.svelte";

  // The bottom panel's logs and terminal tabs, following their pod through an
  // object watch instead of a snapshot (logs) or GetResource polling (terminal).
  let {
    panel,
    obj,
    ctxName,
    namespace,
    name,
    tabId,
    tabKind = "terminal",
    managedId,
    initialContainer = "",
    clusterGone = false,
    client = contextClient(),
  }: {
    panel: "logs" | "terminal";
    obj: Record<string, KubernetesResource>;
    ctxName: string;
    namespace: string;
    name: string;
    tabId?: string;
    tabKind?: PanelKind;
    managedId?: string;
    initialContainer?: string;
    /** The tab's context left the list: nothing is opened on it. */
    clusterGone?: boolean;
    client?: RealtimeClient;
  } = $props();

  // Somebody opened this tab for a shell. That of a volume waits for Connect.
  const ask = untrack(() => (tabKind === "terminal" && !managedId ? {container: initialContainer} : undefined));

  const store = untrack(() => new ObjectStore({client}));
  onDestroy(() => store.close());

  $effect(() => {
    const target = {context: ctxName, gvr: "core.v1.pods", namespace, name};
    if (!clusterGone) {
      untrack(() => store.open(target));
    }
  });

  $effect(() => {
    const live = store.object;
    if (live && tabId) {
      untrack(() => bottomPanelStore.setObj(tabId, live));
    }
  });

  const current = $derived<Record<string, KubernetesResource>>(store.object ?? obj);
</script>

{#if panel === "logs"}
  <LogsPanel obj={current} {ctxName} {namespace} {name} {initialContainer} {clusterGone} />
{:else}
  <TerminalPanel {tabId} {tabKind} {managedId} obj={current} {ctxName} {namespace} {name} {initialContainer} {ask} {clusterGone} />
{/if}
