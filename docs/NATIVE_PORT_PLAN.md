# Plan: porting klados to a native go-gui frontend

Status: **a preview is built** (stage 2; what it has of the web app:
[NATIVE_PARITY.md](NATIVE_PARITY.md)). The owner answered the decisions of
section 10 on 2026-12-20. Whether the preview becomes the default is open.
Sections 1 to 6 and the short answer describe the state at `main` 1bd258e; what
section 7 calls built is.

The question it answers: *what is left until we can start porting actual
klados to the native UI?*

**Short answer.** Very little blocks a first, useful native build. Three
things come first (section 7.1): the shell spike's verdict (running now), the
owner's answers to decisions 1 to 3, and a pinned go-gui fork (one task). That
is about 2 to 2.5 agent-hours plus the owner's answers. Then the walking skeleton
(stage 1, 9 tasks, about 9 agent-hours) gives a read-only native klados that
connects, lists any kind, opens an object and shows its YAML, safe to use on
real clusters. Full parity is about **98 tasks, about 112 agent-hours** with
reviews, in eight stages. Stages 4 and 7 also wait on the plugin UI plan's
wave 1 (`docs/PLUGIN_UI.md` section 14), which is its own work.

**Recommendation.** Build the skeleton now. Make the go or no-go call for the
full port at the end of stage 1, after the owner has used it for a day. Do not
ship a native build to anyone but the owner before the accessibility and IME
bar of section 6 is met. Keep the Svelte app for `klados serve`, frozen at the
cut-over except for fixes and what arrives as templates (section 4).

Markers:

- **[code]**: read in this repository; the path is given.
- **[count]**: counted for this plan with the command given.
- **[spike]**: measured or run by an agent in `spikes/` (their READMEs hold the method).
- **[owner]**: measured or judged by the owner on the 4K Hyprland NVIDIA machine.
- **[source]**: read in a current external source on 2026-12-20; the link is in section 11.
- **[proposed]**: this plan's design. Not built, not measured.
- **[inferred]**: reasoning nobody has checked.

Estimates are in agent working time on this project: one task is 30 to 70
minutes for one agent, 50 on average; a risky, reviewed stage adds one review
round per two tasks (+50%), other stages add +25%. The spike documents give
human effort (weeks, months). Where this plan uses their scope, it re-derives
tasks from their feature tables and says so.

---

## Contents

1. Where things stand
2. The inventory
3. Client architecture
4. The two-frontends question
5. The toolkit risk
6. Accessibility, IME, internationalisation, fonts
7. Stages
8. Testing strategy
9. Risks and unknowns
10. Decisions for the owner
11. Sources

---

## 1. Where things stand

### 1.1 What is proven

| Claim | Evidence | Who, how |
|---|---|---|
| A go-gui list over the real realtime engine, in process, shows 100,000 live pods with server-side sort and filter, keyboard navigation and a live YAML pane | `spikes/nativeui/gogui`, `spikes/nativeui/core`; core tests with `-race`; Xvfb with xdotool; headless Weston; offscreen CPU renderer | [spike] agent, headless |
| That list holds 60 Hz at 3840x2160 | Scroll test: build 2.52 / 3.25 / 8.13 ms (avg / p95 / max), submit 3.23 ms avg, frame interval p95 18.15 ms, **9 dropped of 4,999**, 2,955 KB allocated per frame | [owner] measured, `docs/NATIVE_UI_SPIKE.md` "Owner's results" |
| A YAML editor on go-gui with highlighting, schema completion, hover, diagnostics, search, multiple cursors, split diff and the product's conflict flow | `spikes/nativeui/editor`: 20 features done, 4 partial, 8 missing (its feature table); unit, property, golden and fuzz tests; 14 Xvfb screenshots | [spike] agent |
| The editor is smooth on a 20 MB file at 4K | 572,628 lines opened in 1.7 ms; vertical scroll 2,004 frames, **0 dropped**; keystroke 0.02 ms avg, 0.33 ms max | [owner] measured |
| A terminal and a million-line log view on go-gui, wired to klados' exec and log paths | `spikes/nativeui/terminal`: 77-case conformance corpus against tmux, 13 recorded sessions, two fuzzers; terminal 11 done, 7 partial, 2 missing, 3 added; logs 13 done, 4 partial, 4 missing | [spike] agent |
| The terminal and log view feel smooth | "looks good and smooth"; one minor lag when drag-selecting fast in the log view; no numbers taken | [owner] judged by hand |
| Plugin UI templates draw on go-gui and in Svelte from one evaluator | `spikes/pluginui`: 10 of 10 UIs fit; go-gui renderer 947 lines for the spike's vocabulary (about a sixth of `ui/1.0`) | [spike] agent; [owner] "look great and smooth" |
| The template evaluator and panel path work on the real engine | T0 tracer: a second window costs nothing; view tables must use a template-scoped column set | [spike] `docs/PLUGIN_UI.md` 14.2.1 |
| Plugin UI product work has started | T0 to T4 merged: `schemas/ui.v1.json`, `schemas/ui-model.v1.json`, generated Go types in `internal/plugin/ui/model` and `types`, `internal/celenv` with 27 helpers | [code] `git log` to 1bd258e |
| The exec output loss the terminal spike found is fixed | `1c2b7f6` (15 Dec): backpressure instead of dropping; `b86745a` pauses output for xterm | [code] |
| go-gui builds with `CGO_ENABLED=0`, clean in 32 s, incremental 2.8 s; 86 MB stripped with klados' engine | List spike | [spike] |

### 1.2 What is not proven

- **The app shell.** Composing the list, editor, terminal and template
  renderer in one window, focus moving between them, menus, dialogs, a
  sidebar and a bottom panel. The shell spike (`spikes/nativeui/shell/`) is
  being built now by another agent. Its result is not available to this plan.
  Where the plan depends on it, it says so.
- **Several OS windows** (pop-outs). Same spike.
- **Portal file dialogs** under go-gui. go-gui shells out to zenity or
  kdialog [source: code search finds `zenity` in
  `gui/backend/filedialog/dialog_linux.go`, no `org.freedesktop.portal.FileChooser`].
  klados has its own portal client already (`internal/desktop/portal`, 120 lines)
  [code].
- **IME.** Wired in the editor and terminal spikes, never typed into.
- **Screen readers.** go-gui has AT-SPI, UIA and NSAccessibility backends.
  Its AT-SPI one could be read by no client at all, and had no texts; with
  klados' patches it can and has (6.6), which libatspi itself confirms. Orca
  was never run.
- **macOS and Windows.** No klados spike has run there. go-gui supports
  **Apple silicon only** on macOS; "Intel Macs are not supported" [source:
  README]. Today's release ships a universal macOS build [code
  `.github/workflows/release.yml`].
- **Other GPUs and setups.** Only the owner's NVIDIA card under Hyprland was
  measured. AMD and Intel GPUs, X11 on real hardware, fractional scale (1.5)
  and two monitors with different scales are untested.
- **Start-up time.** No spike measured time to first frame.
- **A day of real work.** Every run so far was a demo.
- **The browser.** go-gui compiles to WebAssembly [source: README; its
  showcase runs in the browser]. Only the size of a klados proxy build was
  measured (33.6 MB raw, 5.2 MB brotli) [spike]. Nothing klados-shaped ran
  in a browser.

### 1.3 go-gui today [source]

Read through the GitHub API on 2026-12-20:

- MIT; 207 stars, 18 forks, 13 open issues; created 1 March 2026; not
  archived.
- Last release v0.101.0 on 1 December. Fifteen releases between 15 October
  and 1 December, none in the 19 days since, while commits continue. (v0.102.0
  followed on 22 December; klados is on it, 5.2.1.)
- **The bus factor has improved since the spike report.** Of the last 400
  commits on `main` (20 December back into November), 229 are by Olaf
  Sabatschus (`ollex`), 159 by Mike Ward (`mike-ward`, the original author)
  and 12 by a third person. `ollex` started in September 2026 and has 413
  commits in all; Mike Ward has 1,791. Sampled commits carry AI co-author
  trailers.
- The Wayland initial-size bug the list spike patched is unchanged upstream
  (no commit to `gui/backend/gl/wayland_linux.go` since 1 December) and was
  never reported. The owner has filed no issue.
- The README claims "full accessibility support", IME, bidi layout and font
  fallback. The code read above does not support the first claim for text
  content.

### 1.4 The verdict in one paragraph

The three hard widgets exist and are fast on the owner's machine. Their
toolkit-free cores (about 3,500 lines for the editor and 4,450 for the
terminal, plus tests) are the most valuable part of the spikes and survive any
toolkit change. What is missing is ordinary application work (chrome,
screens, dialogs, settings), the template renderer, and three things no spike
has settled: screen readers, IME and platforms other than the owner's. The
first was the largest risk, because go-gui lacked the AT-SPI interface the
custom widgets need; it has one now (6.6).

---

## 2. The inventory

### 2.1 Method [count]

Every source file of today's UI was listed and assigned to exactly one row:

```sh
{ find frontend/src -type f \( -name '*.svelte' -o -name '*.ts' -o -name '*.js' \) \
    -not -path 'frontend/src/gen/*' -not -path '*/__tests__/*' \
    -not -name '*.test.ts' -not -path 'frontend/src/api/*'
  find packages/ui/src packages/codemirror-yaml-completion/src -type f \
    \( -name '*.svelte' -o -name '*.ts' \) -not -path '*/__tests__/*' -not -name '*.test.ts'
} | sort        # 259 files
```

A script checked that each of the 259 files belongs to one row and only one.
Lines are `wc -l` (all lines, blank and comments included). Dependencies were
extracted from each file's `import { … } from "$api/…/services/…"`,
`stores/…`, `realtime/…` and `lib/plugins/…` lines, and from `Events.On`.
Excluded and counted apart: generated Connect code (`frontend/src/gen/`,
gitignored), the bindings facades (`frontend/src/api/`, 6,080 lines), and the
tests (184 files, 21,765 lines). `packages/plugin-sdk` has no `src/`.

Categories, as the brief defines them:

- **(a)** becomes a template, drawn by a go-gui template renderer (plugin UI decision 7);
- **(b)** a host widget that exists as a spike (list, editor, terminal, logs);
- **(c)** a host widget that does not exist yet;
- **(d)** shell, chrome and the app's own screens, built directly in go-gui;
- **(e)** logic with no UI that lives in TypeScript today;
- **(f)** not needed by a native client.

### 2.2 Counts [count]

| Category | Rows | Files | Lines |
|---|---|---|---|
| (a) template | 27 | 37 | 3,973 |
| (b) spike widget exists | 9 | 36 | 7,196 |
| (c) widget to build | 3 | 7 | 1,276 |
| (d) shell, chrome, screens | 18 | 75 | 9,782 |
| (e) logic in TypeScript | 10 | 76 | 8,678 |
| (f) not needed | 4 | 28 | 11,417 (9,711 of them generated declarations) |
| **Total** | **71** | **259** | **42,322** (32,611 hand-written) |

Other counts:

- **Routes:** 11 patterns, 8 page components (`frontend/src/routes/routes.ts`).
  By category: ClusterOverview (a); ViewListPage, ViewEventStreamPage (b);
  ClusterList, PluginManagement, SettingsPage, PortForwardPage and the detail
  page frame (d).
- **Detail tabs:** 34 panel keys in `ResourceDetail.svelte`'s map. 26 are
  (a), 7 are (b) (yaml, events, logs, terminal, aggregate-logs, drift,
  related), 1 is (c) (metrics). 18 of the 26 (a) panels import no RPC and no
  store: they draw from the object they are given, which is exactly what a
  template is.
- **Dialogs and overlays:** 11 (apply manifest, create resource, delete
  confirm, kubeconfig import, port-forward, volume browser, volume browser
  collision, bulk dialog, shortcut help, command palette, the generic
  confirm), plus the scale, expand and delete sub-dialogs inside the actions
  toolbar.
- **RPCs:** 160 in `proto/klados/v1/*.proto`. UI code imports 127 distinct
  facade functions. 31 RPCs have no caller found by a name search outside the
  facades (among them 11 of Helm's 13 RPCs: the app has no Helm release
  page; the Helm list is a descriptor view). The search matches by name, so
  common names can hide a few more.
- **Keyboard:** 13 registered shortcuts (10 global in `App.svelte`, 3 in
  `ViewList.svelte`) over three focus modes (normal, terminal, editor), plus
  22 local `keydown` handlers.
- **Accessibility markup:** 111 `aria-*` attributes and 69 `role` attributes.
  The app is English only; `Intl` is used for numbers.

### 2.3 (a) Templates: 27 rows, 37 files, 3,973 lines

These become built-in templates (plugin UI decision 7) and the native client
draws them with its template renderer. Decision 7(b) named nine simple panels.
This plan asks to extend it to all 27 rows (decision 4), so the native
client hand-builds none of them. `docs/PLUGIN_UI.md` section 12, rows 11 to
22, maps the app's pages onto the vocabulary on paper.

| # | What | Files | Lines | Depends on today | Native path, and what it needs |
|---|---|---|---|---|---|
| A01 | Overview tab: descriptor fields, labels and annotations editor, owner chain, container cards with Logs, Shell and port buttons | 8 | 1,127 | `GetResource`, `GetResourceRaw`, `UpdateResource`, `StopForward`; cluster, portforward, streaming stores; plugin overview fields | Template: `fields`, `labels` with edit `patch`, `ref` chain, `repeat` → `card`, `openPanel` actions (rows 11, 18). The largest one |
| A02 | Deployment details | 1 | 74 | object only | Template |
| A03 | Service endpoints | 1 | 135 | `GetResource` | Template with `lookup` of the Endpoints; ports table with `rowActions` → port-forward (row 14) |
| A04 | Ingress rules | 1 | 88 | object only | Template (row 15) |
| A05 | ConfigMap data | 1 | 71 | object only | Template, `code` block |
| A06 | Secret data with reveal and copy | 3 | 254 | `RevealSecret` (values come from the API server, not the cache) | Template `secret` value (row 17); reveal fetches from the server |
| A07 | Node conditions | 1 | 62 | object only | Template, `conditions` |
| A08 | Node drain progress | 1 | 135 | the data function `drain` | Template over an operation (6.3.1 of the plugin UI spec) |
| A09 | RBAC rules | 1 | 40 | object only | Template |
| A10 | Role binding | 1 | 70 | object only | Template |
| A11 | ServiceAccount tokens and secrets | 1 | 127 | `ListResources` | Template with `lookupAll` |
| A12 | StorageClass parameters | 1 | 20 | object only | Template |
| A13 | CSI driver capabilities | 1 | 73 | `ListResources` | Template with `lookupAll` |
| A14 | CRD summary | 1 | 59 | object only | Template |
| A15 | CRD schema browser | 1 | 104 | object only | Template: live form `select` → `code` (row 19) |
| A16 | NetworkPolicy rules | 1 | 180 | object only | Template |
| A17 | EndpointSlice addresses | 1 | 90 | object only | Template |
| A18 | ResourceQuota usage | 1 | 103 | object only | Template, `repeat` → `meter` (row 21) |
| A19 | LimitRange | 1 | 60 | object only | Template |
| A20 | HPA scaling | 1 | 246 | object only | Template, `meter` with marker (row 20) |
| A21 | PDB budget | 1 | 78 | object only | Template |
| A22 | Webhook configurations | 1 | 159 | object only | Template |
| A23 | Conditions tab | 1 | 45 | object only | Template, `conditions` |
| A24 | Pod diagnosis banner | 1 | 92 | a View of events | Template: `callout` + compact `events` host block (row 11) |
| A25 | Validation warning banner | 1 | 25 | object only | Template, `callout` |
| A26 | Cluster overview page (`/c/:ctx`) | 1 | 299 | `GetClusterHealth`, metrics RPCs, realtime topics | Template: `stats` from view facets, `host.cluster.health`, `chart` (row 22). Needs the chart widget (C01) |
| A27 | Plugin settings (JSON Schema form) | 2 | 157 | `Get/SetPluginSettings`, `GetPluginSettingsSchema` | `settings` slot template; schema-only plugins get a template the host derives from the schema [proposed] |

### 2.4 (b) Host widgets that exist as spikes: 9 rows, 36 files, 7,196 lines

| # | What | Files | Lines | Depends on today | Spike | What separates the spike from production |
|---|---|---|---|---|---|---|
| B01 | List page: table, cells, selection, bulk bar and dialog, column picker, view options, smart search, saved filters | 14 | 3,067 | realtime View and object watch; `DeleteResource`, `GetResource(Raw)`, `GetListMetrics`, saved filter RPCs; 9 stores | list (`spikes/nativeui/gogui`, `core`) | From the spike README's "rough edges" and the inventory: no anchored windows (rows shift under churn); fixed column widths, no resize, reorder, pin or hide; PageUp/PageDown move 10 rows; containers drawn without state colours; no selection, bulk delete, row menu, smart search, saved filters, export, namespace filter, details chip and "Load details", plugin cell states, sparkline column |
| B02 | Events tab of an object | 2 | 172 | a View of events by `involvedObject.uid` | list | A compact list on the list widget |
| B03 | Related tab | 2 | 145 | owner-UID Views | list | Grouped lists on the list widget |
| B04 | Events page without the timeline. **Done** (7.9.1) | 3 | 728 | `ViewObjects`, a severity `cel:` filter, columns store | list | Toolbar, detail side panel, newest-N window |
| B05 | YAML tab and editor | 5 | 851 | `GetResourceRaw`, `UpdateResourceRaw`, `GetSchema` | editor (`spikes/nativeui/editor`) | Its table: folding, word wrap, indent guides, unified diff, copy and export buttons, context menu, link in hover, autoscroll and caret blink missing; syntax-error recovery partial; IME untested; screen reader access missing |
| B06 | Drift tab | 2 | 105 | object only | editor's split diff | Unified mode; the tab itself |
| B07 | Logs tab and log viewer | 4 | 1,170 | `StartLogStream`, `StopLogStream`, WebSocket `/ws/logs/{id}` | log view (`spikes/nativeui/terminal/logview`) | Its table: containers choice, previous, tail and full history, download are partial; history paging, format highlighting, restart follow, pop-out missing |
| B08 | Aggregate logs (by selector) | 2 | 320 | log RPCs, `ListResources` | log view | Host UI to fan in several streams |
| B09 | Terminal tab | 2 | 638 | `OpenExecSession`, `CloseExecSession`, WebSocket `/ws/exec/{id}` | terminal (`spikes/nativeui/terminal`) | Its table: paste with primary selection, font and theme settings, ended banner, shell and container choice, tabs, IME partial; pop-out and screen reader access missing; an in-process exec API in place of the spike's `Conn` shim |

### 2.5 (c) Host widgets that do not exist: 3 rows, 7 files, 1,276 lines

| # | What | Files | Lines | Depends on today | Native path |
|---|---|---|---|---|---|
| C01 | Metrics tab and charts: uPlot line charts, threshold lines, shared zoom, time range | 5 | 959 | `GetResourceMetrics`, `GetPluginMetrics`, `GetCapabilities` (metrics) | **Done** (7.9.2): a chart widget on `DrawCanvas`, also for the `chart` block of the template vocabulary |
| C02 | Sparkline list column | 1 | 96 | list metrics | A cell painter in the list widget |
| C03 | Event severity timeline with brush. **Done** (7.9.1) | 1 | 221 | the events View | A small canvas widget with a draggable range |

Not in today's app, so not counted, but needed by the plugin vocabulary:
a graph (plugin UI wave 2, **done**: `widgets/tmpl/graph.go`, PLUGIN_UI.md 4.7.5) and
later the `picture` block (T46, go-gui `Svg`). The editor spike's split diff covers the diff view.

### 2.6 (d) Shell, chrome and screens: 18 rows, 75 files, 9,782 lines

| # | What | Files | Lines | Depends on today | Native path |
|---|---|---|---|---|---|
| D01 | App root: bootstrap, session restore, global shortcuts, routes | 7 | 636 | `GetSession`, `SaveUIState`, `LogFrontend`; 13 stores; `plugins:loaded` | Native app state and navigation (no URLs; screens are values) |
| D02 | Header: cluster switcher, namespaces, plugin header widgets, connection, drains | 2 | 172 | `drain.ListActive`; cluster, preferences stores; topics | go-gui row; plugin `headerWidget` templates |
| D03 | Sidebar: kinds, CRD tree, plugin entries, port-forwards, resize | 3 | 597 | `ListAPIResources`, `GetPluginSidebarEntries`, `StopForward`; topics | go-gui tree (`view_tree`); declarative plugin entries |
| D04 | Bottom panel and pop-out windows | 4 | 467 | `OpenPanelWindow`, `ClosePanelWindow`; object watch; panel topics | go-gui tabs; OS windows through go-gui's multi-window (shell spike) |
| D05 | Command palette | 1 | 306 | 6 stores; plugin commands | go-gui overlay with an input and a list |
| D06 | Shortcut help dialog | 1 | 77 | shortcuts store | go-gui dialog |
| D07 | Toasts and the orphan cleanup toast | 2 | 176 | `GetResolvedPrefs`, volume browser orphan RPCs | go-gui `Toast` |
| D08 | Detail page, drawer and tab frame | 6 | 845 | object watch, `GetResource`, `ListResources`; plugin detail tabs | Native frame; tabs from the descriptor's `detailPanels`, template tabs and host blocks |
| D09 | Object actions toolbar and delete confirmation (15 actions) | 4 | 651 | 17 RPCs: scale, restart, pause, resume, rollback, cron trigger, suspend, resume, PVC expand, cordon, uncordon, drain, delete (plain, cascade, orphan, force) | Native toolbar and dialogs calling the same services; patch-shaped actions can become `objectAction` templates later |
| D10 | Cluster list page and kubeconfig import (`/`) | 3 | 499 | `ListContexts` (via store), `AddKubeconfigPath`, `ImportKubeconfigContent`, `BrowseKubeconfigFile`, column prefs | go-gui table and dialog; portal file dialog |
| D11 | Port-forwards page and dialog | 2 | 543 | 6 port-forward RPCs; `portforward:` topics | go-gui table and form |
| D12 | Plugin management (`/plugins`) | 1 | 464 | 9 plugin RPCs and `BrowsePluginFile` | go-gui screen |
| D13 | Settings, 9 sections (12 files) | 12 | 2,221 | 22 config, cluster and plugin RPCs | go-gui forms |
| D14 | Apply manifest dialog | 1 | 252 | `ApplyManifest`, `BrowseManifestFile`, clipboard read | Editor widget in a dialog |
| D15 | Create resource dialog | 1 | 338 | `CreateResource`, `GetTemplates`, `GetAllTemplateGVRs`, `GetSchema` | Editor widget in a dialog; later the `createForm` slot |
| D16 | Volume browser dialogs | 2 | 142 | cluster, preferences stores | go-gui dialogs |
| D17 | Widget kit: buttons, inputs, combobox, select, badges, tooltip, dialog, two generic tables, menus, column menu | 22 | 1,356 | none | Mostly given by go-gui (`view_button`, `view_input`, `view_combobox`, `view_select`, `view_badge`, `view_tooltip`, `view_dialog`, `view_table`, `datagrid`) [spike: file names in `docs/PLUGIN_UI.md` 1.4] |
| D18 | Theme: light, dark, accent, font size | 1 | 40 | preferences | go-gui theme tokens; klados' palette |

### 2.7 (e) Logic in TypeScript: 10 rows, 76 files, 8,678 lines

"Go has it" means the backend already holds an equivalent. "Server-side"
says whether moving it to the backend would let both frontends share it.

| # | What | Files | Lines | Go has it? | Native path | Server-side, shared? |
|---|---|---|---|---|---|---|
| E01 | Realtime Session client: connection, reconnect and replay, credits, dispatch, topics, diagnostics | 5 | 1,301 | The server side only (`internal/realtime/session`); no Go client | **Not needed in process**: the native client calls `realtime.Views` and `Objects` directly, as the spikes do. Needed only for a remote native or wasm client (section 4) | No: it is the client of the server |
| E02 | List view state: window model, anchors, scroll mapping, columns, selection, status chip, bulk, cells | 13 | 2,193 | Partly: Views do anchors, sort, filter, facets; `spikes/nativeui/core` has `Table`, `Rows`, `Selection` (about 300 lines) | Port into the list core (`internal/ui/list`) | Partly. Column prefs already persist through `ConfigService`. The rest is per-window state |
| E03 | Object watch and namespace list state | 3 | 426 | `realtime.Objects`; the spike's `ObjectPane` | `internal/ui/state` | No |
| E04 | App stores: contexts and connection, namespaces, preferences, columns, session tabs, shortcuts, bottom panel, port-forwards, capabilities, volume browser, dialogs | 18 | 2,016 | The data, yes (`ClusterService`, `ConfigService`, `AppService`, the Hub's topics); the client state, no | `internal/ui/state`: snapshots plus change callbacks, fed by `Hub.On` in process | The data already is; the stores are views of it |
| E05 | Descriptor registry and the printer-column JSONPath generator | 4 | 765 | **Yes**: `internal/resource` (registry, `jsonpath`, discovery descriptors) | Read the Go registry directly; nothing to port | Already is |
| E06 | Smart search language: parse, filter, autocomplete, serialise | 4 | 270 | No (Views take filter terms; the parser is TypeScript) | Port to Go (`internal/ui/search`) | Yes, or keep both with one shared table of golden cases run by Go and Vitest [proposed]. Small; sharing by golden cases is simpler than an RPC per keystroke |
| E07 | Kubernetes helpers: container states, conditions, metadata, owners | 4 | 412 | Partly: enrichers compute `status.readyDisplay`, restart counts; `internal/celenv` has conditions and health helpers | Most uses move into templates (CEL helpers on the host); the rest ports to Go | Yes, through templates and `celenv` |
| E08 | Event helpers: columns, grouping, refs, timeline buckets, types | 5 | 244 | No | Port to Go | Timeline buckets could be View facets [inferred] |
| E09 | Utilities: age, links, delete impact, relationships, CRD tree, download, clipboard, unsaved edits | 15 | 590 | `age` exists in spike core; the rest no | Port what screens need | Delete impact and relationships could be server queries [inferred]; not needed |
| E10 | YAML schema completion package (`packages/codemirror-yaml-completion`) | 5 | 461 | **Yes**: `spikes/nativeui/editor/schema` (completion, hover, validation from klados' own `GetSchema`) | Already ported | Already server-shaped: schemas come from `SchemaService` |

### 2.8 (f) Not needed: 4 rows, 28 files, 11,417 lines

| # | What | Files | Lines | Why not |
|---|---|---|---|---|
| F01 | Same-origin Svelte plugin runtime: loader, context, object stream, slots, `PluginMount`, `PluginCell` | 13 | 1,026 | Plugin UI decision 3 retires it; native plugins are templates. Declarative pieces (sidebar entries, list columns as server cells) are read from Go |
| F02 | Generated type declarations | 5 | 9,711 | Go types come from the same schemas (`internal/plugin/types`, `internal/plugin/ui/model`) |
| F03 | Browser and webview plumbing: console forwarding, navigation timing, reload guard, logger, `termlog` (unused) | 6 | 364 | No browser |
| F04 | Transport: Connect clients, the Wails events shim, error mapping | 4 | 316 | In process; Go errors arrive as they are |
| — | Bindings facades (`frontend/src/api`, not in the 259) | 77 | 6,080 | In process |

### 2.9 Cross-cutting features

Each must exist natively; the row that carries it is named.

| Feature | Today | Native | Row |
|---|---|---|---|
| Keyboard shortcuts with focus modes, user keybindings | `shortcuts.svelte.ts`, `data-focus-mode` | A registry in `internal/ui/state`; go-gui sends keys to the focused widget first, so widgets must leave host shortcuts unconsumed [spike: terminal README] | D01, D06, E04 |
| Theme, accent colour, font size, container state colours | CSS variables | go-gui theme tokens | D18 |
| Session restore (tabs, sidebar width, terminal font size) | `GetSession`, `SaveUIState` | Same RPCs in process | D01 |
| Toasts, error text from the server | `notificationStore`; `connect.NewError` messages | go-gui `Toast`; Go error text directly | D07 |
| Clipboard (copy YAML, values, names; paste a manifest) | `navigator.clipboard` | go-gui clipboard; **no primary selection** on Linux [spike] | many |
| File dialogs (kubeconfig, manifest, plugin; save logs and exports) | `server.Desktop`: portal, then GTK, then downloads folder | klados' portal client moved out of `cmd/`; go-gui's zenity/kdialog as fallback | D10, D12, D14, B07 |
| Open a URL in the system browser | `Desktop.OpenURL` | Portal `OpenURI` or `xdg-open` | E09 |
| Pop-out windows | `Desktop.OpenPanelWindow`, `?panel=` | go-gui multi-window (shell spike) | D04 |
| Read-only per cluster | In the service layer, for both frontends (section 3.2) | The same check | all writes |
| Context ids and twin display names | `clusterStore.label(id)` | The same Go functions (`Manager.DisplayName`) | E04 |
| Desktop versus server capabilities | `GetCapabilities` | Always desktop | E04 |
| Unsaved-edit guard on navigation | `confirmDiscardEdits` | Editor session dirty state plus a navigation hook | B05, D01 |
| Plugin slots (8 kinds today) | Svelte components | Templates; declarative entries and columns from Go | F01, A-rows |
| Notifications outside the window, tray, auto-update | **None today** [code: no such code in `cmd/` or `internal/`] | None needed | — |

### 2.10 The 65 browser checks, natively

`e2e/browser.mjs` has 65 checks. Kinds: **H**, a native headless check
through go-gui's test window and the fake cluster in process (section 8.4);
**B**, a backend Go test, no UI needed; **X**, does not apply to an
in-process client. Count: **55 H, 6 B, 4 X.** Where each one is checked
natively, and what came since, is in `docs/NATIVE_PARITY.md`.

| # | Check (shortened) | Native |
|---|---|---|
| 1 | Pod list renders 100,000 pods | H, **done** |
| 2 | Scrolling to the middle and the end shows real rows | H, **done**: by the scroll bar, and by Home and End, which also select the row they go to |
| 3 | Sorting by name descending and by restarts | H, **done** |
| 4 | Typing a filter narrows the rows | H, **done** |
| 5 | Pods deleted and added at the source change the window | H, **done** |
| 6 | The drawer follows its pod live and shows it gone | H, **done**, otherwise on purpose: stage 1 has the YAML and no drawer, and text never changes under its reader. The row follows live; the YAML says "Changed since it was read" or "Deleted from the cluster", and is read again when asked |
| 7 | The events tab and the namespace dropdown populate | H |
| 8 | Select all, then bulk delete removes exactly the filtered pods | H |
| 9 | Export downloads the filtered view | H (save path injected) |
| 10 | A dropped stream reconnects to the right list | X (no stream in process); H for a remote client |
| 11 | A session that never answers is dropped by the heartbeat | B (Session tests) |
| 12 | The list opens on the realtime engine and mounts no other list root | X (one engine by construction) |
| 13, 14 | A config with the retired `newListEngine` true or false loses the field | B (config tests) |
| 15 | Desktop: F5 and Ctrl+R do not reload; the focused element gets them | H (keys reach the focused widget; there is no reload) |
| 16 | Browser tab: F5 and Ctrl+R reload | X |
| 17 | A plugin column renders after the built-in ones | H |
| 18 | A looping enricher leaves the list usable, cells unavailable, plugin degraded | H |
| 19 | A plugin without `get` on pods gets no pod cells | H |
| 20 | A click on a row of a loading list opens its drawer at once and follows it | H |
| 21 to 24 | Slow load: first rows early and clickable; shown rows do not move; the sort applies once with the hovered row in place; never "empty" or "unsupported" | H (4) |
| 25 | Scrolled during a slow load: the first visible row stays when the sort applies | H |
| 26 | The details chip says trouble while the full sweep fails | H |
| 27 | The Secrets list reaches live without Helm payloads and shows Type | H |
| 28 | The drawer of a Helm release Secret shows its release key | H |
| 29 | Editing a Secret's label in the YAML tab keeps its data | H |
| 30 | View YAML from a row opens the real Secret in the bottom panel | H |
| 31 | A ConfigMap edit that lost to another writer: conflict, text kept, saved against the new version | H |
| 32 | A failed row action toasts the server's message | H |
| 33 | The Delete key opens the bulk delete for the selected pod | H |
| 34 | The row menu at the bottom-right stays inside the window | H |
| 35 | View YAML from the row menu opens it in the bottom panel | H |
| 36 to 41 | Metadata first: shimmer; rows before details with 0 disturbed; cells fill in; at most one resort; hovered row stays; a Status sort during the sweep applies once | H (6) |
| 42 to 45 | Full sweep on demand: chip says not loaded; the drawer does not start it; Load details starts it once; a Status sort starts it | H (4) |
| 46 | Metadata first set in a cluster's settings keeps filters and column prefs | H |
| 47 | Two kubeconfig files with the same context name list both, told apart by file | H |
| 48 | The palette connects the twin picked by display name | H |
| 49 | Each twin opens from the cluster list and lists its own pods | H (no URL; navigation state) |
| 50 | A twin's pod opens in its drawer and detail page; missing under the other | H |
| 51 | A delete from one twin's list removes the pod on that twin only | H |
| 52 | A bottom-panel YAML tab names its twin and says when it is gone | H |
| 53 | A YAML save refused for a read-only twin shows the refusal | H (needs the service-layer guard, 3.2) |
| 54 | A plugin command from the palette acts on the twin on screen | H |
| 55 | The events page of a twin shows no id | H |
| 56 | A favourite namespace and read-only on one twin stay off the other | H |
| 57 | An old name URL redirects to the id | B (the name-to-id migration of saved tabs) |
| 58 | An old name URL two contexts share offers both | X (no URLs) |
| 59 | An Apply Manifest dialog on a twin that leaves the files refuses | H |
| 60 | A context dropped from its kubeconfig while listed says it is not listed | H |
| 61 to 63 | Helm releases: one row per release with real columns; sort; drawer shows status, revision, chart | H (3) |
| 64, 65 | The Helm view downloads payloads; the Secrets list next to it serves none | B (engine statistics) |

Several H checks read diagnostics the web client exposes on `window`
(mounted list roots, frame recordings, resort and "disturbed" counters, the
`rt.fe.view.details` log). The list core must expose the same counters for
the native checks (task N2.3).

---

## 3. Client architecture

### 3.1 How the native client talks to the backend

| Option | What it is | For | Against |
|---|---|---|---|
| I. In process | The native binary runs `server.Bootstrap` and calls the services and `realtime.Views`/`Objects` directly, as every spike does | No serialisation, no loopback HTTP, no token, no Session flow control or 50 ms tick; synchronous `View.Window` reads cost microseconds per frame [spike] | Bypasses what lives in the Connect layer today (3.2); no remote clusters through a server |
| II. Remote over Connect | The native client talks to a `klados serve` over Connect and the Session | One backend for many clients | No Go Session client exists (E01 is TypeScript, about 1,300 lines plus 2,200 of view state); every RPC needs a Go client wrapper; logs and exec over WebSocket |
| III. Both behind one interface | Screens call a Go interface with two adapters | Keeps II open | Costs II's adapter for a use nobody has asked for |

**Recommendation: I, behind a narrow interface (decision 3).** Screens call a
small Go interface, `internal/ui/backend`, shaped like what they need
(contexts, kinds, views, object watches, topics, resource reads and writes,
logs, exec). It is asynchronous in shape: a call returns at once and
results arrive by callback, never by blocking the UI goroutine, because a
remote adapter would be asynchronous. Only the in-process adapter is
built. A remote adapter is built only if decision 2 picks the WebAssembly
route. Hand-written ports, no generic framework.

**As built in N1.2** (the package comment of `internal/ui/backend` is the
reference). Two rules cover everything. Every method is called on the UI
goroutine and every callback runs on it, posted by a function the window
supplies, so screens and state need no locks. And whatever a call starts ends
with the `context.Context` it was given, with nothing else to close: the ctx is
checked on the UI goroutine right before a callback runs, so a cancelled one
never hears a late result. A list keeps its context and kind for life
(`SetQuery` changes namespaces, filter and sort), and answers `Window` and
`Status` at once from memory. Reads run under `cluster.ReadsOnly`, which has
the connection's gate refuse any write, on every cluster: a write that is not
named as one never works. A write (N2.1 on) calls the service method, which
names and guards itself.

What this means for each piece:

- **Realtime.** In process the client acquires a `realtime.View`, reads
  `Window` each frame and redraws on `Subscribe` notifications, coalesced
  with one atomic flag (the spikes' pattern). Anchors, sort, filter, facets
  and `Upgrade` ("Load details") are View methods already [code
  `internal/realtime/view.go`]. The Session is not involved.
- **Events.** UI topics (`status:`, `cluster:`, `discovery:`, `portforward:`,
  `config:updated`, `plugins:loaded`) come from `server.Hub.On` in process
  [code `internal/server/hub.go`]. `Hub.On` does not coalesce (only the
  streams to browsers do), and its handlers run on the emitting goroutine,
  some under a lock, so they may only pass the news on (found in N1.1).
- **Plugin panels.** As built in plugin UI T11: `panel.NewLocal(ctx,
  deps.Panels, post)` (`internal/plugin/ui/panel/local.go`) opens panels for
  a window in process, through the gate and over the evaluations that the
  Session uses, by the rules of `internal/ui/backend`: `Open(ctx, req, fn)`
  on the UI goroutine, `fn` with every newest `PanelState` until `ctx` ends,
  `SetHost` for namespaces, locale and visibility. `inproc` only has to hold
  one `Local`. The client boots without plugins (`NoPlugins`) until stage 4.
- **Logs and exec.** As built in N5.2: `logs.Streamer.Open` and
  `exec.Manager.Open`, which the WebSocket routes use too. The client reads logs
  through `Backend.ReadLog` and `FollowLog`, and opens shells through
  `Backend.OpenShell`, over `ExecService.OpenShell`.

### 3.2 What the Connect layer does today that an in-process client skips

Read in `internal/server/` [code]:

- **Read-only enforcement.** `readonly.go` classifies every RPC. **31 cluster
  writes are refused by a Connect interceptor** before the handler runs; 2
  more are checked by their services (`AppService.CheckWritable`). A native
  client calling `services.ResourceService.ScaleResource` directly skips the
  interceptor. **The guard must move into the service layer before the native
  client can write** (task N2.1). Stage 1 is read-only by design so it can
  ship before that.

  **As built in N2.1 and N2.2** (`internal/services/readonly.go` has the rule
  and the exemptions): every service method that changes a cluster runs
  through `AppService.Serve` by itself and gives the name of what it does, so
  a frontend cannot skip the check, names nothing, and gets the same
  `*services.ReadOnlyError`, `*cluster.UnavailableError` and "may still take
  effect" as the web app. The interceptor has no check of its own any more: it
  leaves the 31 writes to their services and serves the rest as reads. Bulk
  actions go the same way, item by item. Two things go further than the plan:
  the connection's gate refuses every write that was not named, on every
  cluster, so that a service method that forgets the guard cannot work; and it
  asks again before each write, so that read-only turned on in the middle
  also stops a manifest of several objects, a clean-up, and a write that was
  waiting for its cluster. The classification of service methods and the test
  of every write through both paths are in
  `internal/server/service_writes_test.go`.
- Error shaping (`connect.NewError` with the message): not needed; the native
  client shows Go error text.
- The per-launch token and loopback-only checks: not needed in process.
- JSON-bytes encoding of results: not needed; Go structs are used directly.

### 3.3 The client state layer in Go [proposed]

`internal/ui/state` replaces the TypeScript stores (E03, E04). Rules:

- It imports no go-gui. Each store holds a snapshot and notifies on change;
  the go-gui view function reads snapshots each frame.
- It is fed by the backend interface (RPC-shaped calls and `Hub` topics).
- It is tested headless with the fake cluster in process (the spikes' core
  tests show the pattern).

**As built in N1.3**: one `state.Store` with an immutable `Snapshot`, which a
view function takes once per frame, and one notification for all changes that
came together. The Snapshot's `Scope` is a ctx that ends with the active
context; a screen belongs to the Scope it was opened with. It differs from the
web app in three ways: disconnecting the context on screen puts none on screen
(the web app goes on to another connected cluster), the last context comes back
at the start before its cluster answers, and a selection of several namespaces
is kept (`selectedNamespaces` in the session file). The sidebar's groups are a
table in Go that a test compares with `Sidebar.svelte`.

**As built in N1.7**: `internal/ui/shell` sits between this and the drawing.
Screens are values (`Place`), and the last three lists of the active cluster
stay open, so going back finds the filter, the selection and the rows as they
were left.

Stores, from E04: contexts (with connection state, display names, held names),
active context and selected namespaces, preferences, column prefs, session
tabs, shortcut registry with focus modes, bottom-panel tabs, port-forwards,
capabilities (fixed to desktop), volume browser flow, dialog state, toasts.

### 3.4 Where the code lives [proposed]

**As built in N1.1: two modules and no build tag.** `internal/native` is a Go
module of its own, with the binary's `main.go` in it (no `cmd/native.go`);
`internal/ui` stays in the main module and gains `boot/`, which starts the
services. Why: go-gui in the main `go.mod`, even behind a tag, would raise the
versions of `golang.org/x/sys`, `text`, `sync` and more for the shipped app,
change Nix's `vendorHash` and add its modules to every download, for a client
that may still be a no-go. The price: `internal/native/go.mod` repeats the main
module's requirements and wants a `go mod tidy` after they change
(`native:check` fails until then). The forks (5.2) are two `replace` lines in
that file; merging the modules at the cut-over is deleting it and taking those
lines over.

The proposal was one Go module, as today, with a build tag that selects the
frontend:

```
internal/ui/                 toolkit-free: no go-gui import (a test enforces it)
  backend/                   the interface screens use; inproc/ adapter
  state/                     client state (3.3)
  list/                      list core: from spikes/nativeui/core + the port of E02
  editor/ (text, yamlsyn,    the editor core, moved unchanged from spikes/nativeui/editor
           schema, diff)
  yamledit/                  a text that is edited: reading it as an object, merging, comparing, lines of what a cluster refuses
  term/ (vtparse), logview/  the terminal and log-view cores, moved unchanged
  search/                    the smart search language (Go port of E06)
internal/native/             go-gui; built only with the `native` tag
  app/                       window, navigation, screens, dialogs
  widgets/list, editor, term, logview, chart, timeline, tmpl (template renderer)
internal/desktop/portal/     the XDG portal client moved out of cmd/ (file dialogs, OpenURI)
cmd/native.go                //go:build native — boots the services in process and opens the window
```

- **The toolkit-free rule** is a Go test: `go list -deps ./internal/ui/...`
  must not contain `github.com/go-gui-org/go-gui`. The editor and terminal
  spikes already follow it (their READMEs, "Rules that keep the layers
  usable").
- **The template evaluator stays on the host** (`internal/plugin/ui`, plugin
  UI T5 to T8). The renderer contract is `schemas/ui-model.v1.json` and its
  generated Go types (`internal/plugin/ui/model`, from T2). The go-gui
  renderer depends only on those types.
- **Screens stay thin.** Everything that is not drawing or event mapping goes
  into `internal/ui/...` with tests. No abstraction layer over go-gui for
  screens: it would be a second toolkit to maintain. The exit plan (5.3) leans
  on the cores and templates instead.

### 3.5 Plugins in the native client

- Plugin UI is templates (decision 1(a) of the plugin UI spec). The native
  client renders the resolved view model; it evaluates nothing.
- List columns contributed by plugins are server cells already; the list
  widget draws them with their pending, error and unavailable states.
- Sidebar entries are declarative already (`GetPluginSidebarEntries`).
- Svelte plugin components never load natively. A plugin that still ships only
  Svelte components shows its template `fallback` or a "needs a newer
  plugin" notice. The trusted-UI switch (B of the plugin UI spec, 8.3) is
  web only.
- The conformance suite (`testdata/ui-conformance/`, plugin UI 14.5) gains the
  native renderer as its third runner.

### 3.6 Desktop integration

| Need | Today (Wails, `cmd/desktop.go`, 251 lines) | Native |
|---|---|---|
| Main window | Wails webview window | go-gui window |
| Pop-out windows | `OpenPanelWindow` loads the SPA with `?panel=` | A second go-gui window in the same process (shell spike) |
| File open dialogs | Portal, then GTK if its schema resolves, then an error (`cmd/filedialogs.go`) | Portal (moved code), then go-gui's zenity or kdialog. The GTK path and its cgo go away |
| Save dialogs (logs, exports) | Portal, then the downloads folder | Same |
| Clipboard | Browser clipboard | go-gui clipboard; no primary selection |
| Open URL | `Browser.OpenURL` | Portal `OpenURI`, else `xdg-open` |
| Notifications, tray, auto-update | None | None (go-gui has a tray and notifications if wanted later [source: README]) |
| Window decorations on Wayland | Compositor or GTK | libdecor, whose GTK plugin loads GTK 3 for the title bar [spike]; Hyprland draws none |

### 3.7 Wails, CGO, build and packaging

**During the port** both desktop builds exist: the default Wails build
(cgo, GTK, WebKitGTK, the embedded SPA) and `-tags native`
(`CGO_ENABLED=0`, no SPA). `klados serve` (`-tags headless`) is unchanged.

**After the cut-over** [proposed]:

- Wails leaves `go.mod`; `cmd/desktop.go`, `cmd/filedialogs.go`,
  `cmd/gtkdialog_linux.go` and `cmd/webkit_renderer.go` are deleted; `wails3`
  leaves `mise.toml`; the desktop build needs no C toolchain and no frontend
  build.
- The desktop binary no longer starts the loopback HTTP server.
- `klados serve` keeps the SPA and the Connect server (section 4).

**Per platform:**

| Platform | Build | Runtime needs | Packaging |
|---|---|---|---|
| Linux | `CGO_ENABLED=0`, cross-compiles from anywhere [source: README] | Loaded by soname at run time: libwayland-client, libwayland-egl, libEGL (glvnd), libxkbcommon, libdecor and a plugin, libgbm [spike; source: `docs/deployment.md` of go-gui]. Its own fonts are in the binary (6.5); the system's are found by scanning `XDG_DATA_DIRS`, `~/.local/share/fonts`, `/usr/share/fonts` and the directories that fontconfig's files name | Packages of its own (below, N8.6), beside the nfpm and AppImage tasks of the Wails app (`build/linux/Taskfile.yml`) |
| NixOS | `buildGoModule` with `CGO_ENABLED=0`: no `gtk3`, `webkitgtk_4_1`, `wrapGAppsHook3`, and no `pnpmDeps` for the desktop package | As built in N1.9: wayland, libxkbcommon, libglvnd and libdecor (without its GTK plugin) on the binary's run path (`-ldflags -r`), not in `LD_LIBRARY_PATH`, which exec credential plugins and the browser would inherit; the GL driver through glvnd; `gsettings` with its schema and dconf on `PATH` | `packages.native` during the port; `packages.default` after. The frontend's share of Nix upkeep (five `fix(nix)` commits since June for `pnpmDeps` hashes, pnpm pinning and code generation) leaves the desktop package |
| macOS | Metal, cgo-free, **arm64 only** [source] | none | The existing `.app` bundle, codesign and notarise tasks (`build/darwin`); the universal (Intel) build is dropped (decision 7) |
| Windows | Win32 and WGL, cgo-free; a CPU renderer when no OpenGL context is usable [source] | none (no WebView2 runtime) [inferred] | The existing NSIS task (`build/windows`) |

**Size and start-up.** The go-gui list spike is 86 MB stripped, of which
about 80 MB is klados' engine [spike]; unstripped it is 121.5 MB against
134.8 MB for a Wails desktop build from 29 November [count: `ls -l bin/` in
the main checkout]. Expect the native app in the same range as today.
Start-up is measured (N1.9): section 8.5 has the numbers and the budget.

**The Nix package as built in N1.9** (`packages.native` in `flake.nix`,
`nix run .#native`): 230 MB with everything it needs, 91 MB of it the client,
no compiler, shell or GTK. Its `vendorHash` is that of `internal/native/go.mod`.
What to know:

- **The GL driver is the system's**, loaded into the client's process, so it
  must not need a newer glibc than the package has. On the owner's machine
  (glibc 2.44 against 2.42 from `flake.lock`) NVIDIA's driver loads and Mesa's
  does not, and without a driver the client draws on the CPU. Then build with
  the system's nixpkgs, which gives the same `vendorHash`:
  `nix run .#native --override-input nixpkgs nixpkgs`.
- libdecor draws window frames on GNOME only; it comes without its GTK plugin,
  which would add 175 MB.

**The local build on NixOS** (`mise run native:build`, `bin/klados-native`) has the
libraries of the `gogui` shell on its run path, as the package has, so it finds the
driver from a terminal, a launcher and with an `LD_LIBRARY_PATH` of something else;
`bin/.klados-native-libs` keeps them from `nix-collect-garbage`. Elsewhere the system
has them, and the build is as it was.

**Without a GPU** the client draws with the CPU, and says so: a message at each start,
until it is closed, with what helps on this system, and a link in the status bar and a
line in the settings that stay (`app/cpudraw.go`; `Window.CPURenderer` is of klados'
fork, 5.2). The same change of it draws, and hands to the screen, only what differs
from the frame before. A frame of 1,000 pods, in ms of drawing, without the upload
(`BenchmarkCPURenderer`, and Xvfb; Ryzen 5 7600X):

| | before | now |
|---|---|---|
| 3840x2160 at 1.5, the list scrolls | 59 | 10 |
| 3840x2160 at 1.5, the pointer goes from row to row | 59 | 1.7 |
| 3840x2160 at 1.5, a frame in which nothing changed | 59 | 0.6 |
| 1280x800, the list scrolls | 7.7 | 2.5 |
| 1280x800, the pointer goes from row to row | 7.7 | 0.2 |

On a busy machine a list at 4K scrolls at 30 frames a second in place of 13, and the
pointer moves at 60 in place of 14. While nothing happens there are no frames, with
either renderer.

**The Linux packages as built in N8.6** (`mise run native:packages`,
`internal/native/packaging`): a deb and an rpm of 34 MB and an AppImage of 31 MB,
for amd64, in `bin/packages`. nfpm, squashfs-tools and the AppImage runtime come
from nixpkgs or by checksum through Nix; nothing needs root. What to know:

- The binary is linked with nothing but glibc, and asks for no version of a
  symbol of it. It says nothing of the machine that built it (`-trimpath`).
- What it opens at run time (`dlopen`) is declared as dependencies: libwayland-client,
  libwayland-egl, libxkbcommon and libEGL; libdecor, `xdg-open` and `gsettings` are
  recommended. The rpm names sonames, which Fedora and openSUSE both provide.
- The AppImage has libwayland-client, libwayland-egl, libxkbcommon and libffi with
  it, from nixpkgs, and uses them only where the system has none
  (`bundled_linux.go`): the GL driver is built against the system's. They need
  glibc 2.38 (Ubuntu 24.04, Debian 13, Fedora 39); before that a system without
  its own gets X11. Never in it: libEGL and drivers; nor libdecor, which is no use
  without a plugin that needs Pango or GTK, and which Xwayland brings along.
- Without libEGL the CPU draws the window, on Wayland if libwayland-client and
  libxkbcommon are there, else on X11, for which the client needs glibc alone. With
  neither it ends with a panic of go-gui that says so.
- All three have the menu entry, the icon, the licences of klados, of the fonts
  and, in one file, of every Go module in the binary.
- Not signed, and not in the release workflow: that is N8.7.
- Checked by unpacking, by what the binaries ask the loader for, and by starting
  the packed clients in a container that has glibc and nothing else (bubblewrap;
  X11 with Xvfb, and the AppImage on a headless Weston with Mesa and no Wayland
  libraries of the system). Not checked: an installation by apt or dnf.

---

## 4. The two-frontends question

Today one Svelte frontend serves the desktop webview and `klados serve`. A
native desktop client raises the question of who serves the browser.

What the plugin UI plan already changes: every template (plugin UIs, and
with decision 4 the 27 (a) rows) is drawn by both renderers from one model.
Whatever option is chosen, template work is done once. The rest (list,
editor, terminal, logs, chrome, screens: categories (b), (c), (d)) is where
two frontends cost twice.

| Option | Build cost | Keeping cost | What users lose | Plugin UI |
|---|---|---|---|---|
| **1. Native desktop; Svelte kept and developed for serve** | The port only | Every (b), (c) and (d) feature twice, forever: 18,254 lines of Svelte and TypeScript in those categories, plus 8,678 of (e) logic, kept in step [count]; Svelte, Vite, CodeMirror and xterm upgrades | Nothing | Two renderers forever; the conformance suite keeps them equal |
| **1b. Native desktop; Svelte frozen for serve** | The port only | Fixes and dependency updates; templates keep arriving because the web renderer exists anyway [inferred: about one task a month] | Serve users get no new host features (widgets, chrome, screens) after the cut-over; they do get new template panels and plugin UIs | Both renderers; the web one is needed until the cut-over anyway |
| **2. Native only; serve dropped** | The port, minus nothing | Lowest | Remote hosting (`deploy/kubernetes/klados.yaml`, the Docker image) | One renderer after the cut-over |
| **3. One Go UI, native and WebAssembly** | The port, plus a remote backend adapter (a Go Session client with credits, anchors, object watches, topics, reconnect; Connect wrappers for every RPC; logs and exec over WebSocket in the browser; the token flow), plus a light wire-types package so the browser build does not link the engine: about 20 tasks [inferred from the spike's sizing: 2,000 to 3,000 lines plus tests] | One UI codebase; the remote adapter must keep up with every backend change | In the browser: page find, selecting arbitrary text, links (middle-click, new tab), browser shortcuts, browser zoom; screen readers only through go-gui's hidden ARIA mirror (untested); pop-outs become tabs that load the whole module; a 7.4 MB gzip (5.2 MB brotli) first load against 1.4 MB gzip today [spike] | One renderer for both |
| **4. Thin frontends over backend view models** | Extend the panel model to the whole app: chrome, screens and dialogs as server-resolved models | Lower per feature once built | In serve mode every interaction is a round trip | Natural extension of templates |

Option 3's toolkit fact is verified: go-gui has a WebGL/WebAssembly backend
in core and its showcase runs in the browser [source: README]. What is not
known is how it behaves with klados' screens, since only a size proxy was
built. Option 4 is real only where a frontend draws data, which is what
templates already cover. The list, editor and terminal hold local state
(scroll, selection, cursor, the terminal screen) that a server model cannot
replace, so option 4 beyond templates buys little.

**Recommendation: 1b now (decision 2).** Keep the Svelte app for `klados
serve`, frozen at the cut-over except for fixes and what arrives as
templates. Decide between dropping serve (2) and WebAssembly (3) after the
cut-over, when it is known whether serve has users who need new features and
how go-gui's web backend has matured. Two reasons beyond cost: the frozen
Svelte app is also the exit plan if go-gui fails (5.3), and it keeps the
accessible DOM frontend available while native accessibility is unproven.

---

## 5. The toolkit risk

### 5.1 Project health [source]

See 1.3. In short: MIT; nine months old; very active; a second regular
contributor since September 2026 who now writes more commits than the
founder; frequent breaking changes (58 breaking changelog entries over 32
releases, `docs/NATIVE_UI_SPIKE.md` section 7); a release roughly every three
days through October and November, then a pause until 22 December; two bugs
hit in one day of spike work, neither reported. The second contributor
lowers the bus-factor risk. It does not lower the churn risk.

### 5.2 The forks

| Question | Policy |
|---|---|
| Where | **Since 26 December 2026:** [Vilsol/go-gui](https://github.com/Vilsol/go-gui) and [Vilsol/go-glyph](https://github.com/Vilsol/go-glyph), each with a branch `klados`: an upstream tag plus one commit for each change of klados, tagged `vX.Y.Z-klados.N`. `replace` lines in `internal/native/go.mod` name the tags, and Nix, CI and every tool fetch them like any module. The spikes stay on their own patches |
| What is carried | Only bug fixes and hooks klados needs, each also to be sent upstream as an issue or a pull request (none is yet). go-gui, 11 commits: first size on Wayland, presented frames, AT-SPI registration, mouse back and forward, name of a dialog, password, AT-SPI protocol, text for screen readers, colour of rich text, panics contained, the CPU renderer. The largest are the two for AT-SPI (6.6). go-glyph, one: fonts of the application (6.5). Goal: none |
| Settings klados forces | No network access from the toolkit: go-gui's markdown fetches mermaid diagrams from a remote service by default (`gui/markdown_mermaid.go`, plugin UI spec 1.4); klados turns that off and a test checks it |
| Taking upstream | Not on every release. One task per upgrade, about every 4 to 6 weeks or when a fix is needed: rebase the branch on the new tag (below), read the breaking entries of the changelog against the widget surface lists (the editor and terminal READMEs list every go-gui API they touch), run the native checks, the conformance suite and the toolkit-free test, regenerate the screenshot gallery |
| Who reviews | An independent review agent reads the upstream diff for the touched surface and for anything that opens network, file or process access. The owner reads the summary and runs a 4K smoke test before the bump merges |
| Known vulnerabilities | `mise run ci:vuln native` asks about the modules by the names of the forks, under which nobody reports any: look at go-gui's and go-glyph's own advisories with each upgrade |

**To change go-gui** (go-glyph is the same):

1. Clone the fork outside of klados' checkout and commit on its branch `klados`.
2. Try it in klados, from `internal/native`:
   `go mod edit -replace github.com/go-gui-org/go-gui=/path/to/the/clone`. The
   `native:*` tasks, `ci:lint`, `ci:vuln` and `ci:notices` all take the folder.
   Never commit that line. Two things refuse it: `native:check` at its end, as
   `go.sum` still has the tag, and the Nix build, which cannot see the folder.
   `git checkout go.mod` takes it back.
3. Tag the commit `vX.Y.Z-klados.N+1` and push branch and tag, **by the owner's word
   only**.
4. Put the tag into `go.mod`, run `go mod tidy` there, and give `packages.native` in
   `flake.nix` its new `vendorHash`.

**For a new release of go-gui:** rebase `klados` on its tag, drop the commits that it
has made needless, tag `-klados.1` on the new version, and go on with step 3. The
`require` line in `go.mod` gets the new version too.

**A tag is never moved or used again**, not even a minute after the push: Go's checksum
database keeps the first content for ever, and every build with another one fails. A
mistake gets the next number.

#### 5.2.1 From 0.101.0 to 0.102.0 (24 December 2026)

klados builds on 0.102.0 without a change of its code; go-glyph is still 1.31.0. The
page of the release on GitHub ends in the middle of the list, at the limit of 125,000
characters: read `CHANGELOG.md` in the module.

**Of the 17 breaking entries none broke klados.** Eleven are of the data grid, the date
and number fields and locales, which it does not use. What shows here, of these and of
the others:

| Change | Here |
|---|---|
| `OnMouseLeave` has the pointer in the shape's coordinates | None of klados' handlers reads it |
| A `Text` of one line shows a line break as a space (it drew the lines over what is below) | An error of several lines in a one-line place stays in it |
| Deprecated, gone in the next minor release: `Toggle` (now `Checkbox`), `ListBox`, `AccessRoleComboBox` (now `...Combobox`) | Renamed |
| A focused button has a second ring inside its edge, in the colour of its label | Off (`look.theme`): klados' border already shows on every fill, and only what is a stock `gui.Button` would have had two |
| A line that falls on half a pixel goes to the lower one | The borders of some tables are one pixel lower, the text stays |
| Scroll bars have a name | 47 new lines in 21 goldens of `app/testdata/a11y`: the nodes were there, and the goldens leave out what has no name |

**Better without our doing:** on X11 an input method that is slow, hangs, restarts or
starts after klados no longer costs the input or the window; a wheel that reaches the
end of an inner list does not go on with the page around it; a scroll bar with nothing
to scroll no longer takes the click for what is under it; a dialog takes the theme of
its own window; the frame's buffers are kept in large windows. Nothing of klados' own
could go for it. `DialogCfg.CurtainColor` could dim the window behind a dialog as
`App.scrim` does, but would be set in six places for one function of nine lines.

**klados' changes**, by the names that they had as patches before there was a fork. All
eight of go-gui are still needed.

| Patch | On 0.102.0 |
|---|---|
| `gogui/0001` first size on Wayland, `0002` presented frames, `shell/0001` AT-SPI registration | Apply as they are |
| `0001` back and forward, `0002` name of a dialog, `0003` password | Apply as they are. The third is a leak that is still there: the accessibility tree has the text of a password field (tried on 0.102.0 without patches; the line is the same in go-gui's main) |
| `0004` AT-SPI protocol | Its table of roles was fitted to the new role of a toggle button |
| `0005` text | The same for the role Terminal, on four systems; `ContainerCfg` has a file of its own now; one renamed function |

**#1680, the new AT-SPI bridge**, was merged into go-gui's main on 24 December and is
in no release. When one has it:

- **It replaces** `shell/0001` and most of `0004`: registration, signatures and
  properties, the numbers of roles, direct children, the window as a frame, and the
  events for focus, names, values and children. It also names a button by the text in
  it, and #1664 beside it keeps a session bus that hangs from holding up the start.
- **Of `0004` stays** what it does not have: an object that keeps its path when the tree
  around it changes (there it is the index of the node with its role, so a row
  that is inserted makes other objects of all behind it), that a widget can take the
  focus and taking it for a client (`GrabFocus` answers no), places in the parent, the
  roles of a switch and of a password, and an icon being no node.
- **`0005` stays whole**: it has no `Text` and says so. The part in `backend/atspi`
  (about 500 lines) has to be written again on its objects; `gui/a11y_text.go` and
  the widgets do not change.
- **`0003` matters more then**: the bridge of 0.102.0 reaches no client, the new one does,
  so every go-gui app gives its passwords to whatever listens on that bus. The owner
  should tell go-gui.
- The move is a job of its own, with `readertest` and `mise run native:atspi` as its
  check. Before it, offer upstream the stable objects (`A11yNode.ID`): the rest stands
  on them, and it is small.

The same release will have #1679: the window of an input method's candidates opens at
the caret for methods that draw their own preedit.

### 5.3 Exit plan

If go-gui is abandoned, or breaks something klados cannot patch:

1. **Keep the fork.** It is MIT. Maintaining only what klados uses is
   possible. Taking over the whole project is not: its `gui/` package has
   about 488,000 lines with tests [spike].
2. **What survives a toolkit change** [count, from the spikes]: the editor
   core (about 3,500 lines, 2,300 of tests), the terminal and log-view core
   (about 4,450, 1,700 of tests), the list core, the client state layer, the
   template evaluator (host side) and every template.
3. **What is rewritten:** the widgets (about 1,600 lines for the editor,
   1,700 for the terminal, plus list and charts), the template renderer
   (about 12 tasks, plugin UI 14.1), and the shell and screens. That is
   roughly stages 1, 6 and 7 of this plan again plus the renderer: about 45
   tasks [inferred].
4. **Meanwhile** the frozen Svelte app (1b) still works, in the webview or in
   a browser. Deleting the Wails shell at the cut-over removes the webview
   path; keeping its git history makes a return a revert, not a rewrite.

### 5.4 What would make me recommend against the port

- The owner's IME test (fcitx5 on Hyprland) fails and two tasks in the fork
  cannot fix it.
- The AT-SPI `Text` interface cannot be added without restructuring go-gui's
  accessibility tree.
- The shell spike shows that the four widgets cannot share one window with
  sane focus, or that a second OS window is not workable.
- The owner's day with the stage 1 build finds frame pacing or text quality
  problems on real clusters that the demos did not show.
- go-gui changes its licence, or its upstream stops for three months with
  breaking changes klados would need.

None of these is known to be true. Each is checked early in the stages.

---

## 6. Accessibility, IME, internationalisation, fonts

### 6.1 What is known

| Topic | Known | Marker |
|---|---|---|
| Accessibility tree | go-gui builds one (`gui/a11y_tree.go`) and exports it through AT-SPI (Linux), UIA (Windows), NSAccessibility (macOS), and an ARIA mirror on the web | [spike], [source] |
| AT-SPI interfaces | As released: `Accessible`, `Action`, `Component`, `Value`, none of them as at-spi2-core defines it, and **no `Text`**. With the patches of 6.6 all of them, `Text` and `EditableText` | [source] 6f7a827, 6.6 |
| UIA text | No `TextPattern` found by a code search (search, not exhaustive) | [source] |
| Custom widgets | The editor, terminal and log view expose their text (6.6) | N8.1 |
| Screen reader tests | None by a screen reader. klados' go over a private bus, with a client of their own and with libatspi | 6.6 |
| Today's app | 111 `aria-*` attributes and 69 `role` attributes; the list is a `role=grid`; xterm's screen reader mode is off by default | [count], [spike] |
| IME | go-gui: text-input-v3 on Wayland, IBus and fcitx on X11 (fcitx 4, and coming back after the daemon restarts, since 0.102); the editor and terminal spikes wired preedit and commit; never exercised; no surrounding text on Wayland | [spike] |
| Internationalisation | The app is English only; plugins have string tables (plugin UI T49), asked for by `LANG` | [count] |
| Bidi | go-text's bidi is incomplete (issue #316); the editor has no RTL | [spike] |
| Fonts | go-glyph as released scans font directories, without fontconfig; with no fonts there it draws no text and logs nothing. klados brings its own (6.5) | [spike], N8.5 |

### 6.2 What the shell spike should tell (assumed, not seen)

Its brief covers accessibility and text-input research. This plan assumes it
reports: what Orca can reach in go-gui's tree today, whether adding the
AT-SPI `Text` interface for a custom widget is a contained patch, and how IME
preedit and candidate placement behave in composed widgets. If it finds the
`Text` interface is not a contained patch, risk 1 rises and decision 6
becomes harder.

### 6.3 What only the owner can test

- IME with fcitx5 on Hyprland in an `Input` and in the editor (15 minutes,
  with the existing editor demo). This can happen before stage 2.
- Orca on the stage 1 build: does it read the cluster list, the sidebar,
  buttons, tabs and dialogs.
- Text quality and pacing at 4K on real clusters.

### 6.4 The minimum bar before anyone but the owner gets a native build [proposed]

1. Every control has a role and a name in go-gui's tree; the native checks
   locate elements by role and name, so a missing name fails a check.
2. Every action can be done from the keyboard; keyboard scripts in the checks
   reach every screen.
3. Orca reads the cluster list, sidebar, list rows, tabs, buttons and dialogs
   (owner, manual, per release).
4. The YAML editor's text, caret and selection are readable through AT-SPI
   `Text` (a fork patch, task N8.1), because editing YAML is the core task.
   The terminal and log view may follow in a later release; xterm's screen
   reader mode is off by default today. **Done**, all three (6.6), but for the
   owner's run with Orca.
5. IME commits CJK text in inputs and the editor on Wayland and X11 (owner).
6. Fonts: a UI font and JetBrains Mono embedded, system directories for
   fallback, and a visible warning when no font is found. **Done** (6.5).

Until the bar is met, the webview build stays the default and the released
one.

### 6.5 Fonts, as built (N8.5)

- `internal/native/fonts` embeds **Inter** 4.1 for the interface and **JetBrains
  Mono NL** 2.304 for code, each regular, bold, italic and bold italic: the two
  families of the web app, both under the SIL Open Font License 1.1 (the licences
  lie beside the files). They add 1.5 MB to the binary. `look`'s themes name
  them, and importing the package is all it takes; there are no temporary files.
- `make.py` makes the files from the projects' releases, whose checksums are
  those of nixpkgs, the same bytes every time. All characters stay. What goes:
  hinting instructions, which go-glyph does not run; Inter's contextual
  alternates, which draw `->` as an arrow. Inter's digits are the ones of one
  width, so a number that counts does not move what is beside it. The NL cut of
  JetBrains Mono has no ligatures: a column of a terminal or an editor is a
  character.
- Everything is drawn **and measured** with them, whatever is installed; a font
  of the system comes in for a character that they lack (CJK, emoji, icons of a
  Nerd Font). go-glyph cannot do that by itself, but klados' fork of it can
  (5.2): fonts in memory that come first and take part in the fallback; the scan of the
  system's fonts in the background, for which only the first text that needs one
  waits; links to directories are followed, and the directories in
  fontconfig's files are read (on NixOS nothing else says where fonts are); a hook
  for a character that no font has. With the 22 font packages of the owner's
  machine the client starts as fast as with none and takes 17 MB more.
- A character that no font has is said once in the window, as a toast, and once
  in the log: the kind of character ("Han"), and not the character, which may be
  a part of a Secret.
- Tests, each in a process of its own with a search path of its own
  (`fonts_test.go`): text is drawn with no font on the system; a character that
  only a font of the system has, found through links and through fontconfig;
  every character in the client's own texts and every icon that it uses is in
  what is embedded, but for the four scan lines of the VT100.
- To look at: `NATIVE_SCREENSHOTS=<dir>`, `TestScreensOfFonts` (100%, 150%, 200%).

### 6.6 Screen readers, as built (N8.1, N8.2)

**What was there.** go-gui up to 0.102 has an AT-SPI bridge that no client can read
(its main has a new one since 24 December, 5.2.1): names and parents are properties in the protocol and were methods of
other names, references and rectangles went out as loose values, events with an
interface and a signature that libatspi throws away, a button had the number of a
progress bar, there was no window and so no active one, and an object was the index
of a node, another one after each change. Two commits of klados' fork (5.2), each for
upstream:

- The protocol: the interfaces, signatures and numbers of at-spi2-core. An
  object keeps its path as long as its widget is there (`A11yNode.ID`). The bridge goes
  to the bus in the background, builds its tree when a client asks or listens, and
  tells of a name or a state only who asked for it. An icon is no node.
- Texts: `gui.A11yText`, what a widget says of its text: length, a range,
  caret and selection, the row and the place of a character, the character at a
  point, replacing a range, what changed. go-gui's inputs have one, a container
  takes one (`ContainerCfg.A11YText`), `gui.A11yString` is most of one for a text that
  is a string. On it are AT-SPI's `Text` and `EditableText`. Also `A11YActive`
  (on which row the keys act), the role Terminal, `Window.Announce`, and live regions
  with an ID, which are said when they come and when they change, once a second at most.

**Rules.** Offsets are characters (code points); what is one character to a user (an
accent, an emoji of several code points, CR LF) is one for a question by character. All
that touches a text runs on the main thread between two frames, and one answer has
1,048,576 characters at most, so a client asks for a long text in ranges. A password is
bullets. Nothing is computed for changes unless a client listens, which the registry
knows.

**What klados gives**

| | Text | Caret | Is said by itself |
|---|---|---|---|
| YAML editor, manifests, diffs (`widgets/editor/spoken.go`) | What the rows show: no folded line; folding is told as an edit | The primary one, and its selection | What is wrong with the line of the caret, "9 lines folded", in a comparison "Added" and "Removed", when that changes |
| Log (`widgets/logview/spoken.go`) | The lines in view, whole (8,192 cells of one) | The line that the user is at: Ctrl+Up and Ctrl+Down walk | While it is followed and has the keyboard: up to three new lines, or how many and the last |
| Terminal (`widgets/term/spoken.go`) | The rows in view down to the last with something on it | The program's cursor | By the screen reader, as of any terminal |
| Lists, sidebar, pickers, completions | | The row that the keys act on has the focus; below a field it is its active descendant | |

- What is typed over the bus (`EditableText`: dictation, Orca's own editing) goes the
  way of a completion: one step for undo, nothing in a text to be read only, and the
  owner asks about unsaved text as after typing. A terminal takes nothing.
- A log that is followed changes its text once a second for a client, a terminal ten
  times a second, however much comes in.
- What describes a text (its number of lines, whether a log is followed) is there for
  who asks; a change of it is told without the words, or Orca would say each new line
  twice.
- The line and the column are in the line under the text ("Line 12, column 3"), to be
  read there; said with each step they would be in the way.

**Cost** (`BenchmarkShown20MB`, 20 MB of YAML, 2 cores of a machine under load): nothing
while no client asks or listens. The first question about a text counts its characters,
39 ms once; the caret's offset is 11 µs then, a line 6 µs, a key and what it changed
13 µs, a million characters 0.3 ms. A frame of the list takes 0.19 ms, and 0.22 ms
while a client that has walked all of the window listens. The budgets of 8.5 hold.

**Tests.** `internal/native/readertest` is a client of the bus: a private `dbus-daemon`
without services, a registry of its own, and the signature of every answer and event
checked. The widgets' and `app/reader_test.go` use it, also for a Secret: nothing on
the bus holds a value before the user reveals it. `mise run native:atspi` runs the
registry and the library of at-spi2-core (2.58, by nix) on such a bus: against a
headless window, which libatspi finds, reads and types into, and against the built
client under Xvfb, which it hears while the keys go through the list, the palette and
an edit with an error in it (`internal/native/atspi.sh` prints all that is told). The
second has found what the first cannot, as the test window is none of go-gui's
backends. No screen reader ran; the owner's ten steps are in
[NATIVE_ORCA.md](NATIVE_ORCA.md).

**Not there**

- **macOS and Windows.** go-gui's NSAccessibility and UIA backends have names, roles
  and values. `A11yNode.Text` reaches them and nothing reads it: it wants
  `NSAccessibilityNavigableStaticText` (with `accessibilitySelectedTextRange`) in
  `gui/backend/metal/a11y_darwin.go`, and `ITextProvider` with `ITextRangeProvider` in
  `gui/backend/gl/uia_windows.go`. UIA asks on the thread of the window, so there the
  calls need no hop. `A11YActive` and the pace of events are missing there too.
- The numbers beside the text, colours (a level of a log, what is highlighted) and more
  than one caret are not in the text; a secondary caret is not told of.
- Rows have no position in the whole list ("3 of 30"), and a list is a panel and not a
  table: that wants AT-SPI's `Table`.
- Where the window is on the screen: Wayland does not say, so places are in the window.
- Moving the caret of a terminal, and selecting in it.

---

## 7. Stages

### 7.1 Before stage 1 can start

This is the direct answer to the owner's question.

| # | Item | Who | Time |
|---|---|---|---|
| 1 | The shell spike's verdict: widgets composed in one window, focus, multi-window, portal dialogs | Another agent, running now | Spikes of this size took 66 to 83 minutes |
| 2 | Decisions 1, 2 and 3 (start the skeleton; serve's direction; the in-process seam) | Owner | Minutes |
| 3 | The go-gui fork with the two spike patches, tagged and used through `replace`; the two upstream issues written | One agent, one task; the owner pushes the fork (decision 5) | 30 to 70 minutes |

Nothing else blocks stage 1. It does not need the plugin UI work, the
service-layer read-only guard, IME or accessibility, because it is read-only
and for the owner only.

### 7.2 Overview

| Stage | What | Tasks | Agent-hours with reviews | Depends on |
|---|---|---|---|---|
| 1 | Walking skeleton, read-only | 9 | 9.4 | 7.1 |
| 2 | Writes made safe; the list at parity | 14 | 17.5 (risky) | 1 |
| 3 | Editing: the YAML editor to production, apply and create | 9 | 9.4 | 2 (N2.1) |
| 4 | Detail pages through templates | 24 | 30.0 (risky) | 2, 3; plugin UI T7, T8, T11, T12, T15, T16, T21 to T24, T27, T29 |
| 5 | Terminal, logs, bottom panel, pop-outs | 10 | 10.4 | 1; shell spike for pop-outs |
| 6 | Events, overview, metrics | 7 | 7.3 | 2; 4 for the overview template |
| 7 | App screens and chrome to parity | 15 | 15.6 | 2; plugin UI T31 for global slots |
| 8 | Ship readiness and cut-over | 10 | 12.5 (risky) | all; the owner's soak |
| **Total** | | **98** | **about 112** | |

Hours: tasks × 50 minutes × 1.25, or × 1.5 for risky stages (2, 4, 8). Not
included: the plugin UI plan itself (about 52 agent-hours by its own
estimate, waves 1 and 2; 5 of its 50 tasks are done), and the owner's time at
each gate.

**Against the spike documents' human estimates.** They gave 6 to 10 weeks
(editor) and 6 to 8 weeks (terminal and logs) to production for one person,
and 6 to 12 months for the whole port. Those are human effort. Re-derived
from their feature tables as agent tasks: the editor is stage 3 (9 tasks,
about 9 agent-hours) and the terminal and logs are stage 5 (10 tasks, about
10 agent-hours).

**Wall-clock.** With three agents at a time and the dependencies above, about
45 to 60 hours of agent wall-clock time [inferred], spread over the owner's
gates and the plugin UI plan's progress. Stages 1, 2, 3 and 5 do not depend on
the plugin UI plan and can run while it proceeds.

### 7.3 Coexistence until the cut-over

- **As built in N1.1** (`internal/ui/boot`, whose package comment lists what
  the two apps share): the binary is `bin/klados-native` from its own module
  (3.4), not a tag. `config.json` is read and, in stage 1, never written, since
  each app saves the whole file as it knows it. No plugin is loaded (their
  storage and data have one owner, and a start prunes the shared Wasm cache)
  and no port-forward is made. Every cluster is read-only in the backend,
  whatever the settings say.
- **A second binary.** `go build -tags native .` gives the native desktop
  app; the default build stays the Wails app. Nix gets `packages.native`;
  mise gets `native:build`, `native:run`, `native:test`. A runtime flag in
  one binary would link both Wails (cgo, GTK, WebKitGTK) and go-gui, so a tag
  is better.
- **Not released** until stage 8. The owner runs it beside the webview app.
- **Shared config, separate UI state.** Both use `internal/config` (the same
  Go code, so no format conflict). The native build writes its UI session
  to `session-native.json` until the cut-over, because two processes saving
  `session.json` on a 500 ms debounce would overwrite each other [proposed].
- **Settings changed in the native client** lie over `config.json` until then, in
  `session-native.json`: 7.10.2 has the rules, and how to take them back.
- **The cut-over** follows the default-engine plan's shape: flip the default
  build to native with the webview behind a tag for one release (N8.9), then
  delete Wails (N8.10).

### 7.4 Stage 1: walking skeleton (read-only)

The smallest native app a user could run for real work: connect, pick a
cluster, list any kind, open an object, read its YAML. No writes, so it is
safe on real clusters before the read-only guard moves (3.2).

| Task | What | Files | Depends on |
|---|---|---|---|
| N1.1 | **Done**, with the differences 3.4 and 7.3 give. Scaffold: `native` build tag, `cmd/native.go` booting the services in process without the HTTP server, the package tree of 3.4, the toolkit-free test, mise tasks | `cmd/native.go`, `internal/ui/`, `internal/native/app/`, `mise.toml` | 7.1 |
| N1.2 | **Done** (3.1). Backend interface and in-process adapter v0: contexts, connect and activate, kinds from discovery, descriptors, Views, object watches, `GetResourceRaw`, Hub topics | `internal/ui/backend/` | N1.1 |
| N1.3 | **Done** (3.3). Client state v0: contexts with connection state and display names, active context, namespaces, kinds | `internal/ui/state/` | N1.2 |
| N1.4 | **Done.** List core into the product from `spikes/nativeui/core` (`Table`, `Rows`, `Selection`, cell text) with its tests | `internal/ui/list/` | N1.1 |
| N1.5 | **Done** (package comment of `widgets/list`; the shell of N1.7 wires it): rows on canvases instead of a tree of cells, anchored rows, column resize. `mise run native:bench` measures it. List widget into the product from the spike: sort, filter, keyboard, live rows | `internal/native/widgets/list/` | N1.4 |
| N1.6 | **Done**, with folding, indent guides and word wrap, which stage 3 had (N3.2, N3.3), autoscroll while selecting (N3.5) and the copy button (N3.4). Editor core moved, widget in read-only mode, viewer of one object. `completion.go` and `schema` moved in N3.8; `diff` moved, because a refresh finds the reader's place with it | `internal/ui/editor/…`, `internal/ui/yamlview/`, `internal/native/widgets/editor/`, `internal/native/widgets/yamlview/`, `internal/native/look/` | N1.1 |
| N1.7 | **Done.** Shell v0: cluster list, sidebar of kinds, list screen, object view with YAML, status bar; also a command palette, cluster and namespace pickers, back and forward, links to the owner and the namespace. `mise run native:bench` measures the whole window too. The mouse's back and forward buttons need klados' fork of go-gui | `internal/ui/shell/`, `internal/native/app/` | N1.3, N1.5, N1.6 |
| N1.8 | **Done** (8.4). Native check harness and checks 1 to 6; also one session that uses everything the client has, writes to no cluster and leaves the files of the desktop app byte for byte as they were | `internal/native/app/user_test.go`, `checks_test.go`, `session_test.go` | N1.7 |
| N1.9 | **Done** (3.7, 8.5). Nix `packages.native` with the libraries, fonts, `gsettings`, a menu entry and an icon; `mise run native:startup` measures the start of that package. A restart had the last cluster asked everything twice (discovery, access, the search for Prometheus), which `TestStart_AsksWhatItNeeds` now rules out | `flake.nix`, `internal/native/startup.sh`, `internal/native/app/startup.go` | N1.7 |

Parallel: N1.1 first; then N1.2 with N1.3, N1.4 with N1.5, and N1.6 (three
agents); then N1.7; then N1.8 and N1.9.

**Gate.** `mise run native:test` green (core tests, toolkit-free test, checks
1 to 6, headless). Screenshots of each screen from the CPU renderer. The
owner uses it for a day, read-only, on real clusters at 4K, and tries an IME
in the filter box. **The owner's go or no-go for the full port is here**
(decision 1).

### 7.5 Stage 2: writes made safe; the list at parity

| Task | What | Files | Depends on |
|---|---|---|---|
| N2.1 | **Done** (3.2). Read-only guard into the service layer: one guard used by the Connect handlers and the native client for all 33 writes; a test that every write method refuses on a read-only cluster | `internal/services/readonly.go`, services, `internal/server/readonly.go` | 1 |
| N2.2 | **Done** (3.2). Same guard for bulk, plugin command and exec paths; the existing `TestReadOnly_EveryProcedureIsClassified` extended to service methods | `internal/services/`, `internal/server/` | N2.1 |
| N2.3 | **Done** (7.5.1). List state port: anchored windows, scroll mapping, status chip (all in stage 1), diagnostics counters (resorts, disturbed rows) | `internal/ui/list/` | 1 |
| N2.4 | **Done** (7.5.1). Column prefs: width, order, pin, hide, persistence per kind and cluster | `internal/ui/list/`, `internal/ui/shell/`, `internal/ui/backend/` | N2.3 |
| N2.5 | **Done** (7.5.1). Widget: column resize, reorder, pinned columns, sticky header, horizontal scroll | `internal/native/widgets/list/` | N2.4 |
| N2.6 | **Done** (7.5.2). Selection, bulk bar, bulk delete dialog with typed confirmation and delete impact, Delete key | `internal/ui/list/picks.go`, `internal/ui/shell/change.go`, `internal/native/app/change.go`, `internal/services/` | N2.1, N2.3 |
| N2.7 | **Done** (7.5.2), but for plugin items, of which there are none yet. Row context menu, with declarative plugin items, kept inside the window; YAML over the list | `internal/native/widgets/list/picks.go`, `internal/native/app/change.go` | N2.6 |
| N2.8 | **Done** ("As built in N2.8" below). Smart search in Go with a shared table of golden cases, also run by Vitest; autocomplete | `internal/ui/search/`, `internal/native/widgets/list/filter.go`, `testdata/search/`, `frontend/src/lib/search/__tests__/` | 1 |
| N2.9 | **Done** (7.5.3). Saved filters; namespace selector and favourites | `internal/ui/shell/filters.go`, `internal/ui/shell/pick.go`, `internal/ui/backend/`, `internal/native/app/filters.go` | N2.8 |
| N2.10 | **Done** (7.5.3). Load plans: details chip, "Load details", metadata-first placeholder | `internal/ui/list/status.go`, `internal/native/widgets/list/` | N2.3 |
| N2.11 | **Done** (7.5.3; the sparkline column in 7.9.2). Cell renderers: badge, age, progress, containers with state colours, controlledBy, plugin cell states | `internal/native/widgets/list/`, `internal/ui/list/` | N2.5 |
| N2.12 | **Done** (7.5.3). Export the filtered view; portal code moved to `internal/desktop/portal` | `internal/desktop/portal/`, `internal/realtime/export/`, `cmd/`, `internal/native/app/export.go` | N2.1 |
| N2.13 | **Done** (`NATIVE_PARITY.md`). Native checks 7 to 9, 15, 17 to 19, 32 to 34 | checks | N2.6 to N2.12 |
| N2.14 | **Done**. Native checks 20 to 27, 36 to 46 (slow loads, load plans) | checks | N2.10 |

Parallel: {N2.1, N2.3, N2.8}, then {N2.2, N2.4, N2.9}, {N2.5, N2.10, N2.12},
{N2.6, N2.11}, {N2.7, N2.13, N2.14}.

#### 7.5.1 Columns, as built (N2.3 to N2.5)

- **Rules.** `list.Layout` has them, and `testdata/list-columns/cases.json`
  says what they are: `TestColumnCases` (Go) and `view-columns.cases.test.ts`
  (Vitest, over the web's `ViewColumns`) run every case. A rule that changes is
  changed there first. The columns of plugins are among those of the kind's
  descriptor, so they need nothing of their own.
- **Where they are kept.** The client has what `config.json` says and
  keeps what the user changes in `session-native.json`, with all other settings
  and by the rules of 7.10.2, which also says what to do when this becomes the
  main app (`columnPrefs/<gvr>`, where `null` is "reset"). `Backend.Settings` is
  the one place to read. Then decide on the key: the web app reads and writes `columnPrefs[gvr]` for
  all clusters and ignores `clusters[id].columnPrefs`, which is what the native
  client changes.
- **With the mouse.** Drag a title to move its column (held at the edge it
  scrolls the others), drag its right edge for the width, double-click that to
  fit; the right button has sort, fit, pin and hide; "Columns" above the list
  opens the picker. Shift and the wheel, a tilting wheel and a trackpad scroll
  sideways, over the titles too.
- **With the keyboard.** Tab from the rows goes to the titles, one stop for
  all: Left, Right, Home and End go through them, Enter or Space sorts,
  Ctrl+Left and Ctrl+Right move the column, Shift+Left and Shift+Right change
  its width, Menu or Shift+F10 opens its menu, Escape or Down goes back.
  Alt+O opens the picker.
- **For screen readers** a title is a button that says its order, whether it is
  pinned, and "column 3 of 8"; a row says its cells in the order of the columns.
- **Counters.** `Table.Diag` counts per query what the web client logs as
  `rt.fe.view.*` (diag.ts), by the same names. A check reads them from
  `u.client.list.T.Diag()`.
- **Otherwise than in the web app, on purpose:** Name cannot be unpinned (the
  menu of the web's header can); changes hold for the cluster they were made in;
  pinned columns that do not fit into two thirds of a narrow list scroll with
  the others, where the web cuts them off; the picker keeps its rows in place
  while columns are chosen; a column is at least 40 pixels wide, not 20.
- **Known limits:** once a width was changed, the columns do not stretch with a
  wider window, as those of the web do. A menu opened with the keyboard still
  goes by the pointer if that lies over it (go-gui).

#### 7.5.2 Selection, changes and the row menu, as built (N2.6, N2.7)

- **`--allow-writes`.** Without it the client is read-only on every cluster as
  before: `boot.Options.AllowWrites` is what sets `Capabilities.ReadOnly`, so
  the services refuse by name and the gates refuse the rest. Whatever writes
  is there all the same, out of use and with the reason. With it a cluster
  that `config.json` has as read-only stays so, and one that the desktop app
  makes read-only meanwhile is so here within seconds (7.10.2). The
  badge at the top, in red, says that this client changes clusters. The
  window looks for leftover volume browser pods only then, by itself (7.8.3).
- **Selection.** Ctrl and a click, a click on the box, or Space picks a row;
  Shift with a click or the arrows picks up to there; Ctrl+A or the box in the
  header picks all that the filter finds, or nothing if something is picked.
  Escape picks nothing. A click still opens, and picks nothing. Picks are
  objects (`list.Table`, `picks.go`). `Picks()` reads the keys of the whole
  View at the moment it is asked.
- **The bar** stands in place of the title of the list, so no row moves and none
  is covered: how many, Delete, and what else the kind allows (`shell.Ops`:
  labels and annotations; scale for Deployments and StatefulSets; restart for
  those and DaemonSets). In a narrow list the rest is in the row menu, which
  "More…" opens.
- **A change** (`shell.Change`) is frozen when it is asked about: the dialog
  counts and names its objects, and each request carries the UID. It runs
  through `backend.Change` on `services.Bulk`, eight at a time, under the ctx
  of the window. The dialog says what became of the objects as it goes: done,
  already gone, replaced, refused, uncertain (sent, and the cluster went away),
  failed, not begun. Stop, or Escape, begins with no more, and waits for those
  under way, at most 10 seconds. If all went well the dialog closes and the
  status bar says so; otherwise it stays, with the reasons and whom they
  concern.
- **Delete** asks for the name or the count to be typed by the rules and in the
  words of the web app (`delete-impact.ts`; `TestChange_WhatHasToBeTypedFirst`
  has them). Kinds that own others have the choice of the propagation. What
  goes with it is counted meanwhile (`services.Bulk.Dependents`): ReplicaSets,
  Jobs and Pods by owner, what is in a namespace, the Pods of a node, the
  objects of a custom kind. Nobody has to wait for it.
- **The row menu** opens with the right button, the Menu key and Shift+F10, for
  the row, or for all picked ones if the row is one of them. go-gui keeps it
  inside the window.
- **The dialog** is go-gui's modal one with content of the client's own. The
  keyboard starts on Cancel, or in the field to fill in, stays inside, and goes
  back to where it was. Its name is of klados' fork of go-gui.
- **Otherwise than in the web app, on purpose:** an object that leaves the list,
  deleted or not matching the filter any more, leaves the selection, so nothing
  is done to what the user cannot see (the web keeps it, also across another
  filter); Shift again picks another range from the same row instead of adding
  one; Delete works on the row with the keyboard when nothing is picked; the
  row menu acts on the selection (that of the web acts on its row only); a
  single delete carries the UID, and has Force and the propagation; restart is
  offered for many; the counts of what goes along are new; a scale has no
  number to begin with.
- Items of plugins in the row menu are in 7.10.3. Logs and terminal come with stage 5, and the
  reference that kubectl takes is not in the web app either. A kind that cannot
  be deleted or patched is found out by the API server's answer: the discovery
  does not keep the verbs. An outcome that comes after the window was closed is
  in the log only.

#### 7.5.3 Filters, namespaces, details, cells and export, as built (N2.9 to N2.12)

- **Saved filters** (Alt+F, the button beside "Columns", the palette). Those of
  `config.json` are offered and stay as they are: a row says "in config.json".
  New ones are the client's own, in `session-native.json` (`filters` by context,
  `""` for all, and GVR), as `SavedFilter`s whose `search` is the text of the
  box, so nothing of the text is lost and the web app can read them. F2 renames
  one, Shift+Delete deletes it, and one saved under a name that is taken
  replaces it. A filter goes into the box as finished words. `search.Saved` is
  `savedFilterToQuery`, but quotes a value that needs it. When this becomes the
  main app: append them to `savedFilters` of `config.json` once.
- **Namespaces.** A text field in the header with its list right below it, as in
  the web app (`Combobox.svelte`); the rules are in `internal/ui/shell/pick.go`, the
  drawing in `app/namespaces.go`. Typing filters; Enter or a click adds a name or
  takes it out, and the list stays open; "All namespaces" and the cross go back to
  all; Escape, Tab or a click elsewhere close it. Beyond the web app: Alt+N opens
  it with its text selected, Shift+Enter shows one name alone, "All namespaces" can be
  reached with the keys, and the field is there too while the names are not known,
  when any name can be typed.
  After those that are selected come the favourites, and then
  the five used last, as they were when the list was opened. The favourites
  are `favoriteNamespaces` of `config.json`, until the user changes them here
  (Ctrl+D or the star): from then on `session-native.json` has them. The web
  app offers them first, too, changes them in its settings only, and has none
  of the rest.
- **Details** (load plans). The settings are those of `config.json`. The chip says "Loading details 4,000 of 10,000", "Details not loaded",
  "Filter waits for details …" or what is wrong ("Details failing"), in the
  words of the web app, with the reason beside it, and the rest as its tip.
  "Load details" is a button and a command; a sort or a `column:` filter by a
  column without values asks for them too. Meanwhile the rows stay in load order
  and such cells are grey bars that do not move: nothing is drawn until they
  come. A row says "details on their way" or "details not loaded".
- **Cells.** What a cell has no room for is a tip, half a second after the
  pointer came to it: text that is cut, each container with its message and
  restarts, the time of an age, the owner by name, why a dot is red, what "…",
  "–", "—" and "!" mean. For screen readers the containers and "evaluation
  failed" are in the words of the row. The owner is in the row menu ("Go to
  ReplicaSet …"), as a click on a row opens the row. There is no "stale" cell:
  the lists do not get that (`internal/plugin/enrichment.go`).
- **Export** (the button beside "Columns", the palette) writes YAML or JSON of
  what the filter finds, in its order: whole objects and no columns, as the web
  app does, and by the same code (`internal/realtime/export`). So it waits for
  details, and the values of Secrets are never in it. The portal asks where
  (`internal/desktop/portal`); without one the file goes to the downloads folder
  under a name that is not taken. The status bar says where it is and what is
  missing in it.
- **Missing:** an export cannot be cancelled but by closing the window. Filters and
  favourites that the desktop app changes show after a restart.

**Gate.** Every write refuses on a read-only cluster through both paths (Go
tests). The list checks green. The owner's 4K scroll test within the budget
of 8.5.

**As built in N2.8.** `testdata/search/cases.json` is the language of both
apps: what a query says, what the View gets, what is offered, what the box
makes of it. `golden.svelte.test.ts` runs it over the web's parser and
`SmartSearch.svelte`, `golden_test.go` over `internal/ui/search`; a case with
`native` says where the native client does something else, and why. There is no
regular expression and no error in the web's language. 37,000 random queries
read the same in both.

Fixed in the web's parser, which wraps a library for mail: `-(` never returned
(the page hung), and `is:x`, `to:x`, `s:x` and its other mail words threw. They
are text now, as any word before a colon that klados does not know.

What the native client does otherwise:

- `OR`, parentheses, a list (`ns:a,b`) and a qualifier without a value
  (`label: app`) are refused at the box, with the reason, and the rows stay as
  they are. The web leaves the first three out of the filter without a word and
  looks for the last in the names.
- A word that is not finished (`label:`, `or`, an open quote after a
  qualifier) does not count yet. In the web the list is empty while one types a
  qualifier.
- A space in quotes ends no word, and a value with spaces, commas or quotes is
  put in quotes when it is chosen. In the web's box both take the value apart
  (`SmartSearch.svelte`, not changed). A value with both kinds of quotes cannot
  be written, so it is not offered.
- With nothing typed no suggestion is selected yet, so Enter goes to the rows
  and Tab to the next thing; in the web both write `label:`. Suggestions of
  the text before are never taken for those of the text now.
- Escape closes the suggestions, then clears the filter, then goes to the rows
  (the web only has the first). Enter or Down without suggestions goes to the
  rows, and so does the cross that clears.
- `-ns:a,b` is one word in the box, not two.
- `column:status=Running` (`col:`), as on the web since T13: the columns are
  offered, then their values with the counts of the rows that the other words
  leave, and what is in none. The counts follow the rows while they are offered,
  four times a second at the most; the web asks once. A column that the list has
  not, or `column:status=` without a value, is refused at the box and the rows
  stay; the web leaves the second out and sends the first, for the server to refuse.
  When a column goes, a filter by it is refused, and it is in order again when the
  column comes back (`TestTable_FilterByAColumnThatIsGone`).
- What is chosen puts the caret behind it. The toolkit left it where it was, so
  what was typed after a chosen `namespace:` went into the middle of the word.

The filter goes out 150 ms after the last key, as in the web. The table's
owner has to `Poll` at `Wake` for that, as for everything else. Suggestions are
Facets of the View, at most 50 of the most used; the first request for a label
reads all objects off the UI goroutine, but under the lock of the View's
family (`member.Facets`), so a frame may wait for it once. Saved filters
are in 7.5.3.

### 7.6 Stage 3: editing

| Task | What | Files | Depends on |
|---|---|---|---|
| N3.1 | **Done** (7.6.1). Editable YAML tab: save, conflict banner, Refresh, Apply (the spike's `objedit`), unsaved-edit guard on navigation | `internal/ui/yamlview/edit.go`, `internal/ui/yamledit/`, app | N2.1 |
| N3.2 | **Done** in N1.6, folds carried through an edit in N3.1. Folding and indent guides | `internal/ui/editor/`, widget | 1 |
| N3.3 | **Done in N1.6** (`internal/ui/editor/rows.go`). Word wrap | editor core, widget | N3.2 |
| N3.4 | **Done** (7.6.2). Unified diff; the Drift tab; copy and export buttons | `internal/ui/yamledit/drift.go`, `internal/ui/yamlview/drift.go`, widgets | N3.1 |
| N3.5 | **Done** with N3.1. Context menu, autoscroll while selecting, caret blink, links in hover | widget | 1 |
| N3.6 | **Done** (7.6.1). Lint: recovery after the first syntax error | `internal/ui/yamledit/check.go` | 1 |
| N3.7 | **Done** (7.6.3). Apply manifest dialog (file through the portal, paste) | `internal/ui/manifest/`, `internal/native/app/draft.go` | N3.1, N2.12 |
| N3.8 | **Done** (7.6.3). Create resource dialog (templates, schema completion) | the same, `internal/ui/editor/schema/`, `widgets/editor/help.go` | N3.1 |
| N3.9 | Native checks 29, 31, 53 (**done**, `internal/native/app/edit_test.go`), 59; the editor's golden and fuzz tests in CI | checks | N3.1 to N3.8 |

Parallel: {N3.1, N3.2, N3.5}, {N3.3, N3.4, N3.6}, {N3.7, N3.8}, N3.9.

**Gate.** Checks green; the owner edits real objects for a day.

#### 7.6.1 Editing the YAML of an object, as built (N3.1, N3.5)

- **Where.** `internal/ui/yamlview` is the state of an edit, `yamledit` what it
  takes to read, merge and compare texts, `Backend.SaveYAML` the write. The
  widget is `internal/native/widgets/yamlview` over `widgets/editor`, which
  can change its text after `SetEditable`. Without `--allow-writes`, or on a
  read-only cluster, the Edit button is out of use and the bar says why.
- **Edit** (button or Ctrl+E) begins with the newest version: if there is one,
  it is read first. Ctrl+S saves, Cancel or Ctrl+E ends it. The keys of the
  text are those of CodeMirror (package comment of `widgets/editor`); Tab
  indents, and leaves the text right after an Escape that had nothing else to
  do.
- **A save** replaces the object (`UpdateResourceRaw`), as the web app does:
  hidden `managedFields` are left out, and the cluster keeps its own. The
  version sent is always the one that the edit was made from, whatever the text
  says. A text with another name or namespace is refused before it is sent.
  One save at a time; what is typed meanwhile is an edit of what was saved.
  With nothing changed, nothing is sent.
- **Changed meanwhile.** The banner says so while the user types, and names the
  fields. They can look at what changed, put their edit on top, or take the new
  version, which undo takes back. Undo past either is an edit of the old
  version again, and cannot be saved over the new one.
- **Nothing typed is lost.** Deleted, the cluster down, read-only by now, a save
  refused or without an answer: the text stays, and the banner says what is the
  matter. After a save without an answer the object is read again once the
  cluster answers: either it has all that was typed, which ends the edit, or it
  did not get it, and the user can save again. klados never sends it twice.
  Another row, kind or cluster, Escape, the cross, Disconnect, Quit and closing
  the window ask first (`shell.Options.Stay`); if the cluster leaves the
  kubeconfigs, the text can still be copied. A save goes on when its screen is
  left, and the status bar says what became of it.
- **Problems.** The YAML is checked 300 ms after the last key, off the UI
  goroutine; the line and the message show below the text, F8 goes to the next.
  Every error of the syntax is found, not only the first (`yamledit.Check`): what
  the YAML package cannot read is read again field by field and item by item, down
  to the smallest piece that is wrong, so nothing is said of what only follows from
  another error. What is left is checked against the schema of the kind, as in the
  dialog of 7.6.3; unknown fields are warnings, and while there is an error of the
  syntax no field is said to be missing. At most 100 errors of the syntax and 500
  problems are said.
  A field that the API server names is marked in the same way. All else that it
  says is in the banner.
- **Format** (Alt+Shift+F, the palette, the menu of the text; also in the dialog of
  7.6.3) gives each line the indentation that klados writes itself
  (`yamledit.Format`). Only spaces change, so comments, order, texts, long numbers and
  anchors stay as they are, and undo takes it back in one step. It reads the text
  before and after, and refuses one with an error, or that would not say the same
  (`FuzzFormat`). It works off the UI goroutine (0.3 s for 1 MB); taking its text over
  costs 0.8 ms then.
- **Otherwise than in the web app, on purpose:** Format there writes the object anew,
  without comments. "Put mine on top" merges by
  line, so that what others changed stays; the web's Refresh only moves the
  version, and a save then takes their changes back. Where both changed the
  same lines the user's stay, and the banner says so. The banner comes while
  typing, not at the save. Cancel asks. `0644` is 420, as for kubectl, where the
  web sends 644; long integers keep their digits.
- **Missing:** drafts: an edit does not survive the end of the client.
- **What it costs** at 4K, from the key to the frame, p95: 0.6 ms in 1 MB, 2 ms
  with folds and wrapped lines, 0.6 ms in 20 MB (`BenchmarkEditor/…/type`). A new
  version of an object of 1 MB takes 2 ms to compare and merge. The check takes
  1.4 s for 20 MB in the background, up to 3.3 s with errors in it
  (`BenchmarkCheck`), and 1 MB made to be slow takes half a second
  (`TestCheck_Hostile`). Against a schema only texts of up to 4 MB are checked.

#### 7.6.2 Drift and diffs, as built (N3.4)

- **The diff** is `editor.NewDiff` over `yamledit.Compare`: the numbers of both
  sides, "+" and "-", and how many lines are left out where they are the same.
  "Your changes" and "What changed" of an edit, the Drift tab and the trial of a
  manifest are the same widget. Copy takes it as `diff -u` writes it.
- **The Drift tab** is the last one of every kind (the web app has it for custom
  kinds only, and hides it where nothing was applied). It reads the object, as
  the caches do not keep the annotation of `kubectl apply`, and again after each
  change but one of the status alone.
- **Left out** are the status and what the server writes in metadata, as in the web
  app, and also every field that the configuration does not set: the defaults,
  but a label that somebody added too. "What was not applied (n)" counts these and
  shows them. Items of a list are matched by their key; one that nobody applied, a
  sidecar say, is always shown.
- **Not compared:** quantities in another writing (`1000m` and `1`) differ. An
  object applied on the server side only has no such configuration, and the tab
  says so.
- **The values of a Secret** are hidden there, and in the copy of it, as in the trial of
  a manifest (7.6.3), until "Reveal values"; they are hidden again when the Secret
  changes. "Your changes" and "What changed" of an edit show them, as the text does.
- **Export** in the YAML tab saves what is on screen, an edit too, where the portal
  says, or in the downloads folder, readable for the user only.

#### 7.6.3 Applying a manifest and creating an object, as built (N3.7, N3.8)

`internal/ui/manifest` is the state (its package comment has the steps),
`Backend.Try` and `Send` the requests, `internal/native/app/draft.go` the dialog.

- **To open it:** Ctrl+O applies a manifest, Ctrl+N asks for a kind and creates an
  object of it, and "+" beside a list one of its kind. The dialog stays with the
  cluster it was opened for.
- **The text** is pasted, opened from a file (the portal, or the toolkit's own dialog
  where there is none; 16 MB at most), or begins as a template in the namespace of
  the selection (`default` if that is not one). What replaces it is undone by
  Ctrl+Z. It may have any number of objects, also in a `List`, as an export has.
- **Checks as one types:** syntax, `apiVersion`, `kind` and `metadata.name`, kinds
  and namespaces that the cluster does not have, an object that is there twice, and
  the schema of each kind. Each problem has its line.
- **Check** (Ctrl+Enter) asks the cluster about each object, four at a time, with
  dry runs: `GET` and `PATCH …?dryRun=All` for an apply, `POST …?dryRun=All` with
  strict field validation for a create. What comes back is shown object by object,
  with a diff. One that the cluster refuses, or that has a problem, is left out and
  says why; the others can still go. An object in a namespace that the text itself
  makes cannot be tried, and is sent after it. So is one whose kind the text defines
  (a CustomResourceDefinition), once the cluster serves that. What was refused, or
  waits for an answer, is on top of the list; so is what failed when it is done.
- **The question** names the cluster and the number of objects. No key but the button
  sends anything. Then they go out one after another, one request each
  (`PATCH` with the field manager `klados`, or `POST`), and say what became of them:
  created, changed, so already, failed, uncertain, not sent. Stop, a cluster that
  goes down and one that became read-only end it before the next. None is ever sent
  twice; "Back to the text" and Check show what is there by then.
- **Fields of others.** The trial names them, who manages them, and their values now
  and after (`ui/manifest/others.go`, drawn by `app/draftothers.go`). The user says
  for each object, or for all at once, whether it is left out, which it is until
  then, sent without these fields, or takes them over. For an object without them
  the cluster is asked once more, so the diff is always the one of what is sent.
  Only what was named is forced (`services.OthersError`, whose ticket stands for the
  fields, their managers and values): what others changed or took since is asked
  about again once the rest was sent.
- **The values of Secrets** are hidden in all that a Draft says until the user asks for
  them, Secret by Secret ("Reveal values", `ui/manifest/secret.go`); so they are in no
  frame to a browser either. That is what is in `data` and `stringData`, in kubectl's
  annotation, and in a field that a Secret does not have (`yamledit.Hide`). The keys stay:
  `(hidden)`, and `(hidden, changed)` for a value that would be another one. What the API
  server or a policy says of a Secret may quote a value, so it is hidden too, but for
  which fields it is about; that somebody may not do it, or that there is no such
  namespace, is said. Another check hides all again. The text itself is shown as it was
  typed. The warnings of policies about Secrets are not logged (`cluster/link.go`).
- **The web app** has the same Drafts and words since December 2026, for both of its
  dialogs, over a WebSocket (`internal/server/manifest.go`). It writes the text in its
  own editor.
- **Read-only clusters** have all but the last step, which says why. The gate of the
  connection lets dry runs pass for that, if the call says that it is one
  (`cluster.DryRuns`) and the request has `dryRun=All`; the previews of plugins
  stay refused there, as before.
- **Not tried.** A kind that another API server than the cluster's own serves (an
  APIService) is never tried, whoever may write: that one may take no notice of
  `dryRun` and write. klados' built-in groups are known to be the cluster's own. For
  another it reads the APIService of the group and version, or else the
  CustomResourceDefinition; a user who may read neither gets no trial either
  (`AppService.keepsDryRuns`, `UntriedError`). Such an object is "not tried", with the
  reason; the question and its button count them, and show all that would be sent.
  An apply says whether there is one already. If the cluster refuses it for fields of
  others, the user is asked then.
- **Nothing typed is lost** without a question: Escape (twice, from within the text),
  Cancel and closing the window ask. With the dialog the text is gone, and it is in no log.
- **Completion** (Ctrl+Space, or as one types) and hover come from
  `SchemaService.GetSchema`, read once per kind; the YAML tab has them too. The
  links of what a hover says are below it, three at most, and open in the browser;
  the pointer can go there.
- The web app has the same checks, completion and hover, from here (`/ws/yaml`).
- **Otherwise than in the web app:** a new object begins in `default` where not one
  namespace is chosen (there in the first one that is, or in the context's own).
- **Missing:** a kind whose CustomResourceDefinition is in the same
  text has to be applied after it; the discovery does not keep the verbs, so kinds
  that cannot be created are offered too.

**Pictures**: `NATIVE_SCREENSHOTS=<dir>` with `TestScreensOfDraft` and `TestDrift`.

### 7.7 Stage 4: detail pages through templates

Depends on the plugin UI plan for the evaluator, the panel manager with an
in-process API, view tables, actions, forms and dialogs, and on the web
renderer tasks that make the conformance suite real (T21 to T24, T36).

| Task | What | Files | Depends on |
|---|---|---|---|
| N4.1 to N4.12 (cut into tasks, and what is done: 7.7.1) | go-gui template renderer for the `ui/1.0` vocabulary, from `spikes/pluginui/gogui/render`, joining the conformance suite as its third runner (12 tasks, the plugin UI plan's figure) | `internal/native/widgets/tmpl/`, `testdata/ui-conformance/` | plugin UI T7, T8, T11, T36 |
| N4.13 | Detail frame: page and drawer, tab bar from `detailPanels`, template tabs and host blocks, the deleted-object banner. **Done** (7.7.3) | app | N4.1 |
| N4.14 | Object actions toolbar and dialogs (scale, rollback, drain, expand, the four deletes, cordon, cron); `objectAction` templates where an action is a patch. **Done** (7.7.4) but for drain, which waits for operations (N4.22), and the templates, as the client loads no plugins | `internal/native/app/toolbar.go`, `internal/ui/shell/actions.go`, `internal/services/bulk.go` | N2.1, plugin UI T15, T16 |
| N4.15 | Host blocks in the renderer: events, related, metadata, code and yaml, logs, terminal. **Done** (7.7.1; the log of several pods: 7.8.4) | tmpl, widgets | N4.13 |
| N4.16 to N4.23 (cut into tasks, and what is done: 7.7.2) | Built-in templates for the 27 (a) rows (8 tasks). Shared with the web app, which renders them with its own renderer; each replaces a Svelte panel there | `internal/plugin/ui/builtin/`, `frontend/src/lib/components/panels/` removals | plugin UI T21 to T24, T27, T29 |
| N4.24 | Native checks 20, 28 and 50 on the full detail frame | checks | N4.13 to N4.23 |

Parallel: three renderer tasks at a time with one template-authoring task.

**Gate.** The conformance suite passes on the native renderer for every
element it advertises; the web app shows the built-in templates in place of
the old panels with its browser checks green; detail checks green.

#### 7.7.1 The template renderer, as built (N4.1 to N4.9), and the rest

| Task | What | State |
|---|---|---|
| N4.1 | The model without drawing (`internal/ui/panelview`) and the frame of a panel (`widgets/tmpl/panel.go`, `place.go`): states, IDs, tooltips, focus, panics, ticking | done |
| N4.2 | The 17 value types (`values.go`) and the 123 icons | done |
| N4.3 | Containers and display blocks: section, group, tabs, columns, grid, card, repeat, text, markdown, callout, emptyState, fields, stats (`blocks.go`, `text.go`) | done |
| N4.4 | code with a text, long texts, code with a source, and diff (`panelview/long.go`, `code.go`) | done |
| N4.5 | The third runner of the conformance suite, the native gallery, the benchmark | done |
| N4.6 | `actions`: buttons and menu, confirmation, progress, result and undo over RunAction, and the `Action` handler behind every `onClick` (`panelview/actions.go`; `actions.go`, `menu.go`, `question.go`, `toasts.go`) | done, with bulk actions (PLUGIN_UI.md, 4.10.8) |
| N4.7 | `table` with rows (sort, filter, windows, expanded rows, `paged`) and `conditions`, which is one (`panelview/table.go`, `table.go`) | done, with pages (T14) |
| N4.8 | `table` over a view (`viewTable`): the app's list in a panel (`panelview/viewtable.go`, `viewcell.go`; `viewtable.go`) | done, with bulk actions (PLUGIN_UI.md, 4.10.8) |
| N4.9 | `list`, `steps`, `timeline` (`collections.go`), `tree`, `graph` (`graph.go`) | done |
| N4.10 | `form` with the 15 inputs, and the `dialog` of a model with its steps (`panelview/forms*.go`; `form*.go`, `dialog.go`; the window: `app/dialog.go`) | done; a `code` input has no completion or checks from its `schema`, and dates are typed, without a calendar |
| N4.11 | Host blocks: `metadata`, `related`, `events` (`host.go`, `internal/ui/detail`), code with a `source` (`code.go`), `yaml`, `logs` and `terminal` (`tools.go`, `app/paneltools.go`). This is N4.15 | done |
| N4.12 | `chart` (this is N6.5; `chart.go`, 7.9.2) | done |

**How to add a block.** In a new file:

```go
func init() {
	Register("steps", func(at Place, b *panelview.Block) gui.View { return at.steps(b.Key, b.V.(*model.BlockSteps)) })
}
```

- Nothing else is to be registered: `Missing()`, which the host is told so that
  it puts fallbacks in place, is what has no `Register`. In the suite a type
  that is registered may no longer be drawn as missing, and whatever is around
  it has to go on being right.
- `at.Width` is the room there is, and every part works out that of its parts:
  the toolkit knows widths only after the views are built. A part that is
  wider than it was given fails `TestGallery`.
- IDs come from `at.ID(b.Key)` once per block, parts of it append `:name`. An
  ID is what focus, scroll positions and hovering survive an update by, so
  derive it from a key or a label, not from a number.
- What the user chose goes to `at.Memory()` (add a kind there), with
  `Window.InvalidateLayout` after it.
- Controls are a `Press`: name, description that is also the tooltip, why it is
  off, focus outline. A text that repeats the name of what it is in is
  `Silent`; go-gui would have a screen reader say it twice.
- What is costly is worked out in `memo(at, d, …)`, by the pointer of a part of
  the model: `panelview.Share` keeps that for all that an update leaves alone.
- A text that changes by itself calls `at.Until(when)`.
- Texts of a model go through `Line`, `Text` or `Silent`, or through
  `panelview.Plain` where klados' own words are in the same string.

**Tables** (`panelview.Rows` and `TableState`, drawn by `grid`) decide as the web
does (PLUGIN_UI.md 4.16): order, search, selection by row key, columns, open
rows, focus. The order is kept for the session, the rest until the panel closes.

- Only the rows on the screen are built, on `gui.VirtualList`, which measures
  them, since an open row is as high as its blocks. That was enough: no canvas.
- The keyboard is at a cell, which is the one stop of the table. While its row is
  scrolled out of sight an empty shape stands in for it, so its keys still work.
- Widths come from the four longest texts of each column. What is left goes to
  the columns without a width of their own.
- **No room** (`panelview.Beside`): what lacks comes first from the columns that can
  give some, down to their least width: a text that wraps to its longest word and a
  third of its length, up to 240 px, a meter to its label and a bar of 32 px. Then the
  widest columns go below each row, as on the web: a line each, with their name, never
  the first column. Their names stand in a second line of the header and sort, a line
  without a value is left out, and the arrows go through the cells that a row has. So
  nothing scrolls sideways.
- `Handlers.OpenRows` is told which rows are open. No message takes it to the
  host yet, so whoever has none sets none, and a row without blocks cannot open.
- Bulk actions show, off, with the reason: RunAction has no field for rows.

**A table over a view** (`viewed` in `viewtable.go`) is the list of 7.5 in a panel,
`List.Rows` on a `core.Table`, with the head, the bulk bar and the words around it
of the tables with rows. The engine has the rows, whatever their number.

- **Cells.** A column brings its own reader (`list.Column.From`, a
  `panelview.ViewCell`), which makes a cell of its parts as `column-cell.ts` does.
  On a canvas chips are boxes, a meter is a bar with its text, "since" counts on,
  and a secret is dots. Tooltips, the icon of `bool` and `icon`, images and
  sparklines are not drawn there: the text or "—" stands for them.
- **The query** is that of the model, for the panel's own cluster whatever the
  model names, and only if the plugin may list the kind (`Site.View`). With it go
  what the user searches for, as in the box of the lists, and the order, which the
  session keeps. A new model, other namespaces or a search ask for another one;
  the rows stay until it is answered. A selector that this client does not know
  is an error, not a table of other objects.
- **While nobody looks** (another tab, a closed section, `Panel.Rest`) there is no
  View and no timer. Who comes back finds the rows and the place where they were
  (`Table.Resume`). All tables and counts of one kind share one list and watch. Two
  tables with the same query share the View; `views.<v>.count` has one without an
  order of its own, as on the web.
- **Size.** As high as its rows, from 3 to 12, then it scrolls. At its ends, and
  where nothing is to scroll, the wheel turns the page. The first column stays in
  sight; the others are at least as wide as their values need, else they scroll
  sideways.
- **What a row does.** A click and Enter run `onRowClick`, by default its object is
  opened; a click on a reference or a link in a cell goes there. The first two
  `rowActions` are buttons at the end of the row, fewer where they would take more
  than a third of the width. The menu of the row (right button, "…", Shift+F10) has
  all of them, with the reason for one that is off, and also what the cells lead to
  and what can be copied of them. All of it goes by the UID and the version of the
  row, also if it moved meanwhile.
- **Keyboard.** Tab stops at the search, the menu of the columns, the rows and the
  titles; the buttons in the rows are no stops, as the menu has them. The arrows
  move by row, not by cell. `/` and Ctrl+F go to the search, Enter from there to the
  rows. With `select`, Space picks; with `multi` also Shift, Ctrl+A and the boxes.
- **Below it** stands how many items there are or were found, and what is not right
  with them ("Partial", "Cluster unreachable: …"). Without rows the reason
  is in their place, or the template's `empty`.
- An item of go-gui's menus may have no colon in its ID: it does nothing then.

**Texts** (`Place.listing`, for `code` with a text and with a `source`):

- With a title, a header has it, the size of a long text, the language and Copy,
  which says "Copied" for a moment.
- *The whole* of a long text, or of an object's part, is `panelview.LongText`: read
  when it is wanted ("Show all", Copy, or a block with nothing in the model that
  came into view), once, and again when the version is another. The last one stays
  until the new one is there. `Handlers.Text` is `Backend.PanelText` with the
  revision on screen; `app/panel.go` asks again by itself if the state went on
  meanwhile, and `Panel.Set` lets one that was late be asked for again. A failure
  says why and has "Try again"; nothing is copied then.
- Past 16 KiB, or 3,000 lines, all of it is shown by `widgets/editor`, read-only:
  it looks only at the lines on the screen, so 1 MiB takes 0.1 ms of a frame, and 4 to
  6 ms once to open. It has line numbers, search and the keys of the YAML tab. TOML,
  INI and shell have no colours there (`editor.Options.Plain`), only in the first
  lines.
- *A source* is followed as every host block, and read with `Backend.ReadPart`,
  since a watch lacks `binaryData`: when the block is drawn, which in a closed
  section is when it is opened, and again for another resource version, and when the
  cluster is back.

**Logs, terminals and YAML** (`Place.tool`) are widgets of the window
(`widgets/podlogs`, `podshell`, `yamlview`), which `tmpl.Options.Tools` opens; the
renderer has their caption, height, permission and end.

- 60% of the window, 256 px at least; a terminal without a shell is as high as what
  it says. The caption is klados' word on what is shown.
- *A shell* opens on a click only, and is one of the window's: it runs on after the
  panel, and the Terminal tab of its pod and Alt+S have it. On the web it ends with its
  block. A block shows the shells that were opened like its own (with its `command`,
  or without one); of two blocks with the same one the second says "It is shown above".
- *A log* rests while nobody looks (`podlogs.View.Rest`), and goes on behind its last
  line. `tail` has no meaning here: older lines come when the user scrolls to them.
- *An editor* opens to read, with Edit, if the plugin may update the kind and the
  cluster is not read-only; else the object is static text. The values of a Secret are
  read on a click. One that is open stays when editing is no longer allowed, and does
  not save. With something typed it outlives its block, is asked about before the page
  closes, and the text can be taken along when the cluster goes away.
- *Keys*: `Panel.Tool` is the one that has the keyboard, and gets the keys that its tab
  would; a shell gets all of them (`App.panelGrabs`). Out: Ctrl+Shift+M, then Tab, and
  Escape, then Tab.
- A dialog has none of them, and says so.

**A card** that folds is remembered for each object, a section for each kind.

**More of a list** (`more.go`, PLUGIN_UI.md 4.2.1): "Show N more" calls
`Handlers.SelectTab` with the key of the list and `next`. The keyboard goes from the
button to the first of the entries that came (`Place.seam`), which is where the
reader is; a table scrolls by itself, so there it stays on the button.

**Long lists** (`spot.go`): of a `repeat`, `list` or `timeline` with more than 40 entries
those more than a screen away from the window are empty room as high as they were,
20 at a time. 2,000 of them took 20 to 90 ms of every frame, and take 1 to 2 now.
A screen reader finds them when it scrolls, as the rows of a table. The cells of a
grid are all drawn, and so are chips and labels: 2,000 take 10 to 14 ms.

**The keyboard and the page.** The toolkit does not scroll to what Tab reaches; the
panel does (`Panel.revealFocus`). Only what has the keyboard gets a key, never what is
around it: `Place.Keys` is how the title of an item gets those of its list.

**A tree** (`panelview.Tree`) has one stop for the keyboard and the arrows of a file
tree; the level of a node is in its description. **A graph** has one stop, too: the arrows
follow its lines (`panelview.Along`). Its lines are on canvases of at most 500 curves, because the toolkit
drops a canvas with more than 200,000 triangles of a colour without a word, and are drawn again only when
they changed or the keyboard went to another node.

**Actions.** `panelview.Actions` is the web's `ActionRunner`: what needs no klados
is done by the window (`Handlers.Action`), everything else goes to an
`ActionHost`, `panelview.NewHost` over `Backend.RunAction` and `PreviewAction`.
The ctx is the window's. What the screen of a panel does (`app/panel.go`):

```go
opt.Host = panelview.NewHost(windowCtx, backend, shell.ReadOnly, shown) // shown: the ActionRequest of the PanelState on screen
opt.Tell = toasts.Tell                                                  // one tmpl.Toasts for the window
content = append(content, toasts.Views(w)...)                           // last in the window; a scrim while w.DialogIsVisible()
```

- Without `--allow-writes`, or on a read-only cluster, whatever changes
  something is off with that reason. klados refuses it all the same.
- *The question* has klados' words as title, facts and button ("Delete"), then
  the preview, then a box "The plugin says" with all that is the plugin's. Danger
  is `Danger` of the question, not the intent of the template. The keyboard starts
  in the field to type in, else on Cancel for a danger, else on the yes. Escape is
  a no, and so is closing the panel. The preview is asked for once the question
  is on the screen, or by the user where it is only offered.
- *The end* is a toast: done, with Undo for as long as klados offers it; sent;
  refused and "may have taken effect" as warnings; failed as an error. If no
  answer came the same click is sent again after 1 and 3 s, then the toast offers
  to ask again. In this process an answer always comes.
- `TestRunAction_EndToEnd` does it with klados' services, a plugin that has a
  template only, and a synthetic cluster; `TestAnActionOfAPanel` does it in the
  window.

**Forms and dialogs** do what PLUGIN_UI.md 4.8.4 and 4.9.1 say. `panelview.Form` and
`panelview.Dialog` have the drafts, what goes to klados and when, what is wrong and
where, and the step shown. What the window checks while somebody types are klados'
own checks (`ui.CheckInput`), so both say it in the same words.

```go
opt.Input = live.SetInput        // backend.Panel: what is typed, answered by a model with its inputRev
opt.Sources = tmpl.Sources{…}    // namespaces, objects of a view, a file from the disk
opt.Frame = &tmpl.Frame{…}       // only for the panel of a dialog: its window
panel.Reopened()                 // the panel was opened again: it gets what was typed once more
```

- **A control** gets a `control`: its field, ID, name, description (what is wrong, why
  it is off, its help), and whether it hides its text. A new input type is a case in
  `control.draw`. The ID of a field is that of what is around it, and all that is in it
  begins with that and a ":", by which `follow` knows which field has the keyboard.
- **A dialog** is one of the toolkit's, which has one at a time: for klados' question, or
  a file dialog that the toolkit draws itself, it goes aside, and its picture stays under
  the question. "Discard what you entered?" is asked inside it.
- **Read-only**, as this client is unless told otherwise: inputs can be filled in, and
  the submit is off, with the reason. The web has everything off. An input that the
  template disables stays off, for which klados gives its reason and not that of the
  cluster.
- **A secret** is bullets on the screen and for a screen reader (go-gui gave the text
  itself to the accessibility bus, klados' fork does not), and is not
  copied while it is hidden. The eye shows it for a minute.
- **Typed and not sent**: a form in a tab is asked about before the object is closed
  (`App.stays`), as an edit of the YAML is; the web drops it.
- What the keyboard comes to is scrolled into sight, in every panel (`Panel.sight`):
  the toolkit does not.
- Ctrl+Enter submits from anywhere in a form. It is a command of the window, since a
  text of several lines would take it.
- Enter in the list of a `resourcePicker` waits for the search it belongs to, so it
  cannot take an object of the search before.

`TestAUserAtAForm` fills in every type with the keyboard and submits it to a synthetic
cluster; `TestAUserAtADialogOfATemplate` does a flow, with its question and undo.
The forms that people see there are those of klados' own, the Schema tab of a CRD and the
Drain tab of a node, and with `--plugins` those of plugins.

**What the toolkit forces** (the comment above `TestConformance` is the list the
test applies): fewer roles, no heading levels, no separators, no state that is
"not expanded" or "not checked"; a paragraph is one text with its links after it;
removed and added lines have "−" and "+" in the text; a tile reads value first;
the order of a column is in the description of its button; a cell of a table has
the name of what is in it; the current step is a selected one; what is chosen in a
list is in the description of its button; the title of a column of a view table also
says which one it is. A table is held to its file with room for all its columns. All
171 models pass whole.

**The suite has no model** with an `icon`, `image` or `labels` value
(only `values.svelte.test.ts` and the tests of `widgets/tmpl` check them). Both
renderers need one; its `a11y.json` is the web renderer's to write.

**Different from the web on purpose.** Skeletons do not pulse, since that would
have the window drawn all the time. Code has the colours of the native YAML
editor. Only code and diffs can be selected with the mouse; the rest has its
copy buttons. Of a diff no more than 3,000 lines are drawn (the web draws all): that much
takes 3 ms of every frame. Times read
"20 Dec 2026, 14:00:00", as there is no locale. Characters that turn the
direction of a text are dropped where klados' words follow in the same line, and
in all of a question. The words of a plugin are never the title or the button of a
question, which the web still has (PLUGIN_UI.md 4.10.5 asks for this). A name in a
cell is on one line, cut. An action that is off has a grey text, no dashes.

**Cost of an update** that changes one value, at 4K, view, layout and render
list, without what a GPU does (`-bench Panel`; load average 10 on 12 threads):
40 fields 0.3 ms (p95 0.4), 500 labels 1.7 ms (p95 2.7), 3,000 lines of code
2.8 ms (p95 3.5), a table of 200 rows and 16 columns 2.0 to 2.9 ms (p95 3.6 to
3.9; load average 13 to 16). That table also takes 8 to 12 ms to read and to
compare with the one before, on the UI goroutine, for each update that changes
something: `Decode` could move off it. The same model again costs nothing.

**A table over 100,000 pods** of which 100 change each second (`-bench ViewTable`, 4K,
2 threads, load average 29 to 51 on 12): 0.9 ms a frame while it scrolls (p95 7.9),
where the list of the same pods alone in the window takes 10.8 (p95 25). It has 12
rows on screen, the list 56.

**Pictures**: `NATIVE_SCREENSHOTS=<dir>` with `TestGallery` in the shell with
fonts, every model at 280 and 1,280 px in both themes and at 3,840 px dark, to
hold against those of `mise run ui:gallery`; `TestGalleryOfActions` adds an open
menu, a question with its preview, and the toasts, `TestGalleryOfMore` the states of
long texts and lists, `TestGalleryOfForms` a list to choose from and a refused form,
`TestGalleryOfViewTables` every type of value in a view table, `TestGalleryOfDialogs`
(in `app`) a dialog in the window, and `TestScreensOfViewTables` (in `app`) a view
table of a plugin.

#### 7.7.2 The built-in templates: the way they are shipped, and the 27 rows

How they are shipped, protected and written is `docs/BUILTIN_PANELS.md`; its
section 4 has what the vocabulary cannot say yet. One template is about 30 to 60
lines of YAML with its cases.

| Task | Rows | State, and what it needs |
|---|---|---|
| N4.16 | The way of shipping; A12 StorageClass parameters, A18 ResourceQuota, A19 LimitRange, A20 HPA, A21 PDB, A23 Conditions | done |
| N4.17 | A07 Node conditions, A09 RBAC rules, A10 Role binding, A14 CRD summary, A22 Webhook configurations | done |
| N4.18 | A02 Deployment details, A04 Ingress rules, A16 NetworkPolicy rules, A17 EndpointSlice addresses | done; A02 was in no descriptor and is a new tab, Details |
| N4.19 | A03 Service endpoints, A13 CSI driver capabilities, A25 Validation warning banner | done, live where the Svelte panels asked once; A25 with the slot above the tab bar (below) |
| N4.20 | A05 ConfigMap data, A06 Secret data, A15 CRD schema browser | done; A15 shows the fields as a tree, where the Svelte panel had the JSON of the schema |
| N4.21 | A11 ServiceAccount, A24 Pod diagnosis banner | done; A24 with the slot above the tab bar (below) |
| N4.22 | A08 Node drain, A27 Plugin settings | A08 done, as an operation of klados' own (PLUGIN_UI.md 6.3.1); A27 open: the `settings` slot (T27) |
| N4.23 | A01 Overview tab | done (below) |

A26, the cluster overview page, is N6.6 (7.9.3). N4.17, N4.18 and N4.19 can run at the
same time: each adds files of its own to `internal/plugin/ui/builtin` and to the
suite, and they meet only in `ResourceDetail.svelte` (lines taken away), in the
list of bare kinds of the fake cluster (lines added) and in
`TestBuiltinModels_ManyEntries` (an object added). The engine work that N4.19 to
N4.23 named is done: more of a list on demand, long texts outside the model,
`filter` on `lookupAll` with `sources.<name>.complete`, and `RunAction` with
`openPanel` for klados' own templates (`docs/PLUGIN_UI.md` 3.4.1, 4.2.1, 4.4.7,
4.10.5).

**The Overview tab, as built (N4.23).** `overview.yaml` for every kind, and
`fragments/container.yaml` for each container, sidecar, ephemeral and init container.

- Its top is the host block `overview` (PLUGIN_UI.md 4.7.9). What the engine computes for
  the descriptor's fields comes with the object, so the first model is whole.
- Labels and annotations are tables with "Edit", "Remove" and "Add", one key at a time: a
  merge patch of that key alone. The Svelte panel read the object anew and replaced it
  whole, which a change between the two made a conflict, and which takes the right to
  update instead of to patch.
- A container says what it uses of its limits (`metric: {usage, by: container}`), after
  what it asks for, which is there at once. Variables and mounts are tabs of the card:
  of 50 containers with 30 variables each only what is looked at is in the model.
- In the web app the fields of the row stand in the tab for the frame or two before the
  first model, so no frame shows the page empty (a browser check).
- **Measured** (`BenchmarkOverview`, load average 4 on 12 threads): an evaluation takes
  0.4 ms for a pod with one container, 0.9 for three, and 3.1 for 50 containers with 30 variables
  each, 300 labels and 300 annotations, whose model has 79 KB. Of such a pod 10 containers, 25
  labels and 25 annotations stand there at first; the others are a click away. From the click on a
  row to its content the web app takes 33 ms for an ordinary pod (18 before) and 90 ms for that
  one (50 before, all of it at once); the row's fields stand there after 18.
- Left out: "Controlled By", which the chain of owners says one line above, and the number of
  tolerations among the fields, which their heading has.

**The slot above the tab bar, as built (A24, A25)**: `detailBanner`, for klados' own
templates only; PLUGIN_UI.md 4.11 says why, and what would have to hold for plugins.

- **Which kind has which**: its own banner, or else that for every kind. No list in the
  descriptors: `builtin.Banner` finds it.
- **`pod-diagnosis.yaml`** names the cause, what the cluster says of it and what to do.
  Besides what the Svelte banner knew, it has pods that no node takes, containers that run
  for a minute without being ready, and pods whose containers are not made for three
  minutes; it says "OOMKilled" where the container waits in "CrashLoopBackOff" for it, and
  nothing of a pod that is being deleted. It is CEL, not the enricher: 0.03 ms.
- **`warnings.yaml`** goes by the types that klados knows (`health()`), as the health dot of
  the lists; the second table of them in the web app is gone. A type nobody knows may well be
  False without harm (`Paused`), so the Conditions tab colours it, and the banner is silent.
- **In the native client** it is above the tabs of the page, at most 40% of the window
  high, and scrolls.

The native renderer draws these three whole (7.7.1). **`openPanel: portForward`** needs
nothing: the client has no port-forwards and says so in
`host.cluster.capabilities`, so the button is not there.

What the native renderer has to add since:

- **View tables and list columns:** `openPanel` in `rowActions` or `onRowClick` goes to
  RunAction with the row, like a dialog: only `perform.target` is the row's object.
  A `listColumn` with `column.onClick` (4.17) waits for plugins in the client.
- **`navigate.gvr`** and references without the namespace of a cluster-scoped kind:
  nothing, the model has the result.

#### 7.7.3 The page of an object, as built (N4.13, N4.11 in part)

`internal/ui/detail` decides (tabs, states, the overview's model, what host blocks
read) and has no toolkit; `internal/native/app/detail.go` is the page and its bar,
`app/panel.go` a tab that the template renderer draws, `widgets/tmpl/host.go` the
host blocks.

**Where.** An object opens in a drawer over the right of its list (`App.content`,
`drawerWidth`), as in the web app, half as wide as both have room and then as the user
drags its edge; “Full page” or Alt+Enter gives it all of that, and so does a window with
no room for both (720 px). The list under it does not move: its columns stand and are as
wide as if nothing lay over them, a click on another row opens that one, and Escape
closes the drawer. What can be seen of it ends where the drawer begins: its buttons, its
filter and its bars are there, and the columns can be scrolled from under the drawer, the
pinned ones giving way where they are wider than the room (`list.Table.Cover`). So
nothing lies behind the drawer that could take a click, and the web's list ends there,
too, though that lays its columns out anew.

**Tabs** are the `detailPanels` of the kind in the web app's order:

| Kinds | Tabs |
|---|---|
| Pods | Overview, Logs, Terminal, Events, Metrics, YAML, Drift |
| Deployments, StatefulSets, DaemonSets, Nodes | Overview, the template if there is one (Details), Events, Metrics, YAML, Drift |
| ResourceQuotas, LimitRanges, HPAs, PodDisruptionBudgets, StorageClasses | Overview, the template (Usage, Limits, Scaling, Budget, Parameters), Events, YAML, Drift; HPAs have Metrics, too |
| Custom and other kinds without a descriptor | Overview, YAML, Events, Conditions, Related, Drift |
| Every other kind | Overview, Events, YAML, Drift |

- **A new built-in template** needs nothing here: a file of its ID in
  `internal/plugin/ui/builtin` is a tab. **A tab that the window draws** is a line
  in `labels` (`detail/tabs.go`) and one in `openTab` (`app/detail.go`).
- Left out, as they are not there yet: aggregate logs, drain,
  and the panels that are no template yet.
- Events is a model that klados makes itself, and so is the first tab of
  an event, so all of them are one kind of tab with the templates, with the renderer's
  focus, tooltips and copy buttons.

**A tab** is opened when it is first shown, which for a template means through the
gate (`Backend.OpenPanel`), told `Hidden` when another is chosen, and closed with
the object. While it is hidden it is not evaluated, its host blocks watch nothing
(`Panel.Rest`) and its overview is not made anew. Related, which reads lists of the
namespace, is closed and opened again (`opened.leave`). What it showed stays, and so
does its place. The next object of a kind opens on the tab that the kind was left
with, but at the top. (The web app begins each object on its first tab.)

**Nothing flashes.** The old object or tab stays on screen for up to 100 ms, until
the new one has what it is there for (`settled`). After that comes the new page,
empty, and 150 ms after it began the skeletons.

**States.** The object is followed by name (`detail.Followed`), which keeps the
last there was:

| State | What the page does |
|---|---|
| Deleted | A line says so, everything stays, actions are off with that reason |
| Another one of the name | Shows the new one, and a line says that it is new. Events and children are those of the new one |
| Not there, or not permitted | The tabs say why; YAML and logs ask for themselves |
| Cluster down | A line says that this is the last known state; it goes on by itself |
| A panel that ended | The reason and "Try again" in its tab; the others go on |

**Host blocks** decide as 4.15 of the plugin UI plan has them. Events are a table
from 720 px on and the short list below (560 on the web), drawn on
`gui.VirtualList` and not on `widgets/list`: a canvas has no cells for a screen
reader, which the suite asks for, and there are 500 rows at the most. Owners are
followed, not read once.

**Actions.** The question is a dialog over the scrim. While it is open the
window's own keys and dialogs wait, and afterwards the keyboard is where it was.
Toasts are the window's, so they outlive the page.

**Keys.** Ctrl+PgDn and Ctrl+PgUp go through the tabs, the arrows on the bar too,
Enter in the list goes into the tab, Ctrl+E edits the YAML from any tab.

**Where a template leads.** `openPanel` with `logs`, `terminal`, `yaml` or `edit` goes to
that tab of the page if its target is the object on screen, on the container it names,
and else to a tab of the bottom panel, so that the user stays; `open` in a `page` gives
the object the whole page; a link opens the browser. Port-forwards
and the overview of a cluster are not there yet, and a toast says so.

**Plugins** and their slots are in 7.10.3.

**Measured** (`-bench Open`, 1920 x 1080 over 10,000 pods of which 100 change
each second, load average 30 on 12 threads), from the click on a row to the frame with the content,
without a GPU: overview 8.4 ms (p95 17), events 6.4 (12), YAML 5.9 (13), a
template 2.5 (5.1). The web app needs 4 to 14. More than 50 requests a second
wait for klados' own rate limit, so events of many objects in a row take 40 ms.
At 4K beside a list of 100,000 pods that is scrolled and changes (`-bench
Window/scroll-beside`, load average 21), a frame with the overview takes 2.9 ms
(p95 5.4), with the YAML 2.8 (6.6): the page's own part is 0.3 ms.

**Pictures**: `NATIVE_SCREENSHOTS=<dir>` with `TestScreensOfPages`.

#### 7.7.4 The actions of an object, as built (N4.14)

`internal/ui/shell/actions.go` has what a kind's actions are, ask and say, with the
words of `ActionsToolbar.svelte` (`TestActions_AreTheWebApps` reads it: change
both); `internal/native/app/toolbar.go` draws them. The dialog is that of 7.5.2.

- **There are** pause and resume a rollout, rollback, scale, restart, cordon,
  uncordon, expand, trigger, suspend and resume a CronJob, delete, force delete,
  and the two deletes of a Job. Pause, resume and uncordon ask nothing, as on the
  web.
- `objectAction` templates of plugins stand among them (7.10.3). Drain is a tab (N4.22).
  "Browse Volume" of a claim is the window's own (7.8.3). "Edit YAML" of a custom kind is Ctrl+E.
- **One way to write.** Each is an op of `services.Bulk`, through `Backend.Change`,
  and is about the UID that was on screen. A patch has it, so the API server
  refuses it for another object of the name; a rollback, a trigger and an expand
  look at the object first and compare. A rollback of a Deployment also patches by
  the UID it read, for the web too. The replicas of a custom kind go through its
  scale subresource, which knows no UID: the version that was read stands for it.
- **Off, with the reason**, when nothing may be changed, the cluster cannot be
  reached, the object is gone, or by the action's `DisabledWhen`. Such a button can
  be reached and says why, by a tooltip and to a screen reader; the reason that they
  all have is beside them once.
- **While it is done** the bar and the status line say so and the actions are off,
  so nothing is sent twice. What went well is in the status line; what did not is in
  the dialog or, for those without one, in a toast, which also says that a write
  may still take effect.
- **Keys.** Tab and the arrows go through the bar, Home and End to its ends. What
  has no room is in the menu More…, and the last delete always has room. The palette
  has all of them while the object is open ("Restart: Deployment web").
- **Otherwise than on the web, on purpose:** a rollback chooses from the history,
  with dates and images; every question names the cluster; the deletes count what
  goes along; a StorageClass that says nothing of expansion does not allow it, which
  is what Kubernetes makes of it; after a delete the page stays and says so.
- **The same as on the web, and wrong in both:** "Resume Rollout" and "Uncordon"
  are on for an object that never had `spec.paused` or `spec.unschedulable`, as
  `DisabledWhen` is false where the field is missing. They change nothing then.

**Pictures**: `NATIVE_SCREENSHOTS=<dir>` with `TestScreensOfToolbar`.

### 7.8 Stage 5: terminal, logs, bottom panel, pop-outs

| Task | What | Files | Depends on |
|---|---|---|---|
| N5.1 | Move the terminal and log-view cores unchanged; widgets | `internal/ui/term/`, `internal/ui/logview/`, `internal/native/widgets/` | 1 |
| N5.2 | In-process exec and log APIs, used also by the WebSocket routes; `CloseExecSession` ends a running stream | `internal/exec/`, `internal/logs/`, `internal/server/` | 1 |
| N5.3 | Terminal tab: shell and container choice, ended banner, links to the browser, font and theme settings | app | N5.1, N5.2 |
| N5.4 | Logs tab: containers, previous, tail and full history, follow across restarts, download | app | N5.1, N5.2 |
| N5.5 | Log format highlighting (JSON, logfmt, klog, CLF) | `internal/ui/logview/` | N5.1 |
| N5.6 | Aggregate logs by selector | app | N5.4 |
| N5.7 | Bottom panel: tabs, resize, sending a detail tab to it | app | N5.3, N5.4 |
| N5.8 | Pop-out windows | app | N5.7; the shell spike |
| N5.9 | Volume browser flow and the orphan cleanup toast | app | N5.3 |
| N5.10 | **Done**. Native checks 30, 35, 52; the terminal corpus and fuzzers in CI | checks | N5.7 |

**Gate.** Checks green; the owner's hour in vim, htop and a long log; the
fast drag-selection lag in the log view investigated.

Done: N5.1 to N5.10 (below). Left: what 7.8.4 says that only a real
display can show of N5.8.

#### 7.8.1 Logs, as built (N5.1, N5.2, N5.4)

- **Where.** `internal/ui/term` and `logview` are the cores from
  `spikes/nativeui/terminal`, with corpus, recorded sessions and fuzzers;
  `internal/native/widgets/term` and `logview` draw them, in the colours of
  `look`, which now has the 16 of a terminal for both themes. `internal/ui/podlogs`
  is the state of the Logs tab, `widgets/podlogs` its bar. The spike keeps its
  copies.
- **One implementation of streams.** `logs.Streamer.Open` and `exec.Manager.Open`
  are Go APIs; `HandleConn` of both only turns them into WebSocket frames, so the
  web app reads through the same code. Who reads slowly makes the container's log,
  or the program, wait; a few megabytes are on their way at most. (All containers
  at once could hold 1,024 lines of 1 MB before.) A shell ends with its ctx, its
  session, the manager, or at once when its cluster becomes read-only
  (`execGuard`, the one rule for both ways in). Dropped output and a
  `CloseExecSession` that left a stream running, which the spike had found, had
  been fixed before.
- **How a log is read.** The last 1,000 lines first, then it is followed from
  there. Each stream begins behind the last line that is there, by its time and
  how many lines have that one (`logs.Mark`), which is all the API knows. So an
  outage, a broken connection, a rotated or a restarted container lose and repeat
  nothing that the cluster still has: the rest of a container that was restarted
  is read from the one before (`previous`). Where the last line is nowhere any
  more, a note in the log says that lines may be missing. A cluster that is down
  ends the stream (it is one request under `AppService.Serve`), and the log goes
  on when it is back; other failures are tried again after 1 s, 2 s and so on up
  to 30 s, a refusal only when the user asks.
- **Scrolling up** at the first line reads as many older lines as there are, 1,000
  at least; "From the start" reads all. Of all containers the lines are in the
  order of time, older ones too.
- **Keys.** Alt+L shows the logs of a pod, or its YAML; the package comment of
  `widgets/logview` has those of the log, the help (`?`) all. Keyboard only:
  `TestLogsByKeyboard`.
- **Bounded.** 500,000 lines or 128 MB, whichever comes first; the oldest go. That
  holds for coloured lines (their styles were kept for ever), for what a search
  found, and for a hidden tab.
- **The lag of a fast drag** was not the time a frame takes. The spike's canvas
  was drawn again when a line had come, or when there was a selection where there
  was none, but not when the selection changed. So in a log with a line every 50 ms
  a drag was drawn at 20 frames a second (200 of 600 moves), and in a quiet one not
  at all until it ended (1 of 600). Now every move is in the next frame
  (`TestDragIsDrawnAtOnce`, `BenchmarkLog/drag`), and lines that are not in view
  draw nothing.
- **What it costs** at 4K, a frame of the whole window while a pod writes 10,000
  lines a second into a log of 100,000 and more (`BenchmarkFastLog`): 3.8 ms, p95
  5.3 ms, on the owner's machine with a load of 11 to 14 from other work (4.8 and
  8.1 ms with one of 24 to 40); 9,994 lines a second taken, 129 MB of heap with
  451,000 lines. Two fifths are go-gui
  measuring text it has not seen before, which every row is then. A frame of a
  drag, without the rest of the window: 1.0 ms. The budget of 4 ms wants a
  measurement on an idle machine.
- **Otherwise than in the web app, on purpose:** the lines of before a restart stay
  (the web starts anew with the last 200); all containers include the init and
  ephemeral ones, in the order of time; new lines are counted while the user reads
  further up; 500,000 lines in
  place of 50,000; words that name a level are coloured from the start.
- **Hidden,** the log of a page is not read: that costs nothing, and it goes on behind
  its last line when somebody looks. What the cluster has no more by then is missing:
  of a pod that was deleted meanwhile, or beyond a rotation, which a note in the log
  says. In the bottom panel and in a window of its own a log is read also while it is
  hidden, since somebody put it there to keep it; one that is back from the last run
  is read from the first look on.
- **From the list** the menu of a pod opens its log, or that of one of its containers.
  A screen reader gets the lines in view as text (6.6), and the number of lines and
  the last line in view, or the one that was found, as the log's description.

#### 7.8.2 The terminal, as built (N5.3)

- **Where.** `internal/ui/podshell` has the shells of the window and the state of
  the tab, `widgets/podshell` draws it around `widgets/term`,
  `internal/native/app/terminal.go` puts it into the window. `Backend.OpenShell`
  gives what the program writes on a goroutine of the shell, not on the UI
  goroutine: there it is parsed, and while that takes time the program waits. The
  fake cluster has an exec endpoint (`internal/fakecluster/podexec`): a small shell
  (`help` says what it knows, `yes` floods), or a `Program` of a test, over a
  WebSocket and SPDY as the real one.
- **Which shell** (`internal/exec/auto.go`, for both clients): "Automatic" is one exec
  of `sh` with a script that becomes the first of zsh, bash, ash and sh that is there,
  and says which. Only where there is no `sh` the others are tried, each once, and what
  began is remembered for the image and container as long as klados runs. On Windows
  nodes it is pwsh, powershell and cmd. That a program is not there is said by each
  runtime in its own words (`absences`; `podexec.Runtimes` plays them), and any other
  failure is told as it is and ends the search. Never seen against a real runtime but
  for the script itself, which was run in bash, zsh, dash and BusyBox.
- **The tab** (Alt+T): container, shell (Automatic, zsh, bash, ash, sh, as in the web
  app). Who goes to it by a click, Alt+T or the menu of a row gets a shell at once, in
  the container that kubectl's annotation names, or the first; so does who chooses
  another container. Where it is only still the tab of the next object, or one on the
  way through the tabs, nothing connects until "Open a shell in app". Several shells of one pod side by
  side. A shell belongs to the window, not to its tab: it runs on behind YAML, logs,
  another object or another cluster, and ends with the window. The status bar says
  how many are open; it and Alt+S list all of them, ended ones too, and go to one.
- **Read-only.** Without `--allow-writes`, or on a read-only cluster, the tab says
  why no shell opens. Turned on later, it ends the shells (`execGuard`), and they
  say so.
- **Why a shell ended** stands over what it wrote, with a button for the next one:
  the exit code; that the container was restarted, and how it had ended, or that the
  pod is gone (from the watch of the pod, which may come up to 10 s later); that the
  container has no shell, or not the one that was asked for; read-only; the connection
  that was lost, or that the user disconnected. While the cluster does not answer the
  shell stays: it goes on if its connection outlives that. client-go calls a lost
  connection a good end, so `exec.ErrBroken` looks at whether the server had said how
  the program ended.
- **The keyboard** is the shell's whole, F6, Ctrl+K, Ctrl+Q and Escape included,
  except for: Ctrl+Shift+C (Ctrl+C on a selection), Ctrl+Shift+V, Shift+Insert,
  Ctrl+Shift+F (search), Ctrl+Shift+A, and Shift+Page Up, Page Down, Home, End and
  Ctrl+Shift+Up, Down for the scrollback. The way out, which the tab says, is that of
  the web app: Ctrl+Shift+M, then Tab. After it klados' own keys work too, until
  Ctrl+Shift+M or the next visit. An ended shell keeps no keys.
- **What a program can do to klados:** write into its terminal, ring no bell, and
  ask for its size, colours, modes, cursor position and the terminal's name. Its
  titles (OSC 0, 2) are shown nowhere, and it never reaches the clipboard (OSC 52:
  neither write nor read). Links, OSC 8 or plain, open only by Ctrl+click and only
  http and https; while Ctrl is held the terminal shows where a link goes, because
  its text may say another place. A paste cannot end itself early (every ESC in a
  bracketed paste becomes its picture, as in xterm.js; before, a nested end marker got
  through). Answers that the program does not read are dropped beyond 64 KB, a cell
  holds 128 bytes, a link 2,083, a title 1,024: without that a hostile container
  could fill the memory or stop the window.
- **What a flood costs** (`BenchmarkFlood`, 4K, 60 frames a second, 3 cores, on the
  owner's machine with a load of 54 from other work, where `BenchmarkFastLog` takes
  6.4 ms): a frame of 5.3 ms, p95 10.9 ms, under `yes` with 720,000 lines a second,
  and 3.4 and 10.5 ms with a coloured log at 45 MB/s; 80 to 100 MB of heap. The
  budget of 4 ms wants an idle machine here too. It was 30 and 63 ms while 32 KB were
  parsed under one lock; now it is 4 KB. Ctrl+C reaches the program at once, but what
  is on its way still comes: 1 MB in klados and what the kernels hold on the way,
  which on this machine's loopback was 23 MB. A hidden terminal asks for no frames.
  Scrollback: 100,000 lines or 32 MB a shell.
- **For a screen reader** the terminal is a terminal with the name of the shell and
  its pod, and its rows as text (6.6); its description is what there is to know about it, then the line the
  cursor is in. The end of a shell and the way out are live regions.
- **Otherwise than in the web app, on purpose:** a shell outlives the page it was
  opened on (there only one in the bottom panel does); the reasons above (there:
  "Session ended."); no access to the clipboard for programs (there `addon-clipboard`
  gives both ways); links, search, block selection; light colours with a light theme
  (there always dark); 100,000 lines of scrollback in place of 10,000. As there: no
  question before a paste of many lines, and the size of the font, which is shared
  with the logs (`terminalFontSize` of the session, 8 to 24).
- **Not tried:** real input methods, Wayland;
  under Xvfb the real binary was used with real key events. Searching for a word
  that is in every line of a full scrollback takes the UI goroutine 0.1 to 0.3 s,
  four times a second while output comes.

#### 7.8.3 The bottom panel and the volume browser, as built (N5.7, N5.9)

- **Where.** `internal/ui/bottom` has the tabs, the height and whether the panel is
  open, without a toolkit; `internal/native/app/bottom.go` draws it below the list
  and the object, beside the sidebar, and has what is in a tab. `internal/ui/volume`
  is a helper pod from the wish for it to its end, `app/volume.go` its tab.
- **A tab belongs to the window.** What it shows goes on behind another object, kind
  or cluster and in the list of clusters, and says so when its cluster goes away.
  Hidden, it draws nothing; a log goes on being read (7.8.1).
- **Moving there.** Each tab of an object that can be there, Logs, Terminal and YAML, has
  a small button for it, as in the web app, whichever tab is shown, and Alt+J is that of
  the one on screen (`App.putBelow`). Logs and shells that the page has go there as they
  are: the same view, with its lines, its place, its search and its shells. The page goes
  back to what it showed before if it showed them. The YAML is there, too. The menu of a
  pod in a list opens them there too. A shell is on the page of its pod, in the Terminal tab or in a
  template, or in the panel, never in both (`podshell.Session.Docked`); each says where
  the other one is, and Alt+S goes to it wherever that is. The ID of a terminal goes by
  that too, so of several terminal blocks one draws it. Logs can be open in all three.
- **Room.** 300 px at first, half of what there is at most; then as the user sizes it,
  from 120 px to 80 %, with the mouse, the grip and its arrows, or Alt+Up and Alt+Down.
  Alt+Enter gives it all the room, which going somewhere takes back. Its height and
  whether it is open are kept, its tabs are not. An empty one that is open says what
  it is for; without a tab it is there only if the user opens it.
- **Keys.** Ctrl+J opens and closes it, F6 goes there, Ctrl+PgDn and Ctrl+PgUp go
  through the tabs of the part that has the keyboard, the arrows on the tabs too,
  Ctrl+W or Delete closes one, Escape leaves. In a shell all of them are the shell's,
  until Ctrl+Shift+M. Closing a tab asks if a shell still runs in it.
- **Browse Volume** of a claim (toolbar, menu of a row, palette) makes the helper pod
  as the settings say and says what it waits for: no node, the image, the start. Then
  `sh` opens in it, which the image has; others can be opened. Cancel, closing the tab,
  the end of the connection and that of klados delete the pod, also one that was still
  being made. One that ended says why and can be made again. A cluster that is
  read-only has it off, and says so.
- **Leftover pods.** They were told apart by a session label alone, so a second klados
  took the live pods of the first for leftovers, and with `orphanCleanupOnStartup`
  "auto" deleted them. Now each klados, desktop, `serve` or native, holds a lock on
  `$XDG_STATE_HOME/klados/volume-browsers/<session>.lock` from before its first pod to
  its end; the system lets go of it with the process, also after a crash
  (`internal/volumebrowser/sessions.go`).

  | The lock file of the pod's session | The pod |
  |---|---|
  | is locked | is in use: never listed, never deleted |
  | is not locked | is left over: "auto" deletes it, "prompt" asks |
  | is not there (a klados from before, another state directory or machine) | may be in use: always asked about, by name, with what that means |

  New pods have another value of `klados.io/purpose`, because an older klados takes
  whatever it finds under the one before for a leftover. A disconnect deletes the pods
  of its cluster, which it never did: it tried after the connection was gone.
- **Otherwise than in the web app, on purpose:** a shell and a log move, where the web
  opens new ones; one tab for the shells of a pod; the container and the cluster are in
  every tab; closing a tab with a shell asks. The helper pod's shell opens by itself.
- **YAML** of an object is a tab here from the menu of its row or the palette, several at
  a time. It is the view of the object's page, and is edited there too, also in a window
  of its own (Alt+W): for the cluster that the tab is of, whatever is on screen. **What
  was typed is lost only after a question**, asked where it was typed: `bottomTab.loses`
  says what a tab would lose, for its cross, Ctrl+W and Quit; Cancel asks too; closing
  the window puts the tab back as it is; and with the cluster away the text stays, to be
  saved once it is there again. **One text of an object is changed at a time**
  (`App.editedElsewhere`): while it is edited in one place it is only read in the others,
  which say where, and show what was saved.
- **The options of one pod** (`prefs.ForOnePod`) are in a dialog that begins with what the
  settings say: from “Browse Volume With…” in the menu of a claim, the palette, or each
  time with `promptBeforeSpawn`. What `config.json` protects with stays.

**Pictures**: `NATIVE_SCREENSHOTS=<dir>` with `TestScreensOfTheBottomPanel` and
`TestScreensOfVolumes`.

#### 7.8.4 Workload logs, formats, downloads and windows, as built (N5.4, N5.5, N5.6, N5.8)

- **Where.** `internal/ui/podlogs` reads one pod (`Open`), the pods of a workload
  (`OpenWorkload`) or those with some labels (`OpenSelected`; `set.go`);
  `logview.Store.Merge` puts lines among those that are there, and `format.go` knows
  the formats. `internal/logs/save.go` writes whole logs. In `internal/native/app`:
  `savelog.go` the downloads, `windows.go` the windows.
- **Logs of a workload** are the Logs tab of deployments, stateful sets, daemon sets
  and replica sets (the web's "aggregate-logs"), also in the bottom panel, from the
  menu of a row, and for `logs.selector` in templates. The pods are a list with the
  terms of the selector, and what those cannot say is looked at in the client, so
  `matchExpressions` count too (the web app takes only `matchLabels`).
- **Pods come and go.** A new one is read from its start, the lines of one that is gone
  stay. Each line begins with the letters of its pod (A to Z, AA and so on, for as long
  as the view is there), its name without what all names begin with, and the container
  if there are several names; the colour is only a help. The button with the number of
  pods shows a switch for each, and for each name of a container: off, its lines are
  hidden and its log is not read; on again, it goes on behind the last line.
- **The order** is that of the times the kubelets wrote, whenever a line comes: one that
  is late goes where it belongs, and what the user looks at, has found, selected or
  opened stays. Clocks of nodes that differ show. The first lines come together, or
  after 2 s without those of a node that does not answer. Of a container with older
  lines nobody knows what came before its first one here, so nothing of the others is
  shown from before that; further up it is as with one pod.
- **Bounds.** 100 containers at once, and the notice says how many wait; 1,000 pods;
  64 KB of each on their way, where one pod may have some megabytes; 500,000 lines or
  128 MB in all, as with one pod.
- **Formats.** Each line that is drawn is looked at by itself: JSON, logfmt, klog,
  access logs (common, combined, Envoy's); keys, numbers, the level and the time have
  colours. Levels are words, the letters of klog, the numbers of pino and the status of
  a request. A line with colours of its own keeps them. "Formats" turns all of it off.
  Lines out of sight cost nothing, a line about 1 µs, and only its first 16 KB count.
- **A line that is JSON** has a mark before it. A click there, or Enter, opens its
  fields below it, one in a row, strings with their line breaks; again folds it. Ctrl+Up
  and Ctrl+Down go from line to line. Copying it copies the line as it was written. 1,000
  fields, 4 KB of each value and 20 levels of depth are shown; control characters, and
  those that turn the direction of a text, are written as `\u001b`. Nothing goes down
  into the stack (`TestHostileLines`, `FuzzFormats`).
- **Download** (the button, or the palette) reads all that the cluster has of what is
  shown, not what klados read, in the order of the times: `[pod/container] line`, with
  the time first if times are shown. The file is for the user alone. The status bar says
  how far it is and has Stop; it goes on wherever the user goes, and a part of a file is
  deleted. Of a pod that is gone the cluster has nothing: how many containers that were
  is said. The button also has the lines that are shown, as they are shown: what was read,
  without what is filtered out.
- **Windows** (Alt+W, or the button that each tab of the bottom panel has). The tab goes there as it is:
  the same view, with its lines, place and search, the same shells. Alt+J, "Put back" or
  closing the window puts it back into the panel; Ctrl+W closes it for good, and asks if a
  shell runs. A window has the mark of the preview, the read-only hint, the colours of
  the main window as they are, and the keys of a tab; the rest is the main window's. All
  windows are drawn on one goroutine. Going to a shell that is in a window (Alt+S) brings
  its tab back: on Wayland a client cannot raise a window. Which tabs were out is not kept.
- **Quitting** asks if shells still run, with or without windows; the windows end with the
  main one. While it asks nothing has ended.
- **What a flood costs** at 4K, 60 frames a second, 20 pods with 2,500 lines a second
  each (`BenchmarkManyLogs`, on 2 cores that also have the fake cluster): a frame of the
  whole window 2.1 ms, p95 2.7 ms, on the owner's machine with a load of 5 from other
  work, and 3.2 and 4.9 ms with one of 7 to 10. Taking the lines in, which that does not
  count, is 0.8 ms a frame. 49,900 lines a second were taken, 135 MB of heap with 500,000
  lines. `BenchmarkFastLog` beside it: 2.9 and 4.3 ms, 3.0 and 3.8 ms; it was 5.1 and
  7.3 ms before the painter was given no more of a row than its text.
- **Otherwise than in the web app, on purpose:** letters beside the names; pods that come
  later are there; order by time (there by arrival); containers can be switched off; one
  switch for formats and levels; JSON opens; a tab that goes into a window keeps its
  lines (there the log starts anew).
- **Seen on Wayland and X11**, headless and without a graphics card (Weston 15 in an
  Xvfb, drawn by the CPU and by GL in software, and an Xvfb alone, 2026-12-27): a log and
  a shell go into windows, which come up in front and have the keyboard, and are put back
  with the button and with Alt+J. That a tab is back when its window is closed was seen on
  X11 only: the buttons of the title bars that libdecor draws did nothing in that Weston,
  those of the main window neither (Hyprland draws none). A window that has not the
  keyboard takes a click only to get it (go-gui).
- **Not tried on a real display:** drawing two windows at the pace of
  two screens; a main window on another workspace while a log runs in a second one
  (go-gui goes on with it after a second); a different scale for each screen; the taskbar
  (both windows have the class `klados-native`); input methods in the second window.
- **The volume browser** has a window as any tab. **Templates** have none, as in the web
  app: they stand on the page of their object or in a slot of the main window, where
  their links, dialogs and tabs lead. What they show of a pod goes out through the bottom
  panel.
- **Missing:** the container that a template's `openPanel` names, for the logs of a workload.

**Pictures**: `NATIVE_SCREENSHOTS=<dir>` with `TestScreensOfWorkloadLogs`.

### 7.9 Stage 6: events, overview, metrics

| Task | What | Files | Depends on |
|---|---|---|---|
| N6.1 | **Done** (7.9.1). Events page: list widget, toolbar, detail side panel | `internal/ui/events/`, `internal/native/app/events.go` | 2 |
| N6.2 | **Done** (7.9.1). Severity timeline with a brush (C03) | `internal/native/widgets/timeline/` | N6.1 |
| N6.3 | Chart widget: lines, thresholds, shared zoom and cursor (C01). **Done** (7.9.2) | `internal/native/widgets/chart/`, `internal/ui/chart` | 1 |
| N6.4 | Chart widget: time range, units, hover values. **Done** (7.9.2) | same | N6.3 |
| N6.5 | Metrics tab, and the `chart` block in the template renderer. **Done** (7.9.2) | `internal/ui/usage`, `internal/native/widgets/usage`, tmpl | N6.4, N4.1 |
| N6.6 | **Done** (7.9.3). Cluster overview as a built-in template with charts | template, app | N6.5 |
| N6.7 | **Done**. Native check 55; events and related tabs finished | checks | N6.1 |

#### 7.9.1 The page of the events, as built (N6.1, N6.2)

- **Where it is.** "Event Stream" is the last row of the sidebar, as in the web
  app, and in the palette. Its place is the list of `core.v1.events`, so history,
  namespaces, columns and the last kind of a cluster are those of any list.
- **Who filters.** The engine has the events sorted; `events.Stream`
  (`internal/ui/events`) filters, groups and counts them, over all there are, for the
  web app too (below). The timeline needs every event anyway, and
  a range, a text or a group then costs no View and no CEL over 50,000 objects. It
  does so on a goroutine of its own, five times a second at the most: 4 to 10 ms
  for 50,000. It is the `backend.List` under the page's `list.Table`, whose rows
  stay until there is an answer.
  Of kinds and reasons it offers the 500 that most events have: whoever writes
  events makes them up.
- **Following.** At the top, sorted by last seen, the list shows what comes; the
  pointer holds no row there (`list.Options.Follows`). A selected row does, and so
  does the first one of a list that was scrolled: then the page says "Paused, 12
  above", and "Jump to latest" (Alt+E) goes on.
- **The timeline** reaches back to the oldest event that the cluster has, and says
  when that was; what is left of it is hatched, for nothing is known of it. If a
  few events are far older than the others (one in a hundred), it begins after
  them and says how many there are and since when. 60 to 100 steps of 30 seconds
  to a day. It counts events by when they were last seen: when a repeated event was
  seen before that, nobody knows.
- **Its range.** Drag over it, drag an end or the whole, click for one step. With the
  keyboard (Shift+F6 from the rows): Left and Right choose a step, with Shift they
  take in more or less, Home and End, Enter goes to the rows. Escape has all of the
  time again, there and in the rows.
- **An event** opens over the list as any object does, with the tabs of the web
  app's drawer (Details, YAML). Details has links to the object, to what controls
  that, and to the objects that the message names, and says when the object is gone
  or another one has its name.
- **Times and counts** are those of kubectl (`enrichers.EventEnricher`, for the web
  app's columns too): events of the `events.k8s.io` API have no `lastTimestamp` and no
  `count`, and sorted last before.
- **Hidden it holds no View**: on another page, and while an object has the whole
  window. Filters, range and place are there again afterwards, as long as the list
  is among the three that are kept.
- **What it costs** at 4K, with 50,000 events and 100 new ones a second
  (`BenchmarkEvents`, 2 threads, load average 33 to 45 on 12): a frame of 1.2 ms (p95 1.6)
  while it follows, 1.6 (2.3) while it scrolls, 1.0 (1.6) while a range is chosen, 1.5
  (2.0) with an event beside it. The list of 100,000 pods took 2.8 (5.8) to scroll in the
  same run. Not in these times: reading all events from the View takes the UI
  goroutine 0.9 ms (p95 1.6) between two frames, five times a second at the most.
- **The web app** has the same `Stream`, in the server (`internal/server/events.go`,
  `/ws/events`, `lib/event/event-stream.svelte.ts`), since it had code of its own for the
  newest 500 events alone. What was better in either page is in both: all events are
  searched, also by the kind of the object and in any language; a list that was scrolled
  stays where it is; the timeline with its keys and its words; groups by the name of the
  object, sorted by what they show and not by what one of their events has; the filter is
  there again after a visit to an object. Of a group, the web app's drawer has the sums.
  A range is applied when the button is released, and with each key. "Warning" is red here
  and in the timeline, amber elsewhere.
- **A Stream looks for a tenth of the time at the most**, so with 100,000 events that change
  a page follows once or twice a second.
- **What the web page costs** with 100 new and 100 repeated events a second, at 1,000,
  20,000 and 100,000 events, beside the page with the newest 500 (headless Chromium,
  2 threads for the server, load average 12 to 35 on 12): the first rows after 80 to 330 ms (85 to
  320), a visit later 45 to 150 (40 to 140); the first look is 14 KB (420), each second 16 to 25
  KB (150 to 170); the browser is busy 3 to 6% of the time (8 to 14); of a core the server takes
  1, 3 and 10 to 12% for the page (1); a search takes 15 to 30 ms and at 100,000 100 to 120
  (4 to 38, of 500 events). The memory of both is the same.
- **Missing:** the filters are not kept between runs, and cannot be saved. The list has
  no export.

#### 7.9.2 Charts and the Metrics tab, as built (N6.3 to N6.5)

`internal/ui/chart` has a chart without its drawing, `internal/native/widgets/chart`
draws it. `internal/ui/usage` is what an object uses (sources, intervals, which
charts), `internal/native/widgets/usage` the tab.

**A chart** is given a `chart.Data` (title, unit, kind, series, limits, marks) and
a `chart.Span`, which is the time shown and the cursor: the charts that share a
Span zoom and read together.

```go
v := chart.New(id, &span)      // once
v.Set(data); span.SetAll(all)  // whenever there is something new
v.View(w, width)               // each frame
```

- **Kinds**: line, area, stacked area, bar. A stacked series without a sample at the
  time of another has what lies between its own.
- **Gaps.** Samples on a grid (Prometheus) have one where a sample is missing. Others
  (metrics-server) have one where nothing came for four times the usual while. A
  sample alone is a dot.
- **Scales.** Values at 1, 2 or 5 with zeros, bytes at powers of two, all labels of an axis
  in one unit; times round by the clock of the user, also on the days it is
  changed, with the date at midnight. "min: 0" has room for the limits, "auto" is as narrow
  as the values.
- **Long series** keep the first, last, least and greatest sample of each pixel.
- **Told apart** by colour (`look.Colors.Series`, 3:1 or more on the backgrounds,
  neighbours checked for colour-blindness) and by dashes. A series keeps its look
  when others come and go. Limits have their name on the line.
- **The pointer**: the cursor goes to the nearest samples, the legend has the values
  there, the title the time and what happened then (an OOM kill, an event). Dragging
  zooms, a second click or "Reset zoom" shows all. The wheel scrolls the page.
- **Keys**: arrows, Ctrl+arrows, Home and End move the cursor, + and - zoom, Shift+arrows
  move what is shown, 0 or Escape shows all.
- **Screen readers** get an image with a summary (last, least and greatest value of
  each series, limits, events), which says the values while the keys move the
  cursor, and "Table" makes a table of the samples.
- The lines are on one canvas and what moves on another over it, so moving the
  pointer draws no line again.

**The Metrics tab** has the charts, ranges and intervals of the web's: CPU and memory with
requests, limits and events, the same for each container (or pod, of a workload; 10
at first, the web has all), and the metrics of plugins, which only tests load. 15
minutes and 1 hour are read every 15 s, longer ranges every minute, each time
after the answer before. Only while the tab is on the screen: `Feed.Stop` cancels what is
under way, for which the reads of `services.MetricsService` take the context of who
asks. The chosen range stays for the next object, which the web forgets. Without
Prometheus the values of metrics-server are collected while the tab is open, 60 of
each; without either the tab says what to install. "No sources" is said only
once klados has looked for them (`Manager.MetricsKnown`).

**The `chart` block** (`widgets/tmpl/chart.go`): data points, `usage` (the sum of the
object's containers), PromQL (`query`), markers, all kinds and units. The points are in the
model: the panel manager asks for the metrics of all panels (PLUGIN_UI.md 3.4.2), so the block
reads nothing, and shows what the web's does. Charts of one `range` share the zoom, the
cursor and the choice of another range, which the window tells the host like a chosen tab. A
series that has no points says why below the chart. The conformance suite has them: `render/chart`
(kinds, gaps, states) and `node-usage` of the node-annotator (from the template on).

**The use of pods and nodes in their lists** (C02; `usage.Rows`, `list.Options.Seen`) are
two columns, CPU and Memory: the last five minutes as a line, and the present value beside it.

- **They show by themselves** where the cluster has a source of metrics, behind the other
  columns, once that is known (for the first list of a connection a moment after its rows). Not
  for a user who had chosen the columns of that list, or their order, before; whoever only
  changed the sort or a width has not. In a cluster without a source they are hidden; shown
  all the same, they say why they are empty and why they do not sort.
- **They give way first** (`Layout.fit`): if there is no room for one it is behind the others,
  off the right edge, and those stand as if it was not there. At 1280 pixels with the
  sidebar neither fits beside the columns of the pods. The one that the list is sorted by comes
  behind the name then, or the status where that had to come forward, too.
- **What it costs**: one question every 15 seconds for all rows on screen, and one once new
  ones are there for a quarter of a second, and none while the columns are out of view. A list that is
  scrolled, hidden or in a window that is not drawn asks nothing. To Prometheus a question is
  two range queries about the pods on screen by name; to metrics-server it is the list of the
  namespace, or of all if the rows are of several.
- **Sorting** by them is of the whole list, by a question of its own that metrics-server
  answers for the cells, too: docs/REALTIME_REDESIGN.md, section 23. The numbers in the
  cells are those that the rows are sorted by.
- Prometheus is asked about these pods by name (`MetricsService.GetRowMetrics`), so there is
  no limit to the list, where the web app stops at 200 rows. metrics-server has no such
  question: with more than 20,000 the cells say “Too many”, and it is not asked again for
  them. It knows only the present, so the line grows with what is heard.
- **Measured** (`BenchmarkList/quiet/jump` and `jump-usage`: 200 rows further with each
  frame, 75 rows at 4K, all with a line in both columns; view, layout and render list): p50
  1.86 ms for 1.39, p95 2.47 ms for 2.06, of a budget of 4. The areas are one shape and the
  lines another; drawn cell by cell it was 3.35 ms.

**Missing**: a
chart cannot be saved as a picture. Not tried: a real Prometheus, a real screen reader,
a GPU.

**Measured** (`-bench Charts`, six charts of five series with 2,000 samples each at 4K,
view, layout and render list, without what a GPU does; load average 15 on 12
threads, `GOMAXPROCS=2`): a frame in which nothing changed 0.63 ms (p95 0.84), one for a move of
the pointer 0.78 (1.1), one with new samples in a chart 1.6 (2.1). At rest none is drawn.

**Pictures**: `NATIVE_SCREENSHOTS=<dir>` with `TestScreensOfMetrics` (in `app`),
`TestScreens` (in `widgets/chart`) and `TestGalleryOfCharts` (in `widgets/tmpl`).

#### 7.9.3 The overview of a cluster, as built (N6.6)

`cluster.yaml`, the first page of a cluster in the web app and the first row of the
sidebar in the native client (a Place, `shell.Overview`, also in the palette; the client still
opens a cluster on the list it was left on). From top to bottom: what needs attention, workloads, pods by
state and warnings of the last hour, nodes, capacity, use over time, control plane.

- **Every number leads to its list** with the filter set, a search by column that the user can
  see and change. Deployments, StatefulSets and DaemonSets have a hidden column Status for
  that, nodes one for Scheduling.
- **It reads what the lists read**: counts, facets and sums of views (PLUGIN_UI.md 4.6.1),
  nothing of its own but the metrics. What pods request is as the scheduler counts it (init
  containers, sidecars, overhead), in `status.requests` of the enriched pod.
- **Namespaces**: workloads are those of the selected namespaces, capacity is that of all.
- **States**: without the right to list nodes it says so in their place and the rest stands; a
  kind that is not served is a dash; without Prometheus there is no use, and a line says why;
  unreachable is the page of the connection in the native client, a note above the last
  known numbers in the web app.
- **The warnings** are counted by ten minutes and reason, up to 50 of those pairs, so "the last
  hour" is 60 to 70 minutes.
- **Cards of plugins** are below it in the web app; in the native client with their slots.
- **Measured** in the web app over 100,000 pods and 300 nodes on a fake cluster in the same
  process, load average 5 on 12 threads: all numbers after 5.6 s, 35 s of CPU, 1.59 GB. The
  list of pods alone took 5.4 s, 30 s, 1.53 GB. While 100 pods change each second 4% of a
  processor against 3%. The list after the overview is there in 0.14 s, and the overview again in 0.04 s.

### 7.10 Stage 7: app screens and chrome to parity

| Task | What | Depends on |
|---|---|---|
| N7.1 | **Done**, but for plugin commands (N7.13). Command palette (contexts by display name, kinds, actions, plugin commands) | 2 |
| N7.2 | **Done.** Shortcut registry with focus modes, help dialog, keybinding settings | 1 |
| N7.3 | **Done.** Settings: general and appearance (theme, accent, font size, container colours) | 1 |
| N7.4 | **Done**. Settings: cluster (read-only, realtime loading, Prometheus, favourites, remove a kubeconfig) | N2.1 |
| N7.5 | **Done**, but for lists with klados' columns instead of a plugin's (N7.6). Settings: columns, filters, volume browser, cluster list | N2.4, N2.9 |
| N7.6 | Plugin management page. **Done** (7.10.3) | 1 |
| N7.7 | **Done** (7.10.2), also for plugins that have only a schema. Plugin settings through the `settings` slot | plugin UI T32 |
| N7.8 | **Done.** Port-forwards page, dialog and sidebar section | N2.1 |
| N7.9 | **Done**, but for its columns. Cluster list complete: kubeconfig issues, import dialog, twins | N2.12 |
| N7.10 | **Done**; a drain is among the operations over the window (7.10.3). Header: cluster switcher, namespaces, connection, active drains | 1 |
| N7.11 | **Done**, plugin entries too (7.10.3). Sidebar complete: CRD tree, plugin entries, resize, collapse | 1 |
| N7.12 | **Done.** Session restore of tabs; toasts; theme switching while running | 1 |
| N7.13 | Plugin slots as templates. **Done** (7.10.3) | plugin UI T31 |
| N7.14 | **Done** (`identity_test.go`). Native checks 47, 49, 51, 56, 60 (the identity checks not covered earlier) | N7.1, N7.9 |
| N7.15 | **Done** (`helm_test.go`). Native checks 48, 54, 61 to 63 (palette, Helm) | N7.1 |

All in `internal/native/app/` and `internal/ui/state/`. Three agents per
group of mostly separate screens.

#### 7.10.1 The frame of the window (N7.1, N7.2, N7.10 to N7.12)

**Shortcuts** (`internal/native/app/shortcuts.go`; what a chord is and how
conflicts end is `internal/ui/keys`). `commandList` is the one registry: the help,
the palette and the hints come from it. An `id` is the web app's where that has the
command, as config.json keeps the user's keys (`keybindings`) under it: they are
used here, and changed on the page “Keys” of the settings. The user's choice of a key comes before klados'
own; the help says what lost its key, and why one of the user's cannot be used.
None works in a shell. In a text those work that the text has no use for; over a
picker or a dialog only those that say so. A key that a part of the window has a use
for too (`/`, Ctrl+F, Delete, Ctrl+A, Ctrl+Shift+C) goes to that first.
`TestKeys_NoTwoCommandsHaveTheSame` finds a conflict.

**The help** (`?`, `app/help.go`; the search and the columns are `internal/ui/keys/help.go`)
is laid out by `helpGroups`: a line there is a command, with a title shorter than that of
the palette, or keys that a part of the window has for itself. The groups go from what
is needed all day outwards: Basics (find, filter, open, close, back, cluster,
namespaces), Lists, The filter of a list, The columns of a list, The field of the
namespaces, Objects, Logs, Terminal, YAML, Charts, Bottom panel and windows, The
window. What a list does is together, whether a command does it or the list
itself, as nobody who looks for a key knows which. It has two columns where each gets
420 pixels, no group is in both, and they are split where the higher one is lowest. The
field above filters by the words of a line and of its group, and by key ("ctrl+j",
"w"). What does nothing on the screen from which the help was opened is dimmed and
not left out: who looks a key up is often on the way to where it works. A command
without a key of klados' that the user gave one is under "Other commands".

**The palette** (`internal/ui/shell/palette.go`) has the headings of the web app in
its order, with objects of the open list, places and saved filters among them. What
the web app finds is found; as here the best match is chosen by Enter, the group of the
best match comes first, where the web app keeps its order. Before anything is typed it
has the first 20 of each group. Measured: a search through 1,000 contexts and 2,000
kinds takes 0.2 ms (`BenchmarkPalette`).

**The header** (`header.go`) has a button for a connection that is not as it should
be, with its cause and what can be done, also behind the word in the status bar; and
one for what goes on: changes (the dialog of a bulk change can be put aside while it
runs) and exports, with progress and the way back. Quitting asks while a change goes on.

**The sidebar** keeps its width, what is open in it and whether it is there. It has
favourites (Ctrl+D or the star), which the web app does not have. Typing in the tree
filters it. Its rows are made again only when something changes: 0.34 ms for 2,000
kinds, all open (`BenchmarkSidebar`).

**The next start** is where the last run ended: list, filter, scroll place, object and
its tab, whole page or not, and the logs of the bottom panel. Nothing is connected for
that, an object of a disconnected cluster does not come back, and a terminal comes back
as the first tab, as it would start a shell. A crash loses at most what
was filtered and scrolled since the last step.

**Colours and text size** are switched while it runs (palette; Ctrl++, Ctrl+-,
Ctrl+0) and kept in `session-native.json` over the settings. `look.Theme` makes a
theme for a text size, and every text takes its size from it (`look.Size`); what is
kept by theme is kept under its name, so nothing keeps the old look:
`TestAppearance_SwitchedWhileRunning` compares the window with one started so, pixel by pixel.

**Differs from the web app**: news of what went well is in the status bar and not a
toast.

Not tried: a screen, a real screen reader, a change of the system's colours.

#### 7.10.2 Settings, port-forwards and the list of clusters (N7.3 to N7.5, N7.8, N7.9)

**The rule for settings** until the owner decides on the cut-over. A desktop app that
runs beside this client saves the whole of `config.json`, so this client reads it, again
whenever it changes (`config.Layered.Follow`, every 2 seconds), and never writes it. What is changed here is an overlay
(`config.Overlay`, `settings` in `session-native.json`): by context id, or `""` for
all, and by the path of the value in `config.json`, the value that holds instead. So:

- A value that nobody changed here is that of `config.json`, also when the desktop
  app changes it later: filters, favourites, columns, keys, colours, kubeconfigs, what
  protects, in both directions. A file that cannot be read, or that a newer klados
  wrote, changes nothing. A value that is made what `config.json` has is no change any more, and `null` says that nothing is set.
- What protects (`readOnly`, and of the volume browser `readOnly` and
  `promptBeforeSpawn`) can only be made stricter: where `config.json` has it on, for
  the cluster or for all, only `true` counts, whatever the overlay says. The page
  says so instead of offering it.
- Each line of the page says where its value comes from, and has “As in config.json”.

**To reverse it**, once this client owns `config.json`: load it with `config.Load`
instead of `LoadDetached`, write the values of `Services.Layers` into it once, append
`filters`, `portForwards` and `kubeconfigPaths` of the session to `savedFilters`,
`portForwards` and `kubeconfigPaths`, and have `Backend.SaveSetting` call
`Config.Update`. Nothing else knows of the overlay: who reads a setting reads it from
the config. The copies of kubeconfigs in `kubeconfigs-native` can stay there.

**The page** (`Ctrl+,`, the button in the header, the palette) is made from a list,
`prefs.All` (`internal/ui/prefs`): a new setting is one line with its path, words,
default, and choices or a way to read what is typed. `TestAll_FitsTheConfig` finds one
that `config.json` does not have. It is for all clusters or for one, a search goes over
all pages, and a change holds at once; what is no value says why, and what held goes on
to. The pages of the keys, columns and saved filters are lists of their own
(`app/settinglists.go`). A key that another command has can be taken from it.

**The settings of a plugin** (`app/pluginsettings.go`) are its template for the `settings`
slot, on a page of its own below klados' own, also from the button “Settings…” on the page
of plugins. They are about no cluster and are no part of the overlay: a plugin's settings
are in what it stored, which every klados on the computer shares and one of them owns
(`plugin.Owner`). So the form saves with the plugin's own action (`saveSettings`), through
its schema. In a klados that is not the owner the page says so (`PluginInfo.Second`), a
save is refused with the reason, and what was typed stays until the other klados is gone
and this one takes over. What was typed is kept while the client runs, and Quit asks. They
can be set in a client that was started read-only: no cluster changes.

A plugin with only a JSON schema for its settings gets a form made of that
(`prefs.NewSchema`), with a field for each property as in the web app: on and off, one of
a few, a number within its bounds, a colour, a text, a list of texts. For a property of
another type there is none, and it says so. A change is stored at once with all the others.
As one property may need another, what the schema refuses stays on the page, which says why
it is not saved, and Quit asks.

**An accent** makes a theme of its own (`look.Own`): the shades that text is on, or in,
are made as light or dark as 4.5:1 takes. That of a cluster holds while it is on screen.
**Text** goes from 10 to 32 pixels (the web app: 24), and what has text in it grows with
it (`look.Px`, NATIVE_SIZES.md): `TestTextSize_EverythingStaysInItsPlace` finds text that is cut off
from 80 to 200 %.

**Port-forwards** (`docs/port-forwarding.md`) start from the toolbar and the menu of a
pod, a Service or a workload, from a template (`openPanel: portForward`) and from their
page (Alt+P), which is also in the sidebar with those that run. The dialog has the ports
of the object, the local port and the address, and asks before it listens where others
reach it. They need `--allow-writes`: the gate of a client that only reads refuses the
request that opens a tunnel, although it changes no object. Those of `config.json` are
shown, and “Make one here…” begins with what they say.

**The list of clusters** has the columns of the web app, with its rules
(`list.Layout`) and begun with its settings (`columnPrefs._clusterList`): a click on a
title sorts, titles are moved and sized as in other lists, “Columns” (Alt+O) shows and
hides. Without room for all of them the less important ones go first, and the line under
the name says the cluster and the user (`shell.ClusterCells`). Favourites (Ctrl+D) are
first, then by a column, by name, by state or as in the kubeconfigs; twins say their file. What is wrong with a file is said over it, and so is
what is kept under a name and applies to no context (below). “Add…” takes a file or a pasted text; a copy goes to
`$XDG_CONFIG_HOME/klados/kubeconfigs-native`, readable by the user alone, and is deleted
when it is removed. Only what was added here can be removed here.

**What is kept under a name** (`KUBECONFIG_IDENTITY.md`, parked state) has “Apply to…”
for each context of the name, the one it was kept for first, and “Discard…”. Both first
say what they will do, in the words of the web app (`services.MergeSummary`), and that it
holds here alone. **Decision** on what that means for a client that never writes
`config.json`:

- The merge or the discard is done in the memory of this process by the code that the
  web app uses, below the overlay: what it fills in counts as `config.json`'s on the
  page of settings, what the user changed here wins, and what it protects from can only
  be made stricter, as with all else.
- `session-native.json` keeps the choice (`parkedChoices`: the name, the context, and a
  mark of what was kept), and each start does it again. While the context is not there
  it waits, and what is kept goes on to protect all contexts of the name. If the
  desktop app keeps something else for the name by then, the choice was not about that:
  it is forgotten, and the user is asked anew.
- It may end that a context is read-only, but only the one protection that was never
  meant for a certain context: the summary names those contexts, and the button is red
  then. What `config.json` says for a context by its id, or for all, stays.
- Port-forwards that come with it are with those of the desktop app, and start nowhere.
- Refused, with the reason: a context of another name (“settings kept for "a" apply only
  to a context called "a"”), a name that nothing is kept for any more (“no settings are
  kept for "a"”), and all of it beside a file of a newer klados (“config.json is of a newer
  klados, so what it keeps is left as it is”).
- The desktop app has it still and asks for itself. To reverse all this once this client
  owns `config.json`: drop the choices, and the same calls write the file.

**Missing**, against the web app: WebGL for the terminal, which there is none of here;
traffic of a port-forward, which the web app does not have either. **Differs**: The theme of an open dialog stays until it closes.

**Gate.** All 55 H checks green (they are: `NATIVE_PARITY.md`); every route, panel and dialog of section 2 has
a native counterpart or a recorded reason not to.

#### 7.10.3 Plugins, as built (N7.6, N7.13, and what N2.7 and 7.7.3 left)

`--plugins` loads them. What a user sees, slot by slot, is in PLUGIN_ARCHITECTURE.md,
"The native client"; the rule for two processes is there, too, and in the package
comment of `internal/ui/boot`, with how to make the flag the default.

- **Where.** `internal/ui/plugins` has what is known of the plugins (`Store`) and what
  the page does (`Manager`), without a toolkit; `internal/native/app/plugins.go` draws the
  page, `slots.go` everything else. `Backend.WatchPlugins` and what stands below it are
  the way to the services.
- **One kind of panel.** `opened` (`app/opened.go`) is a template in the window, whether a
  tab of klados' own, a plugin's, or any other slot: it opens it through the gate, tells
  it whether anybody looks, runs what its actions do by themselves (open, navigate,
  dialog, …) and has its images. `slotPanel` is one in a slot.
- **A new slot** asks `slotsIn` for its panels in each frame, with what they are about,
  calls `looks` on those that are in sight, and draws in `drawn`, which keeps a panic
  there. `settleSlots` rests the others at the end of the frame. The entry goes by itself
  when the plugin does.
- **Actions that are elsewhere** (a menu, the toolbar, the palette, a click on a cell) are
  run through the panel that has them (`Panel.Run`), which is kept until the question, the
  answer and the toast are over (`tended`), though its menu is gone.
- **Operations** stand over the window at the bottom left, on every page, with cancel and
  result: those of plugins with whose they are, and klados' own (a drain) without a
  mark, also without `--plugins`.
- **The palette** has the commands of plugins under a heading of their own with the mark.
  They are no part of the registry of shortcuts (`commandList`), so none has a key or
  can take one.
- **A Secret** is shown in a plugin's panel only if its manifest has `get` on secrets
  (`PluginService.RevealSecret`), and is forgotten when the panel rests.
- **List columns** are part of the Layout (`list.Column.From`), known to the settings as
  `<plugin>/<id>` and to the engine by their cells.
- **A question** takes no yes for half a second (`look.ReadTime`) and none from a key that
  is held down (`look.NoRepeat`).
- **Otherwise than on the web:** overview fields stand below klados' own overview and not
  among its fields; the actions of a sub-menu are lines of the menu; a command says what
  it changes in its row and not in a tooltip; a disabled plugin is one for every klados
  on the computer.
- **Cards of plugins** stand below klados' own overview of the cluster, side by side as far as
  there is room.
- **Not there:** JavaScript. The `settings` slot is in 7.10.2, `createForm` in the dialog of
  a new object.

**Tests.** `slots_test.go` (a plugin with a template in each slot, as its user has it),
`annotator_test.go` (the example, with its program and an operation), `plugins_test.go` (the
page), `hostile_test.go`; `internal/services/plugin_two_test.go` runs two processes on one
folder. **Pictures**: `NATIVE_SCREENSHOTS=<dir>` with `TestScreensOfPlugins` and
`TestScreensOfSlots`.

### 7.11 Stage 8: ship readiness and cut-over

| Task | What | Depends on |
|---|---|---|
| N8.1 | **Done** (6.6), but for sending it upstream. AT-SPI `Text` interface in the fork for custom widgets (editor first) | 3 |
| N8.2 | **Done** (6.6). Caret and selection events; an Orca smoke script for the owner ([NATIVE_ORCA.md](NATIVE_ORCA.md)), to be run by them | N8.1 |
| N8.3 | Keyboard-only audit. **Done** (8.4): accessibility projection goldens for every screen | 7 |
| N8.4 | IME fixes from the owner's tests (Wayland and X11) | owner's test |
| N8.5 | **Done** (6.5). Embedded fonts, fallback check, no-font warning | 1 |
| N8.6 | **Done** (3.7). Linux packages (AppImage, deb, rpm with the dlopen libraries) | 7 |
| N8.7 | macOS arm64 and Windows packages; the release workflow; one run on each platform | N8.6 |
| N8.8 | **Done** (8.5), in the gate instead of CI. Performance budget guard | 2 |
| N8.9 | Flip: native becomes the default desktop build, the webview behind a tag for one release; soak | all, the bar of 6.4 |
| N8.10 | Delete Wails, the desktop HTTP server path, the GTK dialog code; update `CLAUDE.md` and the docs | N8.9 and the owner's go |

**Gate.** The bar of 6.4 met; the owner's soak of one to two weeks; one run on
macOS and Windows hardware.

---

## 8. Testing strategy

### 8.1 Unit tests for toolkit-free cores

They move with the cores: editor 2,362 test lines, terminal 1,720, list core
159, template evaluator 227 [count: non-blank, non-comment Go lines in
`spikes/`]. They run with `-race` in `mise run ci`. The toolkit-free test
(3.4) runs there too.

### 8.2 Headless rendering

go-gui's test window (`NewTestWindow`, `TestKey`, `TestType`, `TestRender`)
injects real events, and its CPU renderer draws to an image with no display
[spike: used by the editor and terminal]. Tests assert on state and on the
accessibility tree, not on pixels. Screenshots from the CPU renderer feed a
gallery for review and are never compared pixel by pixel (the plugin UI
spec's rule, 14.5).

### 8.3 The plugin UI conformance suite

The native renderer joins `testdata/ui-conformance/` as the third runner: the
same model drawn headless, the same accessibility projection from go-gui's
tree, the same keyboard scripts (plugin UI 14.5, step 3). An element is
advertised by the native renderer only when its cases pass; otherwise the
host substitutes its fallback.

### 8.4 Native checks, the equivalent of the browser checks

A Go test harness [proposed; what N1.8 built is below]:

- boots the services in process against the synthetic cluster, with the
  same specs the browser checks use (`pods=…,churn=…,ttfb_ms=…`), the twin
  kubeconfig and the Wasm guest;
- opens the app in go-gui's test window;
- finds elements by role and name in the accessibility tree, as Playwright's
  `getByRole` does, so every check also tests accessibility names;
- drives keys and pointer events, and reads the list core's diagnostics
  counters for the slow-load and load-plan checks.

It runs in `mise run ci`, unlike the browser checks today. Its feasibility
for a whole app (dialogs, overlays, several windows) is an assumption the
shell spike should confirm.

**As built in N1.8**, for whoever writes the next check:

- A check is the steps of a `user` (`internal/native/app/user_test.go`):
  `u.click("item", "prod")`, `u.types("/web")`, `u.press("Ctrl+K")`,
  `u.reads("grid", "Pods", "10 items, Live")`. `start` opens the client over
  `uitest.New`; what happens in a cluster is done to `uitest.Cluster`. Numbered
  checks go to `checks_test.go`. The tests on `rig` stay for what is about the
  app's own state.
- A step with the mouse waits for its thing to be there once, in view, enabled
  and with nothing over it; keys go to whatever has the keyboard (`u.isAt`
  asks). Both go through the window's own dispatch. No step waits for time:
  the clock of the window goes on 100 ms with each frame, so a toast is gone
  after some frames. What uses `time.Now` or `time.AfterFunc` itself does not
  follow that clock.
- What the client draws on a canvas is not in the tree. A row of a list says
  its cells in its description, and its place comes from the shape behind it;
  YAML is read by copying it. A new canvas (terminal, logs) needs the like.
- A step fails if anything on the way can be used and has no name. go-gui gives
  none to a `gui.Button` with a `Label` (set `A11YLabel`; `look.Button` does),
  to the buttons of its built-in confirm dialog and to the cross of a toast, so
  dialogs and toasts are the client's own content, or go-gui is patched. The
  options of its `Select` are plain text, without a role.
- `user_window_test.go` tries what later stages need: modal dialogs (what is
  behind one is out of reach), context menus with submenus, dropdowns, toasts,
  a native save dialog (`desk` answers it) and a second window, each with a
  `user` of its own. The window that `App.OpenWindow` asks for is taken from
  `App.PendingOpen` and opened by the test: the loop of the toolkit that does
  it in the product is not under test, nor are focus between windows, real
  native dialogs, IME, or a window's place on the screen. The client has to
  use `gui.App` before it can have a second window.
- `rig.close` asserts that no cluster saw more than reads and access reviews
  (`uitest.Cluster.Writes`), unless the test set `Machine.AllowWrites`, which
  starts the client with `--allow-writes`.
- With the race detector the big cluster of checks 1 to 5 has 5,000 pods;
  `native:test` runs them again without it over 100,000.
- A failure leaves `bin/native-checks/<test>.png` and `.txt` (the
  accessibility tree).
- They run in `native:check`, a part of `mise run gate`, not in `ci`.

**Goldens of the accessibility tree** (the first half of N8.3, `a11y_test.go`):
`u.says("columns", "", "")` compares what a screen reader has of a screen, or of
one thing on it, with `internal/native/app/testdata/a11y/columns.txt`, a line for
each thing in view: role, name, what it says of itself, its states and where the
keyboard is. Times, ages and ports are taken out, what surrounds every screen is
only in `list.txt`, and rows after the second are left out. 33 screens: clusters,
the list and what opens over it, every tab of a pod, a deployment with its
dialogs, an edit, events, applying, creating, plugins, a shell and the bottom
panel. A lost role or name, or a button that went, is a line that changes. After a
change that is meant: `go test -run TestAccessibility ./app -update` in
`internal/native`, and read the diff. Texts on a button or a tab are not in them, as
its name counts, and neither are icons, which are characters for private use and no
nodes any more (6.6). Still without a golden: the volume browser, drains, windows of
their own.

### 8.5 Performance budgets [proposed, from measured numbers]

| Scenario | Budget | Basis |
|---|---|---|
| List scroll test at 4K (owner's machine) | frame interval p95 ≤ 18.5 ms; dropped ≤ 0.5%; build p95 ≤ 4 ms; submit avg ≤ 4 ms | [owner] 18.15 ms, 9 of 4,999, 3.25 ms, 3.23 ms |
| Editor, 20 MB file at 4K | 0 dropped while scrolling and typing; keystroke p95 ≤ 0.1 ms | [owner] 0 dropped, 0.03 ms p95 |
| Terminal full-screen redraw | build p95 ≤ 4 ms at 4K | [spike] 2.62 ms p95 at 202x48 under Xvfb; owner numbers missing |
| Log view, a million lines | filter ≤ 200 ms; page build p95 ≤ 3 ms | [spike] 108 to 115 ms; 2.12 ms |
| Start-up to the cluster list | ≤ 1 s | 117 ms warm, 458 ms cold (below) |
| Guard without a GPU | `internal/native/budget/limits.txt` (below) | regression guard only; GPU pacing is the owner's run at each gate |

**The guard as built in N8.8** (`mise run native:budget`, 40 s and the
compilation; a part of `mise run gate`, not of `ci`) measures in go-gui's test
window, with real text: the start to the list of clusters; the heap with 100,000
pods open; a frame of their list at 4K, scrolled and redrawn; the click on a pod to
its page, on Overview and YAML; a key in a text of 1 MB. For each it takes
allocations, KiB, CPU time and time by the clock, and for the list the number of
draw commands, and compares them with `limits.txt`, whose head says how the limits
were chosen. A failure names what, how much and the limit:

    OVER BUDGET: list/scroll/allocs took 7470.1 allocations, and the limit is 6300 (internal/native/budget/limits.txt)

(five needless strings for each cell).

- Allocations and commands are what finds a regression: within 1% from run to run
  for a frame, a fifth for a page, whatever else the machine does. Limits are a third
  above.
- Times find what became several times slower. Two things made the guard fail on a
  busy machine, until they were changed: the median of a round (now it is the
  fastest of all, and the CPU time of the best round), and the short monitor of the
  tests, which took the load for an outage and had 100,000 pods listed again. The
  requests for pods are a budget too, so that would be seen.
- As it is now it held in 20 runs in a row: 15 on the owner's machine while other
  work kept the load between 11 and 37, and 5 on two cores with two busy loops on
  the same two, which made a run last up to three minutes, and a frame no longer.
- A new scenario is a `TestBudget_…` with `budget.Steps` or `budget.Check`, and its
  lines in `limits.txt`.

**Start-up as measured in N1.9** (`mise run native:startup`: the Nix package
under Xvfb, CPU renderer, median of 7, from exec to the frame on screen, on the
owner's machine while other work kept it busy):

| | main | services | window | screen |
|---|---|---|---|---|
| First run, to the cluster list, warm | 39 ms | 53 ms | 81 ms | **117 ms** |
| The same, cold (not in the page cache) | 288 ms | 307 ms | 374 ms | **458 ms** |
| Restart on a list, to all of 1,000 pods, warm | 41 ms | 50 ms | 78 ms | **224 ms** |
| The same, cold | 272 ms | 299 ms | 369 ms | **576 ms** |

Cold, more than half is reading the 91 MB binary. Warm, a third is the Go
runtime and the packages' `init` (26 ms, of which chroma's lexers are 5), then
trying the GL driver and the first frame. Not in it: a GPU, a compositor, and a
real cluster's answers. Drawing with GL compiles shaders on the very first run,
which the driver then caches: with Mesa on the CPU in place of a GPU that run
took 1.1 s to the cluster list (fastest 0.7 s), a restart 0.7 s to the pods. On
a real display `KLADOS_LOG_LEVEL=debug klados-native 2>&1 | grep startup` prints
the steps.

### 8.6 What stays manual

The owner's 4K runs at each gate; IME; Orca; other GPUs, X11 hardware,
fractional scale and two monitors; macOS and Windows runs before release.

---

## 9. Risks and unknowns

Ranked by how likely they are times how much they would cost.

| # | Risk | What would retire it |
|---|---|---|
| 1 | **Accessibility regresses.** The list, editor, terminal and log view are custom canvases. On Linux a screen reader can read them (6.6), by two patches that are not upstream; on macOS and Windows it has names and roles alone | The shell spike's research; N8.1 as an early prototype (it can move to stage 3 if the shell spike finds it hard); Orca on the owner's machine |
| 2 | **Toolkit churn and longevity.** A breaking release every few weeks; a fork with 11 changes; bugs in common paths. Better since a second contributor arrived | The fork policy (5.2); the surface lists; toolkit-free cores; the frozen web app as the exit |
| 3 | **Coupling to the plugin UI plan.** Stage 4 waits on about 12 plugin UI tasks; the panel manager may be built Session-only | Ask now for an in-process panel API in T11; schedule stage 4 after T11, T16, T29 merge |
| 4 | **IME** on Wayland is untested (no surrounding text) | The owner's 15-minute fcitx5 test before stage 2 |
| 5 | **Untested platforms and hardware:** macOS (arm64 only), Windows, AMD and Intel GPUs, X11, fractional scale, mixed-scale monitors | N8.7 runs on each; ask for testers; the webview build stays the release until then |
| 6 | **Read-only bypass** by an in-process client | Closed by N2.1 and N2.2: the services guard themselves, and the gate refuses a write that nobody named (3.2). The client is read-only as a whole unless started with `--allow-writes` (7.5.2) |
| 7 | **Two frontends grow apart** if serve keeps being developed | Decision 2 (1b) |
| 8 | **Fonts**: no fontconfig, so missing glyphs or no text on systems without fonts in scanned directories | **Closed by N8.5**: text no longer depends on the system; what no font has is said (6.5) |
| 9 | **The native check harness** may not cope with dialogs, overlays and several windows in go-gui's test window | **Retired by N1.8**: it does (8.4, with what it cannot show) |
| 10 | **Two processes** (webview and native) sharing state files during the port | A separate session file (7.3); no simultaneous writes to `config.json` from two UIs [inferred: config writes are user actions, rare] |

---

## 10. Decisions for the owner

**Owner's answers, 2026-12-20.**

1. **Not yet, but do not block it on plugin UI.** The skeleton does not start
   now. When it does, stage 1 and the stages that do not need templates
   (1 to 3 and 5) must not wait for the plugin UI plan.
   **Updated 2026-12-22:** stage 1 is approved. It starts once the
   connection state work (one monitored state per cluster) is on main. The
   go or no-go for the full port stays at stage 1's gate.
2. As recommended, (a): the Svelte app serves `klados serve`, frozen at the
   cut-over except fixes and templates; dropping serve or a WebAssembly build
   is decided later.
3. In process, (a).
4. Yes, (a): all 27 simple object panels become built-in templates, the web
   app included.
5. A fork, (a). **Done 2026-12-26**, and one of go-glyph (5.2).
6. As recommended, (a): the bar of 6.4 before anyone else gets a native
   build.
7. As recommended, (a): Linux, macOS on Apple silicon, Windows.

The owner also ran the shell demo (`mise run spike:shell`) on the real
machine and reported that it "works great". IME and compose keys were not
reported on.

1. **Start the walking skeleton now?**
   - (a) Yes, now, beside the plugin UI wave 1; go or no-go for the full
     port at stage 1's gate.
   - (b) Wait until plugin UI wave 1 has landed.
   - (c) No native work.

   **Recommended: (a).** Stage 1 is about 9 agent-hours, read-only and
   reversible, and its day of real use answers questions no demo can. (b)
   delays that answer for no gain: stages 1 to 3 and 5 do not depend on the
   plugin UI. (c) keeps the webview's presentation problems on this machine.

2. **Browser mode: who serves `klados serve`?**
   - (a) 1b: the Svelte app, frozen at the cut-over except fixes and
     templates; decide later between dropping serve and WebAssembly.
   - (b) 1: keep developing both frontends.
   - (c) 2: drop serve at the cut-over.
   - (d) 3: build the go-gui WebAssembly client now.

   **Recommended: (a).** It costs little, keeps the exit open, and keeps an
   accessible frontend while native accessibility is unproven. (b) doubles
   every non-template feature forever. (c) removes remote hosting, which
   exists and is deployable today. (d) costs about 20 tasks for a mode that
   ranks second, with browser losses nobody has measured.

3. **How does the native client reach the backend?**
   - (a) In process, behind a narrow asynchronous interface; only the
     in-process adapter is built.
   - (b) Build an in-process and a remote adapter now.
   - (c) Talk to a loopback Connect server, as the webview does.

   **Recommended: (a).** It is what the spikes measured. (b) builds a Go
   Session client nobody needs unless decision 2 becomes (d). (c) keeps
   serialisation, a token and the Session's flow control between the UI and
   an engine in the same process, for no user benefit.

4. **Extend plugin UI decision 7(b) to every simple object panel?**
   - (a) Yes: all 27 (a) rows become built-in templates, the web app
     included.
   - (b) No: the panels decision 7(b) named become templates (8 of them
     exist; PVC has no panel today); the native client hand-builds the other
     19 rows.

   **Recommended: (a).** It moves about 3,100 more lines of Svelte into
   templates both frontends share, and the vocabulary gets its largest user
   before plugin authors find its gaps. (b) costs about 10 more native tasks
   and leaves those panels in two implementations.

5. **The go-gui fork.**
   - (a) A fork repository with a `klados` branch, carried patches sent
     upstream, upgrades as reviewed tasks (5.2). Needs one push.
   - (b) An in-tree copy of go-gui with the patches applied.
   - (c) Track upstream releases directly, no fork.

   **Recommended: (a).** It is the smallest thing that pins a version and
   carries fixes. (b) puts a very large third-party tree in this repository.
   (c) leaves the two bugs unfixed and every breaking release unplanned.

6. **The bar before anyone else gets a native build.**
   - (a) The bar of 6.4: names and roles, full keyboard use, an Orca smoke
     test, the editor's text readable, IME on Wayland and X11, embedded
     fonts. The webview build stays the release until it is met.
   - (b) Ship when parity is reached; accessibility follows.

   **Recommended: (a).** The webview app is partly accessible today; (b)
   would make the released app worse for anyone who depends on that.

7. **Platforms at the cut-over.**
   - (a) Linux, macOS on Apple silicon, Windows; Intel Macs keep the last
     webview release.
   - (b) Keep a webview build for Intel Macs.
   - (c) Linux only at first.

   **Recommended: (a).** go-gui does not support Intel Macs. (b) keeps Wails
   and cgo alive for one platform. (c) is reasonable if nobody uses the
   macOS or Windows builds, which this plan cannot know.

---

## 11. Sources

Repository, read at 1bd258e: `docs/NATIVE_UI_SPIKE.md`, `docs/PLUGIN_UI.md`
(sections 1 to 4.12, 8, 12, 14, 15), `docs/DEFAULT_ENGINE_PLAN.md`,
`docs/KUBECONFIG_IDENTITY.md`, `docs/REALTIME_REDESIGN.md` (headings),
`spikes/nativeui/README.md`, `spikes/nativeui/editor/README.md`,
`spikes/nativeui/terminal/README.md`, `spikes/pluginui/README.md`,
`frontend/src/`, `packages/ui/src/`, `packages/codemirror-yaml-completion/src/`,
`e2e/browser.mjs`, `cmd/desktop.go`, `cmd/filedialogs.go`,
`internal/server/desktop.go`, `internal/server/readonly.go`,
`internal/server/server.go`, `internal/server/hub.go`,
`internal/realtime/view.go`, `internal/realtime/objects.go`, `flake.nix`,
`.github/workflows/release.yml`, `build/*/Taskfile.yml`.

External, read on 2026-12-20:

- go-gui repository and metadata: https://github.com/go-gui-org/go-gui (API:
  `repos/go-gui-org/go-gui`, `/releases`, `/commits`, `/contributors`); HEAD
  6f7a827 (19 December 2026).
- go-gui README (platforms, Apple silicon only, cgo-free builds, WebAssembly,
  accessibility claims): https://github.com/go-gui-org/go-gui/blob/main/README.md
- go-gui deployment notes (Linux libraries loaded at run time):
  https://github.com/go-gui-org/go-gui/blob/main/docs/deployment.md
- go-gui AT-SPI backend (interfaces implemented):
  https://github.com/go-gui-org/go-gui/blob/main/gui/backend/atspi/atspi_linux.go
- go-gui Linux file dialog (zenity, kdialog):
  https://github.com/go-gui-org/go-gui/blob/main/gui/backend/filedialog/dialog_linux.go
- go-gui showcase in the browser: https://go-gui-org.github.io/showcase/
- go-text bidi issue: https://github.com/go-text/typesetting/issues/316 (as
  cited by the spike document; not re-read).
