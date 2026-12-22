<script lang="ts" module>
  import type {TableColumn} from "../model";
  import type {ViewColumn} from "$lib/realtime/view-columns.svelte";

  const ALIGN: Record<string, ViewColumn["align"]> = {start: "left", center: "center", end: "right"};
  /** The least width of a column that has none, by its values. */
  const LEAST: Partial<Record<string, number>> = {text: 120, badge: 110, ref: 120, link: 120, chips: 140, labels: 160, progress: 190, meter: 220, sparkline: 120};
  const leastWidth = (c: TableColumn) => Math.max(LEAST[c.cell?.t ?? ""] ?? 72, 32 + 9 * c.label.length);
  const HEADER = 34;
  const ROW = 36;
</script>

<script lang="ts">
  import {fromJson, type JsonValue} from "@bufbuild/protobuf";
  import {onMount, untrack} from "svelte";
  import {type Row, ViewQuerySchema} from "../../../../gen/klados/v1/realtime_pb";
  import {contextClient} from "$lib/realtime";
  import ViewTable from "$lib/realtime/components/ViewTable.svelte";
  import {filterTerms} from "$lib/realtime/search";
  import {ViewSelection} from "$lib/realtime/view-selection.svelte";
  import {type ListQuery, ViewStore} from "$lib/realtime/view-store.svelte";
  import {parseSearch} from "$lib/search/parser";
  import ActionBar from "../actions/ActionBar.svelte";
  import type {RowObject} from "../actions/host";
  import {whyOff} from "../actions/state";
  import BlockView from "../blocks/Block.svelte";
  import BlockValue from "../blocks/BlockValue.svelte";
  import {getPanel} from "../blocks/context";
  import {actionsBlock} from "../blocks/registry";
  import type {BlockTable} from "../model";
  import BulkBar from "./BulkBar.svelte";
  import CheckBox from "./CheckBox.svelte";
  import {columnValue} from "./column-cell";
  import ColumnsMenu from "./ColumnsMenu.svelte";
  import {columnWidth, tableSort} from "./rows";
  import SearchBox from "./SearchBox.svelte";
  import {TableState} from "./table-state.svelte";

  // A table over a realtime View, drawn by the app's own list: the engine
  // sorts, searches and selects, and only the rows on screen are here.
  let {block}: {block: BlockTable} = $props();
  const panel = getPanel();
  const k = $derived(block.k);
  const user = $derived(panel.kept(k, () => new TableState()));

  const store = new ViewStore({client: contextClient()});
  const selection = new ViewSelection(store);
  onMount(() => () => store.close());

  const view = $derived(fromJson(ViewQuerySchema, (block.view?.query ?? {}) as JsonValue, {ignoreUnknownFields: true}));
  const allColumns = $derived(block.columns ?? []);
  const isShown = (c: TableColumn) => user.columns.get(c.id) ?? !c.hidden;
  let widths = $state<Record<string, number>>({});
  const columns = $derived(
    allColumns.filter(isShown).map(
      (c): ViewColumn => ({
        id: c.id,
        name: c.label,
        renderType: "text",
        align: ALIGN[c.align ?? "start"],
        width: widths[c.id] ?? columnWidth(c) ?? leastWidth(c),
        alignHeader: true,
        sortable: c.sort !== undefined,
      }),
    ),
  );
  const cellOf = $derived(new Map(allColumns.map((c) => [c.id, c.cell])));
  const sort = $derived(tableSort(block, panel.memory.sort(k)));
  const sortCell = $derived(allColumns.find((c) => c.id === sort?.column)?.sort);

  let search = $state(untrack(() => user.search));
  $effect(() => {
    const text = user.search;
    const t = setTimeout(() => {
      search = text;
    }, 200);
    return () => clearTimeout(t);
  });

  const query = $derived<ListQuery>({
    context: view.context,
    gvr: view.gvr,
    namespaces: view.namespaces,
    fieldSelector: view.fieldSelector,
    terms: [...(view.filter?.terms ?? []), ...filterTerms(parseSearch(search))],
    cel: view.filter?.cel,
    sort: sortCell ? {columnId: sortCell, descending: sort?.desc === true} : null,
    columnIds: view.columnIds,
  });
  let opened = false;
  $effect(() => {
    const q = query;
    untrack(() => (opened ? store.update(q) : store.open(q)));
    opened = true;
  });
  $effect(() => {
    void store.scopeKey;
    void store.matchKey;
    untrack(() => selection.sync());
  });

  const multi = $derived(block.select === "multi");
  const selects = $derived(multi || block.select === "single");
  const rowActions = $derived((block.rowActions ?? []).filter((a) => panel.runner.can(a)));
  const bulk = $derived(block.bulkActions ?? []);
  const object = ({namespace, name, uid, version}: Row): RowObject => ({namespace, name, uid, version});

  // The default click, which has no place of its own, opens the row's object.
  const click = $derived.by(() => {
    const action = block.onRowClick;
    if (!action || whyOff(action)) {
      return undefined;
    }
    if (action.kind === "open" && !action.ref && !action.in) {
      return panel.on.onaction && ((row: Row) => panel.on.onaction?.({...action, ref: {gvr: view.gvr, namespace: row.namespace || undefined, name: row.name}}));
    }
    return panel.runner.can(action) ? (row: Row) => void panel.runner.run(action, {row: object(row)}) : undefined;
  });

  function toggle(row: Row, index: number) {
    if (!multi && !selection.isSelected(row.uid)) {
      selection.clear();
    }
    selection.toggle(row, index);
  }

  // As tall as its rows, up to twelve; the rest scroll.
  const height = $derived(store.body === "rows" ? HEADER + ROW * Math.min(12, Math.max(3, store.total)) + 12 : 200);
  const empty = $derived(block.empty ?? "Nothing to show");
  const emptyActions = $derived(typeof empty === "string" ? undefined : actionsBlock(empty.k, empty.action && [empty.action]));
</script>

{#snippet cell({row, column}: {row: Row; column: ViewColumn})}
  {@const spec = cellOf.get(column.id)}
  {@const value = spec && columnValue(spec, (id) => store.cell(row, id))}
  {#if value}<div class="truncate py-0.5"><BlockValue {value} name={column.name} table /></div>{/if}
{/snippet}

{#snippet emptyMore()}
  {#if typeof empty !== "string" && empty.body}<p class="text-xs text-muted max-w-prose text-center">{empty.body}</p>{/if}
  {#if emptyActions}<BlockView block={emptyActions} />{/if}
{/snippet}

{#snippet headerPrefix()}
  <div role="columnheader" class="flex items-center justify-center">
    <CheckBox
      name="Select all rows"
      checked={selection.empty ? false : selection.count === store.total || "mixed"}
      onclick={() => (selection.empty ? selection.selectAll() : selection.clear())}
    />
  </div>
{/snippet}

{#snippet rowPrefix({row, index}: {row: Row; index: number})}
  <div role="gridcell" class="flex items-center justify-center">
    <CheckBox
      name="Select {row.name}"
      checked={selection.isSelected(row.uid)}
      onclick={(e) => {
        e.stopPropagation();
        if (e.shiftKey) {
          void selection.selectRange(index);
        } else {
          toggle(row, index);
        }
      }}
    />
  </div>
{/snippet}

{#snippet headerSuffix()}<div role="columnheader"><span class="sr-only">Actions</span></div>{/snippet}

{#snippet rowSuffix({row}: {row: Row; index: number})}
  <div role="gridcell" class="px-1">
    <ActionBar actions={rowActions} row={object(row)} inline={2} small align="end" more="More actions for {row.name}" />
  </div>
{/snippet}

<div class="flex flex-col gap-2 min-w-0 w-full">
  {#if block.title || block.search || allColumns.some((c) => c.hidden)}
    <div class="flex items-center gap-2 flex-wrap">
      <p dir="auto" class="flex-[1_1_8rem] min-w-0 text-sm font-medium break-words">{block.title}</p>
      {#if user.search && store.loaded}<p role="status" class="text-xs text-muted">{store.total.toLocaleString()} found</p>{/if}
      {#if block.search}<SearchBox bind:value={user.search} name={block.title || "Table"} />{/if}
      {#if allColumns.some((c) => c.hidden)}
        <ColumnsMenu columns={allColumns} shown={isShown} ontoggle={(c, show) => user.columns.set(c.id, show)} />
      {/if}
    </div>
  {/if}
  {#if bulk.length > 0 && !selection.empty}
    <BulkBar actions={bulk} count={selection.count} rows={async () => (await selection.resolve()).map(({namespace, name, uid}) => ({namespace, name, uid}))} onclear={() => selection.clear()} />
  {/if}
  <div class="rounded border border-border overflow-hidden min-w-0" style:height="{height}px">
    <ViewTable
      {store}
      {columns}
      label={block.title || "Table"}
      sort={sort && sortCell ? {columnId: sort.column, descending: sort.desc} : null}
      emptyMessage={user.search ? "No row matches the search" : typeof empty === "string" ? empty : empty.title}
      emptyAction={user.search || typeof empty === "string" ? undefined : emptyMore}
      prefixGridCols={multi ? ["36px"] : []}
      headerPrefix={multi ? headerPrefix : undefined}
      rowPrefix={multi ? rowPrefix : undefined}
      suffixGridCols={rowActions.length > 0 ? [`${rowActions.length > 1 ? 200 : 110}px`] : []}
      headerSuffix={rowActions.length > 0 ? headerSuffix : undefined}
      rowSuffix={rowActions.length > 0 ? rowSuffix : undefined}
      selectedRow={selects ? (row) => selection.isSelected(row.uid) : undefined}
      onrowclick={click}
      ontoggle={selects ? toggle : undefined}
      onsort={(column, desc) => panel.memory.setSort(k, desc ? `-${column}` : column)}
      onresize={(column, width) => {
        widths[column] = width;
      }}
      onHide={(column) => user.columns.set(column, false)}
      {cell}
    />
  </div>
  {#if block.footer}<p dir="auto" class="text-xs text-muted break-words">{block.footer}</p>{/if}
</div>
