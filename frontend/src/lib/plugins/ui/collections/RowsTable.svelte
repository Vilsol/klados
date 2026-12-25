<script lang="ts">
  import {untrack} from "svelte";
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
  import {ACTIONS, MOST, roomFor} from "./columns-below";
  import Pager from "./Pager.svelte";
  import {missingRows, rowIdentity, searched, sortable, sorted, tableSort, valueText} from "./rows";
  import SearchBox from "./SearchBox.svelte";
  import {TableState} from "./table-state.svelte";

  // A table whose rows are in the model. The host sends 200 at most, so every
  // row is in the document: find-in-page and a screen reader see them all. Of a
  // paged one they are a page, which the host sorted and searched for.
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
  const PAGE = 100;
  const page = $derived(block.source === "paged" ? (block.window ?? {offset: 0, count: rows.length, found: rows.length}) : undefined);
  const none = $derived(page ? (block.total ?? 0) === 0 : rows.length === 0);
  const asks = $derived(!page || panel.on.onpage !== undefined);
  const label = $derived(block.title || name || "Table");
  const allColumns = $derived((block.columns ?? []).map((column, index) => ({column, index})));
  const isShown = (c: TableColumn) => user.columns.get(c.id) ?? !c.hidden;
  const shownColumns = $derived(allColumns.filter(({column}) => isShown(column)));

  const sort = $derived(tableSort(block, panel.memory.sort(k)));
  const shown = $derived.by(() => {
    if (page) {
      return rows;
    }
    const at = allColumns.find(({column}) => column.id === sort?.column);
    const found = searched(rows, user.search);
    return at ? sorted(found, at.index, sort?.desc === true) : found;
  });
  /** The width of a cell with a box to tick or an arrow. */
  const LEAD = 36;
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
  const leads = $derived(Number(block.select === "multi") + Number(hasOpen));
  const span = $derived(shownColumns.length + leads + Number(hasActions));
  const missing = $derived(page ? 0 : missingRows(block));

  const query = $derived(page ? JSON.stringify({offset: user.offset, count: PAGE, sort: panel.memory.sort(k) ?? "", search: user.search, again: user.again}) : "");
  const unasked = JSON.stringify({offset: 0, count: PAGE, sort: "", search: "", again: 0});
  let asked = false;
  $effect(() => {
    if (query && (asked || query !== unasked)) {
      asked = true;
      untrack(() => panel.on.onpage?.(k, JSON.parse(query)));
    }
  });
  let scroller = $state<HTMLElement>();

  function turnTo(offset: number) {
    if (offset === user.offset && offset !== page?.offset) {
      user.again++;
    }
    user.offset = offset;
    if (scroller) {
      scroller.scrollTop = 0;
    }
  }

  // Columns that do not fit beside the others stand below them in each row.
  let box = $state(0);
  // The user may have chosen another size of text; the widths are those of 16 px.
  const scale = () => (Number.parseFloat(getComputedStyle(document.documentElement).fontSize) || 16) / 16;
  const room = $derived(roomFor(shownColumns, rows, box / scale(), LEAD * leads, hasActions));
  const folded = $derived(room.below.length > 0);
  const columns = $derived([...room.beside, ...room.below].flatMap((id) => shownColumns.filter(({column}) => column.id === id)));
  const isBelow = (id: string) => folded && room.below.includes(id);
  const cellsOf = (row: TableRow) => (folded ? columns.filter(({column, index}) => !isBelow(column.id) || row.cells[index]?.state !== "empty") : columns);
  /** A row that is no table row for CSS is none for some browsers' accessibility trees either. */
  const as = (role: "row" | "rowgroup") => (folded ? role : undefined);
  const tracks = $derived(folded ? `grid-template-columns: ${`${LEAD / 16}rem `.repeat(leads)}${room.shares.map((n) => `minmax(0, ${n}fr)`).join(" ")}` : undefined);
  const nameWidth = $derived(`${Math.min(16, Math.max(0, ...columns.filter(({column}) => isBelow(column.id)).map(({column}) => column.label.length))) * 0.92}ch`);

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
    turnTo(0);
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
  const HEAD = $derived(`px-2 font-semibold whitespace-nowrap ${folded ? "" : "border-b border-border"}`);
  const CELL = $derived(
    `px-2 align-top focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent ${folded ? "min-w-0" : "border-b border-border/60"}`,
  );
</script>

{#snippet heading(column: TableColumn, index: number)}
  {@const on = sort?.column === column.id}
  {@const can = page ? asks && column.sortable === true : sortable(rows, index)}
  <th
    scope="col"
    role="columnheader"
    class="{HEAD} {isBelow(column.id) ? 'pb-1' : `py-1.5 ${alignOf(column)}`}"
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
{/snippet}

<div class="flex flex-col gap-2 min-w-0 w-full">
  {#if block.title || block.search || allColumns.some(({column}) => column.hidden)}
    <div class="flex items-center gap-2 flex-wrap">
      <p id="{id}-title" dir="auto" class="flex-[1_1_8rem] min-w-0 text-sm font-medium break-words">{block.title}</p>
      {#if block.search && !none && asks}
        {#if user.search}<p role="status" class="text-xs text-muted">{(page?.found ?? shown.length).toLocaleString()} of {(page ? (block.total ?? 0) : rows.length).toLocaleString()}</p>{/if}
        <SearchBox
          bind:value={
            () => user.search,
            (v) => {
              turnTo(0);
              user.search = v;
            }
          }
          name={label}
        />
      {/if}
      {#if allColumns.some(({column}) => column.hidden)}
        <ColumnsMenu columns={allColumns.map(({column}) => column)} shown={isShown} ontoggle={(c, show) => user.columns.set(c.id, show)} />
      {/if}
    </div>
  {/if}
  {#if bulk.length > 0 && selected.length > 0}
    <BulkBar actions={bulk} count={selected.length} rows={() => selected.map((r) => ({key: r.k}))} onclear={() => user.selected.clear()} />
  {/if}
  {#if none}
    <Empty empty={block.empty ?? "Nothing to show"} />
  {:else}
    <div class="max-h-[36rem] overflow-auto rounded border border-border" bind:clientWidth={box} bind:this={scroller}>
      <table
        role="grid"
        class="w-full text-sm {folded ? 'block' : 'border-separate border-spacing-0'}"
        aria-label={label}
        aria-multiselectable={block.select === "multi" ? "true" : undefined}
        aria-rowcount={page ? page.found + 1 : missing > 0 ? (block.total ?? 0) + 1 : undefined}
        {onfocusin}
        {onkeydown}
        {onclick}
      >
        <thead role={as("rowgroup")} class="sticky top-0 z-10 text-xs text-muted {ground} {folded ? 'block border-b border-border' : ''}">
          <tr role={as("row")} class={folded ? "grid" : undefined} style={tracks}>
            {#if block.select === "multi"}
              <th scope="col" role="columnheader" class="{HEAD} py-1.5 w-8 text-start">
                <CheckBox name="Select all rows" checked={selected.length === 0 ? false : selected.length === shown.length || "mixed"} onclick={selectAll} />
              </th>
            {/if}
            {#if hasOpen}<th scope="col" role="columnheader" class="{HEAD} py-1.5 w-8"><span class="sr-only">Details</span></th>{/if}
            {#each columns.filter(({column}) => !isBelow(column.id)) as { column, index } (column.id)}{@render heading(column, index)}{/each}
            {#if hasActions}<th scope="col" role="columnheader" class="{HEAD} py-1.5 w-px"><span class="sr-only">Actions</span></th>{/if}
          </tr>
          {#if columns.some(({column}) => isBelow(column.id))}
            <tr role={as("row")} class="flex flex-wrap">
              {#each columns.filter(({column}) => isBelow(column.id)) as { column, index } (column.id)}{@render heading(column, index)}{/each}
            </tr>
          {/if}
        </thead>
        <tbody role={as("rowgroup")} class={folded ? "block" : undefined} bind:this={body}>
          {#each shown as row, i (keys[i])}
            {@const key = keys[i]}
            {@const chosen = selects && isSelected(row)}
            {@const open = isOpen(row)}
            {@const cells = cellsOf(row)}
            {@const stopCol = stop.row === key ? Math.min(stop.col, leads + cells.length - Number(!hasActions)) : -1}
            <tr
              role={as("row")}
              data-row={key}
              aria-rowindex={page ? page.offset + i + 2 : undefined}
              aria-selected={selects ? chosen : undefined}
              class={[chosen ? "bg-accent/10" : "hover:bg-surface-hover/50", (click(row) || selects) && "cursor-pointer", folded && "grid border-b border-border/60 pb-1"]}
              style={tracks}
            >
              {#if block.select === "multi"}
                <td role="gridcell" tabindex={stopCol === 0 ? 0 : -1} class="{CELL} py-1.5"
                  ><CheckBox name="Select {rowName(row, i)}" checked={chosen} onclick={() => toggleSelected(row)} /></td
                >
              {/if}
              {#if hasOpen}
                <td role="gridcell" tabindex={stopCol === leads - 1 ? 0 : -1} class="{CELL} py-1.5">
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
              {#each cells as { column, index }, c (column.id)}
                {@const value = row.cells[index]}
                {@const under = isBelow(column.id)}
                <td
                  role="gridcell"
                  tabindex={stopCol === leads + c ? 0 : -1}
                  class="{CELL} {under ? 'flex items-baseline gap-2 py-0.5' : `py-1.5 ${alignOf(column)}`} {folded && room.beside.length === 1 ? '[overflow-wrap:anywhere]' : 'break-words'}"
                  style:grid-column={under ? "1 / -1" : undefined}
                  style:max-width={folded ? undefined : `${columnWidth(column) ?? MOST}px`}
                  >{#if under}<span dir="auto" class="shrink-0 text-xs text-muted" style:min-width={nameWidth}>{column.label}</span>{" "}{/if}{#if value}{#if under}<div
                        class="min-w-0 flex-1 [&_.truncate]:inline [&_.truncate]:whitespace-normal [&_.truncate]:[overflow-wrap:anywhere]"><BlockValue {value} name={column.label} table /></div>{:else}<BlockValue {value} name={column.label} table />{/if}{/if}</td
                >
              {/each}
              {#if hasActions}
                <td
                  role="gridcell"
                  tabindex={stopCol === leads + cells.length ? 0 : -1}
                  class="{CELL} py-1.5 {isBelow(ACTIONS) ? '' : 'whitespace-nowrap'}"
                  style:grid-row={folded && !isBelow(ACTIONS) ? 1 : undefined}
                  style:grid-column={isBelow(ACTIONS) ? "1 / -1" : folded ? "-2 / -1" : undefined}><ActionBar actions={row.actions ?? []} inline={2} small align="end" more="More actions for {rowName(row, i)}" /></td
                >
              {/if}
            </tr>
            {#if open}
              <tr role={as("row")} class={folded ? "block" : undefined}>
                <td role="gridcell" colspan={span} class="{folded ? 'block' : ''} p-3 border-b border-border/60 {placement.raised ? 'bg-bg' : 'bg-surface'}">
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
  {#if page && page.found > page.count}
    <Pager name={label} offset={page.offset} count={page.count} found={page.found} size={PAGE} ongo={asks ? turnTo : undefined} />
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
