<script lang="ts">
  import {Eye, EyeOff} from "lucide-svelte";
  import type {DraftAnswer, ManifestDraft} from "$lib/manifest/draft.svelte";
  import DiffText from "./DiffText.svelte";
  import FieldConflicts from "./FieldConflicts.svelte";

  // The objects of a manifest with what would become of them, or did.
  let {draft, list = $bindable()}: {draft: ManifestDraft; list?: HTMLElement} = $props();

  const page = $derived(draft.page);
  const asking = $derived(page.stage === "asking" && !draft.lost);
  const asked = $derived(draft.items.filter((i) => i.asked));
  const at = $derived(draft.items.findIndex((i) => i.id === draft.at));
  const item = $derived(draft.items[at]);
  const shown = $derived(draft.shown?.id === draft.at ? draft.shown : undefined);
  const id = $props.id();

  // Two of them mixed with the ink, to be read as small text in both themes.
  const TONES = {
    ok: "text-success",
    info: "text-[color-mix(in_srgb,var(--color-accent)_70%,var(--color-fg))]",
    warn: "text-warning",
    bad: "text-[color-mix(in_srgb,var(--color-destructive)_70%,var(--color-fg))]",
  };
  const toneOf = (tone?: keyof typeof TONES) => (tone ? TONES[tone] : "text-muted");

  function onkeydown(e: KeyboardEvent) {
    const last = draft.items.length - 1;
    const to = {ArrowUp: at - 1, ArrowDown: at + 1, PageUp: at - 8, PageDown: at + 8, Home: 0, End: last}[e.key];
    if (to !== undefined && !e.ctrlKey && !e.metaKey && !e.altKey) {
      e.preventDefault();
      draft.show(draft.items[Math.min(Math.max(to, 0), last)].id);
    }
  }

  $effect(() => {
    document.getElementById(`${id}-${draft.at}`)?.scrollIntoView?.({block: "nearest"});
  });
</script>

{#snippet answers(all: DraftAnswer[], of: string, ids: number[])}
  <div role="group" aria-label={of} class="flex flex-wrap gap-2">
    {#each all as a (a.choice)}
      <button
        type="button"
        aria-pressed={!!a.chosen}
        disabled={!!a.off || !asking}
        title={a.off || a.then}
        onclick={() => draft.choose(a.choice, ids)}
        class="text-xs px-2.5 py-1 rounded border transition-colors disabled:opacity-50 {a.chosen ? 'border-accent bg-accent text-accent-fg' : 'border-border hover:bg-surface-hover'}"
        >{a.label}</button
      >
    {/each}
  </div>
{/snippet}

<div class="flex-1 min-h-0 flex flex-col gap-2 px-4 py-3">
  <div class="shrink-0 flex flex-col gap-1 text-xs">
    <p role="status" class="text-sm font-semibold break-words">{page.title}</p>
    {#if page.summary}<p class="text-muted">{page.summary}</p>{/if}
    {#if draft.lost}
      <p role="alert" class="text-destructive">
        The connection to klados broke, so it is not known what became of the rest. What was on its way may have taken effect. Go back to the text and check it again to see what is left.
      </p>
    {:else if page.why || page.off}
      <p class="text-muted">{page.why || `${page.off?.[0].toUpperCase()}${page.off?.slice(1)}.`}</p>
    {/if}
    {#each [page.others, page.untried, page.filled] as note}
      {#if note}<p class="text-warning">{note}</p>{/if}
    {/each}
    {#if draft.all.length > 0}
      <div class="flex flex-wrap items-center gap-2">
        <span class="text-muted">All {asked.length} objects:</span>
        {@render answers(draft.all, `All ${asked.length} objects`, asked.map((i) => i.id))}
      </div>
    {/if}
  </div>

  {#if draft.items.length > 0}
    <div
      bind:this={list}
      role="listbox"
      tabindex="0"
      aria-label="Objects"
      aria-activedescendant="{id}-{draft.at}"
      {onkeydown}
      class="shrink-0 max-h-[35%] overflow-y-auto rounded border border-border bg-bg text-xs focus-visible:outline-2 focus-visible:outline-accent"
    >
      {#each draft.items as i (i.id)}
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <div
          id="{id}-{i.id}"
          role="option"
          tabindex="-1"
          aria-selected={i.id === draft.at}
          onclick={() => draft.show(i.id)}
          style="content-visibility: auto; contain-intrinsic-height: auto 1.75rem;"
          class="flex items-baseline gap-2 px-2.5 py-1.5 cursor-default {i.id === draft.at ? 'bg-surface-hover' : ''}"
        >
          <span aria-hidden="true" class="font-mono w-3 shrink-0 {toneOf(i.tone)}">{i.sign}</span>
          <span class="max-w-[45%] break-words">{i.title}</span>
          <span class="flex-1 min-w-0 break-words {toneOf(i.tone)}">{i.says}</span>
        </div>
      {/each}
    </div>

    {#if item}
      <div class="flex-1 min-h-0 flex flex-col gap-2 rounded border border-border bg-bg text-xs overflow-y-auto">
        {#if item.asked && item.answers}
          <div class="shrink-0 px-3 pt-2 flex flex-col gap-2">
            {@render answers(item.answers, item.title, [item.id])}
            <p class="text-muted">{item.answers.find((a) => a.chosen)?.then}</p>
            {#if shown?.fields}<FieldConflicts conflicts={shown.fields} label="Fields of {item.title} that others manage" />{/if}
          </div>
        {/if}
        {#if shown?.values}
          {@const {shown: reveals, says} = shown.values}
          {@const label = reveals ? "Hide values" : "Reveal values"}
          <div class="shrink-0 px-3 py-2 flex flex-wrap items-center gap-2 border-b border-border">
            <p role="status" class="text-muted">{says}</p>
            <button
              type="button"
              aria-label="{label} of {item.title}"
              disabled={draft.lost}
              onclick={() => draft.reveal(item.id, !reveals)}
              class="ms-auto inline-flex items-center gap-1.5 px-2.5 py-1 rounded border border-border transition-colors hover:bg-surface-hover disabled:opacity-50"
              >{#if reveals}<EyeOff size={12} aria-hidden="true" />{:else}<Eye size={12} aria-hidden="true" />{/if}{label}</button
            >
          </div>
        {/if}
        {#if shown?.says}<p class="shrink-0 px-3 py-2 text-muted break-words">{shown.says}</p>{/if}
        {#if shown?.diff}
          {#key shown.diff}
            <div class="flex-1 min-h-32 {item.asked ? 'border-t border-border' : ''}">
              <DiffText text={shown.diff} label="{shown.says ? 'What would be sent of' : 'Changes of'} {item.title}" />
            </div>
          {/key}
        {/if}
      </div>
    {/if}
  {/if}
</div>
