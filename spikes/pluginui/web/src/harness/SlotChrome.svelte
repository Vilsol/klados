<script lang="ts">
  import {X} from "lucide-svelte";
  import {runAction} from "../render/actions.svelte";
  import type {View as V} from "../render/model";
  import View from "../render/View.svelte";

  // Mock app chrome around each slot, so a view is seen where it lives.
  let {view, now}: {view: V; now: number} = $props();
  const tab = "px-4 py-2 text-xs font-medium whitespace-nowrap border-b-2";
</script>

{#if view.slot === "detailTab"}
  <div class="rounded border border-border bg-bg overflow-hidden">
    <div class="flex items-center border-b border-border bg-surface overflow-x-auto">
      {#each ["Overview", "YAML", "Events", "Related"] as t (t)}
        <span class="{tab} border-transparent text-muted">{t}</span>
      {/each}
      <span class="{tab} border-accent text-accent">{view.label}</span>
    </div>
    <div class="p-4"><View {view} {now} /></div>
  </div>
{:else if view.slot === "overviewField"}
  <div class="rounded border border-border bg-bg p-4 max-w-xl">
    <h3 class="text-xs font-semibold text-muted uppercase tracking-wide mb-2">Overview</h3>
    <dl class="grid grid-cols-[minmax(6rem,max-content)_1fr] gap-x-4 gap-y-2 text-xs">
      <dt class="text-muted">Kind</dt><dd>Node</dd>
      <dt class="text-muted">Name</dt><dd>worker-b</dd>
      <dt class="text-muted">{view.label}</dt><dd><View {view} {now} /></dd>
    </dl>
  </div>
{:else if view.slot === "listColumn"}
  <div class="rounded border border-border bg-bg max-w-xl text-sm">
    <div class="grid grid-cols-[1fr_10rem] text-xs font-semibold uppercase tracking-wider text-muted border-b border-border">
      <span class="px-3 py-1.5">Name</span><span class="px-3 py-1.5">{view.label}</span>
    </div>
    <div class="grid grid-cols-[1fr_10rem] items-center border-b border-border/40">
      <span class="px-3 py-1.5">worker-b</span><span class="px-3 py-1.5"><View {view} {now} /></span>
    </div>
  </div>
{:else if view.slot === "contextMenu"}
  <div class="w-56 rounded border border-border bg-surface shadow-xl py-1 text-sm">
    {#each ["Open", "Edit YAML", "Copy name"] as item (item)}
      <div class="px-3 py-1.5 text-fg">{item}</div>
    {/each}
    <div class="my-1 border-t border-surface-hover"></div>
    {#if view.action && !view.error}
      {@const a = view.action}
      <button
        type="button"
        class="w-full text-left px-3 py-1.5 bg-surface-hover disabled:opacity-50"
        disabled={a.disabled}
        title={a.disabled ? a.disabledReason : undefined}
        onclick={() => runAction(a)}
      >{a.label}</button>
    {:else}
      <div class="px-3 py-1.5"><View {view} {now} /></div>
    {/if}
  </div>
{:else if view.slot === "headerWidget"}
  <header class="flex items-center h-12 px-4 gap-4 rounded border border-border bg-surface">
    <span class="font-semibold text-sm tracking-wide">Klados</span>
    <span class="text-sm font-medium">prod-eu-1</span>
    <span class="ml-auto text-sm"><View {view} {now} /></span>
  </header>
{:else if view.slot === "statusBar"}
  <div class="rounded border border-border bg-bg overflow-hidden">
    <div class="h-24 flex items-center justify-center text-xs text-muted">app content</div>
    <div class="border-t border-border bg-surface flex items-center gap-2 px-3 py-1 text-xs">
      <View {view} {now} />
    </div>
  </div>
{:else if view.slot === "commandOverlay"}
  <div class="relative rounded border border-border bg-bg p-10 overflow-hidden">
    <div class="absolute inset-0 bg-black/50"></div>
    <div class="relative mx-auto max-w-3xl rounded-lg border border-border bg-surface shadow-xl">
      <div class="flex items-center justify-between px-4 py-3 border-b border-border">
        <h2 class="text-base font-semibold">{view.label}</h2>
        <button type="button" class="p-1 rounded text-muted hover:text-fg hover:bg-surface-hover" aria-label="Close"><X size={16} /></button>
      </div>
      <div class="p-4"><View {view} {now} /></div>
    </div>
  </div>
{/if}
