<script lang="ts" module>
  function badgeClass(value: string): string {
    const v = value.toLowerCase();
    if (["running", "active", "bound", "available", "true"].includes(v)) {
      return "bg-accent/20 text-accent border-accent/30";
    }
    if (["error", "crashloopbackoff", "failed", "oomkilled"].includes(v)) {
      return "bg-destructive/20 text-destructive border-destructive/30";
    }
    if (["pending", "terminating"].includes(v)) {
      return "bg-muted/20 text-muted border-muted/30";
    }
    return "bg-muted/10 text-fg border-border";
  }

  const HEALTH_DOT = {healthy: "bg-emerald-500", unhealthy: "bg-destructive", progressing: "bg-amber-500"} as const;
</script>

<script lang="ts">
  import type {Cell, Row} from "../../../gen/klados/v1/realtime_pb";
  import {CellState} from "../../../gen/klados/v1/realtime_pb";
  import {formatAge} from "$lib/utils/age";
  import {cellState, cellStateLabel, cellText, cellTimeMs, containersCell, controllerCell, healthCell, type ControllerCell} from "../cells";
  import type {ViewColumn} from "../view-columns.svelte";
  import CellContainers from "./CellContainers.svelte";
  import PluginCell, {type PluginCellStore} from "$lib/plugins/PluginCell.svelte";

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
     * How a pending cell reads while a metadata-first load leaves details
     * missing: a shimmer while they load, a quiet "not loaded" otherwise.
     * Undefined keeps the generic pending marker (a plugin enricher, a backfill).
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
  const text = $derived(column.renderType === "age" ? ageText(cell) : cellText(cell));

  function ageText(c: Cell | undefined): string {
    const ms = cellTimeMs(c);
    return ms === undefined ? cellText(c) : formatAge(new Date(ms).toISOString(), now);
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
  <span class="px-1.5 py-0.5 text-xs rounded border {badgeClass(text)}" title={text}>{text}</span>
{:else}
  <span class={column.renderType === "age" ? "text-muted" : ""} title={text}>{text}</span>
{/if}
