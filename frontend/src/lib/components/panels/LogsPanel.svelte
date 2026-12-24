<script lang="ts">
  import {onDestroy, type Snippet, untrack} from "svelte";
  import {StartLogStream, StopLogStream} from "$api/github.com/Vilsol/klados/internal/services/logservice.js";
  import {LogOptions} from "$api/github.com/Vilsol/klados/internal/logs/models.js";
  import {streamingStore} from "$lib/stores/streaming.svelte";
  import {sessionStore} from "$lib/stores/session.svelte";
  import {capabilitiesStore} from "$lib/stores/capabilities.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {downloadLogs, downloadText, saveLogs, saveText} from "$lib/utils/download";
  import {LogViewer, Combobox} from "@klados/ui";
  import {getLogger} from "$lib/logger";
  import {resolveLogContainer} from "$lib/kubernetes/containers";
  import type {KubernetesResource} from "$lib/types";
  import {CONTEXT_GONE_MESSAGE, serverMessage} from "$lib/utils/errors";

  const log = getLogger("logs");

  let {
    obj,
    ctxName,
    namespace,
    name,
    initialContainer = "",
    clusterGone = false,
    follow = true,
    initialTail = 200,
    initialPrevious = false,
    initialTimestamps = false,
    recoveries = 0,
    tools,
  }: {
    obj: Record<string, KubernetesResource>;
    ctxName: string;
    namespace: string;
    name: string;
    initialContainer?: string;
    /** The context left the list: no stream is started on it. */
    clusterGone?: boolean;
    follow?: boolean;
    /** Lines loaded at first. */
    initialTail?: number;
    initialPrevious?: boolean;
    initialTimestamps?: boolean;
    /** Counts the cluster's returns from an outage: a stream that broke since the last one is started again. */
    recoveries?: number;
    /** More controls for the bar. */
    tools?: Snippet;
  } = $props();

  // Ephemeral (debug) containers stream logs like any other, and the containers
  // column links straight to them -- omitting them here made resolveLogContainer
  // fall back to containers[0] and stream someone else's logs.
  const containers = $derived<KubernetesResource[]>([
    ...(obj.spec?.containers ?? []).map((c: KubernetesResource) => ({name: c.name, init: false})),
    ...(obj.spec?.initContainers ?? []).map((c: KubernetesResource) => ({name: c.name, init: true})),
    ...(obj.spec?.ephemeralContainers ?? []).map((c: KubernetesResource) => ({
      name: c.name, init: false, ephemeral: true,
    })),
  ]);

  // "" means All: the backend streams every container, prefixing each line
  // with [container].
  let selectedContainer = $state("");

  // svelte-ignore state_referenced_locally
  let timestamps = $state(initialTimestamps);
  // svelte-ignore state_referenced_locally
  let previous = $state(initialPrevious);

  const showTimestamps = $derived(timestamps);
  let streamID = $state<string | null>(null);
  let starting = $state(false);
  let logViewer = $state<ReturnType<typeof LogViewer>>();
  let downloadDropdownOpen = $state(false);

  // Validated container: always valid for the current pod's container list
  const effectContainer = $derived(resolveLogContainer(selectedContainer, containers));

  // Reactive readiness: true once the target container has produced (or is producing) logs.
  // - previous=false: container must be running or terminated at least once
  // - previous=true:  lastState.terminated must exist
  // "" (All) falls through to ready so the multi-container path still works.
  const containerReady = $derived.by(() => {
    if (!effectContainer) return true;
    const statuses = [
      ...(obj.status?.containerStatuses ?? []),
      ...(obj.status?.initContainerStatuses ?? []),
      ...(obj.status?.ephemeralContainerStatuses ?? []),
    ] as KubernetesResource[];
    const cs = statuses.find((s) => s.name === effectContainer);
    if (!cs) return false;
    if (previous) return !!cs.lastState?.terminated;
    return !!(cs.state?.running || cs.state?.terminated || cs.lastState?.terminated);
  });

  // Every watch event brings a new obj, and with it a new containers array;
  // the stream depends on these strings instead, so it restarts only for a
  // recreated pod, a changed container list or a container restart (whose
  // follow stream has ended). With All also for a container that starts, which
  // had no log to follow.
  const containerKey = $derived(containers.map((c) => c.name).join("\n"));
  const uid = $derived<string>(obj.metadata?.uid ?? "");
  const restarts = $derived.by(() => {
    const statuses = [
      ...(obj.status?.containerStatuses ?? []),
      ...(obj.status?.initContainerStatuses ?? []),
      ...(obj.status?.ephemeralContainerStatuses ?? []),
    ] as KubernetesResource[];
    return statuses
      .filter((s) => !effectContainer || s.name === effectContainer)
      .reduce((n, s) => {
        const began = !effectContainer && (s.state?.running || s.state?.terminated || s.lastState?.terminated);
        return n + (s.restartCount ?? 0) + (began ? 1 : 0);
      }, 0);
  });

  // svelte-ignore state_referenced_locally
  let tailLines = $state<number | undefined>(initialTail);
  let failure = $state("");
  let ended = $state(false);
  let attempt = $state(0);
  let startedAfter = 0;
  let scrollToTopOnLoad = $state(false);

  // Default to the pod's first container (or the explicitly requested one) and
  // reset load options when the target changes. Keyed on the target's identity
  // rather than on effectContainer: that would write the resolved container
  // straight back into selectedContainer, so picking "All" ("") was undone on
  // the next reactive pass and the option could never take effect.
  let lastTarget = "";
  $effect(() => {
    const target = `${ctxName}/${namespace}/${name}/${initialContainer}`;
    const first = containers[0]?.name ?? "";
    untrack(() => {
      if (target === lastTarget) {
        return;
      }
      // The pod spec may not have arrived yet; latching now would leave the
      // selection on "" (All) with no way back to the intended default.
      if (!initialContainer && containers.length === 0) {
        return;
      }
      lastTarget = target;
      selectedContainer = initialContainer || first;
      tailLines = initialTail;
      scrollToTopOnLoad = false;
    });
  });

  $effect(() => {
    const container = effectContainer;
    const prev = previous;
    const _ctx = ctxName;
    const _ns = namespace;
    const _name = name;
    const _tail = tailLines;
    const ready = containerReady;
    const _containers = containerKey;
    const _follow = follow;
    void uid;
    void restarts;
    void attempt;
    // container === "" is the All selection, not "nothing selected" — testing
    // it for truthiness would skip the multi-container stream entirely.
    if (_containers === "" || !streamingStore.config || !ready || clusterGone) {
      return;
    }

    let cancelled = false;
    let myID: string | null = null;
    starting = true;
    failure = "";
    ended = false;
    startedAfter = untrack(() => recoveries);

    StartLogStream(
      _ctx,
      _ns,
      _name,
      new LogOptions({
        container,
        follow: _follow,
        tailLines: _tail,
        timestamps: true,
        previous: prev,
      }),
    )
      .then((id) => {
        if (cancelled) {
          StopLogStream(id);
          return;
        }
        myID = id;
        streamID = id;
        starting = false;
      })
      .catch((e) => {
        log.warn("Log stream start failed", {error: String(e)});
        if (cancelled) {
          return;
        }
        starting = false;
        failure = serverMessage(e);
      });

    return () => {
      cancelled = true;
      starting = false;
      streamID = null;
      if (myID) {
        StopLogStream(myID);
      }
    };
  });

  $effect(() => {
    if ((ended || failure) && recoveries > startedAfter) {
      untrack(() => attempt++);
    }
  });

  function handleClickOutside(e: MouseEvent) {
    const t = e.target as HTMLElement;
    if (!t.closest("[data-download-dropdown]")) {
      downloadDropdownOpen = false;
    }
  }

  const filename = $derived(`${namespace}-${name}-${effectContainer || "all"}`);

  let downloading = $state(false);

  async function saveWith(save: () => Promise<string | null>) {
    if (downloading) {
      return;
    }
    downloading = true;
    try {
      const path = await save();
      if (path) {
        notificationStore.success(`Saved logs to ${path}`);
      }
    } catch (e) {
      notificationStore.error("Failed to save logs", serverMessage(e));
    } finally {
      downloading = false;
    }
  }

  function downloadAll() {
    const target = {context: ctxName, namespace, pod: name, container: effectContainer, previous, timestamps};
    if (capabilitiesStore.nativeDialogs) {
      saveWith(() => saveLogs(target));
    } else {
      downloadLogs(target);
    }
  }

  function downloadVisible() {
    const text = logViewer?.visibleText() ?? "";
    if (capabilitiesStore.nativeDialogs) {
      saveWith(() => saveText(`${filename}.log`, text));
    } else {
      downloadText(`${filename}.log`, text);
    }
  }

  const containerOptions = $derived([
    {value: "", label: "All"},
    ...containers.map((c) => ({
      value: c.name,
      label: c.ephemeral ? `${c.name} (ephemeral)` : c.init ? `${c.name} (init)` : c.name,
    })),
  ]);

  onDestroy(() => {
    if (streamID) {
      StopLogStream(streamID);
    }
  });
</script>

<svelte:document onclick={handleClickOutside} />

{#if !streamingStore.config}
  <div class="flex items-center justify-center h-full text-sm text-muted">Waiting for streaming server…</div>
{:else}
  <div class="flex flex-col h-full overflow-hidden">
    <!-- Control bar -->
    <div class="flex items-center gap-2 px-3 py-1.5 border-b border-border bg-surface shrink-0 text-xs flex-wrap">
      <div class="w-36"><Combobox bind:value={selectedContainer} options={containerOptions} placeholder="All" size="xs" /></div>

      <label class="flex items-center gap-1 text-xs text-muted select-none cursor-pointer">
        <input type="checkbox" bind:checked={timestamps} class="accent-accent">
        Timestamps
      </label>
      <label class="flex items-center gap-1 text-xs text-muted select-none cursor-pointer">
        <input type="checkbox" bind:checked={previous} class="accent-accent">
        Previous
      </label>

      <button
        type="button"
        onclick={() => { tailLines = undefined; scrollToTopOnLoad = true }}
        class="text-xs text-muted hover:text-fg border border-border rounded px-2 py-1 transition-colors"
        title="Load full history and jump to beginning"
      >
        Full history
      </button>

      <div class="flex items-center gap-1">
        <button
          type="button"
          onclick={() => sessionStore.terminalFontSize = Math.max(8, sessionStore.terminalFontSize - 1)}
          class="text-xs text-muted hover:text-fg border border-border rounded px-1.5 py-0.5 transition-colors"
          title="Decrease font size"
        >
          −
        </button>
        <span class="text-xs text-muted w-6 text-center">{sessionStore.terminalFontSize}</span>
        <button
          type="button"
          onclick={() => sessionStore.terminalFontSize = Math.min(24, sessionStore.terminalFontSize + 1)}
          class="text-xs text-muted hover:text-fg border border-border rounded px-1.5 py-0.5 transition-colors"
          title="Increase font size"
        >
          +
        </button>
      </div>

      <div class="relative ml-auto" data-download-dropdown>
        <button
          type="button"
          onclick={() => (downloadDropdownOpen = !downloadDropdownOpen)}
          class="flex items-center gap-1 text-xs text-muted hover:text-fg border border-border rounded px-2 py-1 transition-colors"
        >
          Download ↓
        </button>
        {#if downloadDropdownOpen}
          <div class="absolute top-full right-0 mt-1 min-w-[5rem] rounded border border-border bg-bg shadow-lg z-50">
            <button
              type="button"
              onclick={() => { downloadVisible(); downloadDropdownOpen = false }}
              class="w-full text-left px-3 py-1.5 text-xs text-muted hover:bg-surface-hover transition-colors"
            >
              Visible
            </button>
            <button
              type="button"
              onclick={() => { downloadAll(); downloadDropdownOpen = false }}
              class="w-full text-left px-3 py-1.5 text-xs text-muted hover:bg-surface-hover transition-colors"
            >
              All
            </button>
          </div>
        {/if}
      </div>

      {@render tools?.()}
      {#if starting}
        <span class="text-xs text-muted italic">Connecting…</span>
      {/if}
    </div>

    <!-- Log viewer -->
    <div class="flex-1 overflow-hidden">
      {#if clusterGone}
        <div class="flex items-center justify-center h-full text-sm text-muted" data-logs-cluster-gone>
          {CONTEXT_GONE_MESSAGE}: its logs are not streamed.
        </div>
      {:else if streamID}
        <LogViewer
          bind:this={logViewer}
          {streamID}
          streamingConfig={streamingStore.config}
          {showTimestamps}
          {scrollToTopOnLoad}
          fontSize={sessionStore.terminalFontSize}
          onended={() => (ended = true)}
        />
      {:else if !containerReady}
        <div class="flex items-center justify-center h-full text-sm text-muted">
          {previous ? "No previous logs available — container has not terminated yet." : "Waiting for container to start…"}
        </div>
      {:else if failure}
        <div role="alert" class="flex flex-col items-center justify-center gap-2 h-full p-4 text-sm text-destructive text-center break-words">
          The logs could not be opened: {failure}
          <button type="button" class="px-2.5 py-1 text-xs text-fg rounded border border-border hover:bg-surface-hover" onclick={() => attempt++}>Retry</button>
        </div>
      {:else}
        <div class="flex items-center justify-center h-full text-sm text-muted">Loading…</div>
      {/if}
    </div>
  </div>
{/if}
