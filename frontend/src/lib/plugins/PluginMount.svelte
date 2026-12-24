<script lang="ts">
  import type {Component} from "svelte";
  import {getLogger} from "$lib/logger";
  import {streamingStore} from "$lib/stores/streaming.svelte.js";
  import {loadPluginComponent} from "./loader.js";

  const log = getLogger("plugins");

  let {pluginName, component, componentProps, failed = "!"}: {
    pluginName: string;
    component: string;
    componentProps: Record<string, unknown>;
    /** Stands in the place of a component that failed. */
    failed?: string;
  } = $props();

  const base = $derived(streamingStore.config ? streamingStore.pluginsBaseUrl() : null);
  // Resolved into state rather than through {#await}: the boundary only catches errors from synchronous mounts.
  let loaded = $state.raw<Component<Record<string, unknown>> | "failed" | null>(null);

  $effect(() => {
    if (!base) {
      return;
    }
    let live = true;
    loadPluginComponent(pluginName, component, base).then(
      (c) => {
        if (live) {
          loaded = (c as Component<Record<string, unknown>> | null) ?? "failed";
        }
      },
      (e: unknown) => {
        report(e);
        if (live) {
          loaded = "failed";
        }
      },
    );
    return () => {
      live = false;
    };
  });

  function report(error: unknown) {
    log.warn("Plugin component failed", {plugin: pluginName, component, error: String(error)});
  }
</script>

{#snippet broken()}
  <span class="text-xs text-muted" title={`Plugin "${pluginName}" failed`} data-plugin-failed={pluginName}>{failed}</span>
{/snippet}

{#if loaded === "failed"}
  {@render broken()}
{:else if loaded}
  {@const Cmp = loaded}
  <svelte:boundary failed={broken} onerror={report}>
    <Cmp {...componentProps} />
  </svelte:boundary>
{/if}
