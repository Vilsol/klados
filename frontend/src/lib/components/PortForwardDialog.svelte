<script lang="ts">
  import {untrack} from "svelte";
  import {Dialog} from "bits-ui";
  import {X} from "lucide-svelte";
  import {Combobox} from "@klados/ui";
  import {StartForward, ListForwards} from "$api/github.com/Vilsol/klados/internal/services/portforwardservice.js";
  import {capabilitiesStore} from "$lib/stores/capabilities.svelte.js";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {unwrapError} from "$lib/utils/async.js";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {portForwardStore} from "$lib/stores/portforward.svelte";
  import {getLogger} from "$lib/logger";
  import {type ForwardSpec, isTerminal, targetLabel} from "$lib/utils/portforward";
  import {openLink} from "$lib/utils/links";

  const log = getLogger("portforward");

  let {
    onclose,
    oncreated,
    // Quick mode: all context pre-filled, only ask about local port
    prefillContext = "",
    prefillNamespace = "",
    prefillTargetKind = "",
    prefillTarget = "",
    prefillGVR = "",
    prefillRemotePort = 0,
  }: {
    onclose: () => void;
    oncreated?: (spec: unknown) => void;
    prefillContext?: string;
    prefillNamespace?: string;
    prefillTargetKind?: string;
    prefillTarget?: string;
    prefillGVR?: string;
    prefillRemotePort?: number;
  } = $props();

  const isQuickMode = $derived(Boolean(prefillTarget) && prefillRemotePort > 0);

  // The cluster the dialog was opened for; a later cluster switch must not
  // redirect the forward.
  const ctx = untrack(() => prefillContext || clusterStore.activeContext || "");

  // Quick mode state
  let localPortMode = $state<"auto" | "custom">("auto");
  let customLocalPort = $state("");

  // Full mode state
  // svelte-ignore state_referenced_locally
  let targetKind = $state(prefillGVR ? "selector" : prefillTargetKind || "pod");
  // svelte-ignore state_referenced_locally
  let targetName = $state(prefillTarget);
  // svelte-ignore state_referenced_locally
  let targetGVR = $state(prefillGVR);
  let localPort = $state("");
  // svelte-ignore state_referenced_locally
  let remotePort = $state(prefillRemotePort > 0 ? String(prefillRemotePort) : "");
  // svelte-ignore state_referenced_locally
  let namespace = $state(prefillNamespace || clusterStore.homeNamespace(ctx));
  let submitting = $state(false);
  let openInBrowser = $state(true);

  // The tunnel comes up after StartForward returns. Poll (rather than
  // subscribe, which can miss an early event) until it is active, then open
  // the browser once; tell the user if it starts retrying instead. Each poll
  // is fed to portForwardStore, which reports an ending, so every view sees
  // the forward even if its updated event is lost.
  async function followStartup(ctx: string, id: string, open: boolean) {
    let warned = false;
    for (let i = 0; i < 50; i++) {
      try {
        const forwards = (await ListForwards(ctx)) as ForwardSpec[];
        portForwardStore.apply(ctx, forwards);
        const fw = forwards.find((f) => f.id === id);
        if (!fw) {
          return;
        }
        if (fw.status === "active" && fw.localPort > 0) {
          if (open) {
            void openLink(`http://localhost:${fw.localPort}`);
          }
          return;
        }
        if (isTerminal(fw.status)) {
          return;
        }
        if (fw.status === "reconnecting" && fw.error && !warned) {
          warned = true;
          notificationStore.push(`Port forward ${targetLabel(fw)} is retrying`, "info", {details: fw.error});
        }
      } catch {
        // transient — keep polling
      }
      await new Promise((r) => setTimeout(r, 300));
    }
  }

  /** The port that a text names, NaN if it is none; blank is what the field shows then. */
  function portOf(text: string, blank: number): number {
    const t = text.trim();
    if (!t) {
      return blank;
    }
    const n = /^\d+$/.test(t) ? Number(t) : Number.NaN;
    return n >= 1 && n <= 65535 ? n : Number.NaN;
  }
  const local = $derived(
    isQuickMode ? (localPortMode === "auto" ? 0 : portOf(customLocalPort, prefillRemotePort)) : portOf(localPort, 0),
  );
  const remote = $derived(isQuickMode ? prefillRemotePort : portOf(remotePort, Number.NaN));
  const problem = $derived(
    Number.isNaN(local) || (Number.isNaN(remote) && remotePort.trim()) ? "A port is a number from 1 to 65535." : "",
  );
  const complete = $derived(!Number.isNaN(local) && !Number.isNaN(remote) && (isQuickMode || !!(targetName.trim() && namespace.trim())));

  /** Enter in a field starts it, as in any form; in the list of kinds it picks one. */
  function onEnter(e: KeyboardEvent) {
    if (e.key === "Enter" && e.target instanceof HTMLInputElement && e.target.getAttribute("role") !== "combobox" && !submitting && complete) {
      e.preventDefault();
      void submit();
    }
  }

  async function submit() {
    submitting = true;
    try {
      const ns = isQuickMode ? prefillNamespace : namespace.trim();
      const kind = isQuickMode ? prefillTargetKind : targetKind;
      const name = isQuickMode ? prefillTarget : targetName.trim();
      const gvr = isQuickMode ? prefillGVR : targetGVR;

      const spec = await StartForward(ctx, ns, kind, name, gvr, local, remote);
      log.info("Port forward started", {localPort: local, remotePort: remote});
      oncreated?.(spec);
      void followStartup(ctx, spec.id, openInBrowser);
      onclose();
    } catch (e: unknown) {
      notificationStore.error(unwrapError(e));
    } finally {
      submitting = false;
    }
  }
</script>

<Dialog.Root bind:open={() => true, (open) => { if (!open) onclose(); }}>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 bg-black/50 z-40" />
    <Dialog.Content onkeydown={onEnter} class="fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 z-50 max-w-[95vw] bg-surface border border-border rounded-lg {isQuickMode ? 'w-80' : 'w-[26rem]'} shadow-xl">
      <div class="flex items-center justify-between px-4 py-3 border-b border-border">
        <Dialog.Title class="text-sm font-semibold">{isQuickMode ? 'Forward Port' : 'Start Port Forward'}</Dialog.Title>
        <button type="button" onclick={onclose} aria-label="Close" class="p-1 rounded hover:bg-surface-hover transition-colors"><X size={14} /></button>
      </div>

      <div class="p-4 flex flex-col gap-3">
        <p class="text-xs text-muted">Cluster: <span class="text-fg" data-testid="pf-cluster">{clusterStore.label(ctx)}</span></p>
        {#if capabilitiesStore.loaded && !capabilitiesStore.portForwarding}
          <p class="text-sm text-muted">
            Port forwarding isn't available on a hosted klados server — the tunnel would open on the
            server's loopback, not this machine. Use the desktop app, or run
            <code class="font-mono text-xs">kubectl port-forward</code> locally.
          </p>
        {:else if isQuickMode}
          <div class="bg-surface-hover border border-border rounded px-3 py-2">
            <p class="text-xs text-muted mb-0.5">Target</p>
            <p class="text-sm font-mono">{prefillTarget} <span class="text-muted">→ :{prefillRemotePort}</span></p>
          </div>

          <div class="flex flex-col gap-2">
            <p class="text-xs text-muted font-medium">Local port</p>
            <label class="flex items-center gap-2 text-sm cursor-pointer">
              <input type="radio" name="local-port-mode" value="auto" bind:group={localPortMode} class="accent-accent">
              Auto-assign
            </label>
            <label class="flex items-center gap-2 text-sm cursor-pointer">
              <input type="radio" name="local-port-mode" value="custom" bind:group={localPortMode} class="accent-accent">
              Custom:
              <input
                bind:value={customLocalPort}
                placeholder={String(prefillRemotePort)}
                disabled={localPortMode !== 'custom'}
                onclick={() => localPortMode = 'custom'}
                class="w-20 text-sm bg-surface border border-border rounded px-2 py-0.5 font-mono disabled:opacity-40"
              >
            </label>
          </div>
        {:else}
          <div class="flex flex-col gap-1">
            <!-- svelte-ignore a11y_label_has_associated_control -->
            <label class="text-xs text-muted">Target type</label>
            <Combobox
              bind:value={targetKind}
              options={[
                { value: 'pod', label: 'Pod' },
                { value: 'statefulpod', label: 'StatefulSet pod (stable name)' },
                { value: 'selector', label: 'Service / Workload (auto-select pod)' },
              ]}
            />
            {#if targetKind === 'pod'}
              <p class="text-xs text-muted">
                Reconnects while the pod lives. A StatefulSet pod is followed when it is recreated; any other pod is not
                replaced, so forward its Service or workload to survive restarts.
              </p>
            {/if}
          </div>

          <div class="flex flex-col gap-1">
            <label class="text-xs text-muted" for="pf-target-name">
              {targetKind === 'selector' ? 'Service / workload name' : 'Pod name'}
            </label>
            <input
              id="pf-target-name"
              bind:value={targetName}
              placeholder={targetKind === 'selector' ? 'my-service' : 'my-pod-abc123'}
              class="text-sm bg-surface-hover border border-border rounded px-2 py-1.5 font-mono"
            >
          </div>

          {#if targetKind === 'selector'}
            <div class="flex flex-col gap-1">
              <label class="text-xs text-muted" for="pf-gvr">Resource type (GVR)</label>
              <input
                id="pf-gvr"
                bind:value={targetGVR}
                placeholder="core.v1.services"
                class="text-sm bg-surface-hover border border-border rounded px-2 py-1.5 font-mono"
              >
            </div>
          {/if}

          <div class="flex flex-col gap-1">
            <label class="text-xs text-muted" for="pf-namespace">Namespace</label>
            <input
              id="pf-namespace"
              bind:value={namespace}
              placeholder="default"
              class="text-sm bg-surface-hover border border-border rounded px-2 py-1.5 font-mono"
            >
          </div>

          <div class="grid grid-cols-2 gap-2">
            <div class="flex flex-col gap-1">
              <label class="text-xs text-muted" for="pf-local">Local port</label>
              <input
                id="pf-local"
                bind:value={localPort}
                placeholder="auto"
                class="text-sm bg-surface-hover border border-border rounded px-2 py-1.5 font-mono w-full"
              >
            </div>
            <div class="flex flex-col gap-1">
              <label class="text-xs text-muted" for="pf-remote">Remote port</label>
              <input
                id="pf-remote"
                bind:value={remotePort}
                placeholder="8080"
                class="text-sm bg-surface-hover border border-border rounded px-2 py-1.5 font-mono w-full"
              >
            </div>
          </div>
        {/if}
        {#if problem}
          <p role="alert" class="text-xs text-destructive">{problem}</p>
        {/if}
        {#if !(capabilitiesStore.loaded && !capabilitiesStore.portForwarding)}
          <label class="flex items-center gap-2 text-sm cursor-pointer">
            <input type="checkbox" bind:checked={openInBrowser} class="accent-accent">
            Open in browser after connecting
          </label>
        {/if}
      </div>

      <div class="flex justify-end gap-2 px-4 py-3 border-t border-border">
        <button
          type="button"
          onclick={onclose}
          class="px-3 py-1.5 text-xs rounded border border-border hover:bg-surface-hover transition-colors"
        >
          {capabilitiesStore.loaded && !capabilitiesStore.portForwarding ? 'Close' : 'Cancel'}
        </button>
        {#if !(capabilitiesStore.loaded && !capabilitiesStore.portForwarding)}
          <button
            type="button"
            onclick={submit}
            disabled={submitting || !complete}
            class="px-3 py-1.5 text-xs rounded bg-accent text-white hover:bg-accent/90 transition-colors disabled:opacity-50"
          >
            {submitting ? 'Starting…' : 'Start'}
          </button>
        {/if}
      </div>
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>
