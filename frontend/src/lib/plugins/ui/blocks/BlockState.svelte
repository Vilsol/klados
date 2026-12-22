<script lang="ts">
  import {Icon} from "../values";
  import {getPanel} from "./context";

  // What a block draws instead of itself (PLUGIN_UI.md 4.2). The model says
  // no more than the type, the state and the error.
  let {type, state, error}: {type: string; state: "pending" | "error" | "unavailable"; error?: string} = $props();

  const panel = getPanel();
  const id = $props.id();
  const bar = "h-3 rounded bg-surface-hover motion-safe:animate-pulse";
  const CODE = new Set(["code", "diff", "yaml", "logs", "terminal"]);
</script>

{#if state === "pending"}
  <div class="skeleton w-full" role="img" aria-label="Loading" aria-busy="true" data-block-state="pending">
    {#if type === "text"}
      <div class="{bar} w-2/3"></div>
    {:else if type === "fields"}
      <div class="grid grid-cols-[repeat(auto-fill,minmax(min(100%,10rem),1fr))] gap-x-6 gap-y-3">
        {#each [0, 1, 2] as i (i)}
          <div class="flex flex-col gap-1.5"><div class="{bar} w-16"></div><div class="{bar} w-28"></div></div>
        {/each}
      </div>
    {:else if type === "stats"}
      <div class="grid grid-cols-[repeat(auto-fill,minmax(min(100%,7rem),1fr))] gap-3">
        {#each [0, 1, 2] as i (i)}
          <div class="flex flex-col items-center gap-2 border border-border rounded-lg p-3">
            <div class="{bar} h-6 w-10"></div>
            <div class="{bar} w-16"></div>
          </div>
        {/each}
      </div>
    {:else}
      <div class="flex flex-col gap-2 {CODE.has(type) ? 'border border-border rounded p-3' : ''}">
        <div class="{bar} w-1/3"></div>
        <div class="{bar} w-full"></div>
        <div class="{bar} w-5/6"></div>
      </div>
    {/if}
  </div>
{:else if state === "error"}
  <div
    role="note"
    aria-labelledby="{id}-title"
    aria-describedby="{id}-error"
    class="flex gap-2 rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm min-w-0"
    data-block-state="error"
  >
    <Icon name="circle-x" size="m" class="text-destructive mt-0.5" />
    <div class="min-w-0">
      <p id="{id}-title" class="font-medium text-destructive">This part could not be shown</p>
      <p id="{id}-error" class="text-xs font-mono break-words">{error || "No reason was given"}</p>
      {#if panel.plugin}<p class="text-xs text-muted mt-0.5">Plugin {panel.plugin}</p>{/if}
    </div>
  </div>
{:else}
  <p class="text-xs text-muted break-words" data-block-state="unavailable">Not available{error ? `: ${error}` : ""}</p>
{/if}

<style>
  /* A fast load shows nothing at all rather than a flash. */
  .skeleton {
    animation: appear 0s 150ms both;
  }
  @keyframes appear {
    from {
      visibility: hidden;
    }
    to {
      visibility: visible;
    }
  }
</style>
