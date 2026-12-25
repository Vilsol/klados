<script lang="ts">
  import {X} from "lucide-svelte";
  import {APP} from "$lib/plugins/template-entry";
  import {operationsStore, type Operation} from "$lib/stores/operations.svelte";

  let {op, ondismiss}: {op: Operation; ondismiss?: () => void} = $props();

  const running = $derived(op.status === "running");
  const step = $derived(op.steps > 0 || op.fraction !== undefined ? `step ${op.steps}` : "in progress");
  const percent = $derived(op.fraction === undefined ? undefined : Math.round(op.fraction * 100));
  const edge = $derived(
    {running: "border-muted/60", ok: "border-accent", sent: "border-muted/60", error: "border-destructive"}[op.status as string] ?? "border-warning",
  );
</script>

<article aria-label={op.label} class="flex flex-col gap-1 px-3 py-2 rounded border bg-surface text-fg text-sm {edge}">
  <div class="flex items-start gap-2">
    <div class="flex-1 min-w-0">
      <p class="font-medium break-words">{op.label}</p>
      <p class="text-xs text-muted break-words">{op.title} · {op.cluster}{op.target ? ` · ${op.target.name}` : ""}</p>
    </div>
    {#if running && !op.whole}
      <button
        onclick={() => operationsStore.cancel(op)}
        disabled={op.cancelling}
        aria-label="Cancel {op.label}"
        class="shrink-0 text-xs underline opacity-75 hover:opacity-100 disabled:no-underline disabled:opacity-60 transition-opacity"
      >{op.cancelling ? "Stopping…" : "Cancel"}</button>
    {:else if !running && ondismiss}
      <button onclick={ondismiss} aria-label="Dismiss {op.label}" class="shrink-0 opacity-60 hover:opacity-100 transition-opacity">
        <X size={14} />
      </button>
    {/if}
  </div>
  {#if running}
    <div
      role="progressbar"
      aria-label="{op.label}: progress"
      aria-valuemin="0"
      aria-valuemax="100"
      aria-valuenow={percent}
      aria-valuetext={percent === undefined ? step : `${percent}%, ${step}`}
      class="h-1 rounded bg-surface-hover overflow-hidden"
    >
      <div class="h-full bg-accent {percent === undefined ? 'w-1/3 motion-safe:animate-pulse' : 'transition-[width]'}" style:width={percent === undefined ? undefined : `${percent}%`}></div>
    </div>
    {#if op.did}
      <p class="break-words">{op.did}.</p>
    {/if}
    {#if op.waits}
      <p class="text-warning break-words">Waiting: {op.waits}</p>
    {:else if op.message}
      <p class="break-words">{#if op.plugin !== APP}<span class="text-muted">The plugin says:</span>{/if} {op.message}</p>
    {/if}
  {:else}
    <p class="break-words">{op.result}</p>
  {/if}
</article>
