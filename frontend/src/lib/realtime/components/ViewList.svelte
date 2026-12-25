<script lang="ts">
  import {Check, Columns3, Download, Eye, Minus, Trash2} from "lucide-svelte";
  import {create, toJsonString} from "@bufbuild/protobuf";
  import {onDestroy, onMount, untrack} from "svelte";
  import {push} from "svelte-spa-router";
  import {copyText} from "@klados/ui";
  import DeleteConfirmDialog from "$lib/components/DeleteConfirmDialog.svelte";
  import {ObjectFidelity, type Row, ViewQuerySchema} from "../../../gen/klados/v1/realtime_pb";
  import {DeleteResource, GetResource, GetResourceRaw} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
  import {paths} from "$lib/paths";
  import {outage} from "$lib/utils/connection";
  import {serverMessage} from "$lib/utils/errors";
  import {openLink} from "$lib/utils/links";
  import ColumnPicker from "$lib/components/ColumnPicker.svelte";
  import SavedFilterDropdown from "$lib/components/SavedFilterDropdown.svelte";
  import SmartSearch from "$lib/components/SmartSearch.svelte";
  import ViewOptionsMenu from "$lib/components/ViewOptionsMenu.svelte";
  import Sparkline from "$lib/components/charts/Sparkline.svelte";
  import type {MetricResult} from "$lib/components/charts/types";
  import PluginMenuItems from "$lib/plugins/PluginMenuItems.svelte";
  import PluginMenuTemplates from "$lib/plugins/PluginMenuTemplates.svelte";
  import {slotRegistry} from "$lib/plugins/slots.svelte.js";
  import {preferencesStore} from "$lib/stores/preferences.svelte";
  import {descriptorRegistry} from "$lib/registry/index";
  import {registryLoaded} from "$lib/registry/loaded.svelte";
  import {rowActionsTrack} from "$lib/components/rowActions";
  import type {Suggestion} from "$lib/search/autocomplete";
  import type {SearchTerm} from "$lib/search/parser";
  import {bottomPanelStore} from "$lib/stores/bottom-panel.svelte";
  import {capabilitiesStore} from "$lib/stores/capabilities.svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {Rights} from "$lib/stores/rights.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {portForwardDialogStore} from "$lib/stores/portForwardDialog.svelte";
  import {fireShortcutAction} from "$lib/stores/shortcutActions";
  import {shortcutStore} from "$lib/stores/shortcuts.svelte";
  import {volumeBrowserStore} from "$lib/stores/volumeBrowser.svelte";
  import {itemToYaml} from "$lib/utils/yamlClipboard";
  import {type ExportFormat, exportView} from "$lib/utils/download";
  import type {Post} from "../bulk";
  import type {ControllerCell} from "../cells";
  import {markCached} from "../cache-marks";
  import type {RealtimeClient, Scheduler} from "../client";
  import {contextClient} from "../index";
  import {open} from "$lib/plugins/panels/handlers";
  import {renderer} from "$lib/plugins/panels/renderer.svelte";
  import type {TemplateEntry} from "$lib/plugins/template-entry";
  import type {Ref} from "$lib/plugins/ui/model";
  import {fitColumns} from "../column-fit";
  import {takeSearch} from "../list-search";
  import type {RowPreview} from "../row-preview";
  import {facetSuggestions, filterColumns, filterTerms, type FilterTermInit, suggestionRequest} from "../search";
  import {cellIds, NAME_COLUMN, ViewColumns} from "../view-columns.svelte";
  import {showSelection, ViewSelection} from "../view-selection.svelte";
  import {type ListQuery, toViewQuery, ViewStore} from "../view-store.svelte";
  import ViewBulkBar from "./ViewBulkBar.svelte";
  import ViewCell from "./ViewCell.svelte";
  import ViewStatusChip from "./ViewStatusChip.svelte";
  import ViewTable from "./ViewTable.svelte";

  type K8sObject = Record<string, unknown> & {kind?: string; metadata?: {name?: string; namespace?: string; uid?: string}};

  let {
    contextName,
    gvr,
    namespaces = [],
    clusterScoped = false,
    client = contextClient(),
    scheduler,
    searchDebounceMs = 150,
    selectedUid = null,
    onselect,
    onopenowner,
    onopenresource,
    sparklineGvrs = [],
    sparklineData = {},
    sparklineColumns = [],
    onSparklineToggle,
    scrollCap,
    bulkPost,
    exporter = exportView,
  }: {
    contextName: string;
    gvr: string;
    namespaces?: string[];
    clusterScoped?: boolean;
    client?: RealtimeClient;
    scheduler?: Pick<Scheduler, "frame" | "setTimeout">;
    searchDebounceMs?: number;
    selectedUid?: string | null;
    onselect?: (row: Row, fetchObject: () => Promise<K8sObject | undefined>, preview: RowPreview) => void;
    onopenowner?: (ref: {apiVersion: string; kind: string; name: string; uid: string}, namespace: string) => void;
    onopenresource?: (gvr: string, namespace: string, name: string) => void;
    sparklineGvrs?: string[];
    sparklineData?: Record<string, MetricResult[]>;
    sparklineColumns?: string[];
    onSparklineToggle?: (columns: string[]) => void;
    scrollCap?: number;
    bulkPost?: Post;
    exporter?: (queryJson: string, format: ExportFormat) => Promise<void>;
  } = $props();

  const POD_OWNER_GVRS = new Set([
    "apps.v1.deployments",
    "apps.v1.statefulsets",
    "apps.v1.daemonsets",
    "apps.v1.replicasets",
    "batch.v1.jobs",
    "batch.v1.cronjobs",
  ]);

  /** The kinds whose ports can be forwarded, as in the native client (internal/ui/shell/forwards.go). */
  const FORWARD_GVRS = new Set(["core.v1.pods", "core.v1.services", ...POD_OWNER_GVRS].filter((kind) => kind !== "batch.v1.cronjobs"));

  const store = untrack(() => new ViewStore({client, scheduler}));
  const columns = new ViewColumns();
  const selection = new ViewSelection(store);
  export const view = {store, selection, columns};

  let searchQuery = $state(untrack(() => takeSearch(contextName, gvr)));
  let searchTerms = $state<SearchTerm[]>([]);
  let appliedTerms = $state<FilterTermInit[]>([]);
  let now = $state(Date.now());
  let ctxMenu = $state<{x: number; y: number; row: Row} | null>(null);
  let ctxMenuEl = $state<HTMLDivElement | null>(null);
  let ctxMenuHeight = $state(0);
  let columnMenuOpen = $state(false);
  let viewMenuOpen = $state(false);
  let exportMenuOpen = $state(false);
  let deleteTarget = $state<{namespace: string; name: string} | null>(null);
  let confirmOpen = $state(false);

  // Helm releases, which klados makes of Secrets, are changed on their page.
  const canMutate = $derived(clusterStore.canMutate() && !(registryLoaded() && descriptorRegistry.get(gvr).isVirtual));
  const isPod = $derived(gvr === "core.v1.pods");
  const canForward = $derived(capabilitiesStore.portForwarding && FORWARD_GVRS.has(gvr));
  const canViewLogs = $derived(isPod || POD_OWNER_GVRS.has(gvr));
  const canOpenTerminal = $derived(isPod && canMutate);
  // Of the row whose menu is open.
  const rights = new Rights(() =>
    ctxMenu
      ? {
          context: contextName,
          gvr,
          objects: [{namespace: ctxMenu.row.namespace, name: ctxMenu.row.name}],
          actions: ["delete", "exec", "logs", "forward-port", "browse-volume"],
        }
      : null,
  );
  const status = $derived({...store.shownStatus, ...outage(clusterStore.connectionStatus[contextName], store.shownStatus.phase, "rows")});
  const details = $derived(store.details);
  // For metadata-only rows only (Row.fidelity): a server that does not send
  // it leaves every pending cell neutral rather than guess why it waits.
  const cellDetails = $derived(!details ? undefined : details.kind === "loading" ? "loading" : "not-loaded");
  const sortName = $derived(columns.sort ? (columns.visible.find((c) => c.id === columns.sort?.columnId)?.name ?? columns.sort.columnId) : "namespace and name");

  // "Sorted" for a moment once the requested sort replaces the load order.
  let sortCue = $state(false);
  let lastSortApplied = untrack(() => store.sortApplied);
  $effect(() => {
    const n = store.sortApplied;
    if (n === lastSortApplied) {
      return;
    }
    lastSortApplied = n;
    sortCue = true;
    const t = setTimeout(() => {
      sortCue = false;
    }, 2500);
    return () => clearTimeout(t);
  });

  onMount(() => {
    const id = setInterval(() => {
      now = Date.now();
    }, 1000);
    return () => clearInterval(id);
  });

  const columnKey = $derived(
    JSON.stringify([preferencesStore.prefs.userColumns?.[gvr], registryLoaded() && descriptorRegistry.get(gvr).columns, slotRegistry.getListColumns(gvr).map((c) => c.columnId), slotRegistry.getTemplates("listColumn", gvr).map((t) => [t.key, t.column])]),
  );
  $effect(() => {
    void columnKey;
    untrack(() => void columns.load(gvr));
  });

  onDestroy(() => store.close());

  // The kind's columns, hidden ones too: a filter holds whatever is shown.
  const searchColumns = $derived(filterColumns(columns.all.map((e) => e.col).filter((c) => c.id !== NAME_COLUMN)));

  $effect(() => {
    const terms = searchTerms;
    const t = setTimeout(() => {
      appliedTerms = filterTerms(terms, searchColumns);
    }, searchDebounceMs);
    return () => clearTimeout(t);
  });

  const columnIds = $derived.by(() => {
    const ids = new Set(columns.visible.flatMap(cellIds).sort());
    if (ids.has(NAME_COLUMN)) {
      ids.add(`${NAME_COLUMN}:health`);
    }
    return [...ids];
  });

  const query = $derived<ListQuery | undefined>(
    columns.ready
      ? {
          context: contextName,
          gvr,
          namespaces: clusterScoped ? [] : [...namespaces],
          terms: appliedTerms,
          sort: columns.viewSort,
          columnIds,
        }
      : undefined,
  );

  $effect(() => {
    const q = query;
    if (q) {
      untrack(() => store.open(q));
    }
  });

  $effect(() => {
    void store.scopeKey;
    void store.matchKey;
    untrack(() => selection.sync());
  });

  function closeOnClick(close: () => void): () => void {
    const timer = setTimeout(() => window.addEventListener("click", close, {once: true}), 0);
    return () => {
      clearTimeout(timer);
      window.removeEventListener("click", close);
    };
  }

  $effect(() => {
    if (columnMenuOpen) {
      return closeOnClick(() => {
        columnMenuOpen = false;
      });
    }
  });

  $effect(() => {
    if (exportMenuOpen) {
      return closeOnClick(() => {
        exportMenuOpen = false;
      });
    }
  });

  function exportList(format: ExportFormat) {
    exportMenuOpen = false;
    const q = store.query;
    if (q) {
      void exporter(toJsonString(ViewQuerySchema, create(ViewQuerySchema, toViewQuery(q))), format);
    }
  }

  $effect(() => {
    if (viewMenuOpen) {
      return closeOnClick(() => {
        viewMenuOpen = false;
      });
    }
  });

  $effect(() => {
    if (!ctxMenu) {
      return;
    }
    const close = () => {
      ctxMenu = null;
    };
    window.addEventListener("click", close, {once: true});
    return () => window.removeEventListener("click", close);
  });

  // Keeps the menu inside the viewport when opened near its right or bottom edge.
  $effect(() => {
    if (!(ctxMenu && ctxMenuEl)) {
      return;
    }
    void ctxMenuHeight;
    const rect = ctxMenuEl.getBoundingClientRect();
    const maxX = window.innerWidth - rect.width - 8;
    const maxY = window.innerHeight - rect.height - 8;
    if (ctxMenu.x > maxX || ctxMenu.y > maxY) {
      ctxMenu = {
        ...ctxMenu,
        x: Math.max(0, Math.min(ctxMenu.x, maxX)),
        y: Math.max(0, Math.min(ctxMenu.y, maxY)),
      };
    }
  });

  $effect(() => showSelection({context: contextName, gvr, selection}));

  onMount(() => {
    shortcutStore.register({
      id: "delete-selected",
      keys: "Delete",
      description: "Delete selected resources",
      category: "Resources",
      action: () => fireShortcutAction("deleteSelected"),
    });
    shortcutStore.register({
      id: "select-all",
      keys: "Control+a",
      description: "Select / deselect all",
      category: "Resources",
      action: () => toggleSelectAll(),
    });
    shortcutStore.register({
      id: "copy-resource-names",
      keys: "Control+Shift+C",
      description: "Copy selected resource names",
      category: "Resources",
      action: () => void copySelectedNames(),
    });
    return () => {
      shortcutStore.unregister("delete-selected");
      shortcutStore.unregister("select-all");
      shortcutStore.unregister("copy-resource-names");
    };
  });

  const headerState = $derived(
    selection.allMatching && selection.count === store.total && store.total > 0 ? "all" : selection.empty ? "none" : "some",
  );

  function toggleSelectAll() {
    if (selection.empty) {
      selection.selectAll();
    } else {
      selection.clear();
    }
  }

  async function copySelectedNames() {
    if (selection.empty) {
      return;
    }
    try {
      const names = (await selection.resolve()).map((k) => k.name).filter(Boolean);
      if (names.length > 0) {
        await copyText(names.join("\n"));
        notificationStore.push(`Copied ${names.length} name${names.length > 1 ? "s" : ""}`, "info");
      }
    } catch (e) {
      notificationStore.push(`Failed to copy names: ${serverMessage(e)}`, "error");
    }
  }

  async function fetchObject(row: Row): Promise<K8sObject | undefined> {
    try {
      const [obj] = await store.fetchObjects([row.rowId]);
      if (!obj || obj.unavailable || obj.objectJson.length === 0) {
        notificationStore.push(`${row.name} is no longer available`, "error");
        return undefined;
      }
      if (obj.fidelity === ObjectFidelity.METADATA) {
        // Only its metadata is cached (a metadata-first load); this one action reads the whole object.
        return await readObject(row);
      }
      return markCached(JSON.parse(new TextDecoder().decode(obj.objectJson)) as K8sObject);
    } catch (e) {
      notificationStore.push(`Failed to load ${row.name}: ${serverMessage(e)}`, "error");
      return undefined;
    }
  }

  /**
   * The whole object from the API server: the cache's copy has Secret values and binaryData blanked.
   * read is GetResourceRaw for YAML (no computed fields), GetResource for the detail panels.
   */
  async function readObject(row: Row, read: typeof GetResource = GetResource): Promise<K8sObject | undefined> {
    try {
      const whole = (await read(contextName, gvr, row.namespace, row.name)) as K8sObject | null;
      if (!whole) {
        notificationStore.push(`${row.name} is no longer available`, "error");
        return undefined;
      }
      return whole;
    } catch (e) {
      notificationStore.push(`Failed to load ${row.name}: ${serverMessage(e)}`, "error");
      return undefined;
    }
  }

  function rowPreview(row: Row): RowPreview {
    return {
      uid: row.uid,
      namespace: row.namespace,
      name: row.name,
      cells: columns.visible
        .filter((c) => !c.plugin && !c.template)
        .map((c) => ({
          column: $state.snapshot(c),
          cell: store.cell(row, c.id),
          health: c.id === NAME_COLUMN ? store.cell(row, `${NAME_COLUMN}:health`) : undefined,
        })),
    };
  }

  const objectOf = (row: Row) => ({context: contextName, gvr, namespace: row.namespace, name: row.name, onopenresource});

  // What a ref, a link or a label in a template column does.
  const valueHandlers = {
    onopen: (ref: Ref, e: MouseEvent) => open({context: contextName, onopenresource}, ref, e.ctrlKey || e.metaKey),
    onexternal: (url: string) => void openLink(url),
    oncopy: copyText,
    onfilter: (_gvr: string, key: string, value: string) => {
      searchQuery = `label:${key}=${value} `;
    },
  };

  function press(row: Row, entry: TemplateEntry) {
    renderer.use()?.runCell({entry, at: objectOf(row), uid: row.uid, client, label: entry.column?.onClick?.label ?? entry.label});
  }

  // menuRow derives from ctxMenu, so a menu action reads its row before closing the menu.
  function fromMenu(action: (row: Row, e: MouseEvent) => void): (e: MouseEvent) => void {
    return (e) => {
      const row = ctxMenu?.row;
      ctxMenu = null;
      if (row) {
        action(row, e);
      }
    };
  }

  async function openPanel(row: Row, kind: "yaml" | "logs" | "aggregate-logs" | "terminal", container?: string) {
    // The YAML tab reads the object itself (LiveYamlEditor), so it carries no copy of it.
    const obj = kind === "yaml" ? {kind: descriptorRegistry.get(gvr).kind ?? "", metadata: {name: row.name, namespace: row.namespace, uid: row.uid}} : await fetchObject(row);
    if (!obj) {
      return;
    }
    bottomPanelStore.addTab({
      kind,
      container,
      resourceKind: typeof obj.kind === "string" ? obj.kind : "",
      resourceName: row.name,
      ctxName: contextName,
      gvr,
      namespace: row.namespace,
      name: row.name,
      obj,
    });
  }

  function forwardPort({namespace, name}: Row) {
    portForwardDialogStore.target = {context: contextName, gvr, namespace, name, port: 0};
  }

  // One facet request in flight: the Session caps requests and has no cancel, so keystrokes
  // that are superseded while one runs never go out.
  let facetSeq = 0;
  let facetInFlight: Promise<unknown> | undefined;

  async function suggest(value: string): Promise<Suggestion[]> {
    const req = suggestionRequest(value, searchColumns);
    const seq = ++facetSeq;
    if ("static" in req) {
      return req.static;
    }
    while (facetInFlight) {
      await facetInFlight.catch(() => undefined);
      if (seq !== facetSeq) {
        return [];
      }
    }
    const pending = store.facets([req.facet]);
    facetInFlight = pending;
    try {
      const [result] = await pending;
      return (req.as ?? facetSuggestions)(result);
    } finally {
      facetInFlight = undefined;
    }
  }

  function requestDelete(row: Row) {
    deleteTarget = {namespace: row.namespace, name: row.name};
    confirmOpen = true;
  }

  async function confirmDelete() {
    if (!deleteTarget) {
      return;
    }
    const {namespace, name} = deleteTarget;
    try {
      await DeleteResource(contextName, gvr, namespace, name);
      notificationStore.push(`Deleted ${name}`, "success");
    } catch (e: unknown) {
      notificationStore.push(`Failed to delete: ${serverMessage(e)}`, "error");
    }
    deleteTarget = null;
  }

  function onOwner(row: Row, ref: ControllerCell) {
    onopenowner?.({...ref, uid: ""}, row.namespace);
  }

  // Across namespaces the pods are keyed "namespace/name".
  function sparklinePoints(row: Row, metric: string): {t: number; v: number}[] {
    return (sparklineData[`${row.namespace}/${row.name}`] ?? sparklineData[row.name])?.find((m) => m.name === metric)?.series?.[0]?.points ?? [];
  }

  const prefixGridCols = $derived(canMutate ? ["36px"] : []);
  const suffixGridCols = $derived([...sparklineColumns.map(() => "80px"), rowActionsTrack(canMutate ? 1 : 0)]);
  const hasFilters = $derived(searchTerms.length > 0);
  const items = $derived(`${store.total.toLocaleString()} ${store.total === 1 ? "item" : "items"}`);
  const announcement = $derived(store.loaded ? `${items}, ${status.label}` : status.label);
</script>

<ViewTable
  {store}
  columns={columns.visible}
  fit={(shown, room) => fitColumns(shown, columns.all.map((e) => e.col.id), room, namespaces.length === 1)}
  pinnedIds={columns.pinnedIds()}
  sort={columns.sort}
  compact={columns.compact}
  label="{gvr.split('.').at(-1) ?? gvr} list"
  emptyMessage={hasFilters ? "No resources match these filters" : "No resources found"}
  {prefixGridCols}
  {suffixGridCols}
  {scrollCap}
  selectedRow={(row) => row.uid === selectedUid}
  onrowclick={onselect ? (row) => onselect?.(row, () => fetchObject(row), rowPreview(row)) : undefined}
  oncontextmenu={(e, row) => { ctxMenu = {x: e.clientX, y: e.clientY, row}; }}
  ontoggle={canMutate ? (row, index, shift) => { if (shift) { void selection.selectRange(index) } else { selection.toggle(row, index) } } : undefined}
  onsort={(id, descending) => columns.setSort(id, descending)}
  onresize={(id, width) => columns.resize(id, width)}
  onreorder={(ids) => columns.reorder(ids)}
  onTogglePin={(id) => columns.setPinned(id, !columns.isPinned(id))}
  onHide={(id) => columns.setVisible(id, false)}
>
  {#snippet toolbar()}
    <SmartSearch items={[]} {suggest} bind:value={searchQuery} ontermschange={(t) => { searchTerms = t }} />
    <SavedFilterDropdown {gvr} {contextName} currentQuery={searchQuery} onapply={(q) => { searchQuery = q }} />
    <span class="text-xs text-muted tabular-nums" data-total>{items}</span>
    <ViewStatusChip {status} />
    {#if store.detailsOnDemand}
      <button
        type="button"
        onclick={() => store.loadDetails()}
        disabled={store.detailsRequested}
        class="px-2 py-0.5 text-xs rounded border border-border hover:bg-surface-hover transition-colors disabled:opacity-50 disabled:cursor-default"
        title="Load the whole objects, for the columns that need them"
      >Load details</button>
    {/if}
    {#if store.provisional && store.total > 0}
      <span
        class="text-xs text-muted italic"
        data-provisional
        title={details?.kind === "loading"
          ? `Rows stay in the order they loaded while their details fill in. Sorted by ${sortName} when the details have loaded.`
          : `Rows are shown in the order they load, so new ones only appear below. Sorted by ${sortName} when loading finishes.`}
      >in load order</span>
    {:else if sortCue}
      <span class="text-xs text-accent" data-sort-applied>sorted by {sortName}</span>
    {/if}
    <span class="sr-only" role="status" aria-live="polite">{announcement}</span>
    <div class="relative">
      <button
        type="button"
        onclick={() => columnMenuOpen = !columnMenuOpen}
        class="p-1 rounded hover:bg-surface-hover transition-colors"
        title="Manage columns"
        aria-label="Manage columns"
      >
        <Columns3 size={14} />
      </button>
      {#if columnMenuOpen}
        <ColumnPicker
          visibleColumns={columns.visible}
          allColumns={columns.all}
          pinnedNames={columns.visible.filter((c) => columns.isPinned(c.id)).map((c) => c.name)}
          onToggle={(name, visible) => { const c = columns.all.find((e) => e.col.name === name); if (c) columns.setVisible(c.col.id, visible) }}
          onReset={() => columns.reset()}
        />
      {/if}
    </div>
    <div class="relative">
      <button
        type="button"
        onclick={() => exportMenuOpen = !exportMenuOpen}
        class="p-1 rounded hover:bg-surface-hover transition-colors"
        title="Export the filtered list"
        aria-label="Export"
        disabled={store.total === 0}
      >
        <Download size={14} />
      </button>
      {#if exportMenuOpen}
        <div class="absolute right-0 top-full mt-1 z-50 rounded-md border border-border bg-surface shadow-lg py-1 min-w-[100px]" role="menu">
          <button type="button" role="menuitem" class="block w-full text-left px-3 py-1.5 text-sm hover:bg-surface-hover" onclick={() => exportList("yaml")}>YAML</button>
          <button type="button" role="menuitem" class="block w-full text-left px-3 py-1.5 text-sm hover:bg-surface-hover" onclick={() => exportList("json")}>JSON</button>
        </div>
      {/if}
    </div>
    <div class="relative">
      <button
        type="button"
        onclick={() => viewMenuOpen = !viewMenuOpen}
        class="p-1 rounded hover:bg-surface-hover transition-colors"
        title="View options"
        aria-label="View options"
      >
        <Eye size={14} />
      </button>
      {#if viewMenuOpen}
        <ViewOptionsMenu
          compact={columns.compact}
          onCompactChange={(v) => columns.setCompact(v)}
          hasSparklines={sparklineGvrs.includes(gvr)}
          {sparklineColumns}
          {onSparklineToggle}
        />
      {/if}
    </div>
  {/snippet}

  {#snippet emptyAction()}
    {#if hasFilters}
      <button
        type="button"
        onclick={() => { searchQuery = ''; searchTerms = []; }}
        class="px-3 py-1.5 text-sm border border-border rounded hover:bg-surface-hover transition-colors"
      >
        Clear filters
      </button>
    {/if}
  {/snippet}

  {#snippet headerPrefix()}
    {#if canMutate}
      <div role="columnheader" class="flex items-center justify-center {columns.compact ? 'py-1' : 'py-2'}">
        <button
          type="button"
          onclick={toggleSelectAll}
          class="w-4 h-4 rounded border border-border flex items-center justify-center hover:border-accent transition-colors
            {headerState !== 'none' ? 'bg-accent border-accent' : ''}"
          aria-label={selection.empty ? `Select all ${store.total.toLocaleString()} matching` : "Clear selection"}
          aria-checked={headerState === "all" ? "true" : headerState === "some" ? "mixed" : "false"}
          role="checkbox"
          data-select-all
        >
          {#if headerState === "all"}
            <Check size={10} class="text-accent-fg" />
          {:else if headerState === "some"}
            <Minus size={10} class="text-accent-fg" />
          {/if}
        </button>
      </div>
    {/if}
  {/snippet}

  {#snippet headerSuffix()}
    {#each sparklineColumns as scol}
      <div role="columnheader" class="{columns.compact ? 'py-1' : 'py-2'} px-1">{scol}</div>
    {/each}
    <div role="columnheader" aria-label="Actions"></div>
  {/snippet}

  {#snippet rowPrefix({row, index})}
    {#if canMutate}
      {@const selected = selection.isSelected(row.uid)}
      <div role="gridcell" class="flex items-center justify-center">
        <button
          type="button"
          role="checkbox"
          aria-checked={selected}
          onclick={(e) => { e.stopPropagation(); if (e.shiftKey) { void selection.selectRange(index) } else { selection.toggle(row, index) } }}
          class="w-4 h-4 rounded border border-border flex items-center justify-center hover:border-accent transition-colors
            {selected ? 'bg-accent border-accent' : ''}"
          aria-label="{selected ? 'Deselect' : 'Select'} {row.name}"
        >
          {#if selected}
            <Check size={10} class="text-accent-fg" />
          {/if}
        </button>
      </div>
    {/if}
  {/snippet}

  {#snippet cell({row, column})}
    <ViewCell
      cell={store.cell(row, column.id)}
      {column}
      {now}
      health={column.id === NAME_COLUMN ? store.cell(row, `${NAME_COLUMN}:health`) : undefined}
      onnamespace={(ns) => clusterStore.setNamespaces(contextName, [ns])}
      onowner={onopenowner ? (ref) => onOwner(row, ref) : undefined}
      ownerResolvable={(ref) => !!clusterStore.resolveOwnerGVR(ref.apiVersion, ref.kind)}
      onlogs={(container) => void openPanel(row, "logs", container)}
      pluginHost={column.plugin || column.template ? {row, store, gvr, context: contextName} : undefined}
      valueHandlers={column.template && {...valueHandlers, onaction: () => column.entry && press(row, column.entry)}}
      details={row.fidelity === ObjectFidelity.METADATA ? cellDetails : undefined}
    />
  {/snippet}

  {#snippet rowSuffix({row})}
    {#each sparklineColumns as scol}
      <div role="gridcell" class="px-1 flex items-center overflow-hidden">
        {#if store.total > 200}
          <span class="text-xs text-muted" title="Sparklines disabled for >200 resources">Too many</span>
        {:else}
          {@const pts = sparklinePoints(row, scol)}
          {#if pts.length > 0}
            <Sparkline points={pts} height={20} />
          {:else}
            <div style="height: 20px;"></div>
          {/if}
        {/if}
      </div>
    {/each}
    <div role="gridcell" class="flex items-center justify-end gap-1">
      {#if canMutate}
        <button
          type="button"
          onclick={(e) => { e.stopPropagation(); requestDelete(row) }}
          class="p-1 rounded opacity-0 focus-visible:opacity-100 group-hover:opacity-60 hover:!opacity-100 hover:text-destructive transition-all"
          title="Delete"
          aria-label="Delete {row.name}"
        >
          <Trash2 size={13} />
        </button>
      {/if}
    </div>
  {/snippet}
</ViewTable>

<ViewBulkBar {selection} {contextName} {gvr} {canMutate} post={bulkPost} />

{#if ctxMenu}
  {@const menuRow = ctxMenu.row}
  <div
    bind:this={ctxMenuEl}
    bind:offsetHeight={ctxMenuHeight}
    class="fixed z-50 bg-surface border border-border rounded shadow-lg py-1 min-w-36"
    style="left:{ctxMenu.x}px; top:{ctxMenu.y}px"
    role="menu"
    tabindex="-1"
    onclick={(e) => e.stopPropagation()}
    onkeydown={(e) => { if (e.key === 'Escape') ctxMenu = null; e.stopPropagation() }}
  >
    <button type="button" role="menuitem" class="w-full text-left px-3 py-1.5 text-sm hover:bg-surface-hover" onclick={() => { void copyText(menuRow.name); notificationStore.push("Copied name", "info"); ctxMenu = null }}>Copy name</button>
    <button
      type="button"
      role="menuitem"
      class="w-full text-left px-3 py-1.5 text-sm hover:bg-surface-hover"
      onclick={fromMenu(async (row) => { const obj = await readObject(row, GetResourceRaw); if (obj) { await copyText(itemToYaml(obj)); notificationStore.push("Copied YAML", "info") } })}
    >Copy YAML</button>
    <button type="button" role="menuitem" class="w-full text-left px-3 py-1.5 text-sm hover:bg-surface-hover" onclick={fromMenu((row) => void openPanel(row, "yaml"))}>View YAML</button>
    {#if canViewLogs}
      <div class="border-t border-border my-1"></div>
      <button type="button" role="menuitem" class="w-full text-left px-3 py-1.5 text-sm hover:bg-surface-hover disabled:opacity-40 disabled:cursor-not-allowed" disabled={!!rights.why("logs")} title={rights.why("logs")} onclick={fromMenu((row) => void openPanel(row, isPod ? "logs" : "aggregate-logs"))}>View logs</button>
    {/if}
    {#if canOpenTerminal}
      <button type="button" role="menuitem" class="w-full text-left px-3 py-1.5 text-sm hover:bg-surface-hover disabled:opacity-40 disabled:cursor-not-allowed" disabled={!!rights.why("exec")} title={rights.why("exec")} onclick={fromMenu((row) => void openPanel(row, "terminal"))}>Open terminal</button>
    {/if}
    {#if canForward}
      <button type="button" role="menuitem" class="w-full text-left px-3 py-1.5 text-sm hover:bg-surface-hover disabled:opacity-40 disabled:cursor-not-allowed" disabled={!!rights.why("forward-port")} title={rights.why("forward-port")} onclick={fromMenu((row) => forwardPort(row))}>Forward a port…</button>
    {/if}
    <PluginMenuItems
      {gvr}
      ref={{context: contextName, gvr, namespace: menuRow.namespace, name: menuRow.name, uid: menuRow.uid}}
      onclose={() => { ctxMenu = null }}
      fetchObject={() => fetchObject(menuRow)}
      divider
    />
    {#if canMutate && gvr === "core.v1.persistentvolumeclaims"}
      <div class="border-t border-border my-1"></div>
      <button
        type="button"
        role="menuitem"
        class="w-full text-left px-3 py-1.5 text-sm hover:bg-surface-hover disabled:opacity-40 disabled:cursor-not-allowed" disabled={!!rights.why("browse-volume")} title={rights.why("browse-volume")}
        onclick={fromMenu((row, e) => void volumeBrowserStore.spawn(contextName, row.namespace, row.name, {shiftHeld: e.shiftKey}))}
      >Browse Volume</button>
    {/if}
    {#if canMutate}
      <div class="border-t border-border my-1"></div>
      <button type="button" role="menuitem" class="w-full text-left px-3 py-1.5 text-sm text-destructive hover:bg-surface-hover disabled:opacity-40 disabled:cursor-not-allowed" disabled={!!rights.why("delete")} title={rights.why("delete")} onclick={fromMenu((row) => requestDelete(row))}>Delete</button>
    {/if}
    <PluginMenuTemplates at={objectOf(menuRow)} {client} onclose={() => { ctxMenu = null }} />
  </div>
{/if}

<DeleteConfirmDialog
  bind:open={confirmOpen}
  {gvr}
  {contextName}
  namespace={deleteTarget?.namespace ?? ""}
  name={deleteTarget?.name ?? ""}
  onconfirm={confirmDelete}
/>
