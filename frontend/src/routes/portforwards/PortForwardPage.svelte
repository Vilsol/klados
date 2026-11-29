<script lang="ts">
  import {onMount} from "svelte";
  import {Events} from "@wailsio/runtime";
  import {Plus, Play, Square, RotateCw, Copy, Trash2} from "lucide-svelte";
  import ResourceList from "$lib/components/ResourceList.svelte";
  import PortForwardDialog from "$lib/components/PortForwardDialog.svelte";
  import {descriptorRegistry, type DescriptorDef} from "$lib/registry/index";
  import {columnStore} from "$lib/stores/columns.svelte";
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
  import type {KubernetesResource} from "$lib/types";
  import {type ForwardSpec, isTerminal, statusLabel, targetLabel} from "$lib/utils/portforward";
  import {portForwardStore} from "$lib/stores/portforward.svelte";

  const PF_GVR = "_internal.v1.portforwards";

  const pfDescriptor: DescriptorDef = {
    group: "_internal",
    version: "v1",
    resource: "portforwards",
    kind: "PortForward",
    gvr: PF_GVR,
    columns: [
      {name: "Target", expr: "target", renderType: "text"},
      {name: "Namespace", expr: "namespace", renderType: "text"},
      {name: "Local Port", expr: "localPortDisplay", renderType: "text"},
      {name: "Remote Port", expr: "remotePortDisplay", renderType: "text"},
      {name: "Pod", expr: "podName", renderType: "text"},
      {name: "Status", expr: "statusLabel", renderType: "badge"},
      {name: "Message", expr: "error", renderType: "text"},
      // Hidden sentinel so withControlledBy() skips adding its column
      {name: "Controlled By", expr: "", renderType: "controlledBy", hidden: true},
    ],
    overviewFields: [],
    detailPanels: [],
    actions: [],
  };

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
    metadata: {name: string; namespace: string};
  }

  let saved = $state<SavedPortForward[]>([]);
  // Live state comes from the same store as the sidebar and ContainersPanel.
  const items = $derived.by(() => {
    const liveById = new Map((portForwardStore.byContext[ctxName] ?? []).map((f) => [f.id, f]));
    return saved.filter((s) => s?.id).map((s) => toItem(s, liveById.get(s.id)));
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
      metadata: {name: s.id, namespace: s.namespace},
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
      variant: "destructive" as const,
      onClick: () => {
        saved = saved.filter((s) => s.id !== item.id);
        return run(() => RemoveSavedPortForward(ctxName, item.id), "Failed to remove port forward");
      },
    });
    return actions;
  }

  const rowActionsForList = rowActions as (item: Record<string, KubernetesResource>) => ReturnType<typeof rowActions>;

  onMount(async () => {
    descriptorRegistry.registerVirtual(PF_GVR, pfDescriptor);
    await columnStore.loadForGVR(PF_GVR);
  });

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
    <ResourceList {items} contextName={ctxName} gvr={PF_GVR} {loading} rowActions={rowActionsForList} />
  </div>
</div>

{#if dialogOpen}
  <PortForwardDialog onclose={() => { dialogOpen = false }} oncreated={() => refresh()} prefillContext={ctxName} />
{/if}
