<script module lang="ts">
  /** In place of a shell: the first of those below that the container has (exec.Auto in Go). */
  const AUTO = "auto";
  const shells = [AUTO, "zsh", "bash", "ash", "sh"];
  const labelOf = (shell: string) => (shell === AUTO ? "Automatic" : shell);
  /** The shell that the user chose, which stays chosen from terminal to terminal. */
  let chosen = $state(AUTO);
</script>

<script lang="ts">
  import {onDestroy, untrack} from "svelte";
  import {OpenExecSession, CloseExecSession} from "$api/github.com/Vilsol/klados/internal/services/execservice.js";
  import {containersOf, defaultContainer} from "$lib/kubernetes/containers";
  import {preferencesStore} from "$lib/stores/preferences.svelte";
  import {Rights} from "$lib/stores/rights.svelte";
  import {streamingStore} from "$lib/stores/streaming.svelte";
  import {sessionStore} from "$lib/stores/session.svelte";
  import {bottomPanelStore, type PanelKind} from "$lib/stores/bottom-panel.svelte";
  import {volumeBrowserStore} from "$lib/stores/volumeBrowser.svelte";
  import {Terminal, Combobox} from "@klados/ui";
  import type {KubernetesResource} from "$lib/types";
  import {CONTEXT_GONE_MESSAGE, serverMessage} from "$lib/utils/errors";

  let {
    obj,
    ctxName,
    namespace,
    name,
    tabId,
    tabKind = "terminal",
    managedId,
    initialContainer = "",
    ask,
    clusterGone = false,
    command = "",
    refused: refusedNow = "",
    onsessions,
  }: {
    obj: Record<string, KubernetesResource>;
    ctxName: string;
    namespace: string;
    name: string;
    tabId?: string;
    tabKind?: PanelKind;
    managedId?: string;
    initialContainer?: string;
    /** Each one is somebody who asks for a shell, in that container or in any: there is one then, without Connect. */
    ask?: {container: string};
    /** The context left the list: no shell is opened and no input is sent. */
    clusterGone?: boolean;
    /** Runs this instead of a shell the user picks. */
    command?: string;
    /** Why no shell may be opened now. */
    refused?: string;
    /** How many shells are shown, ended ones too. */
    onsessions?: (n: number) => void;
  } = $props();

  const rights = new Rights(() => (clusterGone ? null : {context: ctxName, gvr: "core.v1.pods", objects: [{namespace, name}], actions: ["exec"]}));
  const refused = $derived(refusedNow || rights.why("exec"));

  // ---- terminal-pending (volume browser) lifecycle ----
  const STUCK_REASONS = new Set([
    "ImagePullBackOff",
    "ErrImagePull",
    "InvalidImageName",
    "CreateContainerConfigError",
    "CreateContainerError",
    "RunContainerError",
    "CrashLoopBackOff",
    "Unschedulable",
  ]);
  const STUCK_TIMEOUT_MS = 60_000;

  let pendingStart = $state(Date.now());
  let nowTs = $state(Date.now());

  // Tick every second while pending so the stuck-timeout derivation stays fresh.
  $effect(() => {
    if (tabKind !== "terminal-pending") return;
    const h = setInterval(() => (nowTs = Date.now()), 1000);
    return () => clearInterval(h);
  });

  $effect(() => {
    if (tabKind === "terminal-pending") {
      pendingStart = Date.now();
    }
  });

  interface ContainerState {
    waiting?: {reason?: string; message?: string};
    running?: {startedAt?: string};
    terminated?: {reason?: string};
  }
  interface ContainerStatus {
    ready?: boolean;
    state?: ContainerState;
  }

  // obj is kept current by a live watch (LivePodPanel, LiveResourceDetail).
  const phase = $derived<string>(obj.status?.phase ?? "Pending");
  const containerStatuses = $derived<ContainerStatus[]>(obj.status?.containerStatuses ?? []);
  const firstState = $derived<ContainerState>(containerStatuses[0]?.state ?? {});
  const firstReady = $derived<boolean>(!!containerStatuses[0]?.ready);

  // Until a node has it, a pod has no containers to say what they wait for.
  const conditions = $derived<KubernetesResource[]>(Array.isArray(obj.status?.conditions) ? obj.status.conditions : []);
  const unscheduled = $derived(conditions.find((c) => c?.type === "PodScheduled" && c.status === "False"));
  const waitingReason = $derived<string | undefined>(firstState?.waiting?.reason ?? unscheduled?.reason);
  const waitingMessage = $derived<string | undefined>(firstState?.waiting?.message ?? unscheduled?.message ?? obj.status?.message);
  const containerStateLabel = $derived<string>(
    firstState?.waiting
      ? `Waiting (${firstState.waiting.reason ?? "unknown"})`
      : firstState?.running
        ? "Running"
        : firstState?.terminated
          ? `Terminated (${firstState.terminated.reason ?? "unknown"})`
          : (waitingReason ?? "Unknown"),
  );

  const isStuck = $derived<boolean>(
    tabKind === "terminal-pending" &&
      (phase === "Failed" ||
        (!!waitingReason && STUCK_REASONS.has(waitingReason) && nowTs - pendingStart > STUCK_TIMEOUT_MS)),
  );

  // Transition terminal-pending → terminal when the pod is actually ready.
  let transitioned = $state(false);
  $effect(() => {
    if (
      !transitioned &&
      tabKind === "terminal-pending" &&
      tabId &&
      phase === "Running" &&
      firstReady
    ) {
      transitioned = true;
      bottomPanelStore.setKind(tabId, "terminal");
    }
  });

  function deletePending() {
    // closeTab handles Stop teardown for managed terminal tabs — avoid double-Stop.
    if (tabId) {
      bottomPanelStore.closeTab(tabId);
    }
  }

  async function deleteAndRetry() {
    if (!managedId) return;
    await volumeBrowserStore.retry(managedId);
  }

  interface TermSession {
    id: string;
    container: string;
    /** "" while it is not known which one runs. */
    shell: string;
    started?: boolean;
    clearFn?: () => void;
    closedMessage?: string;
  }

  const containers = $derived(containersOf(obj));

  let selectedContainer = $state("");

  $effect(() => {
    if (initialContainer) {
      selectedContainer = initialContainer;
    }
  });
  let destroyed = false;
  // Shells open on the server. Not state: a teardown reads the state as it was before the change that caused it.
  const live = new Set<string>();
  function closeSession(id: string) {
    if (live.delete(id)) {
      CloseExecSession(id);
    }
  }
  let sessions = $state<TermSession[]>([]);
  let activeIdx = $state(0);
  $effect(() => onsessions?.(sessions.length));
  let error = $state<string | null>(null);
  let loading = $state(false);

  $effect(() => {
    if (containers.length > 0 && !selectedContainer) {
      selectedContainer = defaultContainer(obj);
    }
  });

  const pod = $derived(JSON.stringify([ctxName, namespace, name]));

  // Close all sessions when the target pod changes
  $effect(() => {
    const _pod = pod;
    return () => {
      for (const id of live) {
        closeSession(id);
      }
      sessions = [];
      activeIdx = 0;
      error = null;
      selectedContainer = "";
      wanted = undefined;
    };
  });

  const containerOptions = $derived(
    containers.map((c) => ({
      value: c.name,
      label: c.ephemeral ? `${c.name} (ephemeral)` : c.init ? `${c.name} (init)` : c.name,
    })),
  );

  // What was asked for and is not there yet.
  let wanted = $state.raw<{container: string} | undefined>();
  const asked = $derived(ask); // which is another one only if it is another object
  $effect(() => {
    if (asked) {
      want(asked);
    }
  });
  function want(now: {container: string}) {
    wanted = now;
    if (now.container) {
      selectedContainer = now.container;
    }
  }

  const waitsForContainer = $derived.by(() => {
    const {containerStatuses: main, initContainerStatuses: init, ephemeralContainerStatuses: more} = obj.status ?? {};
    const status = [main, init, more].flatMap((list) => (Array.isArray(list) ? list : [])).find((s) => s?.name === selectedContainer);
    return !!status && !status.state?.running;
  });

  $effect(() => {
    if (!wanted) {
      return;
    }
    const {container} = wanted;
    const there = container ? sessions.findIndex((s) => s.container === container && !s.closedMessage) : Math.min(activeIdx, sessions.length - 1);
    if (clusterGone || refused || there >= 0) {
      wanted = undefined;
      activeIdx = Math.max(there, 0);
    } else if (!loading && selectedContainer && streamingStore.config && rights.answered && !waitsForContainer) {
      wanted = undefined;
      untrack(() => void connect());
    }
  });

  async function connect() {
    if (clusterGone || refused) {
      return;
    }
    error = null;
    loading = true;
    const [container, shell] = [selectedContainer, command || chosen];
    const of = pod;
    try {
      const id = await OpenExecSession(ctxName, namespace, name, container, shell);
      if (destroyed || of !== pod) {
        CloseExecSession(id);
        return;
      }
      live.add(id);
      sessions = [...sessions, {id, container, shell: shell === AUTO ? "" : shell}];
      activeIdx = sessions.length - 1;
    } catch (e: unknown) {
      error = of === pod ? serverMessage(e) : null;
    } finally {
      loading = false;
    }
  }

  function removeSession(i: number) {
    if (i < 0 || i >= sessions.length) {
      return;
    }
    removeSessionById(sessions[i].id);
  }

  function removeSessionById(id: string) {
    const idx = sessions.findIndex((s) => s.id === id);
    if (idx < 0) {
      return;
    }
    closeSession(id);
    sessions = sessions.filter((s) => s.id !== id);
    if (idx < activeIdx || activeIdx >= sessions.length) {
      activeIdx = Math.max(0, activeIdx - 1);
    }
  }

  function markStarted(id: string, shell: string) {
    sessions = sessions.map((s) => (s.id === id ? {...s, started: true, shell: shell || s.shell} : s));
  }

  function markClosed(id: string, info: {code: number; reason: string; receivedData: boolean}) {
    const idx = sessions.findIndex((s) => s.id === id);
    if (idx < 0) {
      return;
    }
    let message = "Session ended before any output. The shell may not exist in this container, or exec may not be permitted.";
    if (info.receivedData) {
      message = info.reason ? `Session ended. (${info.reason})` : "Session ended.";
    } else if (info.reason) {
      message = `No shell could be opened: ${info.reason}`;
    }
    closeSession(id);
    sessions[idx] = {...sessions[idx], closedMessage: message};
  }

  onDestroy(() => {
    destroyed = true;
    for (const id of live) {
      closeSession(id);
    }
  });
</script>

{#if clusterGone && sessions.length === 0}
  <p class="p-4 text-sm text-muted" data-terminal-cluster-gone>{CONTEXT_GONE_MESSAGE}: no shell is opened on it.</p>
{:else if refused && sessions.length === 0}
  <p class="p-4 text-sm text-muted">{refused}</p>
{:else if tabKind === "terminal-pending"}
  <div class="flex flex-col gap-4 p-4 overflow-auto h-full">
    {#if isStuck}
      <div class="flex flex-col gap-3 border border-destructive/50 bg-destructive/5 rounded p-3">
        <div class="text-sm font-medium text-destructive" data-testid="pending-error">
          Pod {name} failed to start: {waitingReason ?? obj.status?.reason ?? phase}
        </div>
        {#if waitingMessage}
          <pre class="text-xs text-muted whitespace-pre-wrap break-words">{waitingMessage}</pre>
        {/if}
        <div class="flex gap-2">
          <button
            type="button"
            onclick={deleteAndRetry}
            class="px-3 py-1.5 text-sm bg-accent text-white rounded hover:opacity-90 transition-opacity"
          >
            Delete &amp; Retry
          </button>
          <button
            type="button"
            onclick={deletePending}
            class="px-3 py-1.5 text-sm border border-border rounded hover:bg-surface-hover transition-colors"
          >
            Delete
          </button>
        </div>
      </div>
    {:else}
      <div class="flex items-center gap-3" data-testid="pending-waiting">
        <div
          class="w-4 h-4 border-2 border-accent border-t-transparent rounded-full animate-spin"
          aria-hidden="true"
        ></div>
        <span class="text-sm text-muted">
          Waiting for pod {name}: {phase}/{containerStateLabel}…
        </span>
      </div>
    {/if}
  </div>
{:else if sessions.length > 0 && streamingStore.config}
  <div class="flex flex-col h-full overflow-hidden">
    <!-- Compact header: selectors + tab bar + new button -->
    <div class="flex items-center gap-2 px-2 py-1 border-b border-border bg-surface shrink-0 text-xs flex-wrap">
      <div class="w-36"><Combobox bind:value={selectedContainer} onValueChange={(container: string) => want({container})} options={containerOptions} placeholder="Container" size="xs" /></div>

      <!-- Shell selector (compact) -->
      {#if !command}<div class="flex gap-1">
        {#each shells as shell}
          <button
            type="button"
            onclick={() => chosen = shell}
            aria-pressed={chosen === shell}
            class="px-2 py-0.5 text-xs rounded border transition-colors
              {chosen === shell
                ? 'border-accent text-accent bg-accent/10'
                : 'border-border text-muted hover:bg-surface-hover'}"
          >
            {labelOf(shell)}
          </button>
        {/each}
      </div>{/if}

      <!-- Session tabs -->
      <div class="flex items-center gap-1 flex-1 min-w-40 overflow-x-auto">
        {#each sessions as s, i (s.id)}
          <button
            type="button"
            onclick={() => activeIdx = i}
            class="flex items-center gap-1 px-2 py-0.5 rounded border whitespace-nowrap transition-colors
              {i === activeIdx
                ? 'border-accent text-accent bg-accent/10'
                : 'border-border text-muted hover:bg-surface-hover'}"
          >
            <span class:line-through={!!s.closedMessage}>{s.shell || "shell"}:{s.container}</span>
            <span
              role="button"
              tabindex="0"
              aria-label="Remove session"
              onclick={(e) => { e.stopPropagation(); removeSession(i) }}
              onkeydown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.stopPropagation(); removeSession(i) } }}
              class="ml-1 hover:text-destructive"
              >×</span
            >
          </button>
        {/each}
      </div>

      <button
        type="button"
        onclick={connect}
        disabled={loading || !selectedContainer || clusterGone || !!refused}
        class="shrink-0 px-2 py-0.5 text-xs border border-border rounded hover:bg-surface-hover disabled:opacity-50 transition-colors"
        title={refused || "New session"}
        aria-label="New terminal session"
      >
        +
      </button>

      <div class="flex items-center gap-1 ml-auto shrink-0">
        <button
          type="button"
          onclick={() => sessions[activeIdx]?.clearFn?.()}
          disabled={sessions.length === 0}
          class="px-2 py-0.5 text-xs border border-border rounded hover:bg-surface-hover disabled:opacity-50 transition-colors text-muted"
          title="Clear terminal"
        >
          Clear
        </button>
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
    </div>

    {#if error}
      <div role="alert" class="shrink-0 px-3 py-1.5 text-xs border-b border-border bg-surface text-destructive">{error}</div>
    {/if}
    {#if clusterGone}
      <div role="status" class="shrink-0 px-3 py-1.5 text-xs border-b border-border bg-surface text-destructive" data-terminal-cluster-gone>
        {CONTEXT_GONE_MESSAGE}: input is not sent.
      </div>
    {/if}
    <!-- Terminal layers: all mounted, active one visible -->
    <div class="relative flex-1 overflow-hidden">
      {#each sessions as session, i (session.id)}
        <div class="absolute inset-0 flex flex-col" class:invisible={i !== activeIdx}>
          {#if session.closedMessage}
            <div role="status" class="shrink-0 px-3 py-1.5 text-xs border-b border-border bg-surface text-muted">
              {session.closedMessage}
            </div>
          {/if}
          <div class="relative flex-1 min-h-0">
            {#if !session.started && !session.closedMessage}
              <p role="status" class="absolute inset-x-0 top-0 z-10 px-3 py-1.5 text-xs text-white/70">Opening {session.shell || "a shell"} in {session.container}…</p>
            {/if}
            <Terminal
              sessionID={session.id}
              streamingConfig={streamingStore.config}
              fontSize={sessionStore.terminalFontSize}
              useWebGL={preferencesStore.prefs.terminalWebGL}
              inputBlocked={clusterGone}
              onclear={(fn: () => void) => { sessions = sessions.map((s) => (s.id === session.id ? {...s, clearFn: fn} : s)) }}
              onstart={(shell: string) => markStarted(session.id, shell)}
              ondisconnect={(info: {code: number; reason: string; receivedData: boolean}) => markClosed(session.id, info)}
            />
          </div>
        </div>
      {/each}
    </div>
  </div>
{:else}
  <div class="flex flex-col gap-4 p-4 overflow-auto">
    {#if !streamingStore.config}
      <p class="text-sm text-muted">Waiting for streaming server…</p>
    {:else}
      <!-- Container selector -->
      <div class="flex flex-col gap-1">
        <!-- svelte-ignore a11y_label_has_associated_control -->
        <label class="text-xs font-medium text-muted uppercase tracking-wide">Container</label>
        <Combobox bind:value={selectedContainer} onValueChange={(container: string) => want({container})} options={containerOptions} placeholder="Select container" />
      </div>

      <!-- Shell selector -->
      {#if command}
        <p class="text-sm text-muted">Runs <code class="font-mono text-fg break-all">{command}</code></p>
      {:else}<div class="flex flex-col gap-1">
        <!-- svelte-ignore a11y_label_has_associated_control -->
        <label class="text-xs font-medium text-muted uppercase tracking-wide">Shell</label>
        <div class="flex gap-2">
          {#each shells as shell}
            <button
              type="button"
              onclick={() => chosen = shell}
            aria-pressed={chosen === shell}
              class="px-3 py-1.5 text-sm rounded border transition-colors
                {chosen === shell
                  ? 'border-accent text-accent bg-accent/10'
                  : 'border-border text-muted hover:bg-surface-hover'}"
            >
              {labelOf(shell)}
            </button>
          {/each}
        </div>
      </div>{/if}

      {#if error}
        <p class="text-sm text-destructive">{error}</p>
      {/if}

      {#if wanted && waitsForContainer}
        <p role="status" class="text-sm text-muted">A shell opens as soon as the container runs.</p>
      {/if}

      <button
        type="button"
        onclick={connect}
        disabled={loading || !selectedContainer}
        class="self-start px-4 py-2 text-sm bg-accent text-accent-fg rounded hover:opacity-90 disabled:opacity-50 transition-opacity"
      >
        {loading || (wanted && !waitsForContainer) ? 'Connecting…' : 'Connect'}
      </button>
    {/if}
  </div>
{/if}
