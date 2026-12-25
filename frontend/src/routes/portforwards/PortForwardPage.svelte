<script lang="ts">
  import {Events} from "@wailsio/runtime";
  import {Plus, Play, Square, RotateCw, Copy, Trash2} from "lucide-svelte";
  import DataTable, {type DataTableColumn} from "$lib/components/DataTable.svelte";
  import {rowActionsTrack} from "$lib/components/rowActions";
  import PortForwardDialog from "$lib/components/PortForwardDialog.svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {copyText} from "@klados/ui";
  import {unwrapError} from "$lib/utils/async.js";
  import {
    ListSavedPortForwards,
    ConnectSavedForward,
    SetPortForwardEnabled,
    RemoveSavedPortForward,
  } from "$api/github.com/Vilsol/klados/internal/services/portforwardservice.js";
  import type {SavedPortForward} from "$api/github.com/Vilsol/klados/internal/config/models.js";
  import {type ForwardSpec, isTerminal, statusLabel, targetLabel} from "$lib/utils/portforward";
  import {portForwardStore} from "$lib/stores/portforward.svelte";

  let {params = {}}: {params?: Record<string, string>} = $props();

  const ctxName = $derived(params.ctx ?? "");

  $effect(() => {
    if (ctxName) {
      clusterStore.setActiveContext(ctxName);
    }
  });

  interface PortForwardItem {
    id: string;
    target: string;
    namespace: string;
    localPort: number;
    localPortDisplay: string;
    remotePortDisplay: string;
    podName: string;
    enabled: boolean;
    status: string;
    statusLabel: string;
    error: string;
  }

  const COLUMNS: {name: string; grow?: number; value: (item: PortForwardItem) => string}[] = [
    {name: "Target", grow: 2, value: (i) => i.target},
    {name: "Namespace", value: (i) => i.namespace},
    {name: "Local Port", value: (i) => i.localPortDisplay},
    {name: "Remote Port", value: (i) => i.remotePortDisplay},
    {name: "Pod", value: (i) => i.podName},
    {name: "Status", value: (i) => i.statusLabel},
    {name: "Message", grow: 4, value: (i) => i.error},
  ];
  const valueOf = new Map(COLUMNS.map((c) => [c.name, c.value]));

  // Sort and widths are per visit, not persisted.
  let sortState = $state<{column: string; direction: "asc" | "desc"} | null>(null);
  let widths = $state<Record<string, number>>({});
  const columns = $derived<DataTableColumn[]>(COLUMNS.map((c) => ({name: c.name, grow: c.grow, width: widths[c.name]})));

  let saved = $state<SavedPortForward[]>([]);
  // Live state comes from the same store as the sidebar and ContainersPanel.
  const items = $derived.by(() => {
    const liveById = new Map((portForwardStore.byContext[ctxName] ?? []).map((f) => [f.id, f]));
    return saved.filter((s) => s?.id).map((s) => toItem(s, liveById.get(s.id)));
  });
  const sorted = $derived.by(() => {
    const value = sortState && valueOf.get(sortState.column);
    if (!(sortState && value)) {
      return items;
    }
    const sign = sortState.direction === "asc" ? 1 : -1;
    return items
      .map((item) => ({item, key: value(item)}))
      .sort((a, b) => {
        const an = Number.parseFloat(a.key);
        const bn = Number.parseFloat(b.key);
        return sign * (Number.isFinite(an) && Number.isFinite(bn) ? an - bn : a.key.localeCompare(b.key));
      })
      .map((k) => k.item);
  });
  let loading = $state(false);
  let dialogOpen = $state(false);

  // Serialize refreshes so a burst of `updated` events can't interleave writes.
  let refreshQueued = false;
  let refreshRunning = false;

  function toItem(s: SavedPortForward, live: ForwardSpec | undefined): PortForwardItem {
    const status = s.enabled ? (live?.status ?? "connecting") : "stopped";
    const localPort = live?.localPort || s.localPort || 0;
    const podPort = live?.podPort;
    return {
      id: s.id,
      target: targetLabel(s),
      namespace: s.namespace,
      localPort,
      localPortDisplay: localPort ? String(localPort) : "auto",
      remotePortDisplay: podPort && podPort !== s.remotePort ? `${s.remotePort} → ${podPort}` : String(s.remotePort),
      podName: s.enabled ? (live?.podName ?? "") : "",
      enabled: s.enabled,
      status,
      statusLabel: statusLabel(status),
      error: s.enabled ? (live?.error ?? "") : "",
    };
  }

  async function refresh() {
    if (!ctxName) {
      return;
    }
    if (refreshRunning) {
      refreshQueued = true;
      return;
    }
    refreshRunning = true;
    loading = true;
    try {
      do {
        refreshQueued = false;
        const [list]: [SavedPortForward[], void] = await Promise.all([ListSavedPortForwards(ctxName), portForwardStore.reload(ctxName)]);
        saved = list ?? [];
      } while (refreshQueued);
    } catch (e: unknown) {
      notificationStore.error("Failed to load port forwards", unwrapError(e));
    } finally {
      refreshRunning = false;
      loading = false;
    }
  }

  async function run(action: () => Promise<unknown>, failure: string) {
    try {
      await action();
    } catch (e: unknown) {
      notificationStore.error(failure, unwrapError(e));
    }
    await refresh();
  }

  function rowActions(item: PortForwardItem) {
    const start = () => run(() => ConnectSavedForward(ctxName, item.id), "Failed to start port forward");
    const stop = () => run(() => SetPortForwardEnabled(ctxName, item.id, false), "Failed to stop port forward");
    const actions = [];
    if (!item.enabled) {
      actions.push({label: "Start", icon: Play, onClick: start});
    } else if (isTerminal(item.status)) {
      actions.push({label: "Retry", icon: RotateCw, onClick: start}, {label: "Stop", icon: Square, onClick: stop});
    } else {
      actions.push({label: "Stop", icon: Square, onClick: stop});
    }
    if (item.localPort > 0) {
      actions.push({
        label: "Copy URL",
        icon: Copy,
        onClick: async () => {
          await copyText(`http://localhost:${item.localPort}`);
          notificationStore.push("URL copied", "success");
        },
      });
    }
    actions.push({
      label: "Remove",
      icon: Trash2,
      destructive: true,
      onClick: () => {
        saved = saved.filter((s) => s.id !== item.id);
        return run(() => RemoveSavedPortForward(ctxName, item.id), "Failed to remove port forward");
      },
    });
    return actions;
  }

  const actionCount = $derived(items.reduce((n, item) => Math.max(n, rowActions(item).length), 0));

  // Same tones the old resource list gave these labels.
  function badgeClass(label: string): string {
    const v = label.toLowerCase();
    if (v === "active") {
      return "bg-accent/20 text-accent border-accent/30";
    }
    if (v === "failed") {
      return "bg-destructive/20 text-destructive border-destructive/30";
    }
    return "bg-muted/10 text-fg border-border";
  }

  $effect(() => {
    if (!ctxName) {
      return;
    }
    const releaseStore = portForwardStore.subscribe(ctxName);
    refresh();
    const unsub = Events.On(`portforward:${ctxName}:updated`, () => {
      refresh();
    });
    const onVisible = () => {
      if (document.visibilityState === "visible") {
        refresh();
      }
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      releaseStore.then((release) => release());
      unsub();
      document.removeEventListener("visibilitychange", onVisible);
    };
  });
</script>

<div class="flex flex-col h-full">
  <div class="flex items-center justify-between px-4 py-2 border-b border-border shrink-0">
    <h1 class="text-sm font-semibold">Port Forwards</h1>
    <button
      type="button"
      onclick={() => { dialogOpen = true }}
      class="flex items-center gap-1 px-2 py-1 text-xs rounded bg-accent text-white hover:bg-accent/80 transition-colors"
    >
      <Plus size={12} />
      New Port Forward
    </button>
  </div>

  <div class="flex-1 overflow-hidden">
    <DataTable
      items={sorted}
      visibleColumns={columns}
      {sortState}
      {loading}
      emptyMessage="No port forwards on this cluster. Start one here, or click a port on the page of a pod."
      fixedColumns
      suffixGridCols={[rowActionsTrack(actionCount)]}
      onsort={(column, direction) => { sortState = {column, direction} }}
      onresize={(column, width) => { widths = {...widths, [column]: width} }}
    >
      {#snippet headerSuffix()}
        <div></div>
      {/snippet}

      {#snippet cell({item, column})}
        {@const value = valueOf.get(column.name)?.(item) ?? ""}
        {#if column.name === "Status"}
          <span class="px-1.5 py-0.5 text-xs rounded border {badgeClass(value)}" title={value}>{value}</span>
        {:else}
          <span title={value}>{value}</span>
        {/if}
      {/snippet}

      {#snippet rowSuffix({item})}
        <div class="flex items-center justify-end gap-1">
          {#each rowActions(item) as action (action.label)}
            <button
              type="button"
              onclick={action.onClick}
              class="p-1 rounded opacity-0 focus-visible:opacity-100 group-hover:opacity-60 hover:!opacity-100 transition-all {action.destructive ? 'hover:text-destructive' : 'hover:text-fg'}"
              title={action.label}
              aria-label={action.label}
            >
              <action.icon size={13} />
            </button>
          {/each}
        </div>
      {/snippet}
    </DataTable>
  </div>
</div>

{#if dialogOpen}
  <PortForwardDialog onclose={() => { dialogOpen = false }} oncreated={() => refresh()} prefillContext={ctxName} />
{/if}
