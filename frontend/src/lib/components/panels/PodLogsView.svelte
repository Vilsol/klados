<script lang="ts">
  import {tick} from "svelte";
  import {type LogLine, MAX_LOG_LINES, VirtualLogViewer} from "@klados/ui";
  import {PodLogs, type LogsRequest} from "$lib/logs/pod-logs.svelte";
  import {sessionStore} from "$lib/stores/session.svelte";

  // The log itself, of a pod or of many, with what there is to say about it.
  let {
    request,
    prefix,
    showTimestamps = false,
    logs = $bindable(),
  }: {
    request: LogsRequest;
    prefix?: (line: LogLine) => {text: string; color?: string}[];
    showTimestamps?: boolean;
    logs?: PodLogs;
  } = $props();

  let viewer = $state<ReturnType<typeof VirtualLogViewer>>();
  let toStart = $state(false);

  // Every version of a pod brings a new request, mostly with the same in it.
  const wanted = $derived(JSON.stringify(request));
  $effect(() => {
    const opened = new PodLogs(JSON.parse(wanted));
    logs = opened;
    toStart = false;
    return () => opened.close();
  });

  export function visibleText(): string {
    return viewer?.visibleText() ?? "";
  }

  /** Reads all lines that there is room for, and goes to the first one. */
  export function fromStart() {
    logs?.older(true);
    toStart = true;
  }
  $effect(() => {
    if (toStart && viewer && !logs?.loading) {
      toStart = false;
      // After the viewer has put what was at the top there again.
      void tick().then(() => viewer?.scrollToTop());
    }
  });

  const says = $derived(logs?.state.text ?? "");
  const TONES = {quiet: "text-muted", warn: "text-amber-600 dark:text-amber-400", bad: "text-destructive"};
  const tone = $derived(TONES[logs?.state.tone ?? "quiet"]);
</script>

{#snippet notice()}
  <span class="min-w-0 break-words">{says}</span>
  {#if logs?.state.retry}
    <button type="button" class="shrink-0 px-2 py-0.5 text-xs text-fg rounded border border-border hover:bg-surface-hover" onclick={() => logs?.retry()}>Retry</button>
  {/if}
{/snippet}

{#if !logs?.known}
  <div class="flex items-center justify-center h-full text-sm text-muted">{logs?.lost ? "klados does not answer. Trying again…" : "Loading…"}</div>
{:else if logs.lines.length === 0 && says}
  <div role="status" data-logs-notice class="flex flex-col items-center justify-center gap-2 h-full p-4 text-sm text-center {tone}">{@render notice()}</div>
{:else}
  <div class="flex flex-col h-full">
    {#if says}
      <div role="status" data-logs-notice class="flex items-center gap-2 px-3 py-1 text-xs border-b border-border bg-surface shrink-0 {tone}">{@render notice()}</div>
    {/if}
    <div class="flex-1 min-h-0">
      <VirtualLogViewer
        bind:this={viewer}
        lines={logs.lines}
        {prefix}
        eofReached={logs.state.ended && !logs.lost}
        lost={logs.lost}
        eofHistory={!logs.state.older && !logs.state.olderError}
        historyLoading={logs.loading}
        historyError={logs.state.olderError}
        droppedLines={logs.dropped}
        maxLines={MAX_LOG_LINES}
        {showTimestamps}
        fontSize={sessionStore.terminalFontSize}
        onLoadHistory={() => logs?.older()}
      />
    </div>
  </div>
{/if}
