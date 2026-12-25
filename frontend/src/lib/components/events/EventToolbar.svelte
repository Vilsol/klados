<script lang="ts">
  import {ALL_EVENTS, type EventsFilter, narrows} from "$lib/event/event-stream.svelte";
  import {rangeWords} from "$lib/event/event-timeline";
  import type {EventsAnswer, EventsChoice} from "../../../gen/klados/v1/eventspage_pb";
  import {Columns3, X} from "lucide-svelte";
  import {Combobox} from "@klados/ui";

  let {
    filter,
    answer,
    onchange,
    above,
    onJumpToLatest,
    columnMenuOpen,
    onColumnMenuToggle,
    now,
  }: {
    filter: EventsFilter;
    answer: EventsAnswer | undefined;
    onchange: (filter: EventsFilter) => void;
    /** How many newer events are above what the list shows; 0 while it follows what comes. */
    above: number;
    onJumpToLatest: () => void;
    columnMenuOpen: boolean;
    onColumnMenuToggle: () => void;
    now: number;
  } = $props();

  const change = (part: Partial<EventsFilter>) => onchange({...filter, ...part});

  /** Also what was chosen and no event has any more. */
  function options(known: EventsChoice[], chosen: string[]) {
    const gone = chosen.filter((v) => !known.some((k) => k.value === v)).map((value) => ({value, count: 0}));
    return [...known, ...gone].map(({value, count}) => ({value, label: value, hint: count.toLocaleString()}));
  }
  /** Opens the list of the kinds or the reasons to choose from. */
  export function pick(what: "kinds" | "reasons") {
    bar?.querySelector<HTMLInputElement>(`[data-pick=${what}] input`)?.focus();
    bar?.querySelector<HTMLInputElement>(`[data-pick=${what}] input`)?.click();
  }
  let bar = $state<HTMLElement>();
  const kinds = $derived(options(answer?.kinds ?? [], filter.kinds));
  const reasons = $derived(options(answer?.reasons ?? [], filter.reasons));

  const events = (n: number) => `${n.toLocaleString()} event${n === 1 ? "" : "s"}`;
  const counted = $derived.by(() => {
    if (!answer) return "";
    const {total, all, warnings} = answer;
    const some = total !== all || narrows(filter);
    return `${some ? `${total.toLocaleString()} of ` : ""}${events(all)} · ${warnings.toLocaleString()} warning${warnings === 1 ? "" : "s"}`;
  });
</script>

<div class="flex flex-wrap items-center gap-2 px-3 py-2 border-b border-border shrink-0" role="toolbar" aria-label="Filter the events" bind:this={bar}>
  <button
    type="button"
    aria-pressed={!filter.hideWarnings}
    onclick={() => change({hideWarnings: !filter.hideWarnings})}
    class="px-2 py-0.5 rounded-full text-xs border transition-colors {filter.hideWarnings
      ? 'text-muted border-border'
      : 'bg-destructive/15 text-destructive border-destructive/30'}"
  >
    Warning
  </button>

  <button
    type="button"
    aria-pressed={!filter.hideNormal}
    onclick={() => change({hideNormal: !filter.hideNormal})}
    class="px-2 py-0.5 rounded-full text-xs border transition-colors {filter.hideNormal
      ? 'text-muted border-border'
      : 'bg-accent/15 text-accent border-accent/30'}"
  >
    Normal
  </button>

  {#if kinds.length > 0}
    <div data-pick="kinds"><Combobox type="multiple" options={kinds} value={filter.kinds} placeholder="All kinds" onValueChange={(v) => change({kinds: v})} size="xs" /></div>
  {/if}

  {#if reasons.length > 0}
    <div data-pick="reasons"><Combobox type="multiple" options={reasons} value={filter.reasons} placeholder="All reasons" onValueChange={(v) => change({reasons: v})} size="xs" /></div>
  {/if}

  <input
    type="text"
    value={filter.text}
    oninput={(e) => change({text: e.currentTarget.value})}
    onkeydown={(e) => { if (e.key === "Escape" && filter.text) { e.preventDefault(); change({text: ""}); } }}
    placeholder="Search message, reason, object…"
    aria-label="Search message, reason, object"
    class="h-6 px-2 text-xs rounded border border-border bg-surface focus:outline-none focus:ring-1 focus:ring-accent"
  />

  {#if filter.to > filter.from}
    <button
      type="button"
      data-testid="time-window-chip"
      onclick={() => change({from: ALL_EVENTS.from, to: ALL_EVENTS.to})}
      title="Show the events of all times"
      class="flex items-center gap-1 px-2 py-0.5 rounded-full text-xs border border-border bg-surface hover:bg-surface-hover transition-colors"
    >
      {rangeWords(filter, now)}
      <X size={10} />
    </button>
  {/if}

  <button
    type="button"
    data-testid="grouped-toggle"
    aria-pressed={filter.grouped}
    title="One row for the events of a reason about an object"
    onclick={() => change({grouped: !filter.grouped})}
    class="px-2 py-0.5 rounded-full text-xs border transition-colors {filter.grouped
      ? 'bg-accent/15 text-accent border-accent/30'
      : 'border-border text-muted'}"
  >
    Group
  </button>

  {#if above > 0}
    <span class="text-xs text-muted" data-testid="paused">Paused, {above.toLocaleString()} above</span>
    <button
      type="button"
      data-testid="jump-to-latest"
      onclick={onJumpToLatest}
      class="px-2 py-0.5 rounded text-xs border border-border hover:bg-surface-hover transition-colors"
    >
      Jump to latest
    </button>
  {/if}

  <div class="flex-1"></div>

  <span class="text-xs text-muted tabular-nums" data-testid="events-count">{counted}</span>

  <button
    type="button"
    onclick={onColumnMenuToggle}
    class="p-1 rounded hover:bg-surface-hover transition-colors {columnMenuOpen ? 'bg-surface-hover' : ''}"
    title="Manage columns"
    aria-label="Manage columns"
    data-testid="column-menu-button"
  >
    <Columns3 size={14} />
  </button>
</div>
