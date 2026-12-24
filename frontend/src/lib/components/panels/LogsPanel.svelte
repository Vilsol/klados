<script lang="ts">
  import {type Snippet, untrack} from "svelte";
  import {sessionStore} from "$lib/stores/session.svelte";
  import {capabilitiesStore} from "$lib/stores/capabilities.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {downloadLogs, downloadText, saveLogs, saveText} from "$lib/utils/download";
  import {Combobox, type LogLine} from "@klados/ui";
  import {resolveLogContainer} from "$lib/kubernetes/containers";
  import type {LogsSource} from "$lib/logs/pod-logs.svelte";
  import type {KubernetesResource} from "$lib/types";
  import {CONTEXT_GONE_MESSAGE, serverMessage} from "$lib/utils/errors";
  import PodLogsView from "./PodLogsView.svelte";

  let {
    obj,
    ctxName,
    namespace,
    name,
    initialContainer = "",
    clusterGone = false,
    follow = true,
    initialTail = 0,
    initialPrevious = false,
    initialTimestamps = false,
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
    /** Lines loaded at first, 0 for klados' own number. */
    initialTail?: number;
    initialPrevious?: boolean;
    initialTimestamps?: boolean;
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

  // "" means All.
  let selectedContainer = $state("");

  // svelte-ignore state_referenced_locally
  let timestamps = $state(initialTimestamps);
  // svelte-ignore state_referenced_locally
  let previous = $state(initialPrevious);

  let view = $state<ReturnType<typeof PodLogsView>>();
  let downloadDropdownOpen = $state(false);

  // Validated container: always valid for the current pod's container list
  const effectContainer = $derived(resolveLogContainer(selectedContainer, containers));

  const request = $derived({
    context: ctxName,
    gvr: "core.v1.pods",
    namespace,
    name,
    container: effectContainer,
    previous,
    lines: initialTail || undefined,
    once: !follow || undefined,
  });
  const containerPrefix = (line: LogLine) => (line.source ? [{text: `[${(line.source as LogsSource).container}] `}] : []);

  // Default to the pod's first container (or the explicitly requested one). Keyed on the target's identity
  // rather than on effectContainer: that would write the resolved container
  // straight back into selectedContainer, so picking "All" ("") was undone on
  // the next reactive pass and the option could never take effect.
  let lastTarget = "";
  let targeted = $state(false);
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
      targeted = true;
    });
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
    const text = view?.visibleText() ?? "";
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
</script>

<svelte:document onclick={handleClickOutside} />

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
      onclick={() => view?.fromStart()}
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
  </div>

  <!-- Log viewer -->
  <div class="flex-1 overflow-hidden">
    {#if clusterGone}
      <div class="flex items-center justify-center h-full text-sm text-muted" data-logs-cluster-gone>
        {CONTEXT_GONE_MESSAGE}: its logs are not streamed.
      </div>
    {:else if targeted}
      <PodLogsView bind:this={view} {request} prefix={effectContainer ? undefined : containerPrefix} showTimestamps={timestamps} />
    {:else}
      <div class="flex items-center justify-center h-full text-sm text-muted">Loading…</div>
    {/if}
  </div>
</div>
