<script lang="ts">
  import {onDestroy, untrack} from "svelte";
  import {ListResources} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {StartLogStream, StopLogStream} from "$api/github.com/Vilsol/klados/internal/services/logservice.js";
  import {LogOptions} from "$api/github.com/Vilsol/klados/internal/logs/models.js";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {streamingStore} from "$lib/stores/streaming.svelte";
  import {sessionStore} from "$lib/stores/session.svelte";
  import {AggregateLogStore} from "$lib/stores/aggregate-logs.svelte";
  import {createVirtualizer} from "@tanstack/svelte-virtual";
  import type {SvelteVirtualizer} from "@tanstack/svelte-virtual";
  import type {KubernetesResource} from "$lib/types";
  import {selectsLabels} from "$lib/kubernetes/selector";
  import {CONTEXT_GONE_MESSAGE, serverMessage} from "$lib/utils/errors";

  const LOOK_AGAIN_MS = 2000;
  const LOOK_AGAIN_MAX_MS = 60_000;

  let {
    obj,
    ctxName,
    namespace,
    clusterGone = false,
    options = new LogOptions({follow: true, tailLines: 200, timestamps: false}),
  }: {
    obj: Record<string, KubernetesResource>;
    ctxName: string;
    namespace: string;
    name: string;
    /** The context left the list: no stream is started on it. */
    clusterGone?: boolean;
    options?: LogOptions;
  } = $props();

  const store = new AggregateLogStore();
  let streamIds: string[] = [];
  let loading = $state(true);
  let error = $state<string | null>(null);
  let podCount = $state(0);

  let scrollEl = $state<HTMLDivElement | undefined>(undefined);
  let sticky = $state(true);
  let programmaticScroll = false;

  const virtualizerStore = createVirtualizer<HTMLDivElement, HTMLDivElement>({
    count: 0,
    getScrollElement: () => scrollEl ?? null,
    estimateSize: () => 20,
    overscan: 15,
  });

  let virt: SvelteVirtualizer<HTMLDivElement, HTMLDivElement>;
  virtualizerStore.subscribe((v) => {
    virt = v;
  });

  $effect(() => {
    const count = store.lines.length;
    untrack(() => {
      virt?.setOptions({
        count,
        getScrollElement: () => scrollEl ?? null,
        estimateSize: () => 20,
        overscan: 15,
      });
      if (sticky && scrollEl) {
        requestAnimationFrame(() => {
          if (sticky && scrollEl) {
            const from = scrollEl.scrollTop;
            scrollEl.scrollTop = scrollEl.scrollHeight;
            // Without a move there is no event, and the next one is the user's.
            programmaticScroll = scrollEl.scrollTop !== from;
          }
        });
      }
    });
  });

  function onScroll(e: Event) {
    if (programmaticScroll) {
      programmaticScroll = false;
      return;
    }
    const el = e.target as HTMLElement;
    const dist = el.scrollHeight - el.scrollTop - el.clientHeight;
    sticky = dist < 40;
  }

  // The pods that were read already, by uid: a new one may have an old one's name.
  const seen = new Set<string>();

  const ownedBy = (o: KubernetesResource, uids: string[]) =>
    (o.metadata?.ownerReferences ?? []).some((ref: KubernetesResource) => uids.includes(ref.uid));

  async function findPods(): Promise<KubernetesResource[]> {
    let matches = (pod: KubernetesResource) => selectsLabels(obj, pod.metadata?.labels);
    // The pods of a CronJob are its Jobs'.
    if (obj.spec?.jobTemplate) {
      const jobs = (await ListResources(ctxName, "batch.v1.jobs", namespace)) ?? [];
      const uids = jobs.filter((j: KubernetesResource) => ownedBy(j, [obj.metadata?.uid])).map((j: KubernetesResource) => j.metadata?.uid);
      matches = (pod) => ownedBy(pod, uids);
    }
    return ((await ListResources(ctxName, "core.v1.pods", namespace)) ?? []).filter(matches);
  }

  /** Reads the logs of the pods that have none yet. */
  async function startStreams() {
    if (!streamingStore.config) {
      return;
    }
    loading = true;
    error = null;
    try {
      const matched = await findPods();
      if (closed) {
        return;
      }

      podCount = matched.length;
      if (matched.length === 0 && seen.size === 0) {
        error = "No matching pods found";
        return;
      }

      let starting = false;
      for (const pod of matched) {
        const podName: string = pod.metadata?.name ?? "";
        const uid: string = pod.metadata?.uid ?? podName;
        if (!podName || seen.has(uid)) {
          continue;
        }
        // The logs of a container that has not started cannot be read.
        if (pod.status?.phase === "Pending") {
          starting = true;
          continue;
        }

        // biome-ignore lint/performance/noAwaitInLoops: streams must start sequentially to track IDs per pod
        const id = await StartLogStream(ctxName, namespace, podName, options);
        if (closed) {
          StopLogStream(id);
          return;
        }
        streamIds.push(id);
        seen.add(uid);

        const ws = new WebSocket(streamingStore.logStreamUrl(id));
        ws.binaryType = "arraybuffer";

        store.addStream(podName, id, ws);

        let buf = "";
        const decoder = new TextDecoder();
        let ended = false;
        const end = () => {
          if (ended) {
            return;
          }
          ended = true;
          if (buf) {
            store.appendLine(podName, buf);
          }
          store.markEnded(podName, id);
          ws.close();
          if (!closed) {
            lookAgain();
          }
        };
        ws.onmessage = (e) => {
          if (typeof e.data === "string") {
            try {
              const msg = JSON.parse(e.data);
              if (msg.type === "error") {
                store.appendLine(podName, `[error: ${msg.message}]`);
              }
              if (msg.type === "eof") {
                end();
              }
            } catch {
              /* empty */
            }
            return;
          }
          const parts = (buf + decoder.decode(new Uint8Array(e.data), {stream: true})).split("\n");
          buf = parts.pop() ?? "";
          for (const line of parts) {
            if (line) {
              store.appendLine(podName, line);
            }
          }
        };
        ws.onclose = end;
        ws.onerror = end;
      }
      if (starting) {
        lookAgain(pendingWait);
        pendingWait = Math.min(pendingWait * 2, LOOK_AGAIN_MAX_MS);
      } else {
        pendingWait = LOOK_AGAIN_MS;
      }
    } catch (e: unknown) {
      error = serverMessage(e);
    } finally {
      loading = false;
    }
  }

  let started = false;
  let closed = false;

  // Pods come and go in bursts, so they are looked for a moment later.
  let looking: ReturnType<typeof setTimeout> | undefined;
  let pendingWait = LOOK_AGAIN_MS;
  function lookAgain(wait = LOOK_AGAIN_MS) {
    clearTimeout(looking);
    looking = setTimeout(() => {
      if (loading) {
        lookAgain();
      } else if (!closed && !clusterGone) {
        void startStreams();
      }
    }, wait);
  }
  const podsKey = $derived(
    ["replicas", "readyReplicas", "updatedReplicas", "currentNumberScheduled", "numberReady", "updatedNumberScheduled", "active", "ready"]
      .map((k) => JSON.stringify(obj.status?.[k] ?? ""))
      .join("/"),
  );
  let lastPods = "";
  $effect(() => {
    const key = podsKey;
    if (started && key !== lastPods) {
      lookAgain();
    }
    lastPods = key;
  });
  $effect(() => {
    if (streamingStore.config && !clusterGone && !started) {
      started = true;
      untrack(() => startStreams());
    }
  });

  // What was in the way of finding the pods is over. Also when there are logs
  // already: an outage ends them, and the look for new pods that follows fails.
  $effect(() => {
    if (clusterStore.connectionStatus[ctxName] === "connected") {
      untrack(() => {
        if (error && !loading && !clusterGone) {
          startStreams();
        }
      });
    }
  });

  onDestroy(() => {
    closed = true;
    clearTimeout(looking);
    for (const id of streamIds) {
      StopLogStream(id);
    }
    store.destroy();
  });
</script>

{#if !streamingStore.config}
  <div class="flex items-center justify-center h-full text-sm text-muted">Waiting for streaming server…</div>
{:else}
  <div class="flex flex-col h-full overflow-hidden" style="--log-font-size: {sessionStore.terminalFontSize}px">
    <!-- Control bar -->
    <div class="flex items-center gap-2 px-3 py-1.5 border-b border-border bg-surface shrink-0 text-xs flex-wrap">
      <span class="text-muted">
        {#if clusterGone}
          <span class="text-destructive" data-logs-cluster-gone>{CONTEXT_GONE_MESSAGE}: its logs are not streamed.</span>
        {:else if loading}
          Connecting…
        {:else if error}
          <span class="text-destructive">{error}</span>
        {:else}
          {podCount}
          pod{podCount === 1 ? '' : 's'}
        {/if}
      </span>

      <button
        type="button"
        onclick={() => store.showPodPrefix = !store.showPodPrefix}
        class="px-2 py-0.5 text-xs border rounded transition-colors
          {store.showPodPrefix
            ? 'border-accent text-accent bg-accent/10'
            : 'border-border text-muted hover:bg-surface-hover'}"
      >
        Pod prefix
      </button>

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

    <!-- Log area -->
    <div bind:this={scrollEl} class="flex-1 overflow-auto font-mono bg-bg" onscroll={onScroll}>
      <div style:height="{$virtualizerStore.getTotalSize()}px" style:position="relative">
        {#each $virtualizerStore.getVirtualItems() as row (row.index)}
          {@const line = store.lines[row.index]}
          {#if line}
            <div
              style:position="absolute"
              style:top="0"
              style:left="0"
              style:width="100%"
              style:transform="translateY({row.start}px)"
              class="px-3 leading-5 whitespace-pre log-row"
            >
              {#if store.showPodPrefix}
                <span style="color: {line.color}" class="mr-1 select-none">[{line.pod}]</span>
              {/if}
              {line.text}
            </div>
          {/if}
        {/each}
      </div>
    </div>
  </div>
{/if}

<style>
  .log-row {
    font-size: var(--log-font-size, 13px);
  }
</style>
