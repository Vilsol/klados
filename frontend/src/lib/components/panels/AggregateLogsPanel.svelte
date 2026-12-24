<script lang="ts">
  import type {LogLine} from "@klados/ui";
  import type {LogsSource, PodLogs} from "$lib/logs/pod-logs.svelte";
  import {sessionStore} from "$lib/stores/session.svelte";
  import {CONTEXT_GONE_MESSAGE} from "$lib/utils/errors";
  import PodLogsView from "./PodLogsView.svelte";

  const COLORS = 8; // --log-color-1 and on

  // The logs of all pods of a workload, or, without a name, of those that labels select.
  let {
    ctxName,
    gvr = "",
    namespace,
    name = "",
    labels,
    clusterGone = false,
    container = "",
    follow = true,
    previous = false,
    tail = 0,
    initialTimestamps = false,
  }: {
    ctxName: string;
    gvr?: string;
    namespace: string;
    name?: string;
    labels?: Record<string, string>;
    /** The context left the list: no stream is started on it. */
    clusterGone?: boolean;
    /** Of that name in each pod, "" for all. */
    container?: string;
    follow?: boolean;
    previous?: boolean;
    /** Lines of each container loaded at first, 0 for klados' own number. */
    tail?: number;
    initialTimestamps?: boolean;
  } = $props();

  let logs = $state<PodLogs>();
  let showPodPrefix = $state(true);
  // svelte-ignore state_referenced_locally
  let timestamps = $state(initialTimestamps);

  const request = $derived({context: ctxName, gvr, namespace, name, labels, container, previous, lines: tail || undefined, once: !follow || undefined});

  const prefix = $derived((line: LogLine) => {
    const from = line.source as LogsSource | undefined;
    if (!from) {
      return [];
    }
    const parts: {text: string; color?: string}[] = container ? [] : [{text: `[${from.container}] `}];
    return showPodPrefix ? [{text: `[${from.pod}] `, color: `var(--log-color-${(from.index % COLORS) + 1})`}, ...parts] : parts;
  });
</script>

<div class="flex flex-col h-full overflow-hidden">
  <!-- Control bar -->
  <div class="flex items-center gap-2 px-3 py-1.5 border-b border-border bg-surface shrink-0 text-xs flex-wrap">
    <span class="text-muted" data-logs-pods>
      {#if clusterGone}
        <span class="text-destructive" data-logs-cluster-gone>{CONTEXT_GONE_MESSAGE}: its logs are not streamed.</span>
      {:else}
        {logs?.state.pods ?? "Connecting…"}
      {/if}
    </span>

    <button
      type="button"
      onclick={() => showPodPrefix = !showPodPrefix}
      aria-pressed={showPodPrefix}
      class="px-2 py-0.5 text-xs border rounded transition-colors
        {showPodPrefix
          ? 'border-accent text-accent bg-accent/10'
          : 'border-border text-muted hover:bg-surface-hover'}"
    >
      Pod prefix
    </button>
    <label class="flex items-center gap-1 text-xs text-muted select-none cursor-pointer">
      <input type="checkbox" bind:checked={timestamps} class="accent-accent">
      Timestamps
    </label>

    <div class="flex items-center gap-1 ml-auto">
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

  <div class="flex-1 min-h-0">
    {#if !clusterGone}
      <PodLogsView {request} {prefix} showTimestamps={timestamps} bind:logs />
    {/if}
  </div>
</div>
