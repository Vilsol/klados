<script lang="ts">
  import {ArrowDown, ArrowUp, ArrowUpDown, ChevronRight} from "lucide-svelte";
  import ActionBar from "../actions/ActionBar.svelte";
  import {keepFocusNear} from "../actions/focus.svelte";
  import {whyOff} from "../actions/state";
  import Blocks from "../blocks/Blocks.svelte";
  import BlockState from "../blocks/BlockState.svelte";
  import BlockValue from "../blocks/BlockValue.svelte";
  import {getPanel, getPlacement, setPlacement} from "../blocks/context";
  import Empty from "../blocks/Empty.svelte";
  import {uniqueKeys} from "../blocks/share";
  import ShowMore from "../blocks/ShowMore.svelte";
  import type {Action, BlockTable, TableColumn, TableRow} from "../model";
  import BulkBar from "./BulkBar.svelte";
  import CheckBox from "./CheckBox.svelte";
  import ColumnsMenu from "./ColumnsMenu.svelte";
  import {cellAfter} from "./grid";
  import {columnWidth} from "./column-width";
  import {missingRows, rowIdentity, searched, sortable, sorted, tableSort, valueText} from "./rows";
  import SearchBox from "./SearchBox.svelte";
  import {TableState} from "./table-state.svelte";

  // A table whose rows are in the model. The host sends 200 at most, so every
  // row is in the document: find-in-page and a screen reader see them all.
  let {block, name}: {block: BlockTable; name?: string} = $props();
  const id = $props.id();
  const panel = getPanel();
  const placement = getPlacement();
  setPlacement({
    get level() {
      return placement.level;
    },
    get raised() {
      return !placement.raised;
    },
    top: false,
  });
  const k = $derived(block.k);
  const user = $derived(panel.kept(k, () => new TableState()));
  const ground = $derived(placement.raised ? "bg-surface" : "bg-bg");

  const rows = $derived(block.rows ?? []);
  const label = $derived(block.title || name || "Table");
  const allColumns = $derived((block.columns ?? []).map((column, index) => ({column, index})));
  const isShown = (c: TableColumn) => user.columns.get(c.id) ?? !c.hidden;
  const columns = $derived(allColumns.filter(({column}) => isShown(column)));

  const sort = $derived(tableSort(block, panel.memory.sort(k)));
  const shown = $derived.by(() => {
    const at = allColumns.find(({column}) => column.id === sort?.column);
    const found = searched(rows, user.search);
    return at ? sorted(found, at.index, sort?.desc === true) : found;
  });
  const keys = $derived(uniqueKeys(shown, (r) => r.k));

  const identity = $derived(rowIdentity(rows));
  const selects = $derived(block.select === "single" || block.select === "multi");
  const isSelected = (row: TableRow) => user.selected.get(row.k) === identity(row);
  const selected = $derived(selects ? shown.filter(isSelected) : []);
  const bulk = $derived(block.bulkActions ?? []);

  const hasActions = $derived(rows.some((r) => r.actions?.some((a) => panel.runner.can(a))));
  const canOpen = (row: TableRow) => row.expandable === true && (panel.on.onexpandrows !== undefined || row.expanded !== undefined);
  const hasOpen = $derived(rows.some(canOpen));
  const isOpen = (row: TableRow) => canOpen(row) && (user.open.get(row.k) ?? row.expanded !== undefined);
  const span = $derived(columns.length + Number(block.select === "multi") + Number(hasOpen) + Number(hasActions));
  const missing = $derived(missingRows(block));

  // The host evaluates only the open rows: tell it which when one lacks its
  // blocks, also after the panel was opened again with rows left open.
  const wanted = $derived.by(() => {
    const open = rows.filter(isOpen);
    return open.some((r) => !r.expanded) ? JSON.stringify(open.map((r) => r.k)) : "";
  });
  $effect(() => {
    if (wanted) {
      panel.on.onexpandrows?.(k, JSON.parse(wanted));
    }
  });

  function toggleOpen(row: TableRow) {
    const open = !isOpen(row);
    user.open.set(row.k, open);
    if (!open) {
      panel.on.onexpandrows?.(k, rows.filter(isOpen).map((r) => r.k));
    }
  }

  function toggleSelected(row: TableRow) {
    if (isSelected(row)) {
      user.selected.delete(row.k);
      return;
    }
    if (block.select === "single") {
      user.selected.clear();
    }
    user.selected.set(row.k, identity(row));
  }

  function selectAll() {
    if (selected.length === shown.length) {
      user.selected.clear();
    } else {
      for (const row of shown) {
        user.selected.set(row.k, identity(row));
      }
    }
  }

  function sortBy(column: string) {
    panel.memory.setSort(k, sort?.column === column && !sort.desc ? `-${column}` : column);
  }

  const click = (row: TableRow): Action | undefined => {
    const action = row.onClick as Action | undefined;
    return action && panel.runner.can(action) && !whyOff(action) ? action : undefined;
  };

  // One cell is the grid's tab stop; the arrows move it.
  let body = $state<HTMLElement>();
  let at = $state.raw({row: "", col: 0});
  const stop = $derived(keys.includes(at.row) ? at : {row: keys[0], col: at.col});
  keepFocusNear(
    () => body,
    () => shown,
    "[role=gridcell]",
  );

  const rowOf = (target: Element) => shown[keys.indexOf(target.closest<HTMLElement>("[data-row]")?.dataset.row ?? "")] as TableRow | undefined;

  function onfocusin(e: FocusEvent) {
    const cell = e.target as HTMLElement;
    const tr = cell.parentElement;
    if (tr?.dataset.row !== undefined && cell.getAttribute("role") === "gridcell") {
      at = {row: tr.dataset.row, col: [...tr.children].indexOf(cell)};
    }
  }

  function onkeydown(e: KeyboardEvent) {
    const cell = e.target as HTMLElement;
    const row = rowOf(cell);
    if (!body || !row || cell.getAttribute("role") !== "gridcell") {
      return;
    }
    const next = cellAfter(body, cell, e.key, e.ctrlKey || e.metaKey);
    const action = click(row);
    if (next) {
      next.focus();
    } else if (e.key === "Enter" && action) {
      panel.runner.run(action);
    } else if (e.key === " " && selects) {
      toggleSelected(row);
    } else if ((e.key === "Enter" || e.key === " ") && canOpen(row)) {
      toggleOpen(row);
    } else {
      return;
    }
    e.preventDefault();
  }

  function onclick(e: MouseEvent) {
    const target = e.target as Element;
    const row = rowOf(target);
    if (!row || target.closest("button, a") || window.getSelection()?.type === "Range") {
      return;
    }
    const action = click(row);
    if (action) {
      panel.runner.run(action);
    } else if (selects) {
      toggleSelected(row);
    }
  }

  const rowName = (row: TableRow, i: number) => (columns[0] && row.cells[columns[0].index] && valueText(row.cells[columns[0].index])) || `row ${i + 1}`;
  const alignOf = (c: TableColumn) => (c.align === "end" ? "text-end" : c.align === "center" ? "text-center" : "text-start");
  const HEAD = "px-2 py-1.5 font-semibold border-b border-border whitespace-nowrap";
  const CELL = "px-2 py-1.5 border-b border-border/60 align-top focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent";
</script>

<div class="flex flex-col gap-2 min-w-0 w-full">
  {#if block.title || block.search || allColumns.some(({column}) => column.hidden)}
    <div class="flex items-center gap-2 flex-wrap">
      <p id="{id}-title" dir="auto" class="flex-[1_1_8rem] min-w-0 text-sm font-medium break-words">{block.title}</p>
      {#if block.search && rows.length > 0}
        {#if user.search}<p role="status" class="text-xs text-muted">{shown.length} of {rows.length}</p>{/if}
        <SearchBox bind:value={user.search} name={label} />
      {/if}
      {#if allColumns.some(({column}) => column.hidden)}
        <ColumnsMenu columns={allColumns.map(({column}) => column)} shown={isShown} ontoggle={(c, show) => user.columns.set(c.id, show)} />
      {/if}
    </div>
  {/if}
  {#if bulk.length > 0 && selected.length > 0}
    <BulkBar actions={bulk} count={selected.length} rows={() => selected.map((r) => ({k: r.k}))} onclear={() => user.selected.clear()} />
  {/if}
  {#if rows.length === 0}
    <Empty empty={block.empty ?? "Nothing to show"} />
  {:else}
    <div class="max-h-[36rem] overflow-auto rounded border border-border">
      <table
        role="grid"
        class="w-full text-sm border-separate border-spacing-0"
        aria-label={label}
        aria-multiselectable={block.select === "multi" ? "true" : undefined}
        aria-rowcount={missing > 0 ? (block.total ?? 0) + 1 : undefined}
        {onfocusin}
        {onkeydown}
        {onclick}
      >
        <thead class="sticky top-0 z-10 text-xs text-muted {ground}">
          <tr>
            {#if block.select === "multi"}
              <th scope="col" class="{HEAD} w-8 text-start">
                <CheckBox name="Select all rows" checked={selected.length === 0 ? false : selected.length === shown.length || "mixed"} onclick={selectAll} />
              </th>
            {/if}
            {#if hasOpen}<th scope="col" class="{HEAD} w-8"><span class="sr-only">Details</span></th>{/if}
            {#each columns as { column, index } (column.id)}
              {@const on = sort?.column === column.id}
              {@const can = sortable(rows, index)}
              <th
                scope="col"
                class="{HEAD} {alignOf(column)}"
                style:width={columnWidth(column) && `${columnWidth(column)}px`}
                aria-sort={can ? (on ? (sort?.desc ? "descending" : "ascending") : "none") : undefined}
              >
                {#if can}
                  <button
                    type="button"
                    class="inline-flex items-center gap-1 min-h-6 rounded-sm cursor-pointer hover:text-fg focus-visible:outline-2 focus-visible:outline-accent"
                    onclick={() => sortBy(column.id)}
                    ><span dir="auto">{column.label}</span>{#if !on}<ArrowUpDown size={10} aria-hidden="true" class="opacity-40" />{:else if sort?.desc}<ArrowDown
                        size={10}
                        aria-hidden="true"
                      />{:else}<ArrowUp size={10} aria-hidden="true" />{/if}</button
                  >
                {:else}<span dir="auto">{column.label}</span>{/if}
              </th>
            {/each}
            {#if hasActions}<th scope="col" class="{HEAD} w-px"><span class="sr-only">Actions</span></th>{/if}
          </tr>
        </thead>
        <tbody bind:this={body}>
          {#each shown as row, i (keys[i])}
            {@const key = keys[i]}
            {@const chosen = selects && isSelected(row)}
            {@const open = isOpen(row)}
            {@const lead = Number(block.select === "multi") + Number(hasOpen)}
            {@const stopCol = stop.row === key ? stop.col : -1}
            <tr
              data-row={key}
              aria-selected={selects ? chosen : undefined}
              class={[chosen ? "bg-accent/10" : "hover:bg-surface-hover/50", (click(row) || selects) && "cursor-pointer"]}
            >
              {#if block.select === "multi"}
                <td role="gridcell" tabindex={stopCol === 0 ? 0 : -1} class={CELL}
                  ><CheckBox name="Select {rowName(row, i)}" checked={chosen} onclick={() => toggleSelected(row)} /></td
                >
              {/if}
              {#if hasOpen}
                <td role="gridcell" tabindex={stopCol === lead - 1 ? 0 : -1} class={CELL}>
                  {#if canOpen(row)}
                    <button
                      type="button"
                      class="inline-flex items-center justify-center min-w-6 min-h-6 rounded text-muted hover:text-fg cursor-pointer focus-visible:outline-2 focus-visible:outline-accent"
                      aria-label="Details of {rowName(row, i)}"
                      aria-expanded={open}
                      onclick={() => toggleOpen(row)}
                      ><ChevronRight size={14} aria-hidden="true" class="transition-transform {open ? 'rotate-90' : 'rtl:rotate-180'}" /></button
                    >
                  {/if}
                </td>
              {/if}
              {#each columns as { column, index }, c (column.id)}
                {@const value = row.cells[index]}
                <td
                  role="gridcell"
                  tabindex={stopCol === lead + c ? 0 : -1}
                  class="{CELL} {alignOf(column)} break-words"
                  style:max-width="{columnWidth(column) ?? 384}px">{#if value}<BlockValue {value} name={column.label} table />{/if}</td
                >
              {/each}
              {#if hasActions}
                <td role="gridcell" tabindex={stopCol === lead + columns.length ? 0 : -1} class="{CELL} whitespace-nowrap"
                  ><ActionBar actions={row.actions ?? []} inline={2} small align="end" more="More actions for {rowName(row, i)}" /></td
                >
              {/if}
            </tr>
            {#if open}
              <tr>
                <td role="gridcell" colspan={span} class="p-3 border-b border-border/60 {placement.raised ? 'bg-bg' : 'bg-surface'}">
                  <div class="flex flex-col gap-4 min-w-0">
                    {#if row.expanded}<Blocks blocks={row.expanded} />{:else}<BlockState type="fields" state="pending" />{/if}
                  </div>
                </td>
              </tr>
            {/if}
          {/each}
        </tbody>
      </table>
      {#if shown.length === 0}<p class="p-3 text-xs text-muted">No row matches the search</p>{/if}
    </div>
  {/if}
  <ShowMore
    k={block.k}
    shown={rows.length}
    more={missing}
    next={block.next}
    note=". Sorting and search see only the {rows.length.toLocaleString()} rows here."
  />
  {#if block.footer}<p dir="auto" class="text-xs text-muted break-words">{block.footer}</p>{/if}
</div>
