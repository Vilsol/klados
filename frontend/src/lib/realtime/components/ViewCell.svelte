<script lang="ts" module>
  import type {Tone, ValueTime} from "$lib/plugins/ui/model";

  // The list's badge heuristic, unchanged: a running state draws in the
  // accent, which is the info tone's colour. toneOf (PLUGIN_UI.md 5.3) is
  // what replaces it.
  function badgeTone(value: string): Tone | undefined {
    const v = value.toLowerCase();
    if (["running", "active", "bound", "available", "true"].includes(v)) {
      return "info";
    }
    if (["error", "crashloopbackoff", "failed", "oomkilled"].includes(v)) {
      return "error";
    }
    if (["pending", "terminating"].includes(v)) {
      return "neutral";
    }
    return undefined;
  }

  const HEALTH_DOT = {healthy: "bg-emerald-500", unhealthy: "bg-destructive", progressing: "bg-amber-500"} as const;
</script>

<script lang="ts">
  import type {Cell, Row} from "../../../gen/klados/v1/realtime_pb";
  import {CellState} from "../../../gen/klados/v1/realtime_pb";
  import {cellState, cellStateLabel, cellText, cellTimeMs, containersCell, controllerCell, healthCell, type ControllerCell} from "../cells";
  import type {ViewColumn} from "../view-columns.svelte";
  import CellContainers from "./CellContainers.svelte";
  import PluginCell, {type PluginCellStore} from "$lib/plugins/PluginCell.svelte";
  import BadgeValue from "$lib/plugins/ui/values/BadgeValue.svelte";
  import TimeValue from "$lib/plugins/ui/values/TimeValue.svelte";

  let {
    cell,
    column,
    now,
    health,
    onnamespace,
    onowner,
    ownerResolvable,
    onlogs,
    pluginHost,
    details,
  }: {
    cell: Cell | undefined;
    column: ViewColumn;
    now: number;
    /**
     * Set only for a metadata-only row (Row.fidelity) while details are
     * missing: its pending cells shimmer while they load and read "not
     * loaded" otherwise. Undefined keeps the neutral pending marker.
     */
    details?: "loading" | "not-loaded";
    /** The Name column's `Name:health` input. */
    health?: Cell;
    onnamespace?: (namespace: string) => void;
    onowner?: (ref: ControllerCell) => void;
    /** Whether the owner's kind maps to a GVR the list can open; owners that do not render as text. */
    ownerResolvable?: (ref: ControllerCell) => boolean;
    onlogs?: (container: string) => void;
    /** What a plugin column's component needs besides the cell. */
    pluginHost?: {row: Row; store: PluginCellStore; gvr: string; context: string};
  } = $props();

  const cs = $derived(cellState(cell));
  const text = $derived(cellText(cell));
  // Only an age column reads it, and only when the cell changes: the clock
  // ticks into TimeValue through now.
  const age = $derived(column.renderType === "age" ? timeValue(cell) : undefined);

  function timeValue(c: Cell | undefined): ValueTime | undefined {
    const ms = cellTimeMs(c);
    return ms === undefined ? undefined : {t: "time", at: new Date(ms).toISOString()};
  }
</script>

{#if cs === CellState.PENDING && details === "loading"}
  <span
    class="inline-block align-middle h-3 w-16 max-w-full rounded bg-surface-hover animate-pulse"
    title="Loading details…"
    aria-label="Loading details…"
    data-cell-state="pending"
  ></span>
{:else if cs === CellState.PENDING && details === "not-loaded"}
  <span class="text-xs text-muted" title="Details not loaded" aria-label="Details not loaded" data-cell-state="not-loaded">–</span>
{:else if cs !== undefined && cs !== CellState.UNSPECIFIED}
  <span
    class="text-xs {cs === CellState.ERROR ? 'text-destructive' : 'text-muted'} {cs === CellState.PENDING ? 'animate-pulse' : ''}"
    title={cellStateLabel(cs)}
    aria-label={cellStateLabel(cs)}
    data-cell-state={CellState[cs].toLowerCase()}
  >{cs === CellState.ERROR ? "!" : cs === CellState.PENDING ? "…" : "—"}</span>
{:else if column.renderType === "plugin"}
  {#if column.plugin && pluginHost}
    <PluginCell entry={column.plugin} {cell} {...pluginHost} />
  {/if}
{:else if column.renderType === "controlledBy"}
  {@const ref = controllerCell(cell)}
  {#if ref}
    {#if onowner && (ownerResolvable?.(ref) ?? true)}
      <button
        type="button"
        class="text-accent hover:underline cursor-pointer"
        title="{ref.kind}/{ref.name}"
        onclick={(e) => { e.stopPropagation(); onowner?.(ref) }}
      >{ref.kind}</button>
    {:else}
      <span title="{ref.kind}/{ref.name}">{ref.kind}</span>
    {/if}
  {/if}
{:else if column.renderType === "containers"}
  {@const value = containersCell(cell)}
  {#if value}
    <CellContainers {value} onopen={onlogs} />
  {/if}
{:else if column.id === "Name"}
  {@const h = healthCell(health)}
  <span class="flex items-center gap-1.5 truncate" title={text}>
    {#if h}
      <span class="inline-block w-2.5 h-2.5 rounded-full shrink-0 {HEALTH_DOT[h.level]}" title={h.reason} aria-label={h.reason}></span>
    {/if}{text}
  </span>
{:else if column.id === "Namespace" && onnamespace && text}
  <button
    type="button"
    class="hover:text-accent cursor-pointer truncate text-left"
    onclick={(e) => { e.stopPropagation(); onnamespace?.(text) }}
  >{text}</button>
{:else if column.renderType === "badge" && text}
  {@const badge = {t: "badge", text, tone: badgeTone(text), tooltip: text} as const}
  <BadgeValue value={badge} />
{:else if age}
  <TimeValue value={age} {now} table />
{:else}
  <span class={column.renderType === "age" ? "text-muted" : ""} title={text}>{text}</span>
{/if}
