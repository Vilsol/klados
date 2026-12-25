# Plan: the realtime engine as the default, then one pipeline

**Status (2026-12-02): approved by the owner, "all as recommended".** That covers the four stages, every recommendation in section 5 (decisions 1 to 13, including the section 18 questions 8, 9, 10 and 12 of `docs/REALTIME_REDESIGN.md`) and option (a) for CRD columns (task A0: the server derives descriptors from discovery, one per GVR, the first connected context's printer columns win). B1 (YAML edits saving the stripped cached object) is being fixed ahead of stage A as an urgent data-loss fix, so tasks A1 and A2 start after it merges and no longer carry item (1). Stage D starts only after the owner's soak and an explicit go.

**B1 done (2026-12-02):** the new list engine is the default. `experimental.newListEngine` is a `*bool`: absent or `true` loads as on, `false` as off. Settings stores off as `false` and on by removing the field (on is the default, so a config that turned it back on is the same as one that never touched it, and stage D has nothing to clean up); `GetConfig` always sends the resolved boolean, and the frontend also counts a missing field as on. The localStorage mirror is `"0"`/`"1"`, missing meaning on. The badge is gone from the list and event stream headers; the list roots carry `data-list-engine="realtime"` or `"classic"`, which the browser checks wait for. The fake cluster no longer forces the setting. The soak can start.

**Stage D done (2026-12-14), at the owner's go:** D1 to D4 merged. The old list pipeline (watcher, `ResourceStore`, the old pages, client-side CEL and cel-js, the old-path `PluginEnricher`, the old Helm watch), the engine setting and the contextual autocomplete preference are deleted, with the RPCs `StartWatch`, `StopWatch`, `GetEvents`, `SetNewListEngine` and `SetContextualAutocomplete`. A config file that still has `experimental.newListEngine` or `contextualAutocomplete` loads and loses the field on the next save. Kept on purpose: the "Not worth doing now" list below. What remains is the optional stage C.

**This is the record of that work.** The files, gaps and line numbers below are those of `fc41f21`; much of it is gone. What is there now: `docs/REALTIME_REDESIGN.md`.

Branch read: `audit/wave-15` at `fc41f21`. Everything below comes from reading the code at that commit; nothing was built or run. Where a claim is "by reading" and has not been reproduced, it says so. Section numbers (§) refer to `docs/REALTIME_REDESIGN.md`.

Short version:

- **Stage A** (about 15 agent-hours, about 6 hours with three engineers). Fix two blocking problems, four small gaps, and move the last two consumers that are still on the old path.
- **Stage B** (about 3 agent-hours, plus 1 to 2 weeks of the owner using it). Turn the new engine on by default and keep the old one behind a setting.
- **Stage D** (about 15 agent-hours). Delete the old pipeline and the setting.
- **Stage C** (optional, about 5 agent-hours). Move topics onto the Session. It is not needed to reach one list pipeline, so it comes last and can be dropped.

Two blocking problems were found that the design does not mention:

- On the new engine, a YAML edit saves the stripped cached object, which wipes Secret values (B1).
- CRD printer columns do not exist on the server (B2).

---

## 1. Inventory

Categories:

- **(a)** Has a new-engine implementation, used when the setting is on.
- **(b)** Uses the new engine whether or not the setting is on.
- **(c)** Still uses old-pipeline code even with the setting on.
- **(d)** Is itself old-pipeline code, to delete.
- **(–)** Uses none of the listed pieces. It is listed because it was a named suspect or shares a component.

### 1.1 Frontend

| File | Uses | State | Notes |
|---|---|---|---|
| `routes/ResourceListRoute.svelte` | `experiments.newListEngine` switch | a | Picks `ViewListPage` or `ResourceListPage`. Collapses into the route at D. |
| `routes/ResourceListPage.svelte` | `ResourceStore`, `<ResourceList>`, `GetResource` for the drawer, `selectionStore`, `columnStore` | d | Old list page. Also serves Helm releases (`helm.v1.releases`), CRDs and unknown kinds when the setting is off. |
| `lib/realtime/components/ViewListPage.svelte` + `ViewList`, `ViewTable`, `ViewCell`, `ViewBulkBar`, `ViewBulkDialog`, `ViewStatusChip` | `ViewStore`, `ObjectStore`, `ViewSelection`, `ViewColumns` | a | New list page. Shows a "new list engine" badge (line 215) that must go at the flip. |
| `lib/components/ResourceList.svelte` | `evalExpr` (cells and client-side sort), `filterItems`, `<DataTable>`, `LegacyPluginCell`, `exportItems`, `selectionStore`, `columnStore`, `HealthBadge`, `ContainerSquares` | d, but also c | Two callers: the old list page, and **the port-forward page (unconditional)**. |
| `routes/portforwards/PortForwardPage.svelte` | `<ResourceList rowActions>` over a local array with a frontend-registered virtual descriptor (`_internal.v1.portforwards`), `columnStore`, `Events.On("portforward:{ctx}:updated")` | c | Uses no watch pipeline, but keeps `ResourceList`, `evalExpr` and cel-js alive. By reading, the old list also gives it selection checkboxes, the old bulk bar and a context menu with Copy YAML, View YAML and Delete (`DeleteResource` on a virtual GVR). Those make no sense for port-forwards. |
| `lib/components/DataTable.svelte` | generic table | – (stays) | Also used by `ViewEventStreamPage`, `ClusterList`, and the detail panels for Containers, Deployment, PDB, HPA, Node and Webhook. **Not deletable**, contrary to the brief's list. |
| `lib/stores/columns.svelte.ts` (`columnStore`) | name-keyed column prefs | – (stays) | `ViewEventStreamPage` uses it, so it is not deletable. `ViewColumns` uses the same per-GVR prefs, keyed by id, and ids equal names. |
| `lib/stores/resource.svelte.ts` (`ResourceStore`) | `ListResourcesWithVersion`, `StartWatch`/`StopWatch`, `watch:` / `:resync` / `status:` topics, `resourceCache` | d | |
| `lib/stores/resourceCache.svelte.ts` | filled by `ResourceStore` | d | Readers: the old `RelatedResourcesPanel`, and `TerminalPanel` (only in its not-followed branch). |
| `lib/stores/createResource.svelte.ts` | the Create dialog store, also named `createResourceStore` | – | Grep false positive: unrelated to `ResourceStore`. Stays. |
| `routes/EventStreamRoute.svelte` | switch | a | |
| `routes/EventStreamPage.svelte` | `ResourceStore` on `core.v1.events`, `DataTable`, `columnStore` | d | |
| `lib/realtime/components/ViewEventStreamPage.svelte` | `ViewObjects`, a severity filter as `cel:`, `DataTable`, `columnStore` | a | Shows only the newest `max_window_rows` (500) events, as "Newest N of M" (gap G7). |
| `routes/ResourceDetailRoute.svelte` | switch | a | |
| `routes/ResourceDetailPage.svelte` | one-shot `GetResource` | d | |
| `lib/realtime/components/detail/LiveResourceDetailPage.svelte`, `LiveResourceDetail.svelte` | `ObjectStore` (`WatchObject`), the `live-detail` context | a | Contains the YAML bug B1. |
| `lib/components/ResourceDetail.svelte` | `liveDetail()` context, panels map, YAML branch | a | Classic branches are deleted at D, and live becomes mandatory. |
| `lib/components/panels/OverviewPanel.svelte`, `ActionsToolbar.svelte` | `evalExpr` fallback when there is no live context | a | The fallback is d. |
| `lib/components/panels/EventsPanel.svelte` | `GetEvents` + `StartWatch(events, ns)` + `watch:` topic | d | Replaced by `LiveEventsPanel`, which has copied markup and **no direct tests**. |
| `lib/components/panels/PodDiagnosisBanner.svelte` | `GetEvents` + `StartWatch` + topic | d | Replaced by `LivePodDiagnosisBanner`, which has no direct tests. |
| `lib/components/panels/RelatedResourcesPanel.svelte` | `resourceCache.findByOwnerUID` | d | Replaced by `LiveRelatedPanel`: owner-UID views, only for the owner kinds in `KNOWN_CHILDREN` (Q9). |
| `lib/components/panels/TerminalPanel.svelte` | `resourceCache.findByNamespaceName` + 2 s `GetResource` polling while not followed | a (via `LivePodPanel`), d for the polling path | |
| `lib/components/BottomPanel.svelte`, `PanelWindow.svelte` (pop-outs) | one `experiments.newListEngine` branch each, for the logs and terminal tabs | a | YAML tabs in both take `tab.obj` (B1). Other tab kinds do not watch. |
| `lib/stores/cluster.svelte.ts` (namespace dropdown) | `startNamespaceWatch`: `LiveNamespaces` when on, otherwise `StartWatch(namespaces)` + topic | a, with the off branch d | Its other `Events.On` calls (`kubeconfigs:updated`, `status:`, `metadata:`, `cluster:{ctx}:permissions`) are small topics (Stage C). |
| `routes/ClusterOverview.svelte` | health topic: `subscribeTopic` on the Session when on, `Events.On` when off | a | No watch involved. |
| `lib/components/Header.svelte` | `Events.On("drain:...")`, namespace list from `clusterStore` | – / a | |
| `lib/components/CommandPalette.svelte` | `createResourceStore` (dialog), `focusedPVC()` | c (through `focusedPVC`) | |
| `lib/utils/focusedPVC.ts` | old `selectionStore` | c | With the new engine, "Browse volume" from the palette or its shortcut finds no selected PVC on a list. It works only on a detail page. |
| `lib/stores/selection.svelte.ts`, `lib/components/BulkActionBar.svelte`, `BulkDeleteDialog`, `BulkMetadataDialog`, `BulkScaleDialog` (mounted by `Layout.svelte`) | old selection and bulk actions | d | Empty while the new engine is on, because `ViewBulkBar` replaces them. |
| `lib/utils/export.ts` (`exportItems`) | client-side export of webview objects | d | Callers: `ResourceList` and `BulkActionBar` only. |
| `lib/components/HealthBadge.svelte`, `ContainerSquares.svelte` | old cells | d | Only `ResourceList` uses them. |
| `lib/components/SmartSearch.svelte` | `filterItems` over `items` for the contextual-autocomplete pool | – (stays) | The new list passes `items=[]` and a `suggest` callback, so the "Contextual autocomplete" preference does nothing there (G9). |
| `lib/components/SavedFilterDropdown.svelte` | shared by both lists | a | |
| `lib/registry/index.ts` | `evalExpr`, cel-js | d (the `evalExpr` part) | Users left after D: none, once `ResourceList`, `LegacyPluginCell` and the `OverviewPanel`/`ActionsToolbar` fallbacks are gone. `descriptorRegistry` stays. |
| `lib/registry/generator.ts` | CRD descriptors from discovery printer columns | a/– (stays) | Exists only on the frontend, hence B2. |
| `lib/plugins/LegacyPluginCell.svelte` | `evalExpr` over the full object | d | The new path uses `ViewCell` with `pluginHost`. |
| `lib/plugins/context.ts` (UI `ctx.k8s.watch`) | **off**: `legacyWatch` (`StartWatch` + `watch:` topic, no snapshot). **on**: `watchObjects()` through `fallbackObjectStream` | **c** | The registered transport is always `fallbackObjectStream` (`ListResourcesWithVersion` + `StartWatch` + topic). `realtimeObjectStream` is written but never registered (review S3). |
| `lib/plugins/object-stream.ts` | `fallbackObjectStream` (d) and `realtimeObjectStream` (unused) | c | |
| `lib/plugins/context.ts` `ctx.events.subscribe` | `Events.On("plugin:event")` only | – | The wildcard leak the §9 table describes is already gone. |
| `lib/plugins/slots.svelte.ts`, `ResourceDetail.svelte` plugin host | unary `ListResources`/`GetResource` | – | Unary. The `ListResources` facade rides the `ListResourcesWithVersion` RPC (see 1.2). |
| `lib/components/panels/AggregateLogsPanel`, `ServiceAccountPanel`, `CSICapabilitiesPanel` | unary `ListResources` | – | |
| `lib/components/Sidebar.svelte`, `OrphanCleanupToast`, `NodeDrainTab`, `PluginManagement`, `App.svelte`, `preferences.svelte.ts`, `portforward.svelte.ts`, `slots.svelte.ts`, `loader.ts` | `Events.On` for small topics (`discovery:`, `volumebrowser:orphans:`, `drain:`, `plugins:loaded`, `plugin:*`, `config:updated`, `portforward:`) | – (Stage C) | These ride the `EventService.Subscribe` multiplexer whatever the setting. |
| `lib/components/PanelWindow.svelte`, `BottomPanel.svelte` | `Events.On`/`Emit` for `panel:*` | – (Stage C) | The handshake already retries every 150 ms. |
| `lib/transport/wails-runtime.ts` (`EventMux`) | `EventService.Subscribe` with stream swapping, `Publish` | Stage C | Every topic consumer above depends on it. |
| `lib/realtime/topics.ts` (`subscribeTopic`) | Session `SubscribeTopics` | a | The only user is `ClusterOverview`. |
| `lib/stores/experiments.svelte.ts`, `routes/settings/GeneralSettings.svelte` | the setting | d at D | |
| `lib/realtime/__tests__/old-pipeline-guard.svelte.test.ts` | asserts the switched consumers never reach the old pipeline | a | Does not cover plugin watches, port-forwards or `focusedPVC`. |
| Metrics (`GetListMetrics` sparklines) | 15 s polling RPC on both lists | – | Parity. "Too many" above 200 rows uses `store.total`. |

### 1.2 Go

| File | Uses | State | Notes |
|---|---|---|---|
| `internal/watcher/manager.go` | `WatchManager`, grace, `VirtualWatchSource`, `SYNC_START`/`SYNC_END`, `:resync` | d | 387 lines plus 13 tests. |
| `internal/services/resource.go` | `watchMgr` construction, `OnDisconnect`/`OnRecovery` hooks, `StartWatch`, `StopWatch`, `GetEvents`, `WatchMgr()` | d | `ListResources`/`ListResourcesWithVersion` **stay**: the frontend's unary `ListResources` facade calls the `ListResourcesWithVersion` RPC. |
| `internal/server/resource_handler.go`, `proto/klados/v1/resource.proto` | `StartWatch`, `StopWatch`, `GetEvents` RPCs | d | Keep `ListResourcesWithVersion` (rename not worth it). |
| `internal/services/helm.go` + `internal/helm/watch.go` | `helm.WatchSource` registered on `watchMgr` | d | 243 lines. The new path uses `helm.SourceFactory` (b). `engine.RegisterVirtual` (unary) stays. |
| `internal/services/plugin.go` `pushLate` + `PluginEnricher` registration into `EnricherRegistry` | emits `watch:` topics for late plugin cells | d | See decision 9: `PluginEnricher` also runs on unary `GetResource`/`ListResources` (`ResourceEngine.enrich`), so `ctx.k8s.list` results carry `plugins.<key>` only through it. |
| `internal/plugin/enricher_adapter.go` (`PluginEnricher`, `OldPathBudget`) | old-path plugin enrichment | d (decision 9) | Tests: `enricher_adapter_test.go` (10), `example_oldpath_test.go`, `services/plugin_late_test.go`. |
| `internal/plugin/watch.go`, `host_api.go` (Wasm `k8s.watch`) | `realtime.Stores` subscription | b | Review N5, accepted by the owner. |
| `internal/plugin/objectstream.go`, `internal/server/realtime.go` `pluginStreams` | server side of the UI plugin object stream | b (no client uses it yet) | |
| `internal/plugin/enrichment.go` | async plugin enrichment for the engine | b | |
| `internal/realtime/projection/projector.go` | Go enrichers, skips `NamedEnricher` | b | Keep the plugin skip. It is cheap and protects the ingest path. |
| `internal/resource/engine.go` `enrich` | full chain on unary List/Get | – | Stays. Plugin enrichers in it depend on decision 9. |
| `internal/server/hub.go` | `Emit`/`On` (locals) used by the Session's `hubTopics`. `Subscribe`, `subscriber.Run`, 75 ms coalescing, backlog | Emit/On stay. Subscribe goes in Stage C | The coalescing serves `EventService.Subscribe` for every topic, not just `watch:`. Only Stage C removes it. |
| `internal/server/events_handler.go` | `Subscribe` (Stage C), `Publish` (keep, restrict to `panel:` in C) | Stage C | |
| `internal/realtime/session/topics.go` | `SubscribeTopics`, **no allow-list** (any Hub topic, including `watch:`) | a | After D no `watch:` topic exists, so this is moot. Add the allow-list in C. |
| `internal/server/realtime.go`, `bootstrap.go` | the engine is built unconditionally | b | |
| `internal/config/config.go` `Experimental.NewListEngine` (`bool`, omitempty), `SetNewListEngine`. Also `config_handler.go`, `services/config.go`, `config.proto` RPC | the setting | changes in B, d at D | |
| `cmd/fakecluster.go:107` | forces the setting on | d at B | |
| `internal/cluster/crd_watch.go` | its own watch loop | – | Out of scope (§9 agrees). |
| `internal/services/plugin.go` `EmitClusterEvent` | no caller | – | Noticed. It is dead, but not part of this work, so it is left alone. (Later its RPC was deleted, and `internal/services/cluster.go` calls the method.) |

---

## 2. Parity gaps: old list page versus new list page

The comparison covers `ResourceListPage` + `ResourceList` + `DataTable` against `ViewListPage` + `ViewList` + `ViewTable` + `ViewCell`, and the detail panels used through them.

### 2.1 Blocking

| # | Gap | Evidence | Why it blocks |
|---|---|---|---|
| **B1** | **YAML views and edits on the new engine start from the stripped cached object.** The drawer's and the detail page's YAML tab get `obj` = `ObjectStore.object`, because `LiveResourceDetail`'s panels map has no `yaml` entry and the classic `YAMLEditor` runs. In it, `current = $derived(obj)`. "View YAML" from a row and the pop-out YAML tab get `fetchObject(row)`, also the cached object. Saving calls `UpdateResource`, which is a **PUT** (`ResourceEngine.Update` → `client.Update`). The cached object has every Secret `data`/`stringData` value set to `""`, every ConfigMap `binaryData` value set to `""`, no `kubectl.kubernetes.io/last-applied-configuration`, and no `managedFields` (`internal/realtime/store/record.go` `strip`). Editing a Secret or binary ConfigMap therefore wipes its values, and editing anything drops last-applied. | By reading the files named. Not reproduced. §9's table says "YAML editing still uses `GetResource` for the full object"; the code does not do that. | Data loss on a common action. |
| **B2** | **CRD printer columns (and the scale "Replicas" column) have no server-side definition.** The frontend builds CRD descriptors from discovery (`registry/generator.ts`, JSONPath to CEL) and `ViewColumns` asks for ids equal to those names. The Projector only knows `reg.Get(gvr)` or `resource.FallbackColumns` (Name, Namespace, Age, Controlled By). An unknown id is `CELL_STATE_UNAVAILABLE` (the `Projector.Require` contract), and sorting by it "sorts every row last" (proto `Sort`). | By reading. Not reproduced. | Every CRD list (cert-manager, Argo, and so on) loses its columns and their sort. |

### 2.2 Not blocking, but fix in Stage A because each is small

| # | Gap | Fix |
|---|---|---|
| G1 | The `Delete` key shortcut (`delete-selected`) is registered only by the old `ResourceList`. `ViewBulkBar` listens for `deleteSelected`, but nothing on the new list fires it. | Register the shortcut in `ViewList`. |
| G2 | `focusedPVC()` reads the old `selectionStore`, so "Browse volume" from the palette or its shortcut does nothing on a PVC list with the new engine. | Read a single explicit `ViewSelection` (a tiny exported getter), or the open drawer's target. |
| G3 | The context menu is not clamped to the viewport (the old one is). | Copy the clamp `$effect`. |
| G4 | F5 fires `refreshList`, which only the old list handles. There is no Refresh button and no "API response ms" label. | Decision 12: drop them (lists are live). Remove the F5 shortcut at D. |
| G5 | The "new list engine" badge in the list header. | Remove at the flip (B). |
| G6 | UI plugin `ctx.k8s.watch` stays on the old pipeline (S3). | Register `realtimeObjectStream` (decision 5). This blocks D, not B. |
| G7 | The port-forward page renders the old `ResourceList`. | Rewrite it as a plain `DataTable` with fixed field accessors and its row actions, with no selection or menu. This blocks D, not B. |

### 2.3 Accepted differences (owner decision, not blocking)

| # | Difference | Today in the code |
|---|---|---|
| G8 | The events page shows only the newest 500 events. Kinds, reasons, grouping and the timeline work on those 500 only. | `ViewEventStreamPage`, "Newest N of M". The old page loaded every event. |
| G9 | The "Contextual autocomplete" preference has no effect on the new list. Facets ignore the current filter. | `SmartSearch items={[]}` plus `suggest`. |
| G10 | Export (Q8) writes stored objects. Secret and ConfigMap binary values are blanked, last-applied and managedFields are stripped, Helm release Secrets are exported as metadata only, rows-only objects are skipped and counted, and there is a 30 s timeout that now includes the details sweep (§22.20 item 2). Exporting an explicit selection is gone. | `internal/server/download.go`. The old path exported enriched webview copies with real Secret values. |
| G11 | The Related tab (Q9) is complete for the 7 owner kinds in `KNOWN_CHILDREN` and empty for the rest (CRD owners, Helm releases). The old tab showed whatever happened to be cached. Services, autoscalers, budgets and policies came later (`internal/plugin/ui/builtin/related.yaml`). | `components/detail/related.ts` |
| G12 | Copy YAML from a row uses the cached object (blanked) for full rows and `GetResource` (real values) for metadata rows (review N6). | Fold into B1: every YAML action reads `GetResource`. |
| G13 | Objects given to plugin detail tabs carry no `plugins.<key>`. Realtime objects never hold plugin output, yet `PLUGIN_ARCHITECTURE.md:604` says detail tabs and `ctx.k8s.list` results do. | Decision 9. |

### 2.4 Checked, at parity or better on the new path

- **Keyboard and accessibility.** Arrow, Page, Home and End keys, Enter opens, Space toggles, `role=grid`, `aria-activedescendant`, `aria-sort`, a live count announcement. The old list had Enter on the row only.
- **Selection.** UIDs with all-matching mode, shift-range resolved on the server, Ctrl+A, Ctrl+Shift+C. It is cleared on a query or namespace change.
- **Bulk actions.** Delete, labels, annotations and scale, frozen with UID preconditions. The server enforces read-only mode (`services/bulk.go`).
- **Columns.** Show, hide, reorder, resize, pin and auto-fit through `HeaderContextMenu`, persisted in the same per-GVR prefs (ids equal names). Compact rows.
- **Search and filters.** Saved filters and SmartSearch terms. Name, namespace, label and annotation search keep the same semantics (`realtime/search.ts` mirrors `search/filter.ts`).
- **Namespaces.** Multi-select is now server-side.
- **States.** Empty, error, forbidden, unsupported and too-large states, each with a reason.
- **Read-only mode.** `canMutate` gating is identical.
- **Unknown kinds.** Fallback columns on both sides.
- **Virtual kinds.** Helm releases through `helm.SourceFactory`.
- **Rows.** Sparklines, the owner link, the namespace link and the container squares, which open logs.
- **Detail.** The drawer's unsaved-edit confirmation exists in `ViewListPage.choose`, but nothing tests it (see 3).

---

## 3. Test coverage lost or to move

### 3.1 Frontend tests that exercise only the old path

| Test file | Pins | Equivalent on the new path? | Action |
|---|---|---|---|
| `__tests__/ResourceList.svelte.test.ts` | no sticky first column, cell alignment by render type, cell `title`, numeric sort, container squares open logs without activating the row | Alignment and title partly in `ViewCell.svelte.test.ts`. Numeric sort is now the server's (Go `CompareRecords` tests). The container-square click has no equivalent. | Port the alignment, title and container-click cases to `ViewList`/`ViewCell` tests (A1). Drop the numeric sort. |
| `__tests__/ResourceListPage.drawer.svelte.test.ts` | follows the object by uid, does not swap to a recreated object, marks it deleted, **asks before discarding unsaved YAML edits** | `ViewListDrawer` and `LiveDetail` cover the first three. **Discard-edits has no new test.** | Port the discard-edits case (A1). |
| `__tests__/resource.svelte.test.ts` | relist on connection recovery and kubeconfig re-import | Go side: `source` reflector `ErrDisconnected` / `Changed`, `cluster/realtime_test.go` | Delete at D. Verify that a Go test covers "kubeconfig re-import replaces the connection and the Source relists" (assumption 5). |
| `__tests__/EventsPanel.svelte.test.ts` (15 cases) | GetEvents with an empty namespace for cluster-scoped objects, warning tint, warnings chip, sort by last seen, First/Last seen/Source columns, linkified message refs including cluster-scoped nodes, related-object link, watch upsert | `LiveDetail.svelte.test.ts` checks only that the tab lists the object. **None of the rendering behaviours are tested on `LiveEventsPanel`**, which copied the markup. | Port the rendering cases to a `LiveEventsPanel` test with `scripted-objects.ts` (A2). Drop the GetEvents and watch cases. |
| `__tests__/PodDiagnosisBanner.svelte.test.ts` | nothing for a healthy pod, eviction reason, unhealthy container summary with a jump link | none for `LivePodDiagnosisBanner` | Port (A2). |
| `__tests__/RelatedResourcesPanel.svelte.test.ts` | cache-based grouping | `LiveDetail` "finds related objects through an owner-UID view" | Delete at D. |
| `__tests__/EventStreamPage.svelte.test.ts` | the Warning toggle hides rows, **the Group toggle groups identical reason+object rows** | `ViewEventStreamPage` test covers severity on the server, not grouping | Port the grouping case (A2). |
| `__tests__/textRegionShortcuts.svelte.test.ts` | Ctrl+A selects rows on the page but text in the log viewer, the YAML view and the drawer | Written against the old list | Re-target to `ViewList` (A1). This is the only test of the capture-phase rules. |
| `__tests__/Exports.svelte.test.ts` | single-object export (detail, bottom tab), bulk export of a selection, list export | `ViewListBulk` "exports the filtered view". Single-object export is path-independent. | Drop the bulk-selection case (feature gone). Keep the rest. |
| `__tests__/navigationEncoding.svelte.test.ts` | "the detail page fetches cluster-scoped objects with an empty namespace" (old `ResourceDetailPage`) | not on `LiveResourceDetailPage` | Port that one case (A2). |
| `__tests__/BulkDeleteDialog.svelte.test.ts`, the selection parts of `columns.svelte.test.ts` | old bulk and selection | `ViewListBulk`, `view-selection.test.ts` | Delete at D. Keep the `columnStore` parts (the events page still uses it). |
| `__tests__/cluster.svelte.test.ts` (11 `StartWatch`/topic refs) | old namespace watch | `namespace-list.test.ts`, guard test | Trim at D. |
| `__tests__/TerminalPanel.svelte.test.ts` | polling and cache while not followed | `LivePodPanel.svelte.test.ts` | Trim at D. |
| `plugins/__tests__/object-stream.test.ts` | fallback snapshot, cap and buffering | `object-stream-realtime.test.ts` (unreachable code today) | Move the cap and snapshot expectations to the realtime transport and drop the fallback at D. |
| `plugins/__tests__/old-path-examples.svelte.test.ts`, the old-path cases of `PluginCell.svelte.test.ts` | `LegacyPluginCell` | the `ViewCell` plugin host tests | Delete at D. |
| `routes/__tests__/ResourceListRoute.svelte.test.ts`, `realtime/__tests__/old-pipeline-guard.svelte.test.ts` | the switch, the guard | – | Invert at B. Delete at D (after D the old pieces no longer compile). |

### 3.2 Go tests that exercise only the old path

| Test | Pins | New-path equivalent |
|---|---|---|
| `internal/watcher/manager_test.go` (13) | grace, restart after 410 and Expired, cleanup on connection close, `StopContext`, `ResyncContext` | Stores grace and churn tests, the reflector's 410 → `RELISTING`, `TestPodDeletedWhileTheWatchIsDownDisappearsAfterTheRelist`, Disconnected. Covered. |
| `internal/services/resource_test.go` `TestGetEvents_ClusterScoped_SearchesAllNamespaces` | events of cluster-scoped objects (Node events live in `default`) | `involvedObjectEvents` passes `namespaces: []` when the namespace is empty, but no test pins it. Add a vitest case (A2). |
| `internal/services/plugin_late_test.go`, `internal/plugin/enricher_adapter_test.go` (10), `example_oldpath_test.go` | `PluginEnricher`, `OldPathBudget`, late push on `watch:` topics | The `enrichment_test.go` asynchronous path. Delete with decision 9. |
| `internal/server/hub_test.go` (coalescing, Subscribe over Connect), `connect_test.go` `TestConnectSubscribeDeliversEvents` | `EventService.Subscribe` | Session topic tests. Delete only in Stage C. |

### 3.3 Browser checks (`e2e/browser.mjs`, not part of `mise run ci`)

Every group except `setting` already runs with the new engine on. The `setting` group's first check ("with the setting off the old list path renders the pods") inverts at B and is deleted at D. Two new checks belong in A:

- A Secret's YAML tab shows real values, and editing a label keeps them. Use the fake cluster's `secrets` key.
- Delete key plus bulk confirm on a selection.

---

## 4. The plan

Each stage merges alone and leaves a working app. `mise run ci` is the gate at every merge. `mise run e2e:browser` (all groups) runs at the end of A, B and D.

### Stage A: blockers, small gaps, last consumers (setting still off by default)

Contract-first task **A0** (one engineer, about 1.5 h, before A3 starts; A1 and A2 do not wait). It writes the CRD-column decision into the design document's §19 notes:

- **Option (a), recommended.** The server derives descriptors for kinds without a built-in one from discovery. This is a Go port of `generator.ts`/`jsonPathToCEL` in `internal/resource`, used by the `descriptor` function in `internal/server/realtime.go` when `reg.Get` misses. Column names stay identical to the frontend generator's, so ids, prefs, sort and filter work unchanged. The descriptor is keyed by GVR, not context; the first connected context's printer columns win. Clusters that disagree on a CRD's printer columns are rare, and this must be documented.
- **Option (b).** The frontend requests `cel:<expr>` ids for generated columns. This needs `sort:cel:` support on the server, which the proto does not promise today, and it leaves two sources of column truth.

**Task A0 as decided: option (a).** `internal/resource/discovery_descriptor.go` ports `generator.ts` (`generateDescriptor`, `jsonPathToCEL`, `crdTypeToRenderType`) to Go. The `descriptor` closure in `internal/server/realtime.go` uses it for a GVR that has neither a built-in descriptor nor an active plugin descriptor; plugin list columns are still appended to it, as the frontend appends them to its generated descriptor. Column ids are the column names (`Column.ID` stays empty, so `ColumnID()` is `Name`), exactly as `columnId()` in `view-columns.svelte.ts` forms them on the frontend. In order: `Name`; `Namespace` for a namespaced kind; each printer column's `name` verbatim, skipped when `jsonPathToCEL` returns `""` for its JSONPath (outside the printer-column dialect `internal/resource/jsonpath` parses) or when the name is already taken (`Name`, `Namespace`, `Age` or an earlier printer column); `Replicas` for a kind with a scale subresource, from `specReplicasPath` (default `.spec.replicas`), unless the name is taken or the path does not translate; `Age` last. The Projector adds `Controlled By`, the `sort:` aliases and `Name:health` as for every kind. One descriptor per GVR, not per context: the first context (in the order contexts first report discovery) whose discovery lists the GVR supplies its printer columns; later contexts' columns are ignored while it lists the GVR, and its own rediscoveries replace them. A context's discovery result (connect, recovery, or the CRD watch's debounced rediscovery after a CRD is installed, changed or deleted) reaches the derived descriptors through `RealtimeInfo.OnChange`, and the GVRs whose winning discovery entry changed are passed to `Projector.Invalidate`. Printer-column CEL is cluster input: it compiles in the Projector's compiler under the same cost limit as every column, and a column whose translated expression does not compile is left out of the derived descriptor, so its id is unavailable and the kind's other columns are unaffected. The golden fixture `internal/resource/testdata/discovery_descriptors.json` is written by a vitest over `generator.ts` and read by the Go test, so the two cannot drift silently.

| Task | Files (disjoint) | Must prove | Agent-hours |
|---|---|---|---|
| **A1. List page** | `lib/realtime/components/ViewList.svelte`, `ViewListPage.svelte`, `ViewTable.svelte` (if needed), `lib/utils/focusedPVC.ts`, `lib/realtime/view-selection.svelte.ts`, `lib/realtime/__tests__/ViewList*.test.ts`, `lib/__tests__/textRegionShortcuts.svelte.test.ts`, `e2e/browser.mjs` (new checks only) | (1) "View YAML", "Copy YAML" and the pop-out YAML read `GetResource`, never the cached object (vitest: a Secret row's View YAML tab has the API's values). (2) The Delete key opens the bulk delete dialog (G1). (3) Clamped context menu (G3). (4) `focusedPVC` finds a single selected PVC on the new list (G2). (5) Ported tests: discard-edits, Ctrl+A capture rules, container-square click. Browser: the Delete key check. | 4 |
| **A2. Detail side and plugin watch** | `lib/realtime/components/detail/*` (new `LiveYamlPanel.svelte`, `LiveResourceDetail.svelte` panels map), `lib/realtime/__tests__/LiveDetail*.test.ts` and new `LiveEventsPanel`/`LivePodDiagnosisBanner` tests, `lib/realtime/components/ViewEventStreamPage.svelte` test only, `lib/plugins/context.ts`, `lib/plugins/object-stream.ts`, `docs/PLUGIN_ARCHITECTURE.md` (watch section) | (1) The drawer and detail page YAML tab is a `LiveYamlPanel` that loads the full object with `GetResource` on open and on a uid change. It shows "Loading…" until then, keeps the conflict and refresh flow, and saving a Secret after a label edit sends its real `data` (vitest with a mocked `UpdateResource`). (2) Ported EventsPanel rendering cases, the banner cases, the event-page grouping case, cluster-scoped events with an empty namespace, the cluster-scoped detail path. (3) With the setting on, `ctx.k8s.watch` uses `realtimeObjectStream` when `client.hasFeature("object_stream")` (the guard test is extended to plugin watches). Browser: the Secret YAML check. | 5 |
| **A3. CRD columns and port-forwards** (after A0) | Option (a): `internal/resource/` (new `discovery_descriptor.go` plus tests), `internal/server/realtime.go` (the `descriptor` closure only), `internal/realtime/engine/` (one integration test: a CRD with printer columns gets cells and sorts). Plus `routes/portforwards/PortForwardPage.svelte` and its test. | (1) Golden test: for the same discovery input, the Go generator produces the same names and CEL as `generator.ts`. (2) Engine test: a printer column's cells and sort. (3) The port-forward page renders on `DataTable` with fixed accessors and its row actions, with no `ResourceList`, `evalExpr`, selection or Copy/View YAML (ported `PortForwardPage` test). | 6 |

Wall time is about 6 h with three engineers. Rollback: each task is one merge commit and can be reverted alone. Everything except the port-forward page and the YAML-from-`GetResource` change is reachable only with the setting on.

Risks:

- The Go port of `jsonPathToCEL` disagreeing with the TypeScript one. The golden test guards this.
- Per-context CRD column differences (documented).
- `LiveYamlPanel` must not reintroduce the "drawer steps back to an older version" problem. It reads once on open, and then the conflict and refresh flow as today.
- UI plugin watches start receiving stripped and partial objects (decision 5).

### Stage B: flip the default, keep a fallback, soak

| Task | Files | Must prove | Agent-hours |
|---|---|---|---|
| **B1. Default on** | `internal/config/config.go` (`NewListEngine *bool`, nil means on), its test, `services/config.go`, `cmd/fakecluster.go` (drop the forced on), `lib/stores/experiments.svelte.ts` (the mirror defaults to on: `!== "0"`, and writes "0"/"1"), `routes/settings/GeneralSettings.svelte` (label "New list engine (turn off to use the old engine while it still exists)"), `ViewListPage.svelte` badge removal (G5), `routes/__tests__/ResourceListRoute.svelte.test.ts`, guard test, `e2e/browser.mjs` `setting` group | Config: absent means on, `true` means on, `false` means off, and an existing `{"newListEngine": true}` file loads as on. The first paint before `GetConfig` already renders the new engine. Pop-outs follow. The `setting` group: the default renders the new engine, turning it off renders the old path, and that persists across a restart. | 3 |

The soak is the owner's real clusters for 1 to 2 weeks with a checklist:

- the CRD lists the owner uses
- a Secret's YAML edit
- the events page on the busiest cluster
- the namespace dropdown with many namespaces
- pop-out logs and terminal
- the Related tab
- export of a large list
- `klados serve` once
- the debug log (§21) on any oddity

Rollback: the per-user switch in Settings (no rebuild), or reverting the one flip commit.

Risks:

- Something only the old path did, found during the soak. That is what the soak is for.
- Long-lived WebSocket Sessions in WebKitGTK across sleep and resume. This is already exercised by the owner since 2026-11-29.

### Stage D: delete the old pipeline and the setting (after the soak)

This is ordered so that the proto and facade removal comes last. The frontend and the Go internals are deleted in parallel first, then one small task removes the RPCs. Tag `pre-one-pipeline` locally before merging D1.

| Task | Files (disjoint) | Must prove | Agent-hours |
|---|---|---|---|
| **D1. Frontend lists, routes, stores** | Delete `routes/ResourceListPage.svelte`, `EventStreamPage.svelte`, `ResourceDetailPage.svelte`. Collapse `ResourceListRoute`/`EventStreamRoute`/`ResourceDetailRoute` (or point `routes.ts` at the new pages). Delete `lib/components/ResourceList.svelte`, `HealthBadge`, `ContainerSquares`, `BulkActionBar` and the three `Bulk*Dialog`, `Layout.svelte` mount, `lib/stores/resource.svelte.ts`, `resourceCache.svelte.ts`, `selection.svelte.ts`, `experiments.svelte.ts`, `lib/utils/export.ts`. Remove the `experiments` branches in `cluster.svelte.ts`, `ClusterOverview.svelte`, `BottomPanel.svelte`, `PanelWindow.svelte`, and the F5 `refreshList` registration in `App.svelte` (decision 12). Delete or trim the old tests from section 3.1 and the guard test. | `pnpm check`, `pnpm test` and `pnpm build` are green. No import of a deleted module is left. `rg 'experiments\.'` is empty. | 4 |
| **D2. Frontend detail, plugins, CEL** | `lib/components/ResourceDetail.svelte` (live context mandatory, classic panels removed), `panels/OverviewPanel.svelte`, `ActionsToolbar.svelte` (no `evalExpr`), delete `panels/EventsPanel`, `PodDiagnosisBanner`, `RelatedResourcesPanel`, `TerminalPanel` polling and cache branch, `lib/plugins/LegacyPluginCell.svelte`, `context.ts` `legacyWatch`, `object-stream.ts` `fallbackObjectStream`. Delete `evalExpr` and cel-js from `lib/registry/index.ts` and from `frontend/package.json` and the lockfile. Remove the `GeneralSettings` toggle. | Same gates, plus `rg cel-js frontend/src` empty and the bundle size reported before and after. | 4 |
| **D3. Go internals** | Delete `internal/watcher/`. In `internal/services/resource.go`, remove `watchMgr`, `StartWatch`, `StopWatch`, `GetEvents`, `WatchMgr` and the hooks. In `internal/services/helm.go`, remove `watchSrc`/`watchMgr`, and delete `internal/helm/watch.go`. In `internal/services/plugin.go`, remove `pushLate` and the `PluginEnricher` registration, and remove `internal/plugin/enricher_adapter.go` `PluginEnricher` (decision 9), with their tests. Remove `internal/config` `Experimental`. | `go vet` (both tags) and `go test -race` green. `go list -deps` shows no `internal/watcher`. | 4 |
| **D4. Contract and docs** (after D1 to D3) | `proto/klados/v1/resource.proto` (remove `StartWatch`, `StopWatch`, `GetEvents`), `config.proto` (`SetNewListEngine`), `internal/server/resource_handler.go`, `config_handler.go`, facades `frontend/src/api/.../resourceservice.js` (`StartWatch`, `StopWatch`, `GetEvents`, `ListResourcesWithVersion` export; keep `ListResources`), `configservice.js`, `e2e/browser.mjs` (delete the `setting` group), `CLAUDE.md` (data flow, Events, Bindings, `watcher/` row, `ResourceStore` row), `docs/ARCHITECTURE.md`, `docs/PLUGIN_ARCHITECTURE.md` (old-path paragraph, line 604), `proto/klados/v1/event.proto` comment, `docs/REALTIME_REDESIGN.md` §12/§13 status | `buf generate`, then the full `mise run ci` and `mise run e2e:browser` | 3 |

Wall time is about 5 h (D1 to D3 in parallel, then D4). Rollback: none at run time. Revert the D merge commits or return to the tag. That is why D waits for the soak.

Risks:

- `ResourceDetail` losing a classic branch that a non-list caller relied on. After D the only caller is `LiveResourceDetail`.
- A test helper (`wails-mock.ts`) still exporting deleted bindings.
- Plugin authors relying on `plugins.<key>` in `ctx.k8s.list` (decision 9).

### Stage C (optional, after D): topics onto the Session

| Task | Files | Must prove | Agent-hours |
|---|---|---|---|
| **C1. `Events.On` over `SubscribeTopics`** | `lib/transport/wails-runtime.ts` (`EventMux` is replaced by a shim that batches same-tick topics into Session topic subscriptions; `Emit` keeps `EventService.Publish`), `lib/realtime/topics.ts`, `routes/ClusterOverview.svelte` (one path) | vitest for the shim. Pop-out handshake browser check (it retries). Every topic consumer still works after a Session reconnect, and consumers that treat payloads as state get a resync (the shim calls a refetch hook, or the consumer refetches on `subscribed`). | 3 |
| **C2. Server** | `internal/server/events_handler.go` (delete `Subscribe`; `Publish` refuses non-`panel:` names), `hub.go` (delete `Subscribe`/`subscriber`/`Run`/coalescing), `hub_test.go`, `connect_test.go`, `event.proto`, `internal/realtime/session/topics.go` (allow-list of the topic prefixes the UI uses: `status:`, `cluster:`, `metadata:`, `discovery:`, `portforward:`, `drain:`, `volumebrowser:`, `plugin`, `panel:`, `config:updated`, `kubeconfigs:updated`; anything else is refused) | Go tests. A forged `status:` publish is refused. | 2 |

Rollback: revert. Stage C is independent of D.

Risk: today's consumers that use payloads as state (health, port-forwards) may miss an event across a reconnect. The current multiplexer has the same gap, so this is no worse.

**Skip it if** the owner prefers the smallest plan. With D done, the old stream carries only small UI topics, and the Hub's coalescing is harmless.

### Totals

- A: 16.5 agent-hours
- B: 3 agent-hours, plus the soak
- D: 15 agent-hours
- C: 5 agent-hours, optional

That is about 35 agent-hours without C and 40 with it.

### Not worth doing now (from §12)

- Renaming or removing `ListResourcesWithVersion`. The unary `ListResources` facade uses it.
- Removing the Hub coalescing outside Stage C. Only `EventService.Subscribe` uses it.
- "The plugin enricher deep-merge". It is already namespaced output. What is left is the old-path `PluginEnricher`, which is decision 9.
- Moving `crd_watch.go` onto a Source.
- Deleting `DataTable` or `columnStore`. Both are still used.
- Deleting `filterItems`/`SmartSearch items`, unless decision 11 removes contextual autocomplete.

---

## 5. Decisions for the owner

1. **Does the fallback setting outlive the flip?** Recommended: yes, through the soak only. D deletes it before the next release, so a release never ships two pipelines. Depends on it: whether B and D can merge together (no) and how long `ResourceStore` and the watcher stay maintained.
2. **What happens to `experimental.newListEngine` in existing config files?** Recommended: at B it becomes `*bool`, with absent meaning on, `true` meaning on and `false` meaning off. Today `false` is never written (`omitempty` on a `bool`), so nobody's off is lost. At D the field is removed. The loader ignores unknown fields and the next save drops it, so no migration code is needed. Depends on it: B1's config test.
3. **Q8, exports.** Today they contain the stored objects:
   - no klados-injected fields, managedFields or last-applied
   - **Secret `data`/`stringData` and ConfigMap `binaryData` values blanked**
   - Helm release Secrets as metadata objects
   - rows-only objects skipped
   - the desktop toast reports counts; serve says nothing (N1)

   Recommended: accept, and have the export summary state "values of N Secrets are redacted", because a Secret export is no longer a backup. Depends on it: a small change in `download.go`'s summary (A2 or D4).
4. **Q9, Related tab.** Today:
   - owner-UID views for 7 owner kinds and at most 4 child kinds, namespace-scoped, released with the tab
   - CRD owners and Helm releases show "no known child kinds", where the old tab sometimes showed cached children

   Recommended: accept. Add kinds to `KNOWN_CHILDREN` when the owner misses one.
5. **Q10, UI plugin `ctx.k8s.watch`.** Today, with the setting off, it delivers raw events from "now" with no snapshot and no cap. With the setting on, it delivers a snapshot plus a 2,000-object cap, still built from the old pipeline. Moving it to the Session (A2) also means:
   - objects are stripped (Secret values blanked, managedFields and last-applied removed)
   - metadata-only objects arrive with `partial: true`
   - at most 16 streams per window (`MaxObjectStreams`)
   - the permission check runs on the server

   Recommended: move now in A2, and document it as a breaking change. No in-repo example uses it.
6. **Q12, identity for `klados serve`.** Today Source keys have no identity, serve has no authentication, and every browser client acts with the server's kubeconfig. The shared cache therefore exposes nothing a client could not already read. Recommended: confirm "no identity until serve gets per-user credentials".
7. **`klados serve` follows the desktop default.** Recommended: yes, same code. Accept N1 (exports in serve are silent about partial content).
8. **Stage C.** Recommended: do it after D as a separate, optional cleanup. It removes the second streaming transport and adds the Publish restriction. It is not required for one list pipeline.
9. **Plugin enricher output outside the list.** `PluginEnricher` (old path) is also what puts `plugins.<key>` into unary `GetResource`/`ListResources` results (`ctx.k8s.list`, YAML refetch). Realtime objects (drawer, detail tabs) already lack it on the new engine, contrary to `PLUGIN_ARCHITECTURE.md:604`. Recommended: delete `PluginEnricher`, `OldPathBudget` and `pushLate` at D, and document that plugin output is visible as cells (list columns, overview fields) only.
10. **Events page window (G8).** Recommended: accept the newest 500 for now. If needed later, kinds and reasons become server-side `cel:` filters like severity. **Done otherwise:** the page has all events, filtered by `internal/ui/events` in the server.
11. **The "Contextual autocomplete" preference (G9).** Recommended: remove it at D. Facets ignore the filter; facets under the filter are left for later.
12. **F5, Refresh and the response-time label (G4).** Recommended: remove them. Lists are live.
13. **Copy YAML from a row.** Recommended: like View YAML, read `GetResource` (real values, as on the old path). Do not copy the blanked cache.

Things the design did not foresee, all covered above: B1, B2, `DataTable`/`columnStore` not deletable, `ListResourcesWithVersion` backing unary list, decision 9, export blanking (decision 3), G1, G2, G4, G9, the port-forward page's old menu and bulk actions, and the absence of a topic allow-list on `SubscribeTopics`.

§9.1's "the proto does not have `SetNewListEngine` yet" is stale: it exists.

---

## 6. Assumptions to check

1. B1 and B2 are proven by reading only: the `ResourceDetail` YAML branch, the `LiveResourceDetail` panels map, `YAMLEditor`'s `current = $derived(obj)`, `ResourceEngine.Update` as a PUT, `store/record.go` `strip`, `view-columns.svelte.ts` `#apply`, `projector.go` `definitions`. Neither was reproduced in a browser.
2. CRD printer columns rarely differ between clusters for the same GVR, so a context-free server descriptor is acceptable.
3. The owner is effectively the only user, and no third-party plugin depends on the UI watch's "events from now, no snapshot" behaviour or on `plugins.<key>` in `ctx.k8s.list`.
4. "One release" in decision 1 means the owner's next tagged release (the repo is merged locally and not pushed between releases).
5. The realtime Source relists after a kubeconfig re-import replaces the connection. Assumed from `cluster/realtime.go` `m.OnConnect(c.signal)` and the reflector's `ErrDisconnected` handling. Not traced end to end, so check that a test pins it before D deletes `resource.svelte.test.ts`.
6. A virtual GVR's object watch (Helm release drawer) is served by its covering Store like any other kind. Not traced.
7. Agent-hour estimates assume Opus subagents in worktrees, as in earlier waves, with CI green at the start of each stage.
8. `e2e/browser.mjs` stays outside `mise run ci`, so its checks are run by hand at the end of A, B and D.
