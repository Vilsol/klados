<script lang="ts">
  import {ArrowDown, ArrowUp, ArrowUpDown} from "lucide-svelte";
  import {onMount, untrack, type Snippet} from "svelte";
  import {dndzone, type DndEvent} from "svelte-dnd-action";
  import type {Row} from "../../../gen/klados/v1/realtime_pb";
  import HeaderContextMenu from "$lib/components/HeaderContextMenu.svelte";
  import {measureColumnWidth} from "$lib/components/autofit";
  import {MAX_SCROLL_PX, renderRange, rowTop, scrollLayout, toActual, toVirtual, visibleRange} from "../scroll-map";
  import type {Fit, FitColumn} from "../column-fit";
  import {RowSlots} from "../row-slots";
  import type {ListSort, ViewStore} from "../view-store.svelte";
  import type {ViewColumn} from "../view-columns.svelte";

  let {
    store,
    columns: given,
    fit,
    pinnedIds = [],
    sort = null,
    compact = false,
    label,
    emptyMessage = "No resources found",
    prefixGridCols = [],
    suffixGridCols = [],
    toolbar,
    emptyAction,
    headerPrefix,
    headerSuffix,
    cell,
    rowPrefix,
    rowSuffix,
    selectedRow,
    onrowclick,
    oncontextmenu,
    ontoggle,
    onsort,
    onresize,
    onreorder,
    onTogglePin,
    onHide,
    scrollCap = MAX_SCROLL_PX,
    follows = false,
  }: {
    store: ViewStore;
    columns: ViewColumn[];
    /** Which of the columns stand where in so much room; without it all do, as they are given. */
    fit?: (columns: FitColumn[], room: number) => Fit;
    pinnedIds?: string[];
    sort?: ListSort | null;
    compact?: boolean;
    label: string;
    emptyMessage?: string;
    prefixGridCols?: string[];
    suffixGridCols?: string[];
    toolbar?: Snippet;
    emptyAction?: Snippet;
    headerPrefix?: Snippet;
    headerSuffix?: Snippet;
    cell: Snippet<[{row: Row; column: ViewColumn; index: number}]>;
    rowPrefix?: Snippet<[{row: Row; index: number}]>;
    rowSuffix?: Snippet<[{row: Row; index: number}]>;
    selectedRow?: (row: Row) => boolean;
    onrowclick?: (row: Row, index: number) => void;
    oncontextmenu?: (event: MouseEvent, row: Row, index: number) => void;
    /** Space on the active row. */
    ontoggle?: (row: Row, index: number, shift: boolean) => void;
    onsort?: (columnId: string, descending: boolean) => void;
    onresize?: (columnId: string, width: number) => void;
    onreorder?: (ids: string[]) => void;
    onTogglePin?: (columnId: string) => void;
    onHide?: (columnId: string) => void;
    scrollCap?: number;
    /** At its top the list shows what comes, and the pointer holds no row there. */
    follows?: boolean;
  } = $props();

  const gridId = `view-grid-${Math.random().toString(36).slice(2, 8)}`;

  let scrollEl = $state<HTMLDivElement | undefined>();
  let headerEl = $state<HTMLDivElement | undefined>();
  let viewport = $state(0);
  let virtualTop = $state(0);
  // Whether the last move was upwards: the overscan goes on the side the list scrolls towards.
  let scrolledBack = $state(false);
  let actualTop = $state(0);
  let pendingVirtual = $state<number | undefined>(undefined);
  let activeIndex = $state(0);
  let expectedActual: number | undefined;

  const rowHeight = $derived(compact ? 28 : 36);
  const total = $derived(store.total);
  const layout = $derived(scrollLayout(total, rowHeight, viewport, scrollCap));
  const range = $derived(visibleRange(total, rowHeight, viewport, virtualTop));
  const viewportRows = $derived(Math.max(1, Math.ceil(viewport / rowHeight)));
  const drawn = $derived(renderRange(range, total, viewportRows, store.maxWindowRows, scrolledBack));
  // Keyed by slot, not index, so a scroll step rebinds row elements instead of rebuilding them.
  const slots = new RowSlots();
  const drawnRows = $derived(
    slots.place(
      Array.from({length: drawn.count}, (_, i) => drawn.first + i),
      (i) => store.rowAt(i)?.uid ?? `#${i}`,
    ),
  );
  const status = $derived(store.shownStatus);
  const dimmed = $derived(store.stale);

  // The row to keep in place while rows move above it or the sort is applied:
  // the one under the pointer, else the active row while the grid has focus
  // and was last moved by the keyboard (a click's focus outlives the pointer
  // and would hold the list off its top), else the selected row on screen.
  let pointerY: number | undefined;
  let focused = false;
  let keyboard = false;

  function pinIndex(): number | undefined {
    if (pointerY !== undefined && !(follows && virtualTop === 0)) {
      const i = Math.floor((pointerY + virtualTop) / rowHeight);
      return i < total ? i : undefined;
    }
    if (focused && keyboard && store.rowAt(activeIndex)) {
      return activeIndex;
    }
    if (selectedRow) {
      for (let i = range.first; i < range.first + range.count; i++) {
        const row = store.rowAt(i);
        if (row !== undefined && selectedRow(row)) {
          return i;
        }
      }
    }
    return undefined;
  }

  onMount(() => {
    store.setPin(pinIndex);
    return () => store.setPin(undefined);
  });

  function onPointerMove(e: PointerEvent) {
    const el = scrollEl;
    if (!el) {
      return;
    }
    const y = e.clientY - el.getBoundingClientRect().top - (headerEl?.offsetHeight ?? 0);
    pointerY = y >= 0 && y < viewport ? y : undefined;
    store.pinChanged();
  }

  function onPointerLeave() {
    pointerY = undefined;
    store.pinChanged();
  }

  // A short highlight on the sorted column when the requested sort is applied at the end of a load.
  let sortFlash = $state(false);
  let lastSortApplied = untrack(() => store.sortApplied);
  $effect(() => {
    const n = store.sortApplied;
    if (n === lastSortApplied) {
      return;
    }
    lastSortApplied = n;
    sortFlash = true;
    const t = setTimeout(() => {
      sortFlash = false;
    }, 1500);
    return () => clearTimeout(t);
  });

  // A sticky cell per row makes every row its own compositing layer in WebKit;
  // stick the pinned columns only while there is something to scroll past.
  let stickyPinned = $state(false);
  let viewWidth = $state(0);

  const pinnedSet = $derived(new Set(pinnedIds));
  // A pinned column is always in view, so in a narrow window it leaves room for the others.
  const pinnedWidth = $derived(viewWidth ? Math.round(Math.min(400, Math.max(200, viewWidth * 0.35))) : 400);
  // A column is no narrower than its title with the sort mark: past that the
  // table scrolls sideways.
  const least = (c: ViewColumn) => c.width ?? Math.max(64, 32 + 9 * c.name.length);
  // The borders and the padding of the two halves of a row, and what stands before and behind the columns.
  const besides = $derived(18 + [...prefixGridCols, ...suffixGridCols].reduce((sum, w) => sum + (Number.parseFloat(w) || 0), 0));
  const fitted = $derived(
    fit?.(
      given.map((c) => {
        const pinned = pinnedSet.has(c.id);
        return {id: c.id, pinned, fixed: c.width !== undefined, width: c.width ?? (pinned ? pinnedWidth : least(c))};
      }),
      viewWidth && viewWidth - besides,
    ),
  );
  let resizing = $state<{id: string; startX: number; startWidth: number; order: string[]} | null>(null);
  // While an edge is dragged no column changes its place under the mouse.
  const order = $derived(resizing?.order ?? fitted?.ids);
  const columns = $derived(order ? order.map((id) => given.find((c) => c.id === id)).filter((c) => c !== undefined) : given);

  function measure() {
    if (!scrollEl) {
      return;
    }
    viewport = Math.max(0, scrollEl.clientHeight - (headerEl?.offsetHeight ?? 0));
    viewWidth = scrollEl.clientWidth;
    stickyPinned = scrollEl.scrollWidth > scrollEl.clientWidth;
  }

  $effect(() => {
    void pinnedGridCols;
    void mainGridCols;
    void store.body;
    untrack(measure);
  });

  onMount(() => {
    measure();
    if (!scrollEl) {
      return;
    }
    const el = scrollEl;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  });

  // Compressed, a native wheel step would move the rows `scale` times as far; step them 1:1 instead.
  // The scrollbar keeps mapping the whole range. A non-passive listener routes every wheel event
  // through the main thread before the page may scroll, so it is attached only while compressed.
  const compressed = $derived(layout.scale !== 1);
  $effect(() => {
    const el = scrollEl;
    if (!el || !compressed) {
      return;
    }
    const onWheel = (e: WheelEvent) => {
      if (layout.scale === 1 || e.ctrlKey || e.deltaY === 0) {
        return;
      }
      e.preventDefault();
      const unit = e.deltaMode === WheelEvent.DOM_DELTA_LINE ? rowHeight : e.deltaMode === WheelEvent.DOM_DELTA_PAGE ? viewport : 1;
      pendingVirtual = (pendingVirtual ?? virtualTop) + e.deltaY * unit;
      el.scrollLeft += e.deltaX;
    };
    el.addEventListener("wheel", onWheel, {passive: false});
    return () => el.removeEventListener("wheel", onWheel);
  });

  onMount(() =>
    store.onAnchorShift((rows) => {
      pendingVirtual = (pendingVirtual ?? virtualTop) + rows * rowHeight;
      activeIndex = Math.max(0, activeIndex + rows);
    }),
  );

  function setVirtualTop(v: number) {
    if (v !== virtualTop) {
      scrolledBack = v < virtualTop;
    }
    virtualTop = v;
  }

  function applyVirtual(v: number) {
    setVirtualTop(Math.min(layout.maxVirtual, Math.max(0, v)));
    const el = scrollEl;
    if (!el) {
      return;
    }
    el.scrollTop = toActual(layout, virtualTop);
    actualTop = el.scrollTop;
    expectedActual = actualTop;
    if (layout.scale === 1) {
      setVirtualTop(actualTop);
    }
  }

  // Runs after the DOM has the new content height, before paint.
  $effect(() => {
    void layout.contentHeight;
    const v = pendingVirtual;
    if (v === undefined) {
      return;
    }
    untrack(() => {
      pendingVirtual = undefined;
      applyVirtual(v);
    });
  });

  // A compressed range rescales when the total changes; a shrinking total clamps.
  $effect(() => {
    const l = layout;
    untrack(() => {
      if (pendingVirtual === undefined && (l.scale !== 1 || virtualTop > l.maxVirtual)) {
        pendingVirtual = virtualTop;
      }
    });
  });

  let lastPositionRev = untrack(() => store.positionRev);
  $effect(() => {
    const rev = store.positionRev;
    if (rev !== lastPositionRev) {
      lastPositionRev = rev;
      untrack(() => {
        pendingVirtual = 0;
        activeIndex = 0;
      });
    }
  });

  $effect(() => {
    if (viewport > 0) {
      store.setViewport(range.first, viewportRows, Math.ceil(virtualTop / rowHeight));
    }
  });

  function onScroll() {
    const el = scrollEl;
    if (!el) {
      return;
    }
    const top = el.scrollTop;
    if (layout.scale === 1) {
      setVirtualTop(top);
    } else if (expectedActual === undefined || Math.abs(top - expectedActual) >= 1) {
      setVirtualTop(toVirtual(layout, top));
    }
    expectedActual = undefined;
    actualTop = top;
  }

  function moveTo(index: number) {
    if (total === 0) {
      return;
    }
    activeIndex = Math.min(total - 1, Math.max(0, index));
    keyboard = true;
    store.pinChanged();
    const top = activeIndex * rowHeight;
    if (top < virtualTop) {
      pendingVirtual = top;
    } else if (top + rowHeight > virtualTop + viewport) {
      pendingVirtual = top + rowHeight - viewport;
    }
  }

  function onKeydown(e: KeyboardEvent) {
    if (e.target !== scrollEl && !(e.target instanceof HTMLElement && e.target.getAttribute("role") === "row")) {
      return;
    }
    const page = Math.max(1, Math.floor(viewport / rowHeight) - 1);
    switch (e.key) {
      case "ArrowDown":
        moveTo(activeIndex + 1);
        break;
      case "ArrowUp":
        moveTo(activeIndex - 1);
        break;
      case "PageDown":
        moveTo(activeIndex + page);
        break;
      case "PageUp":
        moveTo(activeIndex - page);
        break;
      case "Home":
        moveTo(0);
        break;
      case "End":
        moveTo(total - 1);
        break;
      case "Enter": {
        const row = store.rowAt(activeIndex);
        if (row) {
          onrowclick?.(row, activeIndex);
        }
        break;
      }
      case " ": {
        const row = store.rowAt(activeIndex);
        if (row) {
          ontoggle?.(row, activeIndex, e.shiftKey);
        }
        break;
      }
      default:
        return;
    }
    e.preventDefault();
  }

  const activeRendered = $derived(activeIndex >= drawn.first && activeIndex < drawn.first + drawn.count);

  // Header: same interactions as DataTable (sort, resize, drag to reorder, context menu).
  let headerCtxMenu = $state<{x: number; y: number; id: string; name: string} | null>(null);

  $effect(() => {
    if (!headerCtxMenu) {
      return;
    }
    const close = () => {
      headerCtxMenu = null;
    };
    const t = setTimeout(() => window.addEventListener("click", close, {once: true}), 0);
    return () => {
      clearTimeout(t);
      window.removeEventListener("click", close);
    };
  });

  const pinnedColumns = $derived(columns.filter((c) => pinnedSet.has(c.id)));
  const mainColumns = $derived(columns.filter((c) => !pinnedSet.has(c.id)));
  let liveMainColumns = $state<ViewColumn[]>(untrack(() => columns.filter((c) => !pinnedIds.includes(c.id))));
  $effect(() => {
    liveMainColumns = mainColumns;
  });

  function handleDndConsider(e: CustomEvent<DndEvent<ViewColumn>>) {
    liveMainColumns = e.detail.items;
  }

  function handleDndFinalize(e: CustomEvent<DndEvent<ViewColumn>>) {
    liveMainColumns = e.detail.items;
    const ids = e.detail.items.map((c) => c.id);
    // One that was put down where it was leaves the order that fit made for now.
    if (ids.some((id, i) => id !== mainColumns[i]?.id)) {
      onreorder?.(ids);
    }
  }

  // Columns in a fixed order are headers and nothing else: no list to drag in, no stops of its own.
  const FIXED = {dragDisabled: true, autoAriaDisabled: true, zoneTabIndex: -1, zoneItemTabIndex: -1};

  const pinnedGridCols = $derived([...prefixGridCols, ...pinnedColumns.map((c) => `${c.width ?? (c.id === "Name" ? fitted?.name : undefined) ?? pinnedWidth}px`)].join(" "));
  const mainGridCols = $derived([...liveMainColumns.map((c) => `minmax(${least(c)}px, ${c.grow ?? 1}fr)`), ...suffixGridCols].join(" "));
  const colCount = $derived(prefixGridCols.length + columns.length + suffixGridCols.length);

  function alignClass(col: ViewColumn): string {
    return col.align === "right" ? "text-right" : col.align === "center" ? "text-center" : "text-left";
  }

  function ariaSort(id: string): "ascending" | "descending" | "none" {
    if (sort?.columnId !== id) {
      return "none";
    }
    return sort.descending ? "descending" : "ascending";
  }

  function toggleSort(id: string) {
    onsort?.(id, sort?.columnId === id ? !sort.descending : false);
  }

  function snapAllColumnsToPixels() {
    for (const el of scrollEl?.querySelectorAll<HTMLElement>("[data-header-col]") ?? []) {
      const id = el.dataset.headerCol ?? "";
      const col = columns.find((c) => c.id === id);
      // A pinned one does not stretch, and has the width that this window leaves it.
      if (col && !col.width && !pinnedSet.has(id)) {
        onresize?.(id, el.getBoundingClientRect().width);
      }
    }
  }

  function onResizeMove(e: MouseEvent) {
    if (resizing) {
      onresize?.(resizing.id, Math.max(20, resizing.startWidth + e.clientX - resizing.startX));
    }
  }

  function onResizeUp() {
    window.removeEventListener("mousemove", onResizeMove);
    resizing = null;
  }

  // Attached directly (not via Svelte's delegated onmousedown) so it runs before svelte-dnd-action's drag start.
  function resizeHandle(node: HTMLElement, col: ViewColumn) {
    let current = col;
    const onDown = (e: MouseEvent) => {
      e.stopPropagation();
      e.preventDefault();
      const order = columns.map((c) => c.id);
      snapAllColumnsToPixels();
      const width = node.parentElement?.getBoundingClientRect().width ?? current.width ?? 100;
      resizing = {id: current.id, startX: e.clientX, startWidth: width, order};
      window.addEventListener("mousemove", onResizeMove);
      window.addEventListener("mouseup", onResizeUp, {once: true});
    };
    node.addEventListener("mousedown", onDown);
    return {
      update(next: ViewColumn) {
        current = next;
      },
      destroy() {
        node.removeEventListener("mousedown", onDown);
      },
    };
  }

  function autoFit(id: string) {
    const cells = scrollEl?.querySelectorAll(`[data-col="${CSS.escape(id)}"]`);
    if (cells) {
      onresize?.(id, measureColumnWidth(cells));
    }
  }
</script>

{#snippet headerCell(col: ViewColumn, isLast: boolean)}
  {@const sorted = sort?.columnId === col.id}
  {@const sorts = col.sortable !== false}
  <div class="relative" data-header-col={col.id} role="columnheader" aria-sort={sorts ? ariaSort(col.id) : undefined}>
    <!-- div rather than button: native drag-and-drop does not start from a <button>. -->
    <div
      {...sorts ? {role: "button", tabindex: 0} : {}}
      onclick={() => sorts && toggleSort(col.id)}
      onkeydown={(e) => { if (sorts && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); toggleSort(col.id); } }}
      oncontextmenu={(e) => { e.preventDefault(); headerCtxMenu = {x: e.clientX, y: e.clientY, id: col.id, name: col.name}; }}
      class="flex items-center gap-1 px-1 hover:text-fg transition-colors duration-700 text-left w-full cursor-grab active:cursor-grabbing select-none
        {compact ? 'py-1' : 'py-2'} {sorted && sortFlash ? 'text-accent' : ''} {col.alignHeader ? (col.align === 'right' ? 'justify-end' : col.align === 'center' ? 'justify-center' : '') : ''}"
      title={sorted && store.provisional ? `Rows are in load order; sorted by ${col.name} when loading finishes` : undefined}
      data-sort-pending={sorted && store.provisional ? "" : undefined}
    >
      {col.name}
      {#if sort && sorted}
        {#if sort.descending}
          <ArrowDown size={10} class={store.provisional ? "opacity-40" : ""} />
        {:else}
          <ArrowUp size={10} class={store.provisional ? "opacity-40" : ""} />
        {/if}
      {:else if sorts}
        <ArrowUpDown size={10} class="opacity-30" />
      {/if}
    </div>
    {#if !isLast}
      <div
        draggable={false}
        role="presentation"
        class="absolute right-0 top-0 bottom-0 w-1 cursor-col-resize bg-border/50 hover:bg-accent/70 z-20"
        use:resizeHandle={col}
        ondblclick={() => autoFit(col.id)}
      ></div>
    {/if}
  </div>
{/snippet}

{#snippet skeletonRow(index: number, top: number)}
  <div
    role="row"
    aria-rowindex={index + 2}
    aria-busy="true"
    data-skeleton={index}
    class="absolute left-0 min-w-full flex items-center border-b border-border/40"
    style="top: {top}px; height: {rowHeight}px;"
  >
    <div class="grid {stickyPinned ? 'sticky left-0' : ''} z-10 pl-2 h-full items-center bg-bg" style="grid-template-columns: {pinnedGridCols}">
      {#each Array(prefixGridCols.length + pinnedColumns.length) as _, j}
        <div role="gridcell" class="px-1"><div class="h-3 rounded bg-surface-hover animate-pulse" style="width: {50 + ((index + j) % 4) * 10}%"></div></div>
      {/each}
    </div>
    <div class="grid flex-1 pr-2 h-full items-center" style="grid-template-columns: {mainGridCols}">
      {#each Array(liveMainColumns.length + suffixGridCols.length) as _, j}
        <div role="gridcell" class="px-1"><div class="h-3 rounded bg-surface-hover animate-pulse" style="width: {40 + ((index + j) % 5) * 10}%"></div></div>
      {/each}
    </div>
  </div>
{/snippet}

<div class="flex flex-col h-full overflow-hidden isolate">
  {#if toolbar}
    <div class="flex items-center gap-2 px-3 py-2 border-b border-border shrink-0">
      {@render toolbar()}
    </div>
  {/if}

  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <div
    bind:this={scrollEl}
    id={gridId}
    class="flex-1 overflow-auto focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent/60"
    style="overflow-anchor: none"
    role="grid"
    aria-label={label}
    aria-rowcount={total + 1}
    aria-colcount={colCount}
    aria-busy={store.pendingQuery || !store.loaded}
    aria-activedescendant={activeRendered && store.rowAt(activeIndex) ? `${gridId}-row-${activeIndex}` : undefined}
    tabindex="0"
    onscroll={onScroll}
    onkeydown={onKeydown}
    onpointermove={onPointerMove}
    onpointerleave={onPointerLeave}
    onpointerdown={() => { keyboard = false; }}
    onfocusin={() => { focused = true; store.pinChanged(); }}
    onfocusout={() => { focused = false; store.pinChanged(); }}
  >
    <div
      bind:this={headerEl}
      role="row"
      aria-rowindex={1}
      class="flex sticky top-0 z-20 bg-bg text-xs font-semibold uppercase tracking-wider text-muted border-b border-border min-w-full"
    >
      <div class="grid sticky left-0 z-30 bg-bg pl-2" style="grid-template-columns: {pinnedGridCols}">
        {#if headerPrefix}
          {@render headerPrefix()}
        {/if}
        {#each pinnedColumns as col, i (col.id)}
          {@render headerCell(col, mainColumns.length === 0 && i === pinnedColumns.length - 1)}
        {/each}
      </div>
      <div
        class="grid flex-1 pr-2"
        style="grid-template-columns: {mainGridCols}"
        use:dndzone={{items: liveMainColumns, type: "view-columns", flipDurationMs: 150, dropTargetStyle: {outline: "2px dashed currentColor"}, ...(onreorder ? {} : FIXED)}}
        onconsider={handleDndConsider}
        onfinalize={handleDndFinalize}
      >
        {#each liveMainColumns as col, i (col.id)}
          {@render headerCell(col, i === liveMainColumns.length - 1)}
        {/each}
        {#if headerSuffix}
          {@render headerSuffix()}
        {/if}
      </div>
    </div>

    {#if store.body === "status"}
      <div class="flex flex-col items-center justify-center py-12 gap-2" role="row" aria-rowindex={2}>
        <div role="gridcell" class="text-sm text-muted text-center max-w-md" data-status-message>
          <div class="font-medium text-fg">{status.label}</div>
          {#if status.message}<div>{status.message}</div>{/if}
        </div>
      </div>
    {:else if store.body === "skeleton"}
      <div class="relative" style="height: {8 * rowHeight}px">
        {#each Array(8) as _, i}
          {@render skeletonRow(i, i * rowHeight)}
        {/each}
      </div>
    {:else if store.body === "empty"}
      <div class="flex flex-col items-center justify-center py-12 gap-3" role="row" aria-rowindex={2}>
        <div role="gridcell" class="text-sm text-muted">{emptyMessage}</div>
        {#if emptyAction}
          {@render emptyAction()}
        {/if}
      </div>
    {:else}
      <div
        class="relative transition-opacity {dimmed ? 'opacity-60' : ''}"
        style="height: {layout.contentHeight}px;"
        data-dimmed={dimmed}
        role="presentation"
      >
        <div class="absolute inset-0 flex pointer-events-none min-w-full z-20" aria-hidden="true">
          <div class="grid {stickyPinned ? 'sticky left-0' : ''} pl-2 h-full" style="grid-template-columns: {pinnedGridCols}">
            {#each Array(prefixGridCols.length + pinnedColumns.length) as _}
              <div class="border-r border-dotted border-fg/25"></div>
            {/each}
          </div>
          <div class="grid flex-1 pr-2 h-full" style="grid-template-columns: {mainGridCols}">
            {#each Array(liveMainColumns.length + suffixGridCols.length) as _, j}
              <div class="border-r border-dotted border-fg/25" class:border-r-0={j === liveMainColumns.length + suffixGridCols.length - 1}></div>
            {/each}
          </div>
        </div>
        {#each drawnRows as item (item.slot)}
          {@const index = item.index}
          {@const row = store.rowAt(index)}
          {@const top = rowTop(index, rowHeight, virtualTop, actualTop)}
          {#if row}
            {@const selected = selectedRow?.(row) ?? false}
            <!-- Keys are handled on the grid, which tracks the active row through aria-activedescendant. -->
            <!-- svelte-ignore a11y_click_events_have_key_events -->
            <div
              role="row"
              tabindex="-1"
              id="{gridId}-row-{index}"
              aria-rowindex={index + 2}
              aria-selected={selected}
              data-row-index={index}
              data-uid={row.uid}
              class="absolute left-0 min-w-full flex items-center transition-colors group
                {selected ? 'bg-accent/10 border-l-2 border-accent' : 'hover:bg-surface-hover border-l-2 border-transparent'}
                {activeIndex === index ? "after:content-[''] after:absolute after:inset-0 after:z-10 after:pointer-events-none after:ring-1 after:ring-inset after:ring-accent/50" : ''}
                {onrowclick ? 'cursor-pointer' : ''}"
              style="top: {top}px; height: {rowHeight}px;"
              onclick={() => { activeIndex = index; scrollEl?.focus({preventScroll: true}); onrowclick?.(row, index) }}
              oncontextmenu={oncontextmenu ? (e) => { e.preventDefault(); e.stopPropagation(); activeIndex = index; oncontextmenu?.(e, row, index) } : undefined}
            >
              <div
                class="grid {stickyPinned ? 'sticky left-0' : ''} z-10 pl-2 h-full items-center transition-colors {selected ? 'bg-accent/10' : 'bg-bg group-hover:bg-surface-hover'}"
                style="grid-template-columns: {pinnedGridCols}"
              >
                {#if rowPrefix}
                  {@render rowPrefix({row, index})}
                {/if}
                {#each pinnedColumns as column (column.id)}
                  <div role="gridcell" class="px-1 truncate text-sm {alignClass(column)}" data-col={column.id}>
                    {@render cell({row, column, index})}
                  </div>
                {/each}
              </div>
              <div class="grid flex-1 pr-2 h-full items-center" style="grid-template-columns: {mainGridCols}">
                {#each liveMainColumns as column (column.id)}
                  <div role="gridcell" class="px-1 truncate text-sm {alignClass(column)}" data-col={column.id}>
                    {@render cell({row, column, index})}
                  </div>
                {/each}
                {#if rowSuffix}
                  {@render rowSuffix({row, index})}
                {/if}
              </div>
            </div>
          {:else}
            {@render skeletonRow(index, top)}
          {/if}
        {/each}
      </div>
    {/if}
  </div>
</div>

{#if headerCtxMenu}
  {@const menu = headerCtxMenu}
  <HeaderContextMenu
    x={menu.x}
    y={menu.y}
    columnName={menu.name}
    isPinned={pinnedSet.has(menu.id)}
    canHide={menu.id !== "Name" && !pinnedSet.has(menu.id)}
    onSort={(dir) => onsort?.(menu.id, dir === "desc")}
    onAutoFit={() => autoFit(menu.id)}
    onTogglePin={() => onTogglePin?.(menu.id)}
    onHide={() => onHide?.(menu.id)}
    onClose={() => { headerCtxMenu = null; }}
  />
{/if}
