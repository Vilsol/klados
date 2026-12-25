# Plugin UI as data

Status: **built.** The owner approved it on 2026-12-19, "all plugin decisions as
recommended" (section 15), and every task of 14.3 is done, for the web app and the
native client. Sections 3 to 13 say how it is; "as built" notes there win over the
text before them. Section 1 is the state before the first task, 14 and 16 are the
record of the work.

This document specifies how plugins describe their UI: as templates the host
evaluates and each frontend draws. It is written for two readers. Implementers
should read sections 3, 5, 6, 7 and 14. Plugin authors start with the guide and
reference in [plugin-ui](plugin-ui/README.md); sections 3, 4, 5, 10 and 13 here say
more.

Markers:

- **[code]**: read in this repository; the path is given.
- **[spike]**: measured or run in `spikes/pluginui` (its README holds the method).
- **[review]**: measured or found in `docs/audit/plugin-ui-idea-review.md`.
- **[source]**: read in a current external page this session; the link is in section 17.
- **[proposed]**: this document's design before it was built.
- **[inferred]**: reasoning that nobody has checked.

A sentence with no marker is part of the proposal.

---

## Contents

1. Where things stood
2. Goals, non-goals and principles
3. The model
4. The vocabulary
5. The expression language
6. Data functions, commands and operations
7. Security and trust
8. The escape hatch
9. Versioning and compatibility
10. Authoring
11. Theming, density, i18n and accessibility
12. Proof that the vocabulary is large enough
13. A complete plugin, end to end
14. Implementation plan
15. Decisions for the owner
16. Where this disagrees with the review, the experiment and the brief
17. Sources

---

## 1. Where things stood

On 2026-12-15 to 19, before the first task.

### 1.1 Plugin UI then [code]

- **Eight UI slots** (`docs/PLUGIN_ARCHITECTURE.md`, "UI Slots"): sidebar
  entry, detail tab, overview field, command action, status bar widget,
  header widget, list column and context menu item. Every slot except the
  sidebar entry takes a Svelte component (`component: ui/X.js`).
- **The components run in the app's own origin.** The app loads them with
  `import()` from `/plugins/<name>/…`. They can call every RPC
  (`docs/audit/plugin-system.md`, C1). The `PluginContext` is an API, not a
  boundary.
- **Some plugin UI is already data.** Descriptors hold columns and overview
  fields as `{label, expr, renderType}`; the render types are `text`,
  `badge`, `age`, `progress`, `containers` and `controlledBy`
  (`internal/resource/descriptor.go`). Cells are computed on the server by
  cel-go, with a cost limit of 1,000 (`internal/realtime/projection/compile.go`).
  `extensions.metrics` holds PromQL queries the host draws as charts.
  `extensions.settings.schema` is a JSON Schema the host draws as a form.
- **A plugin's enricher output reaches the UI only as cells.** An
  expression reads it as `plugins.<key>`. No object handed to a component
  carries it, so a detail tab cannot show its own plugin's output
  (`PLUGIN_ARCHITECTURE.md`, "Where the output is visible").
- **Read-only mode is enforced per write** since kubeconfig task 7
  (`docs/KUBECONFIG_IDENTITY.md`, "Plugins (task 7)"). The host refuses
  `k8s.create`, `k8s.update`, `k8s.delete` and `exec.open` on a read-only
  cluster. Commands always run.
- **Commands have no target and no result.** `plugin_command` receives
  `{id, context, contextName}` and returns nothing
  (`internal/plugin/wasm_runtime.go:347`). `InvokeCommand` acts on the first
  connected cluster (`internal/services/plugin.go:404-410`). A command whose
  write is refused still returns success to the UI [spike].
- **The loopback server now requires a per-launch token** (`cmd/desktop.go`,
  `internal/server/server.go`, `requireToken`). The token is a cookie with
  `SameSite=Lax`. The review assumed this was still open.

### 1.2 What the review and the experiment established

- **Templates, not Wasm-built trees** [review]. Building a block tree in Wasm
  costs 0.18 ms for a small tab and 6.4 ms for a 200-row table, per render.
  The same tab as host-evaluated CEL costs 7 µs and 0.09 ms.
- **All 10 UIs fit host-evaluated templates** [spike]. The 10 are the 8
  example components, a cert-manager Certificate tab and a Flux
  Kustomization tab. They needed six attribute additions to the starting
  vocabulary and no new block type.
- **Measured costs** [spike]:

  | What | Cost |
  |---|---|
  | One tab, evaluated | 16 to 32 µs |
  | A 200-row `rows` table | 1.27 ms |
  | Object change → tab shows it | 0.38 ms p50 |
  | Object change → tab shows the plugin's new output | 52 ms |
  | Renew clicked → "Issuing" shown, through Wasm | 62 ms |

- **What did not fit well** [spike]:
  - `rows` tables are capped at 200 rows; Flux inventories reach thousands.
  - A value computed from `host.now` goes stale until the object changes.
  - In cells mode an expression guarded by `when` is evaluated anyway, so
    it fails and logs a warning.
  - Each object change blanks plugin values for about 50 ms (two updates:
    the object first, the output second).
  - Dense CEL appears where helpers are missing: the "lifetime used" bar is
    three lines.
  - `ViewCell` could not be reused without pulling in RPC code.
  - go-gui lacked a dimming backdrop for dialogs.
- **Renderer sizes** [spike]: Svelte 390 lines, go-gui 947 lines for the
  spike vocabulary. The owner ran both: they "look great and smooth"
  (`docs/NATIVE_UI_SPIKE.md`, last section).

### 1.3 What the app itself draws [code]

The vocabulary must be able to express the app's own pages. This was read in
`frontend/src/lib/components/panels/`, `frontend/src/lib/realtime/components/`,
`frontend/src/routes/ClusterOverview.svelte` and `internal/resource/builtin.go`.

- **Detail pages** are tabs of panels. Every kind found by discovery, every
  CRD instance included, gets overview, yaml, events, conditions, metadata,
  related and drift (`internal/resource/discovery_descriptor.go:20`).
- **Primitives in use:**
  - label and value grids with a copy button;
  - badges whose colour is guessed from the text (`ViewCell.svelte`
    `badgeClass`, `StatusBadge.svelte`);
  - chips for labels, selectors and finalizers;
  - an owner chain shown as a breadcrumb;
  - conditions tables;
  - container cards with Logs and Shell buttons;
  - stat tiles;
  - progress bars with thresholds (ResourceQuota);
  - a replica gauge with a marker (HPA);
  - tables with row actions (Service ports → port-forward);
  - one card per item (Ingress hosts, TLS);
  - an external "Open" link;
  - code blocks (CodeMirror) and a diff view (`@codemirror/merge`);
  - masked Secret values with reveal and copy;
  - uPlot line charts with threshold lines and a shared zoom;
  - a virtualised log viewer and an xterm terminal;
  - a related panel, which is a grouped list, not a graph;
  - confirmation dialogs (typed confirmation for risky deletes);
  - small forms: scale (a number), PVC expand (a size, checked against the
    StorageClass), the bulk dialog (checkbox, number, text, key/value) and
    the port-forward dialog (radio, combobox, number, checkbox).
- **Inconsistencies a vocabulary removes.** `progress` is a render type with
  no renderer branch, so it draws as text (`ViewCell.svelte`). `formatAge`
  clamps future times to "0s" (`frontend/src/lib/utils/age.ts`).
  `parseQuantity` exists only inside `ResourceQuotaPanel.svelte`. There are
  four separate badge colour heuristics.

### 1.4 What the native frontend can draw [code]

go-gui v0.101.0, the toolkit the owner chose for further experiments, ships
widgets for most of the vocabulary. File names in `gui/` of the module:

- `view_badge`, `view_progress_bar`, `view_tooltip`, `view_button`;
- `view_dialog`, `view_toast`;
- `view_table`, `datagrid`, `view_virtual_list`, `view_tree`, `view_tab_control`;
- `view_select`, `view_combobox`, `view_input`, `view_input_numeric`,
  `view_switch`, `view_toggle`, `view_radio`, `view_date_picker`;
- `view_markdown`, `view_image`, `view_svg`, `view_draw_canvas`,
  `view_expand_panel`, `view_breadcrumb`, `view_stack`;
- `a11y_tree`, an accessibility tree.

The editor, terminal and log view exist as spikes on `DrawCanvas`
(`NATIVE_UI_SPIKE.md`). go-gui has no chart widget; charts and graphs would
be drawn on `DrawCanvas`. go-gui's markdown renders mermaid diagrams by
fetching them from a remote service by default (`gui/markdown_mermaid.go`).
klados must switch that off.

---

## 2. Goals, non-goals and principles

### 2.1 Goals

1. **Almost no custom UI code.** A plugin describes its UI in templates.
   Custom UI code is for the extreme cases of section 8 only. The target is
   that every UI in section 12 needs none.
2. **One description, every frontend.** The same template draws in the
   Svelte webview, in `klados serve` in a browser, and in the native go-gui
   client.
3. **Safe for untrusted plugins.** A template cannot show or change more
   than the permission summary says.
4. **Live and cheap.** Values update within the realtime engine's normal
   latency. Updates cost microseconds on the server and need no plugin code.
5. **Useful now.** The design pays off with the webview alone. It must not
   assume a native frontend will be built.
6. **Writable by authors.** Errors are found at load and name the file, line
   and rule. Templates preview without a cluster.

### 2.2 Non-goals

- Pixel control: colours, fonts, sizes, positions, custom CSS.
- Plugin code that runs per frame, per keystroke or per update to draw.
- Plugin JavaScript in the app's origin (except the migration switch,
  section 8).
- A general application framework: there is no client-side state beyond
  form values, selection and what a renderer keeps for itself (scroll,
  expanded rows).
- Network access for plugins. A UI that needs data outside the cluster (the
  Argo CD API server, for example) is out of reach for reasons that have
  nothing to do with UI.

### 2.3 Principles

1. **Data, not code.** Templates are static data. Wasm returns data, never
   layout.
2. **The host evaluates; renderers draw.** Every expression runs on the
   server. Renderers keep only three pieces of logic, all covered by the
   conformance suite (section 14.5):
   - formatting relative time from a timestamp;
   - the fraction of a time range that has passed;
   - checking declarative input constraints (required, min, max, pattern)
     before submit.
3. **Declared inputs.** A template declares everything it reads: the object,
   Views, lookups, data functions, metrics, logs. The host knows what to
   watch, and the permission summary is computed from the declarations.
4. **Declared effects.** Every action names what it does: a host patch, a
   create, a delete, or a Wasm command with `mutates`. The host confirms,
   checks read-only, audits and reports the result truthfully.
5. **Semantic, not visual.** A template says `tone: error`, never `red`. It
   says `conditions`, not "a five-column table". Host-owned semantic blocks
   get behaviour, state and accessibility right once, for every plugin.
6. **Total, visible failure.** Every value and block has pending, error,
   empty and unavailable states drawn by the host. One failing expression
   never blanks a tab.

### 2.4 The membership rule

An element (value type, block, input, action or slot) belongs in the
vocabulary when all four hold:

1. **Needed.** A UI in section 12 needs it, or an app page does.
2. **Data.** It can be described as data. Its behaviour is the host's. No
   plugin code runs to draw it or to react to a keystroke.
3. **Drawable twice.** Both the web renderer and go-gui can draw it with the
   platform's own widgets, accessibly. The go-gui widget it maps to is named
   in section 4.
4. **Safe.** It cannot reach data or effects beyond the plugin's permission
   summary.

An element stays out when:

- it is styling;
- an existing element with one more attribute covers it;
- it needs plugin code at render time.

**Large on purpose.** When a pattern is common across Kubernetes UIs (a
conditions table, an events list, a logs view), the vocabulary has a
semantic block for it rather than asking authors to compose it from
smaller parts. Composition stays possible. The semantic block is what makes
the result consistent and accessible.

### 2.5 The parity rule

> An element belongs to a released vocabulary version only when
> (a) the host resolves it,
> (b) the web renderer draws it,
> (c) its accessibility projection passes the conformance suite, and
> (d) its go-gui mapping is written down and checked against a go-gui
> widget that exists.
> A renderer may lag behind. It then advertises which elements it lacks,
> and the host substitutes each element's `fallback` (section 9).

This is weaker than "both renderers implement it" (see section 16). It
keeps the webview from paying for a frontend that may never be built.
Since the native renderer exists (`internal/native/widgets/tmpl`), (d) is "it
passes the same conformance suite".

---

## 3. The model

### 3.1 Where templates live

```
plugins/flux-ui/
├── manifest.json            extensions.ui: ["ui/"]
├── ui/
│   ├── kustomization-tab.yaml    one file = one contribution to one slot
│   ├── kustomization-ready.yaml
│   ├── overview-page.yaml
│   └── fragments/
│       └── source-ref.yaml       reusable block trees (section 3.9)
├── strings/                       optional messages by language (section 11.3)
│   ├── en.json
│   └── de.json
├── assets/                        optional images (PNG, SVG), at most 2 MiB in all
└── plugin.wasm                    optional: enrichers, data functions, commands
```

- `extensions.ui` is a list of files or directories. Every `*.yaml` in a
  listed directory is a template, except those under `fragments/`.
- The manifest keeps every other extension key. A template replaces the
  `component` of today's slot entries (section 9.4).
- Templates load with the plugin, before any Wasm runs, and hot-reload with
  it (`internal/plugin/watcher.go`).

### 3.2 A template file

| Field | Type | Default | Meaning |
|---|---|---|---|
| `schema` | `"ui/1"` or `"ui/1.N"` | required | Vocabulary version the file needs (section 9) |
| `slot` | slot name (section 4.11) | required | Where the contribution goes |
| `id` | `^[a-z0-9][a-z0-9-]{0,62}$` | required | Unique per plugin and slot |
| `label` | text | per slot | Tab title, column header, menu label, page title |
| `icon` | icon name (section 4.3.14) | none | Where the slot shows icons |
| `gvr` | GVR | required for per-object slots | The kind it attaches to. `*` means every kind: such a template reads its own object alone, so it has no lookups, views or patches, and it is no list column |
| `kinds` **(1.1)** | list of GVR, at most 16 | instead of `gvr` | The same for each of these kinds, as if the file stood there once for each: for the slots of an object and `listBanner`. The permissions it needs, it needs for each |
| `when` | CEL | `true` | Whether the contribution appears at all, for this object or page |
| `order` | int | 100 | Position among contributions to the slot; built-ins use multiples of 100 |
| `let` | map of name → CEL | none | Named values, evaluated once per update, readable everywhere below |
| `data` | map of name → data source (section 3.4) | none | Inputs from Wasm, lookups, metrics |
| `views` | map of name → view (section 4.6.1) | none | Live lists of other objects |
| `tick` | duration ≥ `5s` | none | Re-evaluate this often while visible, for templates that read `host.now` |
| `blocks` / `value` / `action` / `entry` | per slot | required | The content. Which one a slot takes is in section 4.11 |
| `dialogs` | map of id → dialog (section 4.9) | none | Dialogs and flows actions can open |
| `x-*` | any | ignored | Author notes and tool data |

Text fields such as `label` are prose with `${expr}` interpolation (section
5.1). Fields documented as CEL hold one expression.

### 3.3 What an expression can read

| Name | Type | Bound in | Meaning |
|---|---|---|---|
| `self` | map | per-object slots | The object, stripped as the cache stores it (`REALTIME_REDESIGN.md` 5.3), without any plugin's output |
| `metadata`, `spec`, `status`, any top-level field | dyn | per-object slots | Shorthands for `self.<field>`, as descriptors use them today |
| `plugins.<ownKey>` | map | per-object slots, view rows | This plugin's enricher output for the object. Other plugins' keys are refused at load |
| `let.<name>` | dyn | the template | Named values from `let` |
| `data.<name>` | dyn | the template | A data source's result (section 3.4) |
| `sources.<name>` | map | the template | `{state, complete, problem}` of a data source: whether anything is missing in `data.<name>` (3.4.1) |
| `views.<name>` | map | the template | `{count, facets, sums, missing, state}` of a declared view (section 4.6.1) |
| `host` | map | everywhere except view rows | See below |
| `input.<id>` | dyn | inside forms and dialogs, and blocks next to a live form | The current form values (section 4.8) |
| `params.<name>` | dyn | pages, dialogs, fragments | Values passed in by a route, an action or an include |
| `row` | dyn | table columns, row actions | The row: an object (view tables; as `self`, without plugin output) or a list item (`rows` tables) |
| `item`, `index` | dyn, int | chips, lists, `repeat`, tree nodes | The current element and its position |
| `total` | int | table and list titles, footers | Rows in the source |
| `result` | map | `onSuccess` of an action | The action's result (section 6.3) |

`host` holds:

| Field | Type | Meaning |
|---|---|---|
| `host.cluster.id`, `.name` | string | The context id and its display name |
| `host.cluster.readOnly` | bool | Read-only mode for this cluster |
| `host.cluster.version` | string | The server's version, `v1.31.2` |
| `host.cluster.capabilities` | list of string | `prometheus`, `metricsServer`, `portForward`, `exec` |
| `host.cluster.health` | map | `{livez, readyz, healthz, components}`: the API server's own checks, each `healthy`, `degraded` or `unknown`, and its component statuses, a list of `{name, state, message}`; empty until the first check of an active cluster |
| `host.gvr` | string | The kind of the list or create dialog, in `listBanner` and `createForm` |
| `host.namespaces` | list of string | The selected namespaces; empty means all |
| `host.now` | timestamp | Evaluation time. Reading it requires `tick` (section 3.7) |
| `host.plugin.name`, `.version` | string | This plugin |
| `host.settings` | map | This plugin's settings values (`extensions.settings`) |
| `host.locale` | string | BCP 47, for `plural` and number formatting on the host |

**Scopes are checked at load** [spike: this works]. A list column and a view
table's columns read only the row object and `plugins.<ownKey>`, because
they are cells computed at ingest for every object of the kind. Global slots
have no `self`. Using a name outside its scope is a load error that names
the rule.

**Free identifiers.** For compatibility with descriptors, an unknown
top-level name is a field of the object. The spike found the trap: a
misspelt `stauts.phase` is silently empty. Two mitigations:

- `klados plugin check --crd <file>` type-checks every path against the
  CRD's OpenAPI schema (not built);
- at run time, the host warns once per template and path when a path that
  is not in the kind's schema is read (the schema comes from discovery).

### 3.4 Data sources

A template's `data` map names the inputs that are not the object itself.

| Kind | Example | Result | Live | Needs |
|---|---|---|---|---|
| `fn` | `{fn: clusterHealth, args: {ns: metadata.namespace}}` | The Wasm data function's JSON result (section 6.1) | On `ui.invalidate`, on `refresh`, on target change if `dependsOn: object` | A Wasm module with `plugin_data` |
| `lookup` | `{lookup: {gvr: core.v1.secrets, namespace: metadata.namespace, name: spec.secretName}}` | The other object (stripped), or `null` | Yes, through an object watch | `get` on that GVR |
| `lookup` by reference **(1.1)** | `{lookup: {ref: "refOf(spec.sourceRef, metadata.namespace)", kinds: [source.toolkit.fluxcd.io.v1.gitrepositories, source.toolkit.fluxcd.io.v1.ocirepositories]}}` | The object that a reference names, of one of `kinds`; `null` for an empty reference, unavailable for one to another kind | Yes | `get` on each of `kinds` |
| `lookupAll` | `{lookupAll: {gvr: apps.v1.replicasets, namespace: …, ownerUid: metadata.uid}, max: 100}` | A list of objects, at most `max` (≤ 500); with a `filter`, of those it wants (3.4.1) | Yes, through a View | `list` and `watch` on that GVR |
| `metric` | `{metric: {query: 'ALERTS{alertname="${spec.alert}"}', type: instant}}` | Prometheus instant or range result, or metrics-server usage | Re-queried every `refresh` (default 30 s, minimum 10 s) | `permissions.metrics` for a query; the cluster's Prometheus (3.4.2) |
| `const` | `{const: {...}}` | The literal | n/a | nothing |

Rules:

- **At most 16 data sources per template**, and 32 lookups in all (lookups
  inside `repeat` count each time).
- **Lookups are refused in list columns and view-table columns.** A cell
  computed at ingest must depend only on its own object.
- **A failed source** sets the block that reads it to its error state. The
  rest of the template still draws.
- **Several kinds (1.1).** `lookupAll` takes `kinds: [GVR]` instead of `gvr`, at most 8: the
  objects of each, one kind after the other, in one list of at most `max`. A kind that the
  cluster does not serve has none. Each that cannot be read is said to be missing, below the
  view and in `sources.<name>`. The filter is asked about the objects of all, so it says
  `item.?spec.?sourceRef` where not all have the field.
- **`when` on a source.** A source may have a `when` (CEL over the object
  and `host`). When it is false the source is not fetched, and `data.<name>`
  is `null`.
- **`params` of a dialog (1.1).** A template with `dialogs` may read `params` in its
  sources and views. An open dialog has them; for the panel itself they are empty,
  so such a source needs a `when`: `"params.?revision.orValue('') != ''"`.

#### 3.4.1 `filter`, and whether all were read

```yaml
data:
  bindings:
    lookupAll:
      gvr: rbac.authorization.k8s.io.v1.clusterrolebindings
      filter: "item.?subjects.orValue([]).exists(s, s.kind == 'ServiceAccount' && s.name == args.name)"
    args: {name: metadata.name}
blocks:
  - table:
      rows: data.bindings
      columns: [{label: Name, value: row.metadata.name}]
      empty: "${sources.bindings.complete ? 'No bindings' : 'None found, but not all could be read'}"
```

- **`filter`** is CEL that the host evaluates for each object of the kind,
  before `max`. It reads the object as `item`, and `args`, whose expressions
  read what the arguments of any source do. Nothing else is bound: so it runs
  again for the objects that changed, and for all of them only when an argument
  did. For what the API or the engine can select (a namespace, an owner, labels)
  use those: they are cheaper.
- **`sources.<name>`** tells of a data source, whatever became of it: `state`
  (`pending`, `ready`, `error`, `unavailable`, or `off` when its `when` is
  false), `complete`, `problem` and `failed` **(1.1)**. An expression that reads only it takes no
  state of the source, unlike one that reads `data.<name>`. One that reads both
  decides itself what it says without the data:
  `sources.cpu.state == 'ready' ? data.cpu : []`.
  `failed` is true for `error` and `unavailable`, and not known before there is an answer: an
  expression that reads it is pending as long. So `sources.cpu.failed ? 'Unknown' : …` has a
  word of its own for a failure, and still loads like everything else.
- **`complete`** is true when nothing is missing in what `data.<name>` gives. It
  is false for a kind that is not read to its end yet, or in part only
  (some namespaces are forbidden), for more than `max` objects, more than a
  filter may be asked about, and objects that it failed for. `problem` says
  which, and the view says it below its content by itself. So a list that is
  empty may still have no answer: say "none" only when it is `complete`.
- What was read whole stays so while the cluster is away; the panel says that it
  may be old.
- **Cost.** A filter reads the shared Store of the kind; no panel lists it again.
  It runs aside from the panel, in the plugin's turns of 5 ms, once per version of
  an object. One pass costs at most what an evaluation of a panel may and reads at
  most 64 MiB; what is left is for the next, after a rest of nine times as long.
  At most 20,000 objects of a kind are asked about. One object may cost 100,000.

#### 3.4.2 `metric`, and what a query may hold (T25, as built)

```yaml
data:
  alerts: {metric: {query: 'ALERTS{alertstate="firing",pod="${metadata.name}"}'}}
  load:   {metric: {query: 'sum(rate(http_requests_total{pod=~"${metadata.name}-.*"}[${spec.window}]))', type: range, range: 6h}, refresh: 1m}
  memory: {metric: {usage: memory, type: range}}
blocks:
  - when: "data.alerts.size() > 0"
    text: "${string(data.alerts.size())} alerts fire"
    tone: warn
  - chart: {range: 6h, series: [{label: Requests, data: "data.load[0].points"}]}
```

| `type` | `data.<name>` is a list, with for each series |
|---|---|
| `instant` (default) | `{labels, t, v}`: `data.alerts.exists(a, a.labels.severity == 'critical')` |
| `range` | `{labels, points: [{t, v}]}`: `data.load[0].points`, which a chart's `data` takes, too |

`usage` gives one series without labels: what the object uses in all; with `by: container`
one for each container, with its name as the label `container`. It is from Prometheus
or, without one, from metrics-server, which knows only the present: klados collects it
while the panel is shown. `sparkline: {metric: <name>}` draws the only line of a range, or
the values of an instant result.

**Where `${…}` may stand.** The place decides what the value may be and how klados
writes it, so that no name, label or annotation makes another query of it, at most
one that finds nothing:

| Place | Value | Written |
|---|---|---|
| `{pod="${…}"}`, `!=` | text, number, bool | with `\`, `"` and line breaks escaped |
| `{pod=~"${…}-.*"}`, `!~` | the same, or a list of them (at most 500) | quoted for the regular expression, as one group, then escaped; a list as alternatives, each quoted by itself: `(?:web\.1|db)`. An empty list matches nothing, not even a series without the label |
| `[${…}]`, `[1h:${…}]`, `offset ${…}` | a duration: `5m`, `1h30m`, or CEL's | as a PromQL duration, above 0 |
| any other place of a number: `> ${…}`, `topk(${…}, …)` | a number that is finite | as a number, a negative one in `( )` |

Everything else is a load error at its place in the file: names of metrics, labels
and functions, operators, comments, texts in single quotes or backticks, other quoted texts
(`label_replace`), `[…]` and `\Q…\E` of a regular expression, and what stands
directly on a word or number. A value that does not fit its place (null, a list) is an error
of the source or series; nothing is asked then. [code: `ui/promql.go`; two fuzz tests, and
377,000 queries with hostile values read by Prometheus's own parser had the shape of
their template.]

**What is asked.** Only `query` and `query_range` of the Prometheus that klados uses for the
panel's cluster (found, or set by the user), by GET and through the connection's gate. The query
is one parameter of the request: it names no other cluster, address or path. Within that
Prometheus a plugin with `permissions.metrics` can read every series: PromQL has no
namespaces.

**When.** `ui/panel/metrics.go` asks for all panels of a plugin on a cluster; a panel is only
poked, as by an object. Equal queries are one, however many panels and windows show them.

| Bound, for one plugin on one cluster | |
|---|---|
| Asked | while a window shows the panel, every `refresh` (30 s, at least 10 s; the charts of more than an hour every minute), and at the earliest after ten times as long as the answer took |
| At a time, starts | 2; one every 200 ms, the one that waited longest first |
| Time, size of an answer | 10 s (Prometheus is told, too); 4 MiB |
| Series | 500 for now, 50 over time (15 s to 30 min a step, at most 361 samples); more: `sources.<name>.complete` is false and the view says so |
| Queries held, their memory | 256; 16 MiB. What no panel reads goes after a minute, or when there is no room |
| Of one panel | 16 sources, and 32 different queries of its charts |
| A query with its values | 8 KiB |

| State | When |
|---|---|
| pending | no answer yet, or klados has not looked for the metrics of the cluster yet |
| unavailable | the cluster has no Prometheus (for `usage`: nor metrics-server); it is asked as soon as there is one |
| error | the query is wrong (`bad_data`, `execution`, too large): the template's fault, with its file, line and column, also on the plugin's page. Or Prometheus refuses the login, fails, or does not answer in time |
| stale | the last answer stays while there is no newer one, with the reason. It is asked again after 10 s, then after twice as long each time, 5 minutes at most. While the cluster is away nothing is asked |

The log has no query and no answer of Prometheus, which may quote an object: only the plugin, the
context, the time it took and how many series came.

#### 3.4.3 A source that reads another one **(1.1)**

```yaml
data:
  requests: {lookupAll: {gvr: cert-manager.io.v1.certificaterequests, namespace: metadata.namespace, ownerUid: metadata.uid}}
  orders:
    lookupAll: {gvr: acme.cert-manager.io.v1.orders, namespace: metadata.namespace, filter: "item.metadata.ownerReferences.exists(o, o.uid in args.of)"}
    args: {of: "data.requests.map(r, r.metadata.uid)"}
blocks:
  - text: "${plural(size(data.orders), 'order')}"
```

What a source asks for (`when`, `args`, `namespace`, `name`, `ownerUid`, `labelSelector`, a
query's `${…}`) may read `data.<name>` and `sources.<name>` of others. The order in the
file does not matter: the loader finds it, and refuses a circle, more than 3 in a row, and
`data[…]` with a name that is only known at run time. **Nothing is asked for with half an
argument**: while the other one is pending, or a list that is still being read, the source
is pending, too; and it takes its error. One whose `when` is false is `null`. A `filter` reads
`args` only, as always. [code: `ui/source_order.go`; `readLevel` in `ui/panel/inputs.go`]

### 3.5 Who evaluates what, and where

Everything runs in the klados server process. On the desktop that is the
backend of the app. In `klados serve` it is the server, remote from the
browser. The same code runs in both places.

| Expression | Evaluated by | When | Path to the renderer |
|---|---|---|---|
| List column, view-table column, view filter and sort | Projector, as cells (`cel:` ids, or `<plugin>/<id>` column ids) | At ingest, per object change; backfill for a new expression | Existing `WindowState` rows |
| Every panel expression (the object, `plugins.<ownKey>`, `host`, `data`, `views`, `input`, `let`, `row` of a `rows` table) | Panel evaluator (new, `internal/plugin/ui`) | On a change to any input, coalesced | `PanelState` |
| Action `when` and `disabledWhen` | Panel evaluator, **and again by `RunAction`** | On update; on every invocation | Resolved flags; the server never trusts the client's copy |

A **panel** is one open instance of a template: a tab, a page, a dialog, a
widget. The spike measured both modes. Cells mode costs 55 µs per update,
plus nothing for unchanged objects. Evaluate mode costs 140 µs [spike]. The
product evaluates (14.2.1: cells mode costs a pass over the whole kind).

### 3.6 The panel protocol

The design. What was built differs in names and has more messages: 3.11, and the
comments of `proto/klados/v1/realtime.proto` and `plugin.proto`, which are normative.

Panels ride the realtime Session, like views and object watches.

```proto
// Client → server
message OpenPanel {
  uint32 panel_id = 1;
  string plugin = 2;
  string template_id = 3;          // slot and id, "detailTab/kustomization-status"
  string context = 4;              // context id
  ObjectRef target = 5;            // per-object slots
  bytes params_json = 6;           // pages, dialogs
  RendererCaps caps = 7;           // vocabulary version and missing elements (section 9.2)
}
message UpdatePanelInput { uint32 panel_id = 1; uint32 input_rev = 2; bytes input_json = 3; }
message ClosePanel       { uint32 panel_id = 1; }

// Server → client, latest wins
message PanelState {
  uint32 panel_id = 1;
  uint64 version = 2;
  uint32 input_rev = 3;            // the input this model was computed from
  bytes model_json = 4;            // the resolved view model (section 3.8)
  PanelStatus status = 5;          // OK, LOADING, ERROR, UNAVAILABLE
  string message = 6;
}
```

- **Views inside a panel** are ordinary realtime Views. The model carries
  each table's `ViewQuery`, with the template's column expressions as
  `cel:` column ids. The renderer opens it with `OpenView`, as the list does.
  Virtualisation, sort, search, selection and facets therefore come from the
  existing engine.
- **Paged rows** (section 4.6.1): the window, order and search that a user
  chose are in `PanelHost.tables`. The host keeps the evaluated list and has
  that window of it in the model.
- **Actions** are a unary RPC:

  ```
  PluginService.RunAction{plugin, template_id, action_id, context, target,
                          input_json, panel_version, invocation_id}
    → ActionResult{status, message, field_errors, data_json, operation}
  ```

  The server re-resolves the action against the current state. It refuses
  the action if it is hidden or disabled now, or if it mutates and the
  target cluster is read-only.
- **Feature flag.** `Welcome.features` gains `"panels"`. A client without it
  shows a "this plugin needs a newer klados" notice where the panel would be.

### 3.7 The live update path

```
object change ─► Store ─► Projector (cells incl. cel: ids of open panels)
                     └─► enricher queue ─► plugin_enrich ─► OnReproject ─► cells
                                       (previous output kept meanwhile, 3.10)
panel inputs:  object cells │ views (count, facets, sums) │ lookups (object watches)
               data functions (cache, section 6.1) │ metrics (timer) │ input (form)
               │ host (read-only toggle, namespaces, settings) │ tick
            ─► Panel evaluator: coalesce for 50 ms, evaluate, diff against the last model
            ─► PanelState (only when the model changed)
```

- **Coalescing.** A panel re-evaluates at most every 50 ms. The first
  change after a quiet period evaluates at once.
- **Sharing.** Panels with the same (plugin, template, context, target,
  params) share their inputs across windows and serve clients, and one
  evaluation of them unless a window adds input of its own (14.2.4).
  Data function results are shared by key (section 6.1).
- **Time.** Relative times (`time`, `duration` with `since` or `until`) and
  time-range progress are drawn by the renderer from its own clock, so they
  stay current with no server work. A template that reads `host.now`
  declares `tick` (minimum 5 s) and is re-evaluated at that period while it
  is visible. This fixes the spike's stale "lifetime used" bar twice over:
  `progress.timeRange` needs no tick at all.

### 3.8 The resolved view model

The renderer receives a tree of nodes. It evaluates nothing.

```json
{"t": "fields", "k": "b0", "items": [
  {"label": "State", "value": {"t": "badge", "text": "Ready", "tone": "ok",
                                "tooltip": "Certificate is up to date"}},
  {"label": "Expires", "value": {"t": "time", "at": "2027-03-01T10:00:00Z",
                                  "format": "relative"}}
]}
```

- Every node has `t` (its type) and `k`, a key that stays the same across
  updates. Renderers use the key to keep focus, scroll and expanded state.
- A value that could not be computed carries `state` (`pending`, `error`,
  `unavailable`, `stale`) and, for errors, `error` with the first line of
  the message.
- Elements whose `when` is false are absent.
- Actions carry `id`, `label`, `kind`, `intent`, `disabled`,
  `disabledReason`, `confirm` (resolved text), `asks` (4.10.5) and `mutates`. They never
  carry the patch or the command arguments: those stay on the server. A
  renderer performs none of them by itself: every click goes through
  RunAction (4.10.5), whose answer says what to ask and what to do.
- The model's JSON Schema is `schemas/ui-model.v1.json`. It generates the Go
  types (`internal/plugin/ui/model`) and the TypeScript types
  (`frontend/src/lib/plugins/ui/model.d.ts`), so both renderers code
  against one definition.

### 3.9 Fragments

A fragment is a file `ui/fragments/<name>.yaml` with declared `params` and one of
`blocks`, `value` or `action` **(1.1)**. It stands where such a thing goes:

```yaml
# ui/fragments/health.yaml
schema: ui/1.1
params:
  word: {type: string}
value: {badge: params.word, tone: "params.word == 'Degraded' ? 'error' : toneOf(params.word)"}
```

`- {include: source-ref, params: {ref: spec.sourceRef}}` among blocks,
`value: {include: health, params: {word: status.health.status}}` for a value, and
`rowActions: [{include: sync, params: {app: row}}]` for an action.

- Includes expand at load time. The host checks each fragment against its
  parameter types at every place that includes it.
- Expansion depth is at most 4, cycles are an error, and an expanded
  template is still subject to the limits in 5.6.
- Fragments are the reuse mechanism. There are no plugin-defined
  components.

**A value or an action** is put into the template as if it were written there: what an
include gives a parameter stands in the fragment's expressions in the place of
`params.<name>`, in parentheses. So all that holds for a value or an action in that place
holds for that of the fragment, and nothing else does:

- **Where.** Wherever a value or an action goes, also inside another fragment: the cell of
  a list column or a view table, which knows no `params` at run time, an accessory of a
  tree, the entries of a menu, `rowActions`, `onClick`, `submit`. What the place does not
  take, it does not take from a fragment: a patch as `onClick` is a problem of the include.
- **Scope.** The fragment reads what is bound at the include: the object, `let`, `row`.
  What it gets by `params` it needs no names for, so one that is to stand in a panel and
  in a table takes the object (`params: {app: self}`, `params: {app: row}`).
- **It stands alone.** An include has `include` and `params`, one of an action also `id`.
  A tooltip, a `when` or a label that differs from place to place is a parameter.
- **Ids of actions** are those of the fragment: its `id`, or its label with the parameters
  in it, slugged. One that stands twice in one place needs an `id` at the include.
- **Permissions.** The summary (7.4) and the verbs that a template needs are those of the
  expanded action, its target, its patch paths and a computed key that is constant once
  the parameter is there included.
- **Costs.** A parameter costs in each place where the fragment reads it, and counts to the
  limits of that expression: 4,096 characters with the parameters in it, and its cost.
  What is long goes into a `let`. An expression of a fragment counts once for each include
  among the 1,000 of a template, and what includes put in counts to the 2 MiB of the
  plugin's templates.
- **Names.** An argument means what it means at the include. Where the fragment has a name
  of its own for something else, the item of a macro or `item` of chips, an argument that
  reads that name is refused, not taken for the other one. `has(params.x)`, `params[x]` and
  `params` as a whole are refused, too.
- **Problems** in a fragment are told once, at the fragment, with the first place that
  includes it and how many more there are; what is wrong with an argument at the include.

### 3.10 Fixes the experiment asked for

| Problem [spike] | Fix |
|---|---|
| Plugin values blank for about 50 ms on every change | `internal/plugin/enrichment.go` keeps the last output per UID, not per `uid@resourceVersion`, and serves it until the new output arrives. When the kept output is older than 2 s, the panel model marks values that read it `stale`. Renderers then show a small "updating" marker; before 2 s they show nothing. List cells get no marker: a list is not where a reader looks for freshness. |
| A detail tab cannot read its plugin's output | It is bound as `plugins.<ownKey>` (3.3). Nothing else is needed |
| Guarded expressions fail in cells mode | The loader folds guards into expressions: inside a `when: G` block, an expression `E` compiles as `G ? E : null`. Nested guards are combined. An expression that still errors is drawn in its error state and logged once per template and expression |
| A `rows` table caps at 200 | `rows` tables take `paged: true` (section 4.6.1): up to 10,000 rows, kept on the server, windowed, sorted and searched there |
| Values from `host.now` go stale | `progress.timeRange`, relative `time` and `duration` run on the renderer's clock; templates that read `host.now` declare `tick` |
| Dense expressions | Helper functions (section 5.3) and `let` |
| Commands have no target or result, and a refused write reports success | Section 6.2 |
| `ViewCell` drags RPC code into any importer | The renderer's value components become leaf modules with no imports from `plugins/` or `realtime/`. `ViewCell` uses them, not the reverse (task T21) |

### 3.11 Protocol notes (T10, as built)

Code: `proto/klados/v1/realtime.proto` (its comments are normative and win
over 3.6), `internal/realtime/panels.go`, `internal/realtime/session/panels.go`,
`internal/server/panels.go`, `frontend/src/lib/realtime/client.ts` and
`panel-store.svelte.ts`. Decisions where 3.6 was silent or differs:

- **Messages.** `OpenPanel` (client 18) carries `slot` and `template_id` as
  two fields, `target {gvr, namespace, name}`, `params_json` and
  `caps {model, missing}`; `ClosePanel` (19); `PanelState` (server 15)
  carries `revision`, `status`, `message`, `model_json` and `target_uid`.
  Per window: `Limits.max_panels` 128 and `max_panels_per_plugin` 32.
- **The window's own inputs.** Expressions read `host.namespaces` and
  `host.locale`, and `tick` runs only while a panel is visible. None of that
  is the plugin's, the cluster's or the target's, so `OpenPanel.host`
  (`PanelHost {namespaces, locale, hidden, tabs}`) carries it and
  `UpdatePanelHost` (client 22) replaces the whole of it. The gate (below)
  checks it and brings it into one form (namespaces sorted without repeats,
  `en` for no locale), so windows with equal inputs share. After an update the
  window gets the state for the new inputs, `LOADING` when there is none
  yet. The rest of `host` (3.3) the server knows by itself.
- **What windows share.** `realtime.PanelRequest.ShareKey()` is the identity
  of an evaluation: plugin and its load, slot, template, context, target,
  params, renderer caps, namespaces and locale. Visibility is not part of
  it: a panel is hidden while every window showing it hides it. A test walks
  the request's fields, so a new one must be decided on. While every window
  hides a panel it is not evaluated at all; it is as soon as one shows it.
  `tabs`, the chosen tab of each `tabs` block, is not part of it either: it is
  what one window adds to what it shares (14.2.4), so another choice loads
  nothing again.
- **Status** is `LOADING`, `LIVE`, `STALE` or `ERROR` and covers what
  recovers by itself. What can never be served as asked is a `SubError`
  (kind `PANEL`), after which the server holds nothing: unknown context,
  plugin or template `NOT_FOUND`, disabled plugin `PERMISSION_DENIED`,
  context not connected or plugin not running `UNAVAILABLE`, a malformed
  request or a target that does not fit `INVALID_ARGUMENT`. An open panel
  ends the same way when its context is disconnected (`UNAVAILABLE`) or
  leaves the kubeconfig files, or its plugin or template goes away
  (`NOT_FOUND`, `PERMISSION_DENIED`) or its plugin degrades
  (`UNAVAILABLE`); the client does not reopen it. "Unavailable" (an older
  server) is a client-side state only.
- **A bug in the provider** ends the one panel it hit, `INTERNAL`; a panic
  anywhere else in a Session ends that Session, never the process. The log
  gets the stack and the panic's type, not its value, which may quote an
  object. The Session calls the provider from one goroutine, which it guards;
  goroutines of the provider's own must recover theirs.
- **The model travels as JSON bytes**, like every structured payload here.
  Both renderers read it with the types generated from
  `schemas/ui-model.v1.json`; proto messages for the recursive vocabulary
  would be a third definition to keep in step, and unknown nodes (9.2) are
  simplest in JSON. The Session only copies the bytes.
- **Whole models, not patches.** Measured with `BenchmarkPanelUpdate`
  (`internal/realtime/session`) on the experiment's resolved models and the
  example of 3.8, one changed value per update:

  | Model | Whole `PanelState` | Session CPU | RFC 6902 patch | Diff and encode |
  |---|---|---|---|---|
  | status bar, 3.8 example | 194 to 333 B | 0.5 to 1.4 µs | 73 to 97 B | 6 to 18 µs |
  | detail tabs (4 models) | 1,588 to 3,162 B | 1.4 to 7 µs | 96 to 121 B | 72 to 135 µs |
  | 200-row `rows` table (Flux inventory) | 57,752 B | 33 µs | 104 B | 3.3 ms |

  With every tenth value changed, patches of the tabs grow to 590 to 1,045
  B, and of the table to 27 KB. At the Session's ceiling of one state per
  tick (20 per second), a tab costs a window at most 64 KB/s and its CPU
  stays in microseconds. A patch must be relative to what that window last
  applied; latest-wins delivery (a slow window skips states) and reconnects
  then need per-window model state on the server and a resync path in both
  renderers, for bytes that do not matter at these sizes. The one case
  that matters is an unpaged 200-row table under a fast rollout: about
  1.1 MB/s at the ceiling, which flow control caps to what the window
  acks. Pages (T14) keep the rest of larger tables out of the model; should serve
  mode over a slow link need more, the additive form is replacing blocks by
  their `k`, behind a feature of its own.
- **Revision names a state**, not a position: every change of any panel
  takes one from `realtime.NextVersion`, so a number is never used for two
  states while the server runs, also not after the panel was closed and
  opened again or its plugin reloaded. Within one evaluation it increases,
  with gaps; a window that changes its `PanelHost` may join an evaluation
  whose state is older, so clients compare for equality only. A panel follows
  its target's name, and `target_uid` says which object the state is about.
  RunAction (T15) names both, so an action chosen from one model or for one
  object never runs against another.
- **Negotiation.** `Welcome.features` lists "panels" with "model/1.N" (the
  newest minor of each model major the host produces) and "ui/1.N" (the
  template vocabulary). Clients announce nothing: opening a panel is the
  announcement, so a client that never opens one is never sent a panel
  message. `caps.model` is required; a major the host does not list is
  refused, a newer minor is accepted (the host substitutes, 9.2). The client
  checks `Welcome` before sending: no "panels", or no listed major, makes the
  panel unavailable with the reason, because an older server ignores
  unknown messages and the panel would wait forever. It is opened on a later
  Session that offers it.
- **First state at once.** A panel is fresh until the window has been sent a
  state that is not `LOADING`. While it is, its notifications flush the
  Session at once instead of at the next tick, so a cold tab costs the
  evaluation, not the evaluation plus up to 50 ms. Every flush runs the same
  code, and flushes already happen after any client message (acks, pongs),
  so an extra one cannot reorder anything; a test checks that a view's LIVE
  still follows its rows. The extra flushes are bounded by the fresh
  panel's own notifications. Views and object watches keep the tick: safe
  by the same argument, but a view's first notification is usually the first
  batch of a cold Store, so an early flush would split its first page into
  two states and two renders. Object watches are the candidate if the
  drawer's cold open matters.
- **Flow control.** `PanelState` is a data message. The Session keeps no
  model: it reads the panel's newest state when it may send and skips a
  revision the window has seen. A slow window costs an id, a revision and
  two flags per panel, and receives only the newest state once it acks. An
  ended panel is closed and reported (a control message) in every flush,
  out of credit too, so it frees its evaluation at once. The credit an ack
  frees goes round: over the six classes of data (views, object watches,
  topics, requests, object streams, panels), and in each class over its
  subscriptions (`session/rotation.go`). The turn passes only when a message
  went out, so neither the rhythm of flushes and acks nor a panel that
  changes before every ack keeps another subscription waiting for more than
  one round.
- **Provider.** The panel manager (T11) implements `realtime.Panels`
  (`Versions`, `Open(ctx, req, notify)` returning `Current`, `Update` and
  `Close`; none of them may wait) and is wired in `server.Bootstrap` as
  `deps.Panels = GatePanels(ctx, hub, manager, …)` (14.2.4). `Deps.Panels` is the `PanelGate`, the only way
  to the manager for the Session and for a client in process (the native
  one), which reads `Current` on its UI goroutine, closes a panel that ended
  and stops panics itself. The gate checks the renderer's model major and the
  bounds of the window's inputs and brings the request into the form
  `ShareKey` compares. It lets a request through when the plugin is installed
  and active, `(slot, id)` is a template it declares (a `listColumn` for the object
  of a row that was clicked; a
  dialog is `<id>#<dialog>`), the context is known and connected, and the
  request has the shape of its slot: object slots name an object of the
  template's `gvr` (`*` any kind), `listBanner` and `createForm` only the
  kind, global slots nothing but at most a `gvr`, a `command` optionally the
  object the user picked; kind and names are well formed; `params_json` comes
  only with a page or a dialog and is a JSON object of at most 64 KiB. It
  ends panels on a disconnect and re-checks them on kubeconfig loads,
  `plugins:loaded` and `plugin:error`. A plugin loaded anew that still has
  the template keeps its panels: the gate opens each again with the new
  `PanelRequest.PluginLoad`, on the consumer's goroutine, and then closes the
  old one, so the manager never has to notice a reload. Between two loads
  (`PluginInfo.Reloading`) it leaves the plugin's panels alone and refuses
  new ones `UNAVAILABLE`; one that ended stays ended. Tests and the
  contract server use
  `realtimetest.Panels`, a scripted provider that shares panels as the
  manager does.
- **Client.** `PanelHandle.setHost` and `PanelStore.setHost` send
  `UpdatePanelHost`; a reconnect opens the panel with the newest inputs. A
  state that is `LOADING` without a model leaves the store's model as it is, so
  a form is not thrown away with what was typed.
- **Forms** (T27, feature `panel_input`): `UpdatePanelInput` (client 21)
  `{panel_id, form, input_rev, values_json, more}`, described in 4.8.5. The
  answer's revision is `inputRev` in the form of the model and not a field of
  `PanelState`, because a panel may hold several forms; so field 6 of it and
  field 9 of `OpenPanel` are not used.
- **Tables** (T14): `PanelHost.tables`, by the table's key, has the window, the
  order, the search and the open rows (4.6.1). They come like the chosen tabs
  and with them, so a reconnect needs nothing of its own. The rows are in the
  model: a page of 100 is about 40 KiB, and a click on a row, which names a
  revision, needs no second kind of state.
- **Reserved.** Client 20 and server 16 were kept for messages of T14 that it does
  not need;
  server 17 `PanelActionResult`, only if an action's outcome must reach the window
  rather than RunAction's caller (T15, T19).
- **Trust.** The frontend store parses `model_json` with `JSON.parse` into
  plain data and checks it names its model version, slot and template; a
  model that does not parse is an error, not drawn. No field is markup or
  code.

### 3.12 Evaluator notes

Decisions task T7 took where sections 3 to 5 were open or ambiguous [code:
`internal/plugin/ui/eval*.go`]. The models of every conformance template
and spec example are goldens in `testdata/ui-conformance/models/`
(`<plugin>/<template>/<case>/inputs.yaml` and `model.json`; fixtures in
`testdata/ui-conformance/fixtures/`).

- **Purity.** `ui.Evaluate(ctx, template, bindings)` reads no clock
  (`Host.Now` is an input), does no I/O and keeps no state; the same inputs
  give the same model byte for byte. `ctx` only carries the time budget.
  Data sources, views, table windows, the selected tab and form values are
  inputs (`Bindings`); `EvaluateDialog` evaluates a dialog as its own panel.
- **Nodes.** The evaluator builds its own node structs, one per kind, with
  `t` and `k` first in JSON; every model is validated against
  `schemas/ui-model.v1.json` in the tests. The generated `model` types stay
  the renderers' contract.
- **Keys** are positions: `2.0` is the first block of the third; tabs
  `<k>/<tab id>.<i>`, columns `<k>.c<i>.<j>`, repeat items `<k>[<item
  key>].<i>`, actions `<parent>:<id>`, inputs `<form>:<id>`. A block's `key`
  replaces its own segment. Keys are unique among siblings: a second `a` is
  `a~2`, or `a~3` when there is an `a~2`. An item gives its key at most 128
  bytes.
- **States.** An element takes the worst state of its expressions: error,
  then unavailable, then pending. A pending optional attribute (tooltip,
  title, subtitle, sub, help, a progress label) is left out until it
  resolves; errors always show. An error reads `<file>:<line>:<col>:
  <message>` at the failing expression; a failed input (a let name, a data
  source, plugin output) is reported at the expression that reads it.
  Each failure is in `Result.Diagnostics` once per place and kind.
- **Missing fields.** "No such key" and "no such attribute" are null, so
  empty, as in the Projector. A `status` or `spec` that is not there has no fields, here and
  in a cell (`celenv.Field`), so that `status.?phase.orValue('Unknown')` is what it says; a field of something that is not a map is an
  error. null, `""`, `[]` and `{}` are empty; `0` and `false` are values.
- **when** that is false removes the element (a field row too); one that
  is pending or fails puts the element in that state. Guard folding is
  evaluation order: nothing inside a false `when` runs, so a guarded
  expression never fails in evaluate mode. A template `when` that is pending
  or fails is the panel's status.
- **let** names are evaluated in the order written, kept as CEL values; a
  failing name fails the expressions that read it (`let.x: …`). A table's
  `let` runs once per row.
- **Plugin output** binds when fresh or stale; values that read it are
  `stale` once `Host.Now - StaleSince` is 2 s. Pending output makes them
  pending, failed output an error, an unavailable plugin unavailable; values
  that do not read `plugins` are unaffected. Data results work the same
  (`DataResult.Since`), a source without a result is pending, a source
  whose `when` is false is null. A declared view without a summary is
  pending for the expressions that read it.
- **Words or CEL.** A tone (and a time or number format, an intent) given
  as CEL must give one of its words; null gives none; anything else is the
  element's error. A badge without a tone takes `toneOf(text)`.
- **Formatting.** Numbers are grouped by `host.locale` (default `en`):
  `integer` for ints, `decimal` (2 places) for doubles, `percent` (0
  places), `compact` (`humanize`); a unit follows a thin space. Text values
  and `${}` format numbers the same way. Durations and quantities use the
  helpers `formatDuration` and `formatQuantity`; a quantity with no suffix
  or `m` is CPU (`250m`, `1.5 cores`), `of` shares the unit (`1.5 / 4 GiB`).
  A time is a timestamp, an RFC 3339 string (an offset becomes UTC) or Unix
  seconds; anything else is an error. `copy: true` copies the text shown;
  a time copies its RFC 3339 form, a link its URL; collections, bars,
  icons, images, secrets and sparklines have no default copy.
- **Refs.** A ref is a map (4.1) or an object (`self`, a looked-up object):
  an object refers to itself, and the panel's object keeps the template's
  GVR. With discovery (`Bindings.Kinds`) an unserved kind is `served:
  false` with the tooltip of 4.3.10. A link of another scheme than http(s)
  is `safe: false`, drawn as text, and listed in the diagnostics.
- **Tables.** A rows table draws at most 200 rows, with `total` the
  source's length and a notice; rows carry typed sort keys (`sortBy` wins; a
  text sorts by its first 256 bytes),
  their resolved row actions and `onClick` (`TableRow.onClick` is new in the
  model schema). A paged table keeps at most 10,000 rows and draws the
  window of `Bindings.Tables[k]` (default 0 and 100, at most 200 rows) of those
  that its search leaves, in its order (`eval_paged.go`, 4.6.1). A view table carries its
  `ViewQuery` (context, gvr, namespaces defaulting to `host.namespaces`,
  `FIELD_LABEL` terms for equality selectors, `FIELD_OWNER_UID`,
  `filter.cel`, `fieldSelector`) and, for each column, how to draw it from
  the engine's cells (4.6.1, "What a view table's column carries"); view
  `names` and set-based selectors have no engine term yet
  and make the table unavailable (T12). Its `total` comes from
  `Bindings.Tables[k].Total`; a title or footer that reads `total` is left
  out until it is known. Its row and bulk actions and its `onRowClick` come
  without the `when`, `disabledWhen`, effect and confirmation that read the
  row or `total`: RunAction resolves those. Column defaults: id from the label, align by value type,
  width `auto`; `defaultSort` is the first column of a view table, and none for
  `rows`, which stand in the order of their list.
- **Containers.** Only the selected tab (`Bindings.Tabs[k]`, else the first
  visible) is evaluated; the others are `pending` without blocks. An
  `include` is a `group` node holding the fragment's blocks, with `params`
  from its arguments and the fragment's defaults. A fields, stats or actions
  block with nothing visible is absent.
- **Caps.** chips and labels 20 by default, list and timeline 50, repeat 50
  (at most 200), conditions and steps 200, tree 500 nodes (at most 2,000)
  and 32 levels. A timeline is sorted by time, newest first by default.
- **Where T7 stops.** `code.source` carries the ref; fetching it is T24. Host blocks carry their target (default the panel's object)
  and options; their data is T24's. Forms carry inputs with their values
  (given values, else `default` evaluated), `when`, `required`,
  `disabledWhen`, options, constraints with the defaults of 4.8.2, a
  resource picker's query and what is wrong with them (4.8.5); flows
  carry every step that is shown (4.9.1). Actions carry what the renderer performs (open,
  navigate, copy, external, refresh, dialog, openPanel) and never an
  effect; read-only mode disables a mutating action before `disabledWhen`;
  `delete` confirms with "Delete <name>?" by default.
- **Limits** (5.6): at most 5,000 nodes and 512 KiB of JSON. A running count
  of everything the model holds (texts, errors, sort keys, params, points,
  refs, queries, options) stops the evaluation in time; the finished model
  is measured once more by its fields, then serialised and trimmed from the
  end, so a field nobody counted cannot get past. `Result.JSON` is the model
  as the window receives it. Strings over 64 KiB (code and diff: 1 MiB) are
  cut with "…", error texts at 500 bytes. Names, namespaces, labels and
  GVRs are never cut, because a name cut short is another name: over 512
  bytes they are the element's error. Each cut adds a
  notice to the model once. The panel's cost budget is 2,000,000; past it,
  or past `ctx`'s deadline (the panel manager's, 20 ms at first), no expression runs
  and the result is `TooExpensive` with "This view is too expensive to
  draw", naming the plugin.
- **Speed.** A plain field path (`status.phase`, `let.p`) is read without
  CEL, as the Projector reads one. cel-go builds a cost tracker for every
  evaluation and applies each cost option to a fresh map, so `celenv`
  charges its helpers through one shared estimator instead of one option
  per overload. Measured (`BenchmarkEvaluateConformance`, `taskset -c 6-11`,
  `GOMAXPROCS=6`, load average 10 to 13 from other work, median of 5): the
  cert-manager tab 66 µs and 612 allocations, the Flux tab 50 µs, the node
  tab 16 µs, a status bar value 2 µs, the object already decoded; the
  model's JSON, which `Evaluate` now makes too, adds 20 to 25%, and measuring
  the model and metering the calls about 10%. A 200-row expression table of four
  columns with a per-row let takes 1.6 ms (8 µs a row for five CEL
  evaluations), more than the spike's 1.27 ms, which had no sort keys,
  tones or cost tracking. CEL evaluation and its allocations (GC is about a
  third) dominate.
- **Schema.** A block in state pending, error or unavailable carries only
  `t`, `k`, `state` and `error`: its content fields are required only
  otherwise (`$defs/Unresolved`).

Decisions task T8 took [code: `internal/plugin/ui/sources.go`,
`internal/celenv/meter.go`]:

- **Data sources.** `const` is bound as written. The evaluator never
  fetches: `ui.Sources(ctx, template, bindings)` evaluates each source's
  `when` and arguments (the object, `host`, `params`) into requests, and
  `ui.ResolveSources(ctx, requests, resolver, permissions)` reads lookups
  through a `Resolver` (one object by an object watch; a list by a View
  whose scope is the query and which requires no column, so no pass over a
  kind) and returns the results the evaluator reads as `Bindings.Data`. fn
  and metric results come from their own caches (6.1, 3.4.2).
- **What a lookup may read.** Kinds the manifest declares, checked again at
  run time (`ManifestPermissions`: `get` for a lookup, `list` and `watch`
  for a lookupAll), and only what the user may read: a Forbidden or
  Unauthorized read is "Not permitted: <verb> on <gvr>" in the values that
  read the source. A missing object is null, a lookup whose name is empty
  reads nothing and is null, failing arguments are the source's error.
  Results are stripped as the cache strips objects: no `managedFields`, no
  last-applied annotation, Secret `data` and `stringData` and ConfigMap
  `binaryData` blanked (keys kept).
- **Limits.** 32 lookups a panel (the 33rd is an error); a lookupAll's
  `max` is 500 at most and cuts what the resolver returns.
- **Caching and invalidation, for T11.** A request's `Key` (kind, context
  id, namespace, name, or the list query and `max`) is its identity: equal
  keys are one read and one watch for every panel, window and serve client.
  A change to a watched object or list is a new result for its key; the
  last result stays, with `Since`, while a key is read again (stale after
  2 s). `ReadsObject` marks requests whose key can change with the panel's
  object: ask `Sources` again when it changes. `Template.Deps()` says what
  else to watch: the plugin's output, the tick, the data sources, views and
  form input the template reads.
- **Budgets.** An expression over the cost limit of its place (cells 1,000,
  panel values 10,000, lists 100,000, paged rows 1,000,000) is its
  element's error, "too expensive: the expression costs more than N", and a
  diagnostic of kind `cost`. Past the panel's 2,000,000, or the panel
  manager's deadline, no expression runs: `Result.TooExpensive`, no model,
  "This view is too expensive to draw: … (plugin <name>)"; switching the
  template off after three is T11's.
- **Work: calls are charged before they run** [code: `internal/celenv/`
  `meter.go`, `work.go`]. cel-go's cost counts steps, after the fact: a call
  is mostly one step however much it handles, and a value that holds the
  same list twice at every level is terabytes when it is written out. So an
  evaluation has a second budget, its **work**: the data its calls handle,
  in units of about 1 ns. Before a call runs it is charged the bound its
  function declares in `celenv.works`, from the sizes of its arguments;
  over the budget it does not run, and the expression is "too expensive:
  `<function>` handles too much data". The rule for a new function: give it
  a bound there, or the environment does not build, and a bound that is too
  low, `free` included, fails tests that call every overload with hostile
  arguments and hold what it allocated, the CPU time it took and the list
  items it touched against the charge; a fuzz target does so for whole
  expressions. Whatever writes a value out, shared parts each time
  (conversion, `format`, `toJson`, a result a caller takes), measures it
  first and pays for the measuring. **Comparisons** (`==`, `!=`, `in`,
  `distinct`, `sets.*`) are not measured: klados compares by itself
  (`compare.go`), pays for each pair of parts before it looks at it and stops
  at the first difference, so `spec == {}` costs the same however large
  `spec` is. Maps go by sorted key, so a comparison costs the same each time.
  `substring`, `charAt` and `truncate` read a text only as far as they must.
  Bounds on single calls stay beside it:
  100,000 items for `lists.range`, 1 MiB for a built string, 10,000
  instructions and 4,096 bytes for a regular expression, an exponent of 100
  for a quantity, 200 levels for a built value.
- **The deadline** is looked at every 64 KiB of work, in the middle of a
  comparison too, and every eighth step of a loop. No single call may do more
  than the work limit, about 30 ms.
- **Loops take time in proportion to their length** (`@step`, `order.go`).
  cel-go's cost tracker keeps the values of every iteration and looks through
  them at each step, so a filter of 20,000 items took 0.6 s.
- **Quick programs** [code: `quick.go`]. The cost of a small expression
  without a loop is known before it runs, but for the length of its strings.
  A cell like that is planned without the cost tracker; a call that gets a
  string over 64 bytes hands over to the tracked program. Values, errors and
  limits are the same, and projecting the built-in kinds takes 6 to 14% fewer
  instructions than before the metering.
- **Numbers that are not finite** (a division by zero) are the element's
  error, at the one place where CEL numbers become plain ones. A model that
  still does not serialise is the panel's error.
- **Map order.** Go iterates a map in a random order, and so did every CEL
  comprehension over a map: `m.map(k, k)` gave its keys in a different
  order from one evaluation to the next, in templates and in Projector cells
  alike. `celenv.Env.Parse` wraps the range of every comprehension (every
  macro over a map expands to one: `map`, `filter`, `all`, `exists`,
  `exists_one`, the two-variable forms, `transformList`, `transformMap`,
  `transformMapEntry`, `countBy`, `groupBy`, `sumBy`) in `@ordered`, which
  iterates a map in the order of its keys sorted (strings by bytes, numbers
  by value); anything else passes through. It is planned as a plain node,
  not a function call, so the cost tracker charges it nothing and a
  comprehension over a list allocates nothing more: the Projector's pod
  benchmarks keep their allocations (123 and 228 per object). The other ways
  a map turns into ordered output already sort (string formatting,
  `toJson`, `toYaml`, label selectors); `selectorString` errors, include
  parameters and `let` failures are taken in key order.
- **Hostile templates** (`eval_hostile_test.go`, measured under load):
  repeat in repeat at 200 by 200 stops at 5,000 nodes in about 10 ms and 7
  MiB; 10 MB strings in 30 fields give a 485 KiB model in 1 ms; includes
  four deep, repeating, about 9 ms; 600 expressions near their limit stop at
  the panel budget in about 100 ms and 56 MiB, or at the deadline; endless
  tree children stop at `maxNodes`; a paged table of 50,000 rows keeps
  10,000 and evaluates the window.

---

## 4. The vocabulary

This section is normative. Sizes:

| Kind | Count | Members |
|---|---|---|
| Value types | 17 | text, badge, time, duration, number, quantity, bool, progress, meter, ref, link, chips, labels, icon, image, secret, sparkline |
| Blocks | 32 | display 9, containers 7, collections 6, host features 8, interactive 2 |
| Inputs | 15 | text, textarea, number, quantity, duration, datetime, select, multiSelect, toggle, resourcePicker, namespacePicker, keyValue, stringList, code, file |
| Actions | 12 | open, navigate, copy, external, download, refresh, dialog, openPanel, command, patch, apply, delete |
| Slots | 14 | 8 existing (one renamed) and 6 new (section 4.11) |

Versions: everything in this section is `ui/1.0` unless it is marked
**(1.1)**. Section 14 explains the two waves.

### 4.1 Conventions

- **Field types.**
  - `CEL<T>`: one expression whose result is a `T`.
  - `text`: prose with `${expr}` interpolation.
  - `ref`: a map `{gvr | group+kind | apiVersion+kind, namespace?, name, text?}`.
    The host resolves `group+kind` through discovery [spike: this works].
  - `action`: section 4.10.
  - `value`: any value type of 4.3.
- **Bare enum words.** A field that takes a tone, an intent, a format or
  another enumerated word accepts the bare word as a constant: `tone: warn`.
  Anything that is not one of the enum's words is compiled as CEL:
  `tone: "x > 0 ? 'error' : 'ok'"`. This removes the spike's
  double-quoting trap (`tone: "'neutral'"`).
- **A GVR or an expression** is taken by `navigate.gvr`: what is written like a GVR
  (`apps.v1.deployments`) is that kind, everything else an expression that gives
  one. It has to be a GVR when the action is drawn and when it runs
  (`realtime.ParseGVR`); what is not makes the action an error of the template and
  leads nowhere, and null disables it. Every other `gvr` is a constant, because the
  loader checks permissions for it.
- **Tones**: `neutral`, `ok`, `warn`, `error`, `info`. When no tone is
  given, the element is drawn in the default colour, which is different
  from `neutral` (muted) [spike]. `ok` is green, not the accent colour,
  because the accent colour is blue like `info` [spike].
- **Intents** (actions only): `default`, `primary`, `danger`.
- **Sizes** are words (`xs` to `xl`), never pixels. The host maps them.
- A value shorthand is allowed where a value is expected: a bare string is
  `{text: <that string as CEL>}`.
- **How a block is written.** A block is a map with exactly one type key,
  plus the shared keys `when`, `let`, `key` and `fallback`.
  - **Sibling form.** For `text`, `markdown`, `code`, `diff`, `picture`,
    `repeat`, `steps`, `conditions`, `tabs`, `columns` and `actions`, the
    type key holds the main field and the other fields sit next to it:
    `{text: "…", tone: info}`.
  - **Object form.** Every other block holds all its fields inside the type
    key: `{table: {rows: …, columns: …}}`. An empty object takes every
    default: `{events: {}}`.

  The spike used the same two shapes.

### 4.2 Fields and states every element shares

**On every value:**

| Field | Type | Default | Meaning |
|---|---|---|---|
| `when` | `CEL<bool>` | `true` | Hide the value, and its field row in `fields` |
| `tone` | tone | none (`toneOf(value)` on `badge`) | Semantic colour |
| `tooltip` | `CEL<string>` | none | Extra description, reachable by hover and keyboard focus |
| `empty` | text | `—` | Shown when the value is `null`, `""` or an empty list |
| `copy` | `bool` or `CEL<string>` | `true` inside `fields`, `false` elsewhere | A copy button; `true` copies the displayed text |
| `onClick` | action | none | Only `open`, `navigate`, `external`, `copy`, `dialog` or `openPanel`; makes the value a link. In a `listColumn` it is about the object of the row (4.17) |

**On every block:** `when`, `let` (scoped to the block), `key` (`CEL`, for
blocks inside `repeat`), and `fallback` (a block used by a renderer that
lacks this one; section 9.2).

**States.** The host sets them, and every renderer must draw them as shown:

| State | Cause | Value draws | Block draws | Accessibility |
|---|---|---|---|---|
| pending | A cell or data source has no result yet | A short shimmer bar | A skeleton of its own shape, after 150 ms (no flash for fast loads) | `aria-busy="true"`; accessible name "Loading" |
| error | An expression failed (cost, type, missing key) or a source failed | `!` in the error tone; tooltip with the first line of the error | A callout in the error tone: what failed, the plugin's name, and Retry when a data source failed | The error text is the accessible description |
| unavailable | Plugin degraded, disabled or unloaded; kind not on this cluster | `—` muted; tooltip says why | A muted line saying why | As text |
| empty | `null`, `""` or an empty list | The `empty` text, muted | The block's `empty` (text or `emptyState`) | As text |
| stale | Plugin output older than 2 s while a newer object is shown (3.10) | The value plus a small "updating" dot | n/a | Description "updating" |
| read-only | The target cluster is in read-only mode | n/a | A mutating action is disabled with "Read-only mode is on for <cluster>". This is checked before the template's own `disabledWhen` [spike]. A form whose submit mutates shows a callout at the top and disables its inputs | The reason is the disabled control's description |
| not allowed | The cluster does not let the user do it (RBAC), and has said so | n/a | A `patch` or `delete`, and a `dialog` whose form submits a patch of the object shown, is disabled with "The cluster does not let you change pods in namespace shop", after read-only and `disabledWhen`. Until the cluster has answered, and when it does not say, it stays on. What a `command` or an `apply` sends is not known beforehand, so these stay on. A template needs nothing for it | The reason is the disabled control's description |

**Accessibility, for every element:**

- Every interactive element is reachable with Tab, in source order, and
  has a visible focus ring.
- Every name comes from a `label` or the visible text.
- A tone is never the only signal. The text carries the meaning, and
  icons need a `label`.
- Tooltips are descriptions (`aria-describedby`) and appear on keyboard
  focus as well as on hover.

**Renderers.** "Web" names the Svelte component. "go-gui" names the widget
in `gui/` of go-gui v0.101.0 that the element maps to. Where an element
names no renderer, both draw it as text in the surrounding layout (`span`
on the web, `Text` in a `Row` or `Column` in go-gui).

#### 4.2.1 More than fits

`repeat`, `list`, `timeline`, a table of `rows`, `chips` and `labels` show their
`max` first (at most 200; a table 200) and offer the rest: "Show 200 more", with "of
800" when that is not all, in chips and labels as in blocks. The template does
nothing for it.

- **In the model** `more` says how many entries are missing, and `next` how many
  to ask for to see more: as many again as there are, 200 at least. Without `next`
  no more can be shown. A value with `next` has a `k`.
- **A window asks** by putting `next`, as text, under the key of the list into
  `PanelHost.tabs`, beside its chosen tabs. It gets an evaluation of its own over
  the inputs that it shares (14.2.4), so nobody else's panel grows. The entries
  come below those that are there, with their keys, so the reader keeps the place.
- **The keyboard.** On the web it stays on the button, which goes below the new
  entries. In the native client it goes to the first of them.
- **Bounds.** At most 2,000 entries of a list, 64 choices of a window, and the
  model's own limits (5.6), of which such a list leaves 1,000 elements and 64 KiB
  to the rest of the view. Where a bound stops it, the view says how many fit. More
  that is too expensive to draw leaves the list as the template shows it and says
  so; it never counts against the template.

### 4.3 Value types

Value types appear in `fields`, table cells, `stats`, chips, overview
fields, list columns, the status bar and the header. Where one goes, the
include of a fragment with a value goes **(1.1)** (3.9).

#### 4.3.1 `text`

Plain text. Non-strings are formatted: numbers by locale, lists joined with
", ", maps as compact JSON.

| Field | Type | Default |
|---|---|---|
| `text` | `CEL<any>` | required |
| `mono` | `bool` | `false`. For machine identifiers: images, IPs, hashes |
| `maxLines` | `int` | `1`: truncate with an ellipsis and show the full text in the tooltip. `0` wraps |

```yaml
- label: Image
  value: {text: "spec.containers[0].image", mono: true}
```

- **Accessibility:** a truncated text keeps the full text as its accessible name.
- **Web:** `<span>`. **go-gui:** `Text`.

#### 4.3.2 `badge`

A short status word.

| Field | Type | Default |
|---|---|---|
| `badge` | `CEL<string>` | required |
| `variant` | `pill`, `dot` | `pill`. `dot` draws the list's health dot followed by the text |
| `tone` | tone | `toneOf(badge)` (5.3), the one mapping that replaces the app's four heuristics |

```yaml
- value: {badge: status.phase}                      # tone from toneOf: Running → ok
- value: {badge: plugins.certManagerUi.state, tone: "{'Issuing': 'info'}[?plugins.certManagerUi.state].orValue(toneOf(plugins.certManagerUi.state))"}
```

- **Accessibility:** the text is the content; the colour is not announced.
- **Web:** `Badge`. **go-gui:** `Badge`.

#### 4.3.3 `time`

A point in time, past or future.

| Field | Type | Default |
|---|---|---|
| `time` | `CEL<timestamp or RFC 3339 string>` | required |
| `format` | `relative`, `absolute`, `date`, `both` | `relative` |

- **Relative:** a past time reads "3d" in tables and "3d ago" elsewhere; a
  future time reads "in 3d" [spike: the future is needed]. The tooltip
  holds the absolute time in the user's time zone.
- **Updates:** the renderer redraws relative times every second under a
  minute, every 30 s under an hour, and every 60 s beyond that.

```yaml
value: {time: status.notAfter}     # "in 29d"
```

- **Accessibility:** a `time` element with `datetime`; the accessible name
  uses full words ("in 29 days").
- **Web:** `formatAge`, extended to the future (task T21). **go-gui:** `Text`.

#### 4.3.4 `duration`

A span of time.

| Field | Type | Default |
|---|---|---|
| `duration` | `CEL<duration, int seconds or Go duration string>` | one of `duration`, `since`, `until` |
| `since` / `until` | `CEL<timestamp>` | live: the renderer counts from its clock |
| `precision` | 1 to 3 units | 2 (`2h30m`) |

```yaml
- value: {duration: spec.interval}                     # "10m"
- value: {since: "status.?startTimestamp.orValue(null)"}   # "4m12s", counting
```

- **Web, go-gui:** text, as for `time`.

#### 4.3.5 `number`

| Field | Type | Default |
|---|---|---|
| `number` | `CEL<int or double>` | required |
| `format` | `integer`, `decimal`, `percent` (0.42 → 42%), `compact` (1.2k) | `integer` for ints, `decimal` for doubles |
| `precision` | 0 to 6 | 0 for integer, 2 otherwise |
| `unit` | text | none; appended with a thin space |

Numbers align to the end in tables by default.

#### 4.3.6 `quantity`

A Kubernetes quantity.

| Field | Type | Default |
|---|---|---|
| `quantity` | `CEL<string or quantity>` | required |
| `unit` | `cpu`, `bytes`, `count`, `auto`, or an expression that gives one **(1.1)**: a table of all resources has another in each row | `auto`, from the suffix (`m` → cpu, `Ki`/`M`/… → bytes) |
| `base` | `binary`, `decimal`, or an expression **(1.1)** | `binary` for bytes |
| `of` | `CEL<string or quantity>` | none; draws "1.5 / 4 GiB" |

- **Format:** CPU below 1 core reads `250m`, above reads `1.5 cores`.
  Bytes read `1.5 GiB`. The tooltip shows the raw quantity. This replaces
  the local `parseQuantity` of `ResourceQuotaPanel.svelte` with one host
  implementation.

```yaml
value: {quantity: status.allocatable.memory}     # "62.7 GiB"
```

#### 4.3.7 `bool`

| Field | Type | Default |
|---|---|---|
| `bool` | `CEL<bool>` | required |
| `labels` | `[text, text]` | `[Yes, No]` |

- **Draws:** a check or cross icon plus the label. A `null` value draws
  `empty`.
- **go-gui:** `Text` with an icon.

#### 4.3.8 `progress`

Completion of a task, or the part of a time range that has passed.

| Field | Type | Default |
|---|---|---|
| `progress` | `CEL<double>`, 0 to 1 | one of `progress`, `value`+`max`, `timeRange` |
| `value`, `max` | `CEL<number>` | |
| `timeRange` | `{start: CEL<timestamp>, end: CEL<timestamp>}` | The renderer computes the fraction from its clock, so the bar stays current with no tick |
| `label` | text | none; drawn next to the bar |
| `indeterminate` | `CEL<bool>` | `false` |

```yaml
- label: Lifetime used
  value:
    timeRange: {start: status.notBefore, end: status.notAfter}
    tone: "timestamp(status.renewalTime) < host.now ? 'warn' : 'ok'"   # needs tick: 1m
```

This is the spike's three-line expression, reduced to one line.

- **Accessibility:** `role="progressbar"` with `aria-valuenow`, `-min`,
  `-max`; `aria-valuetext` is the label.
- **Web:** `Progress` (new; today's `progress` render type has no branch in
  `ViewCell`). **go-gui:** `ProgressBar`.

#### 4.3.9 `meter`

A level against a capacity, with thresholds and markers: quota used against
hard, NodePool usage against limits, HPA replicas.

| Field | Type | Default |
|---|---|---|
| `meter` | `{value: CEL, max: CEL, min?: CEL}`; numbers or quantities | required |
| `thresholds` | list of `{at: fraction, tone}` | `[{at: 0.7, tone: warn}, {at: 0.9, tone: error}]`; with `[]` the bar keeps its own `tone` |
| `markers` | list of `{at: CEL value, label: text}` | none; for requests, desired replicas |
| `label` | text | `"<value> / <max>"` formatted by `unit` |
| `unit` | as `quantity.unit` | `auto` |

```yaml
value:
  meter: {value: status.currentReplicas, min: spec.minReplicas, max: spec.maxReplicas}
  markers: [{at: status.desiredReplicas, label: desired}]
```

- **Accessibility:** `role="meter"`; markers listed in the description.
- **Web:** `Meter` (new). **go-gui:** `ProgressBar` plus marker ticks on a
  `DrawCanvas`.

#### 4.3.10 `ref`

A link to a Kubernetes object.

| Field | Type | Default |
|---|---|---|
| `ref` | `CEL<ref>` | required |
| `showKind` | `bool` | `false`; prefix with the kind |
| `health` **(1.1)** | `bool` | `false`; the dot of the object, below |

- **`health`** draws the dot that the list of the kind has before a name: healthy,
  progressing or unhealthy with the reason, and a ring for an object that does not exist.
  klados reads the object, with the rights of the user, and the template learns nothing
  of it: no expression can read the dot, so the manifest names no permission for it.
  Without a dot stay an object of a kind without a status, one that the user may not
  read, and one that is not read yet. An inventory of Flux, the resources of a Helm release
  or what a composite resource is made of need it: they name objects of any kind.
  - It is for the references that the host evaluates: not in a view table or a
    `listColumn`, whose cells are computed from their own object alone.
  - **What it costs.** At most 100 objects for a panel (`ui.MaxHealth`); the view says when there
    are more. Of 4 or more of one kind and namespace klados reads the list, once for all windows and
    panels, as if the user had it open; fewer are watched one by one. ConfigMaps, Secrets,
    roles and other kinds that never have a status are not read. [code: `ui/eval_health.go`, `panel/inputs.go`]
- **Click:** opens the drawer. Opening the detail page follows the app's
  convention.
- **Unknown kind:** a kind that is not on the cluster draws plain text with
  the tooltip "Kind X is not served by this cluster".
- **Scope:** the namespace of a kind that has none is dropped, here and in every
  other reference (`open`, `target`, a chip's `ref`, `navigate.namespaces`), so a
  template may always pass the one of its object. In a list or a view table, whose
  cells the engine computes, the window does it at the click, and finds the GVR of
  a reference that has only a kind.
- **Permissions:** none. A ref only links; the app shows the object with the
  user's own credentials, as for any object.

```yaml
value: {ref: "{'group': 'source.toolkit.fluxcd.io', 'kind': spec.sourceRef.kind, 'namespace': spec.sourceRef.?namespace.orValue(metadata.namespace), 'name': spec.sourceRef.name}", showKind: true}
```

- **Accessibility:** a link whose name is the text and whose description is
  the kind. The dot is an image before it, named "unhealthy: Failed".
- **Web:** `ResourceLink` (new leaf). **go-gui:** `Button` styled as a link.

#### 4.3.11 `link`

An external URL.

| Field | Type | Default |
|---|---|---|
| `link` | `CEL<string>` | required |
| `text` | text | the URL's host and path |

- **Schemes:** only `https:` and `http:`. Any other scheme (`javascript:`,
  `file:`, a custom scheme) draws as plain text. That is no failure: an address
  for git or of a registry is what many objects have.
- **Opening:** the desktop opens the URL in the system browser through the
  host. `klados serve` uses `window.open` with `noopener,noreferrer`.
  Nothing opens without a click.
- **Draws:** an external-link icon; the tooltip is the full URL.

#### 4.3.12 `chips`

A list of short items.

| Field | Type | Default |
|---|---|---|
| `chips` | `CEL<list>` | required |
| `item` | `{text: CEL, tone?, tooltip?, ref?, health?}` with `item` bound; `health` **(1.1)** is the dot of the object of `ref` (4.3.10) | `{text: item}` |
| `max` | int | 20; then a "+N more" button (4.2.1) |
| `variant` | `chip`, `square` | `chip`. `square` draws small coloured squares, the container-state marks of the pod list; it requires `item.tooltip` |

```yaml
value: {chips: spec.taints, item: {text: "item.key + ':' + item.effect", tone: "item.effect == 'NoExecute' ? 'error' : 'warn'"}}
```

- **Accessibility:** a list with list items; a square chip's accessible name
  is its tooltip.
- **Web:** `Chip`. **go-gui:** `Row` of `Badge`.

A chip does something, and looks like a button, when `item` has `onClick`, an action as that of a value (4.2),
with `item` bound: `onClick: {label: "Forward port ${string(item.containerPort)}", openPanel: portForward, port: item.containerPort}`.
Without the action (its `when` is false) it is a chip, and with a `ref` the link wins.

#### 4.3.13 `labels`

A label or annotation map.

| Field | Type | Default |
|---|---|---|
| `labels` | `CEL<map<string,string>>` | required |
| `max` | int | 20 |
| `filterLink` | bool | `true`: a click opens the list of this kind filtered by `key=value` |

- **Draws:** `key=value` chips (`KeyValueBadge`), each with copy.

#### 4.3.14 `icon`

| Field | Type | Default |
|---|---|---|
| `icon` | name from the host's icon set | required |
| `label` | text | required: the accessible name |

- **Icon set:** a curated set of about 120 lucide names, listed as an enum
  in the schema. An unknown name is a load error. go-gui draws the same
  SVGs (lucide is ISC licensed).

#### 4.3.15 `image`

| Field | Type | Default |
|---|---|---|
| `image` | path under `assets/` (PNG, WebP or SVG) | required |
| `alt` | text | required |
| `size` | `s`, `m`, `l` | `m` |

- **Sources:** no remote URLs. A remote image tells a third party that the
  user opened this object, and it can change after review.
- **SVG:** in an `<img>` a browser runs no script and loads nothing, and the server answers with
  `Content-Security-Policy: sandbox` for one that is opened by itself. go-gui has no bound on what
  a file costs it, so the native client draws what the SVG of a `picture` may have (4.4.9), and the
  `alt` when nothing is left.
- **Web:** `<img>` from `/plugins/<name>/assets/…` (same origin, behind
  the token). **go-gui:** `Image`, `Svg`.

#### 4.3.16 `secret`

A Secret value, masked until the user reveals it.

| Field | Type | Default |
|---|---|---|
| `secret` | `{key: CEL<string>, name?: CEL<string>, namespace?: CEL<string>}`; name and namespace default to the panel's object when it is a Secret | required |
| `decode` | `text`, `hex`, `auto` | `auto`: text if valid UTF-8, else a hex preview, as `SecretValue.svelte` |

- **Reveal and Copy** (T33, as built) go one way, `PluginService.RevealSecret`
  (an RPC of that name; `Backend.RevealSecret` in the native client). The request
  names the state of the panel on screen, as an action's does, and the Secret's
  namespace, name and key; the answer is the base64 as the cluster has it, read
  from the API server, because the Stores have only the keys
  (`REALTIME_REDESIGN.md` 5.3). It is refused when that state offered no such value
  (`ui.Result.Secrets`), when the manifest does not declare `get` on
  `core.v1.secrets`, whatever the loader let through, and when the panel's own
  Secret is another one of its name by now. It is a read, so read-only clusters
  have it. Copy asks for the value again, also when it is on screen.
- **Where the value is.** In that one answer, and then in the window that asked:
  in what is drawn, until the user hides it, looks at another tab, closes the
  panel or hides the browser's window, and until the Secret changes (`rev` in the
  model, for the panel's own Secret; of another Secret klados does not see that).
  There is no time limit. It is in no expression, model, message of the realtime
  session, log, error or name of a control, and other windows have nothing of it.
  What client-go says of an answer that it cannot read quotes it, so an error is
  klados' own words or the API server's. Once revealed it is text, which a screen
  reader reads. The clipboard is the system's, and klados keeps nothing of it.
- **Long values.** The first 64 KiB or 1,000 lines are drawn, with a note of how
  long it is; Copy has all of it. What is not text shows its first 32 bytes as hex,
  and is copied as base64.
- **Audit:** each request has a line at INFO, `secret value read` or `secret value
  refused`: for what (`reveal`, `copy`), client, plugin, template, cluster, and the
  Secret with its UID and the key, those only once it was read.
- **Permission:** `get` on `core.v1.secrets`. klados' own panel (`@klados`) has it
  by the user's click alone.
- **Not in the rows of a view table:** they are not in the panel's state. The cell
  stays masked, without buttons.
- **Accessibility:** buttons named "Reveal value of tls.crt" and "Copy
  value of tls.crt".

#### 4.3.17 `sparkline`

| Field | Type | Default |
|---|---|---|
| `sparkline` | `{metric: <data source name>}`, `{usage: cpu or memory}` (of the object, over the last hour) or `{series: CEL<list<number>>}` | required |
| `unit` | as `quantity.unit` | `auto` |

- **In view-table columns** only `usage` is allowed, which is the list's
  existing CPU and memory sparkline.
- **Accessibility:** `role="img"`; the accessible name summarises it
  ("CPU, last 120m, min 80m, max 240m").
- **Web:** `Sparkline` (uPlot). **go-gui:** `DrawCanvas`.

### 4.4 Display blocks (9)

#### 4.4.1 `text`

```yaml
- text: "Issuing: ${condition(self, 'Issuing').?message.orValue('a new certificate is being issued')}"
  tone: info
```

| Field | Type | Default |
|---|---|---|
| `text` | text | required |
| `tone` | tone | none |

- **Accessibility:** a paragraph.

#### 4.4.2 `markdown`

Rich text for descriptions, help, alert annotations and CRD field docs.

| Field | Type | Default |
|---|---|---|
| `markdown` | text, or `CEL<string>` with `expr: true` | required |
| `maxLength` | int | 32 KiB; longer input is cut with a notice |

- **Parsed on the host.** CommonMark plus GFM tables is turned into a
  rich-text model: paragraphs, headings (demoted to level 4 and below),
  lists, code, emphasis, strong, inline code, links and tables. Renderers
  draw that model, so two Markdown parsers can never disagree.
- **Restrictions:** raw HTML is escaped; links follow the `link` rules;
  images must come from `assets/`.
- **As built (T26)** [code: `ui/markdown.go`, goldmark]. Headings are level 4 to
  6; the renderers close them up below the heading that the text stands under. HTML,
  as blocks and in lines, is text. A link that is not http or https is text with its address
  after it, and one that is has its host after it unless its text says so. An image is
  `![what it shows](assets/logo.png)`; of any other there is what it is said to show and the
  address, and nothing is fetched. In the native window an image stands on a line of its own.
  Task lists, strikethrough, footnotes and bare addresses are not read.
- **What `${…}` puts in is Markdown, too:** a name with two `_` in it may come out slanted.
  Put such names in backticks.
- **Bounds:** 32 KiB (`maxLength`, at most 1 MiB); lists and quotes 12 deep; its parts count
  among the 5,000 of a model. goldmark takes seconds for some texts of 32 KiB that are made
  for it (3.6 s for a table of 2,000 columns) and cannot be stopped, so klados first counts what it
  would compare again and again (brackets, stars, markers of a line, cells). A text that is over it, or longer than about 330 KiB,
  is shown as it is written, and the view says so; ordinary texts are far below. 32 KiB of ordinary Markdown took 2 to 5 ms
  (12-thread machine under load), each time the panel is evaluated.
- **Web:** `RichText`. **go-gui:** `widgets/tmpl/text.go`. go-gui's own `Markdown` widget is not used,
  because it parses for itself and fetches mermaid diagrams remotely.

#### 4.4.3 `callout`

A banner, like the pod diagnosis banner.

| Field | Type | Default |
|---|---|---|
| `callout` | `{title: text, body: text or {markdown}, tone, icon?, actions?: [action]}` | required |
| `live` | `bool` | `false`; `true` announces it politely when it appears after the panel opened |

```yaml
- when: "conditionStatus(self, 'Ready') == 'False'"
  callout: {title: "Not ready", body: "${condition(self, 'Ready').message}", tone: error,
            actions: [{label: Events, navigate: {to: tab, tab: events}}]}
```

- **Accessibility:** `role="note"`, or `role="status"` when `live`.
- **go-gui:** `Column` with a tone border.

#### 4.4.4 `emptyState`

| Field | Type | Default |
|---|---|---|
| `emptyState` | `{icon?, title: text, body?: text, action?: action}` | required |

It is used on its own, and as the `empty` of tables, lists and trees.

#### 4.4.5 `fields`

Label and value pairs, like the overview panel.

| Field | Type | Default |
|---|---|---|
| `items` | list of `{label: text, value: value, when?, help?: text}`, at most 40 | required |
| `layout` | `grid`, `stack`, `inline` | `grid`: 1 to 3 columns by width, as the Overview tab. `inline` is a stat row |

```yaml
- fields:
    layout: inline
    items:
      - {label: Ready, value: {badge: "conditionStatus(self, 'Ready')"}}
      - {label: Revision, value: {text: "status.?lastAppliedRevision.orValue('')", mono: true}}
      - {label: Interval, value: {duration: spec.interval}}
```

- **Accessibility:** a description list (`dl`/`dt`/`dd`); `help` is the
  description of the label.
- **go-gui:** a `Row` or `Column` of `Text` pairs.

#### 4.4.6 `stats`

Stat tiles, like the deployment panel and the cluster overview.

| Field | Type | Default |
|---|---|---|
| `items` | list of `{label: text, value: value, sub?: text, tone?, sparkline?, onClick?}`, at most 8 | required |

```yaml
- stats:
    items:
      - {label: Ready, value: {number: "views.nodes.facets.ready[?'True'].orValue(0)"}, sub: "of ${views.nodes.count}"}
      - {label: Cordoned, value: {number: "views.nodes.facets.cordoned[?'true'].orValue(0)"}, tone: warn}
```

- **Accessibility:** a group; each tile's name is its label, value and sub
  ("Ready 2 of 4").
- **go-gui:** `Row` of `Column`.

#### 4.4.7 `code`

Read-only code or YAML.

| Field | Type | Default |
|---|---|---|
| `code` | `CEL<string or any>`; non-strings are serialised as YAML with stable key order | one of `code`, `source` |
| `source` | `{ref: CEL<ref>, path?: CEL<string>}`: another object, live, or the part of it at `path` (written as `dig` takes it) | |
| `title` | text | none; what the text is (a file name, a key), above it with the language, its size when it is long, and Copy |
| `language` | `yaml`, `json`, `toml`, `shell`, `ini`, `text`, `log`, `auto` | `yaml` for objects, else `text`. `auto` goes by the end of `title` (`.yaml`, `.sh`, …), then by how the text begins |
| `maxLines` | int | 30, then "Show all" |
| `wrap` | bool | `false` |

- **Limits:** at most 1 MiB; a longer text is truncated with a notice. A
  `source` needs `get` on that kind.
- **Long texts stay out of the model.** One of more than 16 KiB, and every one
  once those in the model take 128 KiB, is there with its first `maxLines` lines,
  or none, and `size`, `lines` and `sum`, which is another one for another text.
  Whoever shows all of it, or copies it, fetches it for the state on screen:
  `PluginService.PanelText` with the block's `k` and what RunAction takes of a
  panel. NotFound means that this state is gone; the next model has the text again.
  Of a block with no lines in the model the renderer keeps the height and fetches
  it when it comes into view. A panel keeps at most 4 MiB of such texts, for as
  long as its states are known (14.2.4), and says so when there are more.
- **Values the cache does not keep** (`binaryData` of a ConfigMap) are read by a
  `source` with a `path` when the block is on screen. In a collapsed `section`
  that is when the user opens it. Such a value is shown and copied as base64.
- **Web:** static lines, coloured by the editor's parsers (4.14). **go-gui:** a
  text; all of a long one in the editor of the YAML tab, read-only.

#### 4.4.8 `diff`

| Field | Type | Default |
|---|---|---|
| `diff` | `{left: CEL, right: CEL}`; objects are serialised as YAML | required |
| `leftLabel`, `rightLabel` | text | `Before`, `After` |
| `mode` | `split`, `unified` | `split`; renderers switch to unified when narrow |
| `language` | as `code` | `yaml` |

```yaml
- diff: {left: "fromJson(metadata.annotations['kubectl.kubernetes.io/last-applied-configuration'])", right: "{'spec': spec}"}
  leftLabel: Last applied
  rightLabel: Live
```

- **Web:** static lines, matched by `@codemirror/merge` (4.14). **go-gui:** the
  editor spike's diff.

#### 4.4.9 `picture` **(1.1)** (T46, as built)

A static drawing that the plugin computes, with regions that can be clicked.
This is the vocabulary's escape valve for custom visualisations (section 8.3):
heat maps, flame graphs, maps.

| Field | Type | Default |
|---|---|---|
| `picture` | `CEL<map>`: `{svg, alt, regions?: [{x, y, w, h, label, action}]}`, as a rule `data.<name>` of an `fn` source | required |
| `size` | `m`, `l`, `full` | `l` |
| `regions` | actions, each with an `id`; `item` is the region that was clicked | none |

```yaml
data:
  heat: {fn: heat}
blocks:
  - picture: data.heat
    size: full
    regions:
      - {id: pod, label: "Open ${item.label}", open: "ref('core.v1.pods', item.namespace, item.label)"}
```

- **What the function returns.** `svg` is the source of an SVG, `alt` says in words what it shows and
  is required. A region is a rectangle in the coordinates of the SVG's `viewBox`; `label` is its
  name, and `action` the `id` of one of the block's `regions`. Whatever else it holds is `item.<name>`
  there, as `item.namespace` above. So the result says where a click does something and to what, and
  never what: that is in the template, where the check of the permissions sees it. Kinds: those of a
  value's `onClick`, and a `command` that does not mutate. (In YAML quote the key: `'y': 10`.)
- **Nothing of the SVG is passed on** (`internal/plugin/ui/svg.go`). It is read into shapes and lines
  of text, and these are written anew as one `svg` with nothing in it but `path` (`M`, `L`, `C`, `Z`,
  absolute) and `text`, in pixels of the drawing. Reading that again gives the same text.

| | |
|---|---|
| Drawn | `svg`, `g`, `path`, `rect`, `circle`, `ellipse`, `line`, `polyline`, `polygon`, `text`, `tspan`; `transform`, `viewBox` |
| Looks | `fill`, `stroke`, their `-opacity` and `opacity`, `fill-rule`, `stroke-width`, `-linecap`, `-linejoin`, `-dasharray`, `-dashoffset`, `color`, `display`, `visibility`, `font-size`, `font-weight` (normal or bold), `font-style`, `font-family` (sans-serif or monospace), `text-anchor`, `dominant-baseline`; as attributes or in a `style` attribute |
| Colours | names, `#rgb` and longer, `rgb()`, `rgba()`, `currentColor` |
| Left out, and said below the view | any other element, `url()` (gradients, patterns, clips), `filter`, `mask`, markers, text that is turned or stretched, `rotate`, `textLength` |
| Left out silently | `defs`, `title`, `desc`, `metadata`, `id`, `class`, event handlers, `href` and every other attribute |
| Refused, with the reason in the block's place | no XML, no UTF-8, a DOCTYPE with declarations (one without is ignored), an entity that XML does not have, no size |

- **Different from SVG:** what has no colour of its own takes that of the text around the picture,
  which `currentColor` is too, so that a drawing is legible in both themes. Texts stand over all
  shapes. `opacity` of a group is that of each shape in it. A `tspan` without an `x` goes on with
  the line as it looks. The font is the renderer's: leave a tenth more room for words.
- **Size.** `width` and `height` (px, pt, mm, cm, in) are the drawing's own size, at most 4,096 pixels a
  side; without them it is the `viewBox`'s, brought between 100 and 4,096. `m` is drawn at most 240 pixels
  high, `l` 480, neither larger than its own size; `full` is as wide as its place and at most 2,000
  pixels high. A place narrower than two thirds of the drawing scrolls.
- **Limits.** 256 KiB as it comes and as it is written (a data function returns no more than that in
  all), 5,000 shapes and lines of text, 50,000 corners with curves as so many lines, 20,000 letters, 500 for a line,
  nested 32 deep, 16 parts of a dash pattern and 20,000 dashes, 500 regions. A shape is compared with itself
  before it is let through: go-gui cuts one at every height where its lines cross, so 2 KB of path could
  hold it up for seconds. All shapes together cover the drawing at most 64 times.
  What is over a limit is refused as a whole, but for regions, a line's end and dashes. Reading 250 KB takes 20 ms, and
  what is let through costs the native client at most 0.2 s, once for each width.
- **Filled alike.** go-gui fills a single outline right only when it does not cross itself, so
  klados writes one that does twice into its path. A test fills random shapes with go-gui and holds them to the
  rule of SVG (`TestPicture_ShapesAreFilledAsInABrowser`).
- **Accessibility:** an image named by `alt`, and a group "In the picture" of the regions, each a link or a
  button with its `label` and what it does, with one stop for Tab. The arrows go through them as
  one reads, from above and from the left, Home and End to the first and the last.
- **Web:** `frontend/src/lib/plugins/ui/picture/`: an `<img>` with a `data:` URL, never markup of the page.
  **go-gui:** `widgets/tmpl/picture.go`, `Svg`.

### 4.5 Containers (7)

#### 4.5.1 `section`

| Field | Type | Default |
|---|---|---|
| `title` | text | none |
| `description` | text | none |
| `collapsible` | bool | `false` |
| `collapsed` | `CEL<bool>` | `false`; the initial state only. The user's choice is kept per template and kind for the session |
| `actions` | list of action | none; drawn in the header |
| `blocks` | blocks | required |

- **Accessibility:** a region with a heading, whose level follows nesting.
  The collapse control is a button with `aria-expanded`.
- **go-gui:** `ExpandPanel` / `Column`.

#### 4.5.2 `group`

`{group: {blocks}}`. No visual. It exists to put one `when` or `let` on
several blocks.

#### 4.5.3 `tabs`

| Field | Type | Default |
|---|---|---|
| `tabs` | list of `{id, label: text, badge?: value, when?, blocks}`, at most 12 | required |

- **Nesting:** one level of tabs inside a slot that is itself a tab. Deeper
  nesting is a load error, because tab soup is unusable.
- **Selection** is kept per template and object for the session.
- **Accessibility:** `tablist`, `tab` and `tabpanel`; arrow keys move
  between tabs.
- **go-gui:** `TabControl`.

#### 4.5.4 `columns`

| Field | Type | Default |
|---|---|---|
| `columns` | 2 to 4 entries of `{width: 1..4, blocks}` | required |

- **Layout:** columns stack when the renderer's width is under 640 logical
  pixels. Reading order is source order.
- **go-gui:** `Row`.

#### 4.5.5 `grid`

| Field | Type | Default |
|---|---|---|
| `grid` | `{minWidth: s, m or l, blocks}`; usually cards, often inside `repeat` | required |

It auto-fills cards in rows. **go-gui:** `Row` with wrap.

#### 4.5.6 `card`

| Field | Type | Default |
|---|---|---|
| `title` | text | required |
| `subtitle` | text | none |
| `icon` | icon name | none |
| `badge` | value | none; drawn in the header |
| `onClick` | non-mutating action | none; makes the title a link (the card body is not one big link) |
| `collapsible` | bool | `false`; the user can fold the card to its header |
| `collapsed` | `CEL<bool>` | `false`; the initial state only. The user's choice is kept per object for the session, by the card's key: give the `repeat` around it a `key` |
| `actions` | list of action | none; drawn in the footer |
| `blocks` | blocks | none |

```yaml
- grid:
    minWidth: m
    blocks:
      - repeat: spec.rules
        as: rule
        blocks:
          - card:
              title: "${rule.?host.orValue('*')}"
              actions: [{label: Open, external: "'https://' + rule.host", when: has(rule.host)}]
              blocks:
                - table:
                    rows: rule.http.paths
                    columns:
                      - {label: Path, value: {text: row.path, mono: true}}
                      - {label: Backend, value: {ref: "{'gvr': 'core.v1.services', 'namespace': metadata.namespace, 'name': row.backend.service.name}"}}
```

- **Accessibility:** an `article` with a heading. In one that folds the title is a
  button with `aria-expanded`; when the title is a link, a button "Details of
  <title>" stands before it. The badge stays when it is folded, the actions go.
- **go-gui:** `Column` with a border.

#### 4.5.7 `repeat`

| Field | Type | Default |
|---|---|---|
| `repeat` | `CEL<list>` | required |
| `as` | identifier | `item`; `index` is bound too |
| `key` | `CEL` | `index`; give one when items reorder |
| `max` | int, at most 200 | 50; then "Show N more" (4.2.1) |
| `blocks` | blocks | required |
| `empty` | text or `emptyState` | none |

- **Nesting:** depth 2 at most. Every expanded node counts against the
  limits in 5.6.
- **Why it is in:** the spike avoided `each`, but the app's own pages need
  it: one card per container, per Ingress host, per TLS entry, per Gateway
  listener.

### 4.6 Collections (6)

#### 4.6.1 `table`

A table has exactly one source:

- **`view`**: a host realtime View. It is live, virtualised and unbounded.
  Its columns are cells.
- **`rows`**: a list expression, drawn as given: 200 rows, then more on demand
  (4.2.1). Each row's cells carry a typed sort key, so the renderer sorts
  small tables itself.
- **`rows` with `paged: true`**: at most 10,000 rows. The host keeps the
  evaluated list, sorts and searches all of it, and sends a page of 100. This is
  for Flux inventories and PolicyReport results; "A paged table as built" below.

| Field | Type | Default |
|---|---|---|
| `view` | the name of a declared view, or an inline view (below) | one source |
| `rows` | `CEL<list>`; `row` bound in columns | one source |
| `paged` | bool | `false` |
| `columns` | list of column, at most 16 | required |
| `title` | text; `total` bound | none |
| `footer` | text; `total` bound | none |
| `empty` | text or `emptyState` | "Nothing to show" |
| `defaultSort` | `{column: id, desc: bool}` | views: the first column. `rows`: none, the order of the list |
| `search` | bool | `true` for a view, and for a paged table of more than 20 rows |
| `select` | `none`, `single`, `multi` | `none` |
| `rowKey` | `CEL` | `metadata.uid` for views, else `index` |
| `max` | int, at most 200 | 200; how many `rows` are shown first (4.2.1) |
| `onRowClick` | non-mutating action, `row` bound | views: `open` the row object. Others: none |
| `rowActions` | list of action, `row` bound, at most 6 | none; two inline, the rest in a menu |
| `bulkActions` | list of `patch`, `apply` or `delete`, done to each selected row with `row` bound (4.10.8) | none; requires `select: multi` |
| `expand` | `{blocks}` with `row` bound | none; `rows` and paged sources only, evaluated when a row opens |

A column:

| Field | Type | Default |
|---|---|---|
| `id` | identifier | the label, slugged |
| `label` | text | required |
| `value` | value, `row` bound | required |
| `align` | `start`, `end`, `center` | `end` for number, quantity, duration and time; else `start` |
| `width` | `xs` … `xl`, `auto` | `auto` [spike: renderers guessed widths from text length] |
| `sortBy` | `CEL` | the value |
| `hidden` | bool | `false`; the user can show it |

A view:

| Field | Type | Default |
|---|---|---|
| `gvr` | GVR | required |
| `namespaces` | `CEL<list<string>>` | `host.namespaces` |
| `labelSelector` | `CEL<string or map>`: a map of labels, or a text in kubectl's syntax without `<` and `>` | none |
| `ownerUid` | `CEL<string>` | none |
| `names` | `CEL<list<string>>` | none |
| `fieldSelector` | only the selectors the engine allow-lists (`involvedObject.uid=…` for Events) | none |
| `filter` | `CEL<bool>` over the row, and `args` | none |
| `args` **(1.1)** | map of name → `CEL` over the panel's object, `host` and `params` | none |
| `facets` | map of name → `CEL` over the row | none; `views.<v>.facets.<name>` is a map of value → count (top 50), and `views.<v>.missing.<name>` how many rows it leaves out |
| `sums` | map of name → `CEL<number or quantity>` over the row, or `{of, by}` **(1.1)** | none; `views.<v>.sums.<name>`, and `views.<v>.missing.<name>` how many rows it leaves out. With `by`, a map of its values → the sum of `of` (the 50 largest) |

How a view maps onto the engine:

- `namespaces`, `labelSelector`, `ownerUid` and `names` may read the
  panel's object. The host evaluates them to constants and sends them as
  structured filter terms: `FilterTerm.FIELD_LABEL`, `FIELD_OWNER_UID` and
  `FIELD_NAME` already exist in `realtime.proto`. So no expression is
  compiled per object.
- `filter`, `facets` and `sums` read only the row. They are cells.
- **`args`** scope a filter by a value of the object:
  `filter: "spec.nodeName == args.node && status.phase != 'Failed'"` with
  `args: {node: metadata.name}`. They are allowed only as `<value of the row> == args.x`
  or `<value of the row> in args.x` (a list, of which the first 500 count), joined with
  `&&`: the row's side is a cell that all panels share, and the engine compares it with a
  constant (`FIELD_CELL`), as text. So no value of an object is ever part of an
  expression, and another node costs no backfill. [code: `ui/view_args.go`]
- `count`, `facets`, `sums` and `missing` are over the rows of the view: its
  scope and its `filter`. They follow every change, and cost a change the same
  whatever the number of rows, so a badge or a status bar can stand on them. One
  view with a facet does the work of a filtered view per value.
- **A facet's values** are texts: a text of at most 256 bytes as it is, numbers
  and booleans written out (`facets.ready[?'true'].orValue(0)`), and `''` for an
  empty text and for null. `?` and `orValue` are needed: a value that no row has
  is not in the map. **A list** counts under each of its items, as often as it has
  it (`self.results.map(r, r.result == 'fail', r.policy)` counts failures by policy);
  add `.distinct()` to count rows. An empty list is nothing to count, and not missing.
- **A sum** is an int, a double when one of the cells is one, or a quantity
  (`"1500m"`) when one of them is: give it to `number` or `quantity`. It is exact;
  a sum of doubles is rounded once, at the end. A null or empty cell adds nothing.
- **What is missing.** `missing.<name>` counts the rows that the map or the sum
  leaves out, whatever the reason: the cell is still being computed, failed or is
  unavailable, a facet's value is not among the 50 most frequent, is a time,
  a map or a longer text, a sum's is no number. Of a list it counts the items whose
  values are past the 50. A value that stands on them can say so:
  `sub: "${views.pods.missing.cpu > 0 ? 'without ' + plural(views.pods.missing.cpu, 'pod') : ''}"`.
  An expression that reads a facet or a sum of which no row is known yet is
  pending, like one that reads a view that has not loaded. While a view loads,
  its `state` is `syncing` and the numbers grow.
- **A view that may not be read** has no count: what reads it is unavailable, with the
  reason, and not 0. An expression that asks for `views.<name>.state` (`forbidden`,
  `unsupported`, `error`) decides itself what it says.
- **More than 10,000 distinct values** of a facet (a name, a UID) are not counted:
  the map is empty, and `missing` is every row.

```yaml
views:
  nodes:
    gvr: core.v1.nodes
    facets: {ready: "conditionStatus(self, 'Ready')", cordoned: "string(spec.?unschedulable.orValue(false))"}
blocks:
  - table:
      view: nodes
      title: "Nodes (${total})"
      select: multi
      columns:
        - {label: Name, value: {text: metadata.name}}
        - {label: Ready, value: {badge: "conditionStatus(self, 'Ready')"}}
        - {label: Taints, value: {number: "size(spec.?taints.orValue([]))"}}
      bulkActions:
        - {label: Cordon, patch: {body: "{'spec': {'unschedulable': true}}"}, confirm: "Cordon ${total} nodes?"}
```

**What a view table's column carries.** The engine computes a view table's
cells, so the model has no values for its rows; each column says how to draw
one. This is the contract of the two renderers (`$defs/ColumnCell`, one
definition per value type, so the generated types tell which options go with
which):

```json
{"id": "state", "label": "State", "align": "start", "width": "auto",
 "cell": {"t": "badge", "main": "badge",
          "parts": {"badge": "cel:status.phase", "tone": "cel:toneOf(status.phase)", "tooltip": "cel:status.message"},
          "options": {"variant": "pill", "empty": "—"}},
 "sort": "cel:size(status.phase)", "sortable": true}
```

- **`t`** is the value type.
- **`main`** names the part that is the value: its null is the empty text and
  its state the value's. A renderer that lacks the type gets `t: "text"` and
  draws that part. An icon, an image and a sparkline have none; as text they
  show the empty text.
- **`parts`** maps each computed field to the view column id of its cell,
  **`options`** holds the constant ones with the defaults of 4.3 filled in.
  Both go by the field names a template writes, a nested field with dots
  (`meter.value`, `timeRange.start`, `markers.0.at`), so there is one
  vocabulary and no mapping to learn. A field that takes a word or CEL
  (`tone`, `format`) is in one or the other.
- **`sort`** is the cell to sort by: `sortBy`, else a cell the loader makes
  (below), else the main part where that has an order (text, badge, time,
  number, bool, a fraction, a range's end, since, until, a link). Without it
  the column does not sort. It is the same for a renderer that lacks the type.
- **Cells made by the loader**, as if the template had written them, because
  a renderer must not need a table of words or a parser of quantities and
  durations: a badge's default tone, `toneOf(<badge>)`, and the number behind
  a value whose own cell may be text: `cores(<quantity>)`,
  `seconds(<duration>)`, and `ratio(<value>, <max>)` for a meter (its `min`
  taken off both) and for progress given as value and max. `250m` sorts
  before `1`, and a `rows` table has the same order. They count among the
  plugin's cells (14.2.3).
- **`view.columnIds`** is every id of the parts and sorts, once each; the
  query asks for exactly those.
- **States** are the cell's: a main part that is null or empty shows
  `options.empty`; an error, pending or unavailable cell is that state of
  the value; the part `when`, if false, draws nothing.
- **The renderer formats** a view table's numbers, quantities, durations and
  times, by `options` and the rules of 4.3. This is the one exception to
  formatting on the host: the engine keeps values, which sort and filter,
  not texts.
- **Not in a view table:** `item` of chips (map the list itself), text with
  `${}` inside a value, `onClick` on a value (use `onRowClick`). The loader
  warns.

Alternatives not taken: a value node with holes in it (its types would no
longer say what a drawn value has), and one id per column with the rest left
to the renderer (what the model did first: a renderer could not tell a badge
from a time).

**A paged table as built (T14).** Code: `internal/plugin/ui/eval_paged.go`, `rows.go`;
`collections/RowsTable.svelte` and `Pager.svelte`; `widgets/tmpl/table.go`.

- **What a user has.** A page of 100 rows, "Rows 101 to 200 of 3,412" with buttons for the
  first, previous, next and last, the headers to sort by and a line to search in. The rest is
  a table of rows: keys, open rows, actions, columns that go below in a drawer. Pages
  and no endless scrolling, because rows have different heights, and because a page is
  whole for find-in-page and a screen reader.
- **Sort and search** are over all rows, by the cells as they are drawn: `sortBy` or the
  value's own order, with the numbers in texts read as numbers; every word of the search
  in some cell, in any case. No pattern, at most 512 bytes and 16 words. Both renderers
  leave that to the host, which has one order for both.
- **A page keeps its rows.** When rows come or go before it, the window moves with those it
  has (by the median of how far they moved), so nothing shifts under the reader;
  `window.offset` of the model says where it is. The first page stays the first. It needs
  `rowKey`: without one a row is its place in the list. `PanelTable.again` asks for the same
  place anew.
- **What it costs.** The list is evaluated once per change of the inputs (cost at
  most 1,000,000). The first sort by a column, and the first search, go through the cells of every
  row, once per change: with five columns and 10,000 rows 20 to 28 ms and 104 to
  123 ms, and every later page, order or search 1 to 5 ms (of a data source of 100,000 rows,
  of which 10,000 are kept; a Ryzen 5 7600X with a load of 18). They keep 1 to 6 MiB.
- **Bounds.** Going through the rows for an order, and for a search, has a budget of its own: a
  cost of 4,000,000 (at most a quarter of a second) and 16 MiB. Where that ends, the rows
  from there on are left out of sorted and searched pages, and the view says so. It never
  counts against the template. It is done in turns of an evaluation's time (5.6), between
  which other plugins have theirs, and after a long one what changes on the cluster waits
  ten times as long; a user's click does not.
- **What windows share.** The list, the orders and the texts are of the inputs, for all
  windows. Windows that chose the same share the evaluation itself.
- **Selecting** is on the page: a bulk action (4.10.8) is for rows that the user sees.

- **Accessibility:** `role="grid"` with row and column headers. Arrow keys
  move between cells. Enter runs `onRowClick`; Space toggles selection.
  Sortable headers are buttons with `aria-sort`.
- **Web:** the realtime `ViewTable` for view sources; a small `Table` for rows,
  paged ones too.
- **go-gui:** the list of the native client for a view (NATIVE_PORT_PLAN.md
  7.7.1), whose arrows move by row; a table on `gui.VirtualList` for rows, whose arrows
  move by cell.

#### 4.6.2 `list`

A compact list of items, for narrow places: status popovers, cards, the
drawer. The item shape follows Raycast's list item [source].

| Field | Type | Default |
|---|---|---|
| `items` | `CEL<list>` or `view: <name>` | required |
| `item` | `{title: text, subtitle?: text, icon?, accessories?: [value], ref?: CEL<ref>, onClick?, actions?}`, with `item` bound | required |
| `max` | int | 50 |
| `empty` | text or `emptyState` | none |

- A list of a `view` is not drawn yet: the loader warns, and the block is
  unavailable. Use a view table.
- **Accessibility:** a list; arrow keys move; Enter activates.
- **go-gui:** `Listbox` / `Column`.

#### 4.6.3 `tree`

| Field | Type | Default |
|---|---|---|
| `roots` | `CEL<list>` | one of `roots`, `source` |
| `children` | `CEL<list>` with `item` bound | none |
| `source` | `{schema: CEL<map>, search?: CEL<string>}`: the fields of an OpenAPI schema (below) | instead of `roots`, `children` and `node` |
| `source` | `{ownership: {root: CEL<ref>, kinds: [GVR], depth?}}` or `{references: {root: CEL<ref>, follow: CEL<list<ref>>, owned?: [GVR], depth?}}` **(1.1)**: objects (below) | instead of `roots` and `children` |
| `showRoot` **(1.1)** | bool | `true`; `false` for `ownership` and `references` leaves the root out, and the tree begins with what is below it: on the page of the root itself |
| `node` | `{label: text, value?: value, accessories?: [value], icon?, ref?, tone?}`; up to 4 accessories **(1.1)** are more values after `value`, and empty ones are left out | required, but of objects |
| `expandDepth` | int | 1 |
| `maxNodes` | int, at most 2,000 | 500 |
| `empty` | text or `emptyState` | "Nothing to show" |

```yaml
- tree:
    source: {ownership: {root: self, kinds: [apps.v1.replicasets, core.v1.pods]}}
    node:
      label: "${item.metadata.name}"
      value: {badge: "item.kind == 'Pod' ? item.status.phase : ''"}
- tree:
    source: {references: {root: self, follow: "item.?spec.resourceRefs.orValue([]).map(r, refOf(r))"}}
```

- **A schema** (`crd-schema.yaml`). A node for each field: its name, its type with
  what it must be (`[]object, required`), and below them its default, what it may
  be and the first 600 bytes of its description. What is in a list or a map stands
  below its field at once. A `$ref` is named and not followed, so a schema that has
  itself in it has an end. With a `search` only the fields that have it in their
  name, or at the end of their path (`template.spec`), in the fields around them.
- **On demand.** Of a schema only what is open is in the model. A node with `more`
  has that many children that are not there: a window that opens it puts `open`
  under `<k of the block>[<k of the node>]` into `PanelHost.tabs`, beside its chosen
  tabs (4.2.1), and has 64 such choices. One evaluation looks at 20,000 fields and 32
  levels, and says when there is more: 10,000 fields take it 2 ms, a search in them 3 ms.

- **Objects (T44, as built).** klados walks from object to object, for a tree and for a graph
  (4.7.5) alike, as in the examples above.

  | Source | Below an object is | `depth` | Needs |
  |---|---|---|---|
  | `ownership` | what has it in `metadata.ownerReferences`, of the declared `kinds` in their order: Rollout → ReplicaSets → Pods | as many as there are kinds, at most 4 | `list` and `watch` on each kind |
  | `references` | what `follow` names, a list of refs that is evaluated for each object as `item`: Crossplane's `resource trace`. With `owned`, also what it owns of those kinds: an Argo CD Application down to the pods | 5 | `get` on what is followed; `list` and `watch` on `owned` |

  - **`node`** has the object as `item`, stripped as everywhere. Without a `node`, or a `ref`
    in it, a node is named by its kind and name, and opens its object.
  - **`root`** is `self`, or a ref of a constant kind that needs `get`. An empty one gives `empty`.
  - **Once.** Each object is in a tree once, below the first that leads to it; a graph has all lines.
    So objects that name each other have an end.
  - **What is missing is said.** An object that does not exist, may not be read, or is of a kind that the
    plugin did not declare or the cluster does not serve is a node with its kind, its name and
    the reason; `follow` is not asked about it. A kind that may not be listed, one that is not read
    yet and what did not fit stand below the view (`notices`).
  - **Live, and shared.** Lists are Views by `ownerUid`, objects are object watches: the same as those of
    `lookupAll` and `lookup`, so nothing is read twice, and what leaves the walk is let go. The
    evaluator asks for what it does not know yet (`Result.Reads`), and the panel gives it
    (`Bindings.Reads`); a change is one evaluation, however deep. [code: `ui/eval_walk.go`]
  - **Bounds** for one panel: 128 lists (one for each owner and kind), 64 objects read by their names,
    500 objects of a list, `maxNodes`.
- **Accessibility:** `tree` and `treeitem` with `aria-expanded`; arrow keys
  as in a file tree.
- **go-gui:** `Tree`.

#### 4.6.4 `conditions`

Kubernetes conditions with the right tone for each type.

| Field | Type | Default |
|---|---|---|
| `conditions` | `CEL<list>` | `status.?conditions.orValue([])` |
| `polarity` | map of type → `positive`, `negative`, `neutral` | the host's maps (`internal/realtime/projection/health.go`) plus `Ready`, `Synced`, `Healthy` positive and `Stalled`, `Drifted` negative |
| `show` | `all`, `problems` | `all` |
| `columns` | subset of `type, status, reason, message, lastTransitionTime, lastUpdateTime, observedGeneration` | the first five |

- **Tones:** a positive condition that is True is ok, False is error. A
  negative condition that is True is warn or error. Unknown is neutral.
  `lastTransitionTime` is drawn as a relative time; the app's own
  `ConditionsPanel` shows a raw timestamp.
- **Draws as** a `table`, with the same accessibility.

#### 4.6.5 `timeline`

Ordered history: Helm and Argo CD history, HelmRelease history, operation
results.

| Field | Type | Default |
|---|---|---|
| `items` | `CEL<list>` | required |
| `item` | `{time: CEL<timestamp>, title: text, body?: text, tone?, icon?, ref?}` | required |
| `order` | `desc`, `asc` | `desc` |
| `max` | int | 50 |

- **Accessibility:** an ordered list of entries, each with a `time` element.
- **go-gui:** `Column` with a drawn rail.

#### 4.6.6 `steps`

Progress through known steps: Argo Rollouts canary steps, Velero phases,
wizard progress.

| Field | Type | Default |
|---|---|---|
| `steps` | `CEL<list>` | required |
| `item` | `{label: text, detail?: text, state?: CEL}`; `state` is one of `done`, `current`, `pending`, `failed`, `skipped` | `label` from `item` |
| `current` | `CEL<int>` | none; sets the states when `item.state` is absent |
| `failed` | `CEL<bool>` | `false`; marks the current step failed |
| `orientation` | `horizontal`, `vertical` | `horizontal`; renderers switch when narrow |

```yaml
- steps: spec.strategy.canary.steps
  current: "status.?currentStepIndex.orValue(0)"
  failed: "status.?abort.orValue(false)"
  item: {label: "${has(item.setWeight) ? 'Weight ' + string(item.setWeight) + '%' : has(item.pause) ? 'Pause' : 'Analysis'}"}
```

- **Accessibility:** a list; the current step has `aria-current="step"`.

### 4.7 Host features (9)

These blocks embed something the app already has. The plugin passes
references; the host streams the data.

**Permission rule.** A host block scoped to the panel's own object (its
events, related objects, metadata or YAML) needs no permission. It shows
what the app already shows on that object's page. Any other target needs
the permission for the data shown.

#### 4.7.1 `events`

| Field | Type | Default |
|---|---|---|
| `for` | `CEL<ref>` | `self` |
| `kinds` **(1.1)** | list of GVRs | none; instead of `for`: the events of all objects of these kinds |
| `namespaces` **(1.1)** | `CEL<list<string>>`, with `kinds` | `host.namespaces`; `[]` is all |
| `ownedBy` **(1.1)** | `CEL<ref>`, with `kinds` | none; only of this object and of what it owns |
| `types` | `Normal`, `Warning` | both |
| `limit` | int | none (virtualised); with `compact`, 5; with `kinds` the newest 200, at most 500 |
| `compact` | bool | `false`; a short list for banners |

- **Source:** a View of `core.v1.events` with the allow-listed field
  selector `involvedObject.uid=…` [code].
- **Permission:** another object's events need `list` and `watch` on
  `core.v1.events`.
- **Of many objects.** `events: {kinds: [core.v1.pods, apps.v1.replicasets]}` draws the
  events of a cluster's objects, newest first, with what each is about, under a timeline in
  which the user chooses a time; `{ownedBy: self, kinds: […]}` those of the object and of what
  it owns, directly or through each other, up to 4 levels, as an ownership tree walks (what
  is gone already has no events here). The kinds are constants, and each needs `list` and
  `watch`: a plugin has to say of what it shows events, and the user agrees to that. The
  host makes the query (a View with `FIELD_CELL` terms on kind and API group of the object, and with `ownedBy` on its
  uid, too; at most 500 objects), so neither the template nor a renderer can widen it.
  Permissions name no namespaces; which of them the user may read the cluster decides.
  [code: `eventsOfMany` in `ui/eval_host.go`]
- **Web:** `LiveEventsPanel` (4.15). **go-gui:** the list table.

#### 4.7.2 `logs`

| Field | Type | Default |
|---|---|---|
| `logs` | `{pod: CEL<ref>}` or `{selector: {namespace: CEL, labels: CEL<map>}}` | required |
| `container` | `CEL<string>` | the first container; the user can switch |
| `follow`, `previous`, `timestamps` | bool | `true`, `false`, `false` |
| `tail` | int | 500 |

- **Permission:** `permissions.logs`, always. Logs are sensitive.
- **Features:** the host's log viewer, with search, wrap, download and
  pop-out to the bottom panel.
- **Accessibility:** `role="log"`. New lines are not announced; announcing
  every line is unusable.
- **Web:** `LogViewer`. **go-gui:** the log view spike.

#### 4.7.3 `chart`

| Field | Type | Default |
|---|---|---|
| `series` | list of `{label: text, query?: PromQL with values (3.4.2), usage?: cpu or memory, data?: CEL<list<{t, v}>>, unit?}`, at most 8 | required |
| `kind` | `line`, `area`, `stackedArea`, `bar` | `line` |
| `unit` | as `quantity.unit`, or `ratio` | `auto` |
| `range` | `15m`, `1h`, `6h`, `24h`, `7d` | `1h`; the user can change it when Prometheus is present |
| `markers` | list of `{value: CEL, label: text, tone?}` | none; request and limit lines |
| `min` | `zero`, `auto` | `zero` |
| `height` | `s`, `m`, `l` | `m` |

```yaml
- chart:
    kind: area
    series:
      - {label: CPU, usage: cpu}
      - {label: Requested, query: 'sum(kube_pod_container_resource_requests{resource="cpu",node="${metadata.name}"})', unit: cpu}
    markers:
      - {value: "quantity(status.allocatable.cpu)", label: allocatable, tone: warn}
```

- **Queries** are those of 3.4.2: the same places for values, bounds, states and
  permission (`permissions.metrics: true`; the summary says "Queries the cluster's Prometheus").
  They can read what stands around the chart, as `let` and the item of a `repeat`. `usage` needs
  nothing beyond what the app shows.
- **Several results** of a query are several lines, 20 at most, with the values of the labels
  in which they differ after the series' label: "Memory shop", "Memory kube-system".
- **The model has the points**, whatever they come from; the host asks, and neither renderer
  reads metrics for a panel. A series without points has a state and the reason, which stands
  below the chart: the others are drawn all the same. A marker whose value the object lacks is
  left out.
- **The range.** With Prometheus the user can choose another one than the template's. The charts of a
  panel to which the template gives the same `range` share the choice, the zoom and
  the cursor; the choice stands above the first of them. The model has `rangeKey` for it, and the
  window tells the host with its tabs (`PanelHost.tabs`): each window has its own. Until Prometheus has
  answered, a chart keeps the samples that it had, as series that are `pending` with points, and says
  beside its title that another range is being read.
- **Gaps** are where a sample is missing. Values are written as everywhere in klados, times by the user's
  clock. An axis from zero has room for the markers. A series keeps its colour when others go, and lines
  are told apart by dashes, too.
- **Accessibility:** an image with a summary (the last, least and greatest value of each series, the
  markers), "Table" for the samples, a switch for each series. Keys: arrows (10 samples with Ctrl), Home and
  End move the cursor and a screen reader says the values there, + and - zoom, Shift+arrows
  move what is shown, 0 and Escape show all. Dragging zooms, a double click shows all.
- **Web:** `frontend/src/lib/plugins/ui/chart/`, drawn as SVG and not with uPlot: it takes the
  colours of the theme, it is a real drawing in the tests, and it has the scales and words of
  `internal/ui/chart`, which the conformance suite compares. `MetricsChart` stays what the app's own Metrics
  tab uses. **go-gui:** `widgets/tmpl/chart.go` (NATIVE_PORT_PLAN.md 7.9.2).

#### 4.7.4 `terminal`

| Field | Type | Default |
|---|---|---|
| `terminal` | `{pod: CEL<ref>, container?: CEL<string>, command?: list}` | required |

- **Start:** only on a click on "Connect". Never automatic.
- **Read-only:** a read-only cluster refuses the shell on the server
  (`exec.open` and the app's exec service), and the block shows that
  message.
- **Permission:** `permissions.exec`.
- **Web:** `Terminal` (xterm). **go-gui:** the terminal spike.

#### 4.7.5 `graph` **(1.1)** (T42, T43, as built)

Things and the lines between them: Gateway → routes → Services, Argo CD managed
resources, a Crossplane composition.

| Field | Type | Default |
|---|---|---|
| `nodes` | `CEL<list>` | one of `nodes`, `source` |
| `node` | `{id: CEL, label: text, group?: text, badge?: value, tone?, ref?}`, with `item` bound | required with `nodes`, there with an `id` |
| `edges` | `CEL<list<{from, to, label?}>>`, by the ids; at most 1,000 | none |
| `source` | `ownership` or `references` of objects, as `tree.source` (4.6.3) | instead of `nodes` and `edges` |
| `layout` | `layered-lr`, `layered-tb` | `layered-lr` |
| `maxNodes` | int, at most 300 | 150 |
| `empty` | text or `emptyState` | "Nothing to show" |

```yaml
- graph:
    nodes: spec.stages
    node: {id: item.name, group: Stage, label: "${item.title}", badge: {badge: item.state}, tone: toneOf(item.state)}
    edges: "spec.links.map(l, {'from': l.from, 'to': l.to, 'label': l.?when.orValue('')})"
    layout: layered-tb
```

- **Layout on the host** (`internal/plugin/ui/graph`): the places of the boxes and the curves of the
  lines are in the model, so the renderers cannot disagree. All boxes are 184 by 48 pixels.
  Nodes stand in layers along the lines, in an order with few crossings; a line that closes
  a circle runs back, one to its own node is a loop. Parts that are not connected stand beside
  each other. Equal input gives an equal layout.
- **What does not fit is said** below the view: nodes past `maxNodes`, lines past 1,000,
  and lines to nodes that there are not. Of several nodes with one id the first is drawn.
- **Words of a line** stand on its curve where those before them left room, and are cut after 20
  letters; the list has them whole.
- **Cost.** 20 nodes with 24 lines are laid out in 40 µs. 300 nodes with 1,000 random lines, the most
  there can be, take 5 ms and 7 MB; their panel is evaluated in 12 ms, is a model of 340 KB, and
  a frame of it takes the native client 4.5 ms (p50, all nodes in sight on a 4K screen). Nothing makes
  it more: the places where lines pass a layer are at most 4,000, the longest lines beyond that go
  straight.
- **Drawing.** A box has the group and the badge above, the label below, and its tone as a bar at its
  left. A long name is cut before its last ten characters, which tell pods apart. A graph
  larger than its place scrolls. The lines of the node that has the keyboard are in the accent colour.
- **Accessibility:** a group "Graph" of links, or of images where there is nothing to open, named by group, label
  and badge, with one stop for Tab. The arrows along the lines follow the first of them, the others go
  through the nodes layer by layer, Home and End to the first and the last, and Enter opens the
  object. "As a list" shows the nodes as a list, each with its lines, until it is pressed again or the panel
  closes.
- **Web:** `frontend/src/lib/plugins/ui/graph/`, lines as SVG and boxes over them. **go-gui:**
  `widgets/tmpl/graph.go`, lines on a `DrawCanvas` and boxes over them.

#### 4.7.6 `related`

`{related: {for: self}}`. The host's related panel: owners, owned objects
and selected pods, grouped by kind. A kind that the cluster does not serve is
not mentioned. No fields beyond `for`. Only `self` is allowed.

#### 4.7.7 `metadata`

`{metadata: {for: self}}`. The host's metadata view: labels, annotations,
the owner chain, finalizers. Only `self` is allowed.

#### 4.7.8 `yaml`

| Field | Type | Default |
|---|---|---|
| `yaml` | `{for: CEL<ref>}` | `self` |
| `editable` | bool | `false` |

- **Editing** goes through the host's editor, with schema completion, its
  save flow and its conflict flow. It needs `update` on the kind. Read-only
  mode disables editing.
- **Another object** needs `get` on its kind.

#### 4.7.9 `overview`

`{overview: {}}`. What klados' own Overview tab has at its top: the chain of the
object's owners, the overview fields that the kind has from klados' descriptor, and
those of plugins, from their descriptors with klados' mark, their templates and
components. Only `self` is allowed.

- **The values** are those that the engine computed for the object
  (`Bindings.Overview`), so they are in the model: badges have the tone of their
  word, ages tick, and a field that names a node, a namespace, a service account,
  a volume or a class is a link. The renderer adds what is not klados' to know: the owners
  of the owner, and the `overviewField` templates in their places.

### 4.8 Inputs and forms

#### 4.8.1 `form`

| Field | Type | Default |
|---|---|---|
| `id` | identifier | required |
| `inputs` | list of input, at most 40 | required |
| `submit` | action (`patch`, `apply`, `command` or `saveSettings`) | required unless `live` |
| `submitLabel` | text | the label of `submit`, else "Apply" |
| `live` | bool | `false`. A live form has no submit; its values are bound as `input.<id>` for the other blocks of the panel. Use it for a "Warnings only" toggle or a version selector |
| `validate` | list of `{rule: CEL<bool>, message: text}` over several inputs; asked once every input is in order | none |
| `layout` | `stack`, `grid` | `stack` |

**How values flow:**

1. **In the renderer.** It checks the declarative constraints (`required`,
   `min`, `max`, `minLength`, `maxLength`, `format`; not `pattern`, see
   4.8.4) on every change, with no round trip.
2. **On the server.** On change, the renderer sends `UpdatePanelInput`:
   after 300 ms for typing, at once for selects and toggles. The host
   re-evaluates `when`, `options`, `disabledWhen` and `validate`, and
   returns field errors in the model. No plugin code runs. Over a network
   in `klados serve` this costs one round trip per pause in typing.
3. **On submit.** The host validates everything again (it does not trust
   the client) and runs the action. The action's `fieldErrors` map back to
   the inputs.
4. **Hidden and disabled inputs.** An input that becomes hidden is dropped from
   the submitted values. A disabled one counts as its `default`.

**Fields on every input:**

| Field | Type | Default |
|---|---|---|
| `id` | identifier | required |
| `label` | text | required |
| `help` | text | none |
| `placeholder` | text | none |
| `default` | `CEL`, evaluated once when the form opens | type's zero |
| `required` | `bool` or `CEL<bool>` | `false` |
| `when` | `CEL<bool>` | `true` |
| `disabledWhen`, `disabledReason` | `CEL<bool>`, text | none |
| `validate` | list of `{rule: CEL<bool>, message: text}` reading `input` and `self` | none |
| `sensitive` | bool | `false`; masked, never logged, never sent back and shown nowhere (4.8.5). Its `default` is not used |

**Accessibility, for every input:** a visible label tied to the control,
`help` as its description, and `aria-invalid` plus the error text when
invalid. Errors are announced when they appear after submit, not while the
user types.

#### 4.8.2 Input types (15)

| Type | Extra fields (defaults) | Value | Web | go-gui |
|---|---|---|---|---|
| `text` | `minLength`, `maxLength` (1,024), `pattern` (RE2), `format`: `dns1123Label`, `dns1123Subdomain`, `labelKey`, `labelValue`, `email`, `url` (the Kubernetes CEL format names [source]) | string | `Input` | `Input` |
| `textarea` | `maxLength` (65,536), `rows` (4) | string | `Textarea` | `Input` multiline |
| `number` | `min`, `max`, `step` (1), `integer` (`true`) | int or double | `NumberInput` | `InputNumeric` |
| `quantity` | `unit`: `cpu`, `bytes`, `any`; `min`, `max` as quantities | string, `"512Mi"` | number plus a unit select | `InputNumeric` + `Select` |
| `duration` | `min`, `max` | string, `"10m"` | `Input` with a parser | `Input` |
| `datetime` | `min`, `max` (`CEL<timestamp>`), `dateOnly` (`false`) | RFC 3339 string | date and time inputs | `DatePicker` |
| `select` | `options`: a list or `CEL<list<string or {value, label, description}>>`, at most 1,000; `style`: `dropdown`, `radio`, `segmented`; `allowCustom` (`false`) | string | `Combobox`, `RadioGroup` | `Select`, `Combobox`, `Radio` |
| `multiSelect` | as `select`, plus `minItems`, `maxItems`; `style`: `dropdown`, `checkboxes` | list | `Combobox` multi, checkboxes | `Listbox` |
| `toggle` | `style`: `switch`, `checkbox` | bool | `Switch`, `Checkbox` | `Switch`, `Toggle` |
| `resourcePicker` | `gvr`, `namespaces`, `labelSelector`, `multi` (`false`); backed by a host View with search; needs `list` and `watch` | ref or list of refs | `ViewTable` in a popover | `VirtualList` in a popover |
| `namespacePicker` | `multi` (`false`) | string or list | the namespace `Combobox` | `Combobox` |
| `keyValue` | `keyFormat`: `labelKey`, `any`; `valueFormat`; `maxEntries` (64) | map | `KeyValuePairEditor` | rows of `Input` |
| `stringList` | `itemFormat`, `maxItems` (64) | list | rows of `Input` | rows of `Input` |
| `code` | `language`: `yaml`, `json`, `text`; `schema`: a GVR (its OpenAPI schema drives completion and validation) or an inline JSON Schema; `maxLength` (1 MiB) | string | `YAMLEditor` | editor spike |
| `file` | `accept` (extensions), `maxSize` (1 MiB), `as`: `text`, `base64` | string | file input | native dialog |

Notes:

- A select's `options` may read `input`, which gives dependent selects
  (cluster issuer → its solvers).
- `resourcePicker` lists only kinds the plugin declared.

#### 4.8.3 Example

```yaml
slot: createForm
id: velero-backup
gvr: velero.io.v1.backups
blocks:
  - form:
      id: backup
      inputs:
        - {id: name, label: Name, type: text, format: dns1123Subdomain, required: true,
           default: "'manual-' + string(host.now).substring(0, 10)"}
        - {id: scope, label: What to back up, type: select, style: radio,
           options: [{value: all, label: Whole cluster}, {value: ns, label: Some namespaces}]}
        - {id: namespaces, label: Namespaces, type: namespacePicker, multi: true, when: "input.scope == 'ns'", required: true}
        - {id: ttl, label: Keep for, type: duration, default: "'720h'"}
        - {id: snapshots, label: Snapshot volumes, type: toggle, default: "true"}
      submit:
        label: Create backup
        apply:
          object: >-
            {'apiVersion': 'velero.io/v1', 'kind': 'Backup',
             'metadata': {'name': input.name, 'namespace': 'velero'},
             'spec': {'includedNamespaces': input.scope == 'ns' ? input.namespaces : ['*'],
                      'ttl': input.ttl, 'snapshotVolumes': input.snapshots}}
```

#### 4.8.4 Renderer notes (web inputs, T28)

Code: `frontend/src/lib/plugins/ui/inputs/`. `Form.svelte` draws a `form`
block; `FormState` (`form.svelte.ts`) and `Fields.svelte` are what a dialog or
a flow (T29) builds on. What 4.8.1 and 4.8.2 left open is decided here, for
every renderer unless it says web.

**The values are the user's.** A new model changes what a field looks like and
what is wrong with it, never what is in it, nor the caret, the focus or an
open menu.

1. **First value.** A field takes its value from the first model that resolves
   it and never again. A field that the host disables shows the value of the
   model instead, its default, because that is what counts; the user's is back
   when it is enabled again. On a read-only cluster what was typed stays in view. An untouched value goes back to the host exactly as it
   came (`"1e3"` stays `"1e3"`). If the object changes underneath, the form
   still shows, and submits, what the user saw.
2. **Hidden.** A field that `when` hides leaves the submitted values. Its text
   is kept while the form is open and is there again when the field returns.
   If it had the focus, the focus moves to the wrapper of the next field, which
   takes no keystrokes; Tab goes on from there.
3. **A choice that disappeared** stays chosen, is marked "no longer
   available", and is an error at once that stops the submit, unless
   `allowCustom` is set. The form never chooses another value. If the option
   comes back, the error goes. A namespace that is not in the list is only
   marked: the list may be incomplete.
4. **Pending options.** The field keeps its last options and an open menu, is
   busy, and takes no change. Nothing is judged against options that are
   loading. A field that was never resolved draws a skeleton and stops the
   submit.
5. **In a state of its own** (4.2), or when a renderer fails at it, the form keeps
   what was typed, and has it again with the next model. A failed one offers to
   copy it, as text and without what is `sensitive`. If it fails again with that
   in it, the user says when it goes.
6. **Closed.** All values are dropped. Leaving nothing behind is what a
   `sensitive` input needs; it holds for all.

**Telling the host.** One function, `FormHost.send({form, rev, values})`,
which `panelForms(store)` (`panel-host.ts`) maps to `UpdatePanelInput`. It is
called 300 ms after the last
keystroke and at once for a choice, a toggle or a row; one call carries all
values.

- `rev` counts up from the model's `inputRev`. A model with a lower `inputRev`
  than the last update answers older values: the renderer takes only
  `readOnly` from it. **So the host must answer every update with a model that
  carries its `inputRev`, also when nothing else changed.**
- `values` holds every input the form has shown, hidden ones too: the host
  decides which count, so it must treat a hidden input as null for the other
  expressions. (Leaving them out would make `when: "input.a == ''"` on `a`
  itself flip for ever.) The submit carries only the fields shown.
- An empty number, quantity, duration, datetime, file or single object has no
  value and is `null`, and so is text that does not read as its type; empty
  text and an empty single choice are `""`, then `[]`, `{}` and `false`. The
  host must not put the `default` in place of a `null`.
- After the panel was opened again (a reconnect), the host calls `resend`,
  registered through `FormHost.onreopen`. `FormHost.closed` tells that the form is
  not drawn any more.
- `send` may throw when the values are too large for a message. The form goes
  on with the renderer's checks, and the submit checks everything.

**Checks.** The renderer reports only what the host would refuse too, and only
its own findings stop a submit; the host's last errors do not, because the
submit asks it again.

- `pattern` is checked by the host alone. It is RE2, which cannot blow up; the
  browser's engine backtracks, and a pattern from an untrusted plugin could
  freeze the window.
- Lengths count code points. A length limit never cuts what is typed.
- An error shows once the user has left the field they changed, and on all
  fields after a submit was tried; then it follows every keystroke. An error of
  the host shows only on the value it judged and goes with the next change.
- After a refused submit the focus goes to the first wrong control and one
  alert names all of them.

**Types.**

- `quantity`: a unit typed with the number wins and moves to the unit control
  when the focus leaves. `cpu` and `bytes` refuse negative values, `cpu`
  anything finer than `1m`, `bytes` the suffixes `m`, `u` and `n` (`512m` is
  half a byte, never what was meant). Bounds compare exactly.
- `duration`: Go's syntax. `1d` is refused with "Write 24h".
- `datetime`: entered in the user's time zone, which is shown, and sent in UTC.
  A `dateOnly` date is midnight UTC, so that `timestamp()` reads both. A local
  time that the clock skips is an error.
- `number`: text, not the browser's number control, which hides what it cannot
  read and changes with the mouse wheel. Whole numbers past 2^53 are refused.
- `select`: `radio`, `segmented` and `checkboxes` become a searchable menu
  above 20 options or with `allowCustom`.
- `namespacePicker`: a user who may not list namespaces types the name.
- `keyValue`, `stringList`: an empty row is nothing. Enter goes to the next
  control or a new row; pasted lines become rows. Ctrl+Enter submits from
  anywhere.
- `code`: Tab indents; Escape, then Tab leaves the editor.
- `file`: `maxSize` counts the file's bytes, not its base64. A file that is
  refused leaves the one chosen before.
- An unknown type draws a placeholder with its label; its value goes back
  unchanged.

**Sensitive.** Text is masked, with a button that shows it for at most 60 s. A
choice, a toggle, a date and a file have nothing to mask. No error quotes the
value and no control has a `name`. The value is in `send` and in the submit,
as `validate` needs it: **the host must not log it, echo it or keep it after
the panel closes.**

**Disabled** controls stay in the tab order (`aria-disabled`), so that their
reason can be read. A read-only form shows its reason once, above the fields,
and as each control's description. The native client lets the user fill such a form in,
and only the submit is off: it is read-only unless it is told otherwise, and nobody
could try a form there. So `disabledReason` of an input that the template disables is
the template's, on a read-only cluster too.

**Colours.** `destructive` as text, and white on `accent` and `destructive`,
are below 4.5:1 in the app's theme. Inputs mix them darker or lighter; the
tokens themselves are the owner's call (4.13, 4).

#### 4.8.5 Host evaluation (T27, as built)

Code: `internal/plugin/ui/eval_forms.go` (which values count, the rules) and
`eval_inputs.go` (the types and their checks), `gatedPanel.SetInput`
(`internal/server/panels.go`), `handle.SetInput` (`panel/manager.go`),
`PanelHandle.setInput` (`client.ts`), `panelForms` and `FormBlock.svelte`
(`inputs/`). End to end over a Session and in process: `TestFormEndToEnd`; the
web's half: `panel-host.svelte.test.ts`. Models: the `scaler` set (14.5).

**The way of a value.**

- An update holds what changed since the last one, by input id. The window
  counts updates per form; the form of the model that answers one has its count
  as `inputRev`, 0 before any. Every update is answered so, also when nothing
  else changed, unless a later one overtakes it. While there is nothing to
  evaluate over (no object yet, a switched-off template) there is no answer; it
  comes with the next model.
- The gate reads each value by the declared type (below), completes the update
  with what it has, and gives the manager the whole form. It keeps that for as
  long as the panel is open: a plugin that is loaded anew gets it again, as far as
  its new form has the input with that type.
- **Large values travel in parts** on the same Session (`more`), and only when they
  changed: a file goes up once, not with every keystroke beside it. A bound under
  the message size (1 MiB) would refuse a file that the vocabulary allows (1 MiB,
  1.4 as base64), or leave `when` and `validate` without it. An upload beside the
  socket would need its own order against the keystrokes, its own authorisation
  and an end of its own for a secret file, and a client in process has none. All
  forms of a panel hold at most 8 MiB, which is what a submit takes, and those of
  all panels 64 MiB; the panel that asks for more ends. The web stops at 7 MiB
  before it sends, and the form goes on without answers.
- The model gives the values back, for a form that is drawn anew, but no
  sensitive one, none over 64 KiB, and none once half of the model is full: what
  was typed never costs the form its fields. A `default` that does not fit is an
  error of its field, not an empty field that would be submitted.
- When the window closes the form (an update without values), the gate forgets
  what the model does not give back.

**Which values count.** The same for a keystroke and for the submit, a function
of the values alone:

1. Each value is read by its input's type. Text stays text, a whole number is an
   int only where `integer` is, a list and a map hold only text (at most 10,000
   entries), a picked object has the declared `gvr` and nothing but a name and a
   namespace. A value of another type, or of no input, is as if it had not been
   sent.
2. An input with no value has its `default`; `null` is a value. Nothing at all is
   `""`, `[]`, `{}`, `false`, or null for the types that have no empty value.
3. `when` and `disabledWhen` are asked after those of the inputs they read. An input
   that is hidden is null for everything else, a disabled one has its default. In
   a circle the input written first sees what was sent, so nothing flips.

**Checks**, the first that fails: `required`; the type's own constraints, `pattern`
and `format`; the rules of `validate` in order. Then, if every input is in order,
the form's own `validate`, whose messages are the form's `errors`.

- A renderer in this process asks the same code while the user types
  (`ui.CheckInput`), but for `pattern` and the rules.
- `pattern` is not anchored, as `matches()` is not: write `^…$`.
- Rules are not asked of a value that is null. They are asked of empty text and
  empty lists: write `input.a == '' || …` for an optional one.
- A rule that fails to run is a no, with the reason. One that reads something still
  loading says nothing while the user types, and stops the submit.
- A disabled input is not checked. A field in state pending or error stops the
  submit.
- YAML or JSON in a `code` input is not parsed, and its `schema` only helps the
  editor. A picked object is not looked up.
- All of it is paid for from the panel's budget; a rule may cost 1,000,000, so that
  it can look through a file. A form that is too expensive for what one window typed
  says so there, and does not switch the template off for the others (5.6).
- Two forms of one id in a panel (a form in a `repeat`, a fragment included twice)
  are refused: the second is an error.

**The submit.** `ui.ResolveAction`, with the submitted values as `Bindings.Input`,
gives `ResolvedAction.Form`: `Fields` and `Errors`, which RunAction must answer
with instead of running anything unless `Form.OK()`, and `Values`, those that count,
for `saveSettings` and a command's arguments. RunAction refuses it as `input`, with
`field_errors` by input id and the form's own errors as its message, and checks it
again when the user confirms. It is checked over the newest inputs, so a value that
was wrong when the form was drawn may be right by now, and the other way round. It is the evaluation that made the
`Effect`, so nothing can be sent that was not checked. A value of another type is an
error there, and so is a field that the user was not shown. `Form` is nil for
every other action.

**Sensitive inputs.** The value is in the memory of the gate and the manager while
the form is open, and nowhere else.

- The model does not have it, nor do the states that are remembered for actions.
- What a template shows cannot either: every expression reads `•••` in its place,
  but for `when`, `disabledWhen`, `required` and the `rule` of a `validate`, which
  give a yes or a no, and the `patch`, `apply` and `args` that are sent.
- klados shows nothing of what is sent. It finds where the value went by evaluating
  the body once more over `•••`: what differs is hidden in the preview, the undo's
  included, and in the `result` that `onSuccess` reads, and is `*` in the log's
  paths. Then a policy's own text is not shown either. The name or namespace of an
  object to apply may not come from a sensitive input: names are shown everywhere.
- An error of an expression that reads one does not quote it. Refusals of the
  Session and the gate name no value, and no log line has one.

**Live forms.** Their values, defaults included, are bound before the rest of the
panel is evaluated. Where `let` reads them and they read `let`, a form sees what
`let` makes of the values as they were sent.

**What happens meanwhile.** Typing needs no cluster: during an outage the panel is
`STALE` and still answers. When the object changes, the options and checks follow
and the values stay; when it is gone the last model stays, with the error; another
object of the name gets what was typed too, and RunAction refuses a click that was
meant for the first. When the cluster turns read-only the form is, with
everything in it. Two things take the form off the screen until there is a model
again: a refusal (403), and a plugin that is loaded anew while the object is gone.
Then it comes back with what the model gives back.

**Cost** (`BenchmarkTyping`: a pod tab as in 14.2.4 and a form of ten inputs with
three rules, `GOMAXPROCS=3`, load average 13 to 22): a keystroke costs 0.16 to 0.18
ms of CPU, 0.48 with one window alone; the answer is there after 0.4 ms, and after
17 ms when 100 windows send one at the same moment. 100 people who never stop
typing send 330 a second, so 5% of a core. An object's change costs 100 windows
with a form 19 ms of CPU and 14 ms p50, 10 of them 3.2 and 2.3.

### 4.9 Dialogs and flows

`dialogs` in a template defines named dialogs that actions open.

| Field | Type | Default |
|---|---|---|
| `title` | text | required |
| `size` | `s`, `m`, `l` | `m` |
| `blocks` | blocks | none |
| `form` | a form (4.8.1) of `inputs`, `layout` and `validate` | none |
| `steps` | list of `{id, title: text, inputs, blocks?, when?, validate?}`, at most 8 | none; a multi-step flow |
| `submit` | action | required with `form` or `steps` |
| `submitLabel`, `cancelLabel` | text | the label of `submit`, else "Apply"; "Cancel", or "Close" without a `submit` |

- **Steps.** Values persist across steps. Next validates the current step
  on the host. Back never loses values. Cancel discards everything, after a
  "Discard changes?" prompt when the user has typed something.
- **On success:** the dialog closes and a toast shows `onSuccess.toast`, or
  `"<label>: done"`. With `onSuccess.stay: true` the dialog stays and shows
  the result.
- **Confirmations are not dialogs.** They are the `confirm` field of an
  action (4.10).
- **Accessibility:** `role="dialog"`, `aria-modal`, focus trapped, first
  input focused, Escape cancels, `aria-current="step"` on the step
  indicator.
- **Web:** bits-ui `Dialog`. **go-gui:** `Dialog` over a `Stack` layer with
  a translucent backdrop. The spike used `Float` and said go-gui has no
  stacking layout, but v0.101.0 ships `gui.Stack` (`gui/view_stack.go`).
  Whether a translucent layer dims the page is not checked.

#### 4.9.1 Dialogs as built (T29)

Code: `ev.dialog` and `formRun.shows` (`internal/plugin/ui`), `dialog/` in
`frontend/src/lib/plugins/ui` (`DialogState` is what an open dialog knows,
`DialogView.svelte` draws it) and `PluginDialog.svelte`, `open-dialog.ts` in
`frontend/src/lib/plugins/panels`. In a browser: the last checks of the `plugins`
group.

**A panel of its own**, `<template>#<dialog>`, with its own inputs and the action's
`params`, for the object of the panel it was opened from. That panel goes on below it.
The `dialog` action is the window's to perform (`perform` has `dialog` and `params`
when the server is asked: when the action has a `confirm`, or belongs to a view
table's row, whose `params` read the row). From a row the dialog is still about the
panel's object; the row comes in `params`, and a `target` made of them is confirmed.

**Evaluation.**

- All steps are one form. The inputs of a step whose `when` is false count as hidden
  ones: null for everything else, and not checked. The model leaves such a step out. A
  step's `when` is asked after those of the inputs it reads; in a circle what was sent
  decides, as for inputs. Input ids are unique across the steps.
- `validate` of a step or of the dialog's form is asked once the inputs beside it are in
  order, and gives `steps[].errors` or `errors`. The submit asks all of it (`input`,
  4.8.5); a rule about several steps belongs in the last.
- The template's `let` is evaluated for the dialog, too. One that reads a live form of the
  panel finds it as it is at first, not as the user left it: what the dialog needs of that
  goes into its `params`.
- A summary is a step with `inputs: []` and blocks that read `input`. A sensitive value
  reads `•••` in it.
- Every model has all steps that are not skipped. **Which one is shown only the renderer
  knows**: the host has no use for it.

**Next** shows what the renderer finds wrong in the step, sends what was typed, and waits
for the model that answers it (`inputRev`). It goes on when that has no error of the
step's inputs and no `errors`. A form too large to be sent goes on without an answer:
the submit checks it. Back stops the waiting, and keeps everything. When the step shown
goes away, the one in its place is shown.

**Submit** sends the values of the steps shown. `refused` with `field_errors` shows them at
the fields and goes to the first step that has one; any other refusal stands above the
buttons. A question comes on top, and a no leads back to the dialog as it was. `ok` and
`sent` close it, `onSuccess.stay` keeps it open with the toast's words in it, and
nothing to lose. `uncertain` stays, says so, and does not offer to repeat it. An action
in the dialog's blocks closes it only with `onSuccess.close`.

**Closing** asks when something was typed since it was opened or saved. While the submit
runs, closing hides it: the panel stays open until the answer, and a refusal is told in a
toast. One dialog is open at a time: an action in it that opens another, and anything that
leads elsewhere (an object, a list, a log), closes it first.

**An open dialog** belongs to no part of the page, so it outlives the panel, menu or plugin
it came from:

| Meanwhile | What was typed | Can be sent |
|---|---|---|
| Another object gets the name | stays, with the dialog as it was drawn for the first | never: the request has the UID that the action was clicked for, and RunAction refuses any other (`object`) |
| The object is deleted | stays | no, with the reason; nor when another takes its name |
| The cluster is down | stays, and Next works | RunAction refuses it (`unavailable`) |
| Read-only comes on | stays, read-only (in the native client it can still be changed) | no; again when it goes off |
| The plugin is loaded anew | stays, also in the server's gate, as far as the new form has the inputs | yes |
| The plugin, its template or the dialog goes | stays to be read and copied | no; "Try again" opens it anew |
| The template's `when` turns false | stays | no, until it is true |
| The user may not read the object any more | is kept but not shown | no |
| The connection to klados breaks | stays, and is sent again | when it is back |
| The page is left | stays if something was typed, else the dialog closes | yes |

**What a renderer has to do** (in the native client:
`internal/ui/panelview/forms_dialog.go`, `internal/native/widgets/tmpl/dialog.go` and
`internal/native/app/dialog.go`):

1. Open the panel `<template>#<dialog>` with `params` and the target of the panel that the
   action was in, and note that panel's `target_uid`. Every request of the dialog has
   this UID, never that of its newest state; a state with another one is not drawn.
2. Send its inputs as those of form `""`, and keep the drafts itself, over a state
   without a model as well.
3. Keep which step is shown by its id, and Next as above.
4. Draw the model's `dialog`: title, the steps with the one shown (`aria-current="step"`),
   `blocks`, the step's `blocks`, its inputs, the errors, Cancel, Back, and Next or the
   submit. The step stands in a group named "Step 2 of 3: Settings". The focus goes to its
   first input, or to the group.
5. Keep the panel open until the submit is answered, and ask before typed values are lost.
6. The window is over the app's panels and under the question of 4.10.5. Above the title
   it says "Plugin <name>" in klados' words: the rest of it is the plugin's, which may
   call it anything.

### 4.10 Actions

#### 4.10.1 Fields on every action

Where an action goes, the include of a fragment with an action goes **(1.1)** (3.9).

| Field | Type | Default |
|---|---|---|
| `id` | identifier, its own among the actions beside it | the label, slugged; required when the label has no letter a-z or digit |
| `label` | text | required |
| `icon` | icon name | none |
| `intent` | `default`, `primary`, `danger` | `danger` for `delete`, else `default` |
| `when` | `CEL<bool>` | `true`; hides the action |
| `disabledWhen` + `disabledReason` | `CEL<bool>` + text; both or neither | none |
| `confirm` | text, or `{title, body: text, confirmLabel, typeToConfirm: CEL<string>, preview: bool}` | none; `delete` always confirms |
| `target` | `CEL<ref>`; a `text` in it is dropped. Of a patch or a delete its kind is a constant, or one of `kinds` | the panel's object; `row` in row actions |
| `kinds` **(1.1)** | patch and delete: list of GVR, at most 16, that `target` may be of: a reference from the object, or a row that may be of several kinds. The manifest needs the verb on each | none. For a target of another kind the action is off, and says why |
| `mutates` | bool | derived: `true` for `patch`, `apply`, `delete`. **Required** on `command` |
| `onSuccess` | `{toast?: text, refresh?: [data names], navigate?: action, run?: action, close?: bool, stay?: bool}`; `result` bound. `navigate` takes `open` or `navigate`: a link opens on a click only. `run` **(1.1)** is a second `patch`, `apply` or `delete` with the same click (4.10.7) | a toast `"<label>: done"` |

- **`preview: true`.** The confirm dialog shows what will change. A patch
  shows a changed-paths diff, `spec.suspend: false → true`, from a dry run of
  the cluster. An apply shows the YAML of an object it would make, and the diff
  of one that exists. Without `preview` the user can ask for it (4.10.6).
- **Bulk.** Bulk actions run once per selected row, at most 100 rows a run (4.10.8).

#### 4.10.2 Action kinds (12)

| Kind | Fields | Effect | Needs |
|---|---|---|---|
| `open` | `open: CEL<ref>`; `in`: `drawer`, `page` (`drawer`) | Opens an object | nothing |
| `navigate` | `navigate: {to: list, page, overview, events or tab; gvr?, namespaces?, labelSelector?, search?, types?, page?, params?, tab?}`; `tab` with `to: page` **(1.1)** opens the page at that tab of one of its `tabs`, whatever the user chose there before; `search` is what a user types into the list (`column:status=Failed`), `types` are those of the events (`[Warning]`) | Moves within the app | nothing; `page` must be this plugin's |
| `copy` | `copy: CEL<string>` | Copies to the clipboard; toast "Copied" | nothing |
| `external` | `external: CEL<string>` | Opens an `http(s)` URL (rules of 4.3.11) | nothing |
| `download` | `download: {content: CEL<string> or a data source name, filename: text, mime}`; at most 16 MiB | Desktop: the native save dialog through the host. Serve: a blob download | nothing. There is no download from a URL: the host does not fetch URLs for plugins |
| `refresh` | `refresh: [data names]` or `true` | Runs the data sources again | nothing |
| `dialog` | `dialog: <id>`, `params: map of CEL` | Opens a dialog of this template | nothing |
| `openPanel` | `openPanel: logs, terminal, portForward, yaml or edit`; `container?`; `port?` for `portForward` | Opens the host's own panel for the target | `logs` → `permissions.logs`; `terminal` → `permissions.exec`; `portForward` is desktop only (`GetCapabilities`) |
| `command` | `command: <id>`, `args: map of CEL`, `mutates` (required) | Runs a Wasm command with a target and a result (6.2) | the module; writes need verbs |
| `patch` | `patch: {body: CEL<map or list>, type: merge or json (merge), subresource: "", status or scale (""), ifUnchanged: bool (false), undo?: {body: CEL}}` | The host patches the target with field manager `klados-plugin-<name>` | `patch` verb (new) on the GVR; read-only refused |
| `apply` | `apply: {object: CEL<map>, mode: create or serverSide (create)}` | The host creates or server-side-applies the object | `create` (and `patch` for serverSide) on its GVR |
| `delete` | `delete: {propagation: background, foreground or orphan (background)}` | The host deletes the target | `delete` on the GVR |

**Declarative mutations are the main addition.** Most ecosystem actions are
an annotation or a field patch [source]:

- Flux reconcile sets `reconcile.fluxcd.io/requestedAt`; suspend patches
  `spec.suspend`.
- Argo CD refresh sets `argocd.argoproj.io/refresh`; sync merge-patches
  `operation`.
- Argo Rollouts abort, retry and promote are status patches; restart
  patches `spec.restartAt`.
- KEDA pause is an annotation; External Secrets force-sync is an annotation;
  Crossplane pause is `crossplane.io/paused`; Velero schedule pause patches
  `spec.paused`.
- `cmctl renew` adds an `Issuing` condition through the status
  subresource. That is a JSON patch to `/status/conditions/-`.

None of these needs Wasm. The host performs them, so it knows exactly what
changes. It can preview the change, check read-only, refuse a stale write
(`ifUnchanged` holds the call to the `metadata.resourceVersion` that the user
saw), audit, and offer undo. What a plugin may not write is in 4.10.6.

```yaml
- label: Suspend
  patch: {body: "{'spec': {'suspend': true}}", undo: {body: "{'spec': {'suspend': false}}"}}
  when: "!spec.?suspend.orValue(false)"
  confirm: {title: "Suspend ${metadata.name}?", body: "Flux stops applying changes until it is resumed.", preview: true}
- label: Reconcile now
  patch: {body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now)}}}"}
  onSuccess: {toast: "Reconcile requested"}
```

#### 4.10.3 Results, progress, cancellation and undo

- **Pending.** The control shows a spinner and blocks double submits.
  Fifteen seconds after a click the host shows "still running" with the
  invocation id.
- **Result.** It comes from the host, never from the renderer's guess.

  | Status | Shown as |
  |---|---|
  | `ok` | `onSuccess`. The toast begins with what klados saw, in its own words, and the plugin's stand apart: "Changed web (pods). The plugin says: Refreshed"; also after `copy`, or with nothing before them |
  | `error` | An error toast, or field errors on a form |
  | `sent` | A command that does not say how it went. The toast has what klados saw it change, if anything: "Deleted db (pods). The plugin does not say how it went" |
  | `refused` | A warning toast that names the refusal ("Read-only mode is on for prod"; "Not permitted: patch on kustomizations"). Nothing happened. The refusals `object`, `changed`, `gone`, `disabled`, `revision` and `reloaded` mean that the view is out of date: it is already updating. `evaluation` means that the template failed or took too long, which nothing will change by itself |
  | `uncertain` | An error toast that says it may still take effect; never offered as "try again" |
  | `running` | Nothing at the control: it goes on as an operation, which has its own place (6.3) |

- **Progress and cancellation** exist only where they are honest:
  - host patches, applies and deletes are one API call each: no progress,
    no cancel;
  - bulk runs show per-target progress and can stop between targets;
  - Wasm commands that take long are operations (6.3), which report
    progress and can be cancelled between steps. A single Wasm call is
    never cancelled mid-call: stopping a guest closes its module and
    degrades the plugin (`PLUGIN_ARCHITECTURE.md`, "Breaker").
- **Undo** is offered only for a `patch` with a declared `undo`. The toast
  shows Undo for 10 s. Undo is itself a mutating action: it checks
  read-only again, and is refused when what it writes over is not as the
  patch left it. klados computes whether it restores what was there, and asks
  the user when it does not (4.10.6). Delete and apply have no undo. A command has
  undo only when it declares an `undo` command, which is subject to the
  same rules.

#### 4.10.4 The `actions` block

A row of buttons.

| Field | Type | Default |
|---|---|---|
| `actions` | list of action, at most 12 | required |
| `align` | `start`, `end` | `start` |

- **Draws:** the first three as buttons, the rest in a "More" menu. A
  `primary` action comes first.
- **Hidden and disabled.** Hidden actions are absent. A disabled action
  stays visible and shows its reason as a tooltip and as its accessible
  description.
- **Web:** `Button` and `DropdownMenu`. **go-gui:** `Button` and `Menu`.

#### 4.10.5 RunAction (T15, as built)

Code: `internal/services/pluginaction*.go`, `internal/plugin/ui/resolve.go`,
`proto/klados/v1/plugin.proto`; `$api` `RunAction`. A frontend in the same
process calls `PluginService.RunAction` directly; the RPC only translates.

**The request** says what was clicked, never what it does: an invocation id,
the panel (plugin, slot, template, context), the `revision` and `target_uid`
of the `PanelState` shown, the action's key `k`, the row for an action of a
view table's rows (with the `version` that the view's window had for it) or the rows of a
bulk action (4.10.8), what it goes on `after` (4.10.7), the form's values, and with a confirmation the id of the question and what the user
typed.

**The answer** is `ok`, `sent`, `confirm`, `refused` with a code, `error`,
`uncertain`, or `running` with the id of an operation (6.3). An RPC error tells nothing about what happened; the same
request again does. `perform` is what the frontend must do now (open,
navigate, copy, open a link), with the values evaluated now, not those of the
model.

**Checks**, in this order; the first that fails answers:

1. the plugin is installed, enabled and running (`plugin`);
2. it has the slot and template (`template`);
3. the revision is known (`revision`), and of this panel, this load of the
   plugin (`reloaded`) and this object (`object`);
4. the action exists (`gone`), once (`ambiguous`), both in what was shown and
   in what is current; one the model had no room for was not shown;
5. the context is loaded (`context`) and connected (`unavailable`);
6. the cluster is writable (`readOnly`), if the effect changes something: patch,
   apply and delete always do, a command when it says so, and one that says
   it does not has every write refused by the plugin host;
7. the kind of the resolved target is written as kinds are, whatever the loader
   let through, and the manifest declares the verb on it (`permission`);
8. the object is the one shown, by UID (`object`), and the action is offered,
   can be evaluated (`evaluation`), is enabled (`disabled`) and the same
   (`changed`), and the form it submits is in order (`input`, before `changed`).
   For an action that changes something the object is read from
   the cluster first, and the effect is computed from that; so is another
   target, and the object of an `apply`, which may not exist yet (`create` is
   refused when it does);
9. klados can do it (`unsupported`);
10. the user confirmed it (`confirm`, `typed`).

9 also refuses what a plugin may not write (`permission`, 4.10.6). Just before it
runs, `AppService.Serve` checks 5 and 6 again. No check can write:
they run under `cluster.ReadsOnly`.

**The same action.** It is evaluated with the inputs of the revision shown and
with the newest ones, both with the submitted form values, which are the
user's own.

- At one and the same time, everything must be equal: id, label, kind,
  `mutates`, target and the whole effect (patch body, arguments, options,
  text, URL). So any difference is a change of data, and is refused even when
  the user could not have seen it.
- What the user could read off it must also be equal to what was drawn then:
  id, label, kind, `mutates`, target, the object it opens, the site of a link
  and the place it navigates to. So `host.now` cannot swap them while the
  panel stands still, and a label with a relative time may be refused at the
  minute's turn. The rest of an effect may depend on the time of the click
  (`requestedAt`, a link to a time range), and so may the name of an object to
  apply, which the question shows.
- A row is not in the model, so the request says what the window showed: the
  row's `version`, which stands for one state of one object. An action that
  changes something, whose effect reads the row (`row`, `plugins` or a `let`),
  is refused (`changed`) when the view has another version by now: what the user
  saw is not known any more. One that does not read it, "suspend: true" or a
  delete, does the same whatever the row says. Then the row of the view is
  compared with the one on the cluster, as above.
- An object with another UID is another object. A plugin loaded anew is
  another plugin, whatever its files say.
- Not compared: the confirmation's text, which is asked with its newest
  words, the icon, the intent, the resource version, and data the action does
  not read. `ifUnchanged` is for those who want more.

**Confirmation** is asked by the host, not by the renderer from the model:
the model's `confirm` only tells that a question will come. The first request
gets `confirm` with the question, and nothing happens. The question has an `id`;
the same request with that id as `confirms`, and what the user typed, runs exactly
that: the action is evaluated again at the time of the question, and must be
equal in everything, the texts and the target's UID included. Any other id, one
of a question that was refused, forgotten or asked anew, runs nothing and gets
the question that stands, or a new one. So a confirmation may be sent again when
its answer was lost: it never answers a question that nobody saw. A question is
asked:

- when the action has a `confirm`, or had one when it was shown; `delete`
  always has;
- when an action that changes the cluster has another target than the panel's
  object or the row clicked, whatever the template says. An `apply` always
  does, unless it is the panel's own object;
- when the request confirms something and no such question stands.

An action that changes the cluster and is not asked about first says so in its hint,
in klados' words, as a palette command, a menu entry and a button: "Changes nodes
worker-1 at once". The model has `asks` on an action without a `confirm` that klados
asks about all the same: a command, which runs the plugin's code, an `apply`, whose
object is known at the click only, and what goes to another object than the one the
user sees.

The question (`services.ActionConfirmation`):

| Field | Whose word | |
|---|---|---|
| `id` | host | goes back as `confirms` |
| `plugin`, `cluster`, `target`, `targetUid` | host | `plugin` begins with the plugin's `name`, which no two have: "flux-ui (Flux UI)"; `targetUid` is missing when the object does not exist yet |
| `effect.text` | host | all that happens, in one sentence: "Deletes the object, and then everything that it owns." |
| `effect.kind`, `count`, `creates`, `mode`, `subresource`, `propagation`, `command` | host | the same as fields; `count` is missing when klados cannot know it (a command) |
| `danger` | host | `true` for every `delete`, and for an `intent: danger` |
| `preview` | host | `show`: ask for the preview at once, the template wants it; `offer`: when the user wants it; missing: there is none (4.10.6) |
| `pluginTexts`: `label`, `title`, `body`, `confirmLabel`, `typeToConfirm` | plugin | may say anything; without control characters, bidi overrides and other invisible ones, and cut |

A renderer must draw all of the host's words, above the plugin's texts and
apart from them, and the plugin's texts as the plugin's. It must never put
`title` or `confirmLabel` where the user expects the app to speak.
It takes no yes in the first 0.5 s, nor from a key that is held down: the plugin
chose where the click was that brought the question up, and a second one was not for
it.

A question waits 10 minutes; confirming a forgotten one asks again. At most 64
wait, because each keeps the state of its panel; past that the oldest is
forgotten.

**Once.** The client makes an id for each click. It is claimed before the
checks, so the same request twice, at once or later, runs once: the second
waits and gets the first one's answer. An id is good for one request only.
What ran is remembered for 10 minutes after it ended, at most 4,096 of them, and
1,024 of one client; past that new clicks are refused, not old ones forgotten. A refusal is not
remembered: nothing happened. A double click has two ids; the same action of
the same object is refused (`busy`) while one runs and for 0.5 s after it
began.

**What an error means.** Before the effect began, nothing happened: `refused`. After
that an answer is `uncertain`, and the id never runs it again, when:

- its answer was lost, as `cluster.Manager.Serve` finds, or its caller left;
- a write got a server error (5xx): etcd may still commit what the API server
  gave up on, and a proxy may have lost the answer. Not so when the error says
  that an admission webhook failed or refused: they are asked before the write;
- the cluster turned unavailable while it ran, unless the effect is `oneWrite`:
  the last call it makes is its only write, so if the gate kept a call back,
  nothing was sent. A plugin's command is not: its code goes on, whatever became
  of the cluster. klados knows what it sent (6.2), so an early answer is `uncertain`
  if the answer to a write is missing, and else an `error`, which does not run again
  either. What it has not sent by then it never does.

An effect says that it did nothing with an `*ActionRefusal`. Everything else is
`error`: the cluster or the plugin refused it. No write is sent twice, not even by
client-go, which repeats what is answered with a `Retry-After`: the connection
lets it do so only after a 429, which comes before the work.

**Commands** run through `plugin_action`, with their target, arguments and form
values; 6.2 has what their answers mean. A module that has only `plugin_command` can
be told its cluster and nothing else. So a command of it with a target, arguments
or form values is refused as `unsupported`: dropping them would do something else
than was shown. In a slot that is about an object every command has a target.
A command with `mutates: true` always asks (check 10), whatever the template says, for
its code may change more than the object it is shown for: "Runs the plugin's own code,
which may change all that the plugin has permission for: pods (create, patch, delete),
deployments.apps (patch)." The kinds and verbs are the manifest's, what it may delete
first, at most 12 kinds and the number of the others. With `mutates: false` the text,
of a template that asks, is "Runs the plugin's own code. While it runs, klados refuses
every change that it tries."
Without them its answer is `sent`, and `onSuccess` is not used.

**The log** has one line at INFO for each action that the server does, refused
ones and questions included (DEBUG for those the frontend performs): client,
invocation, plugin, slot, template, action id, kind, `mutates`, context, target
with its UID, the paths a patch changes, what it undoes, confirmed, result,
refusal. So has a click that was turned away as `busy` or for an id that was used,
and a preview, as `plugin action preview` with its outcome. Never the label, the texts, the
reason, the arguments or the error, which may quote an object or a form. Nor the
name of a target that is not on the cluster, which may be a form's value: only of
one that was read from there or sent there. The line is written also when the
effect panicked.

**What the panel manager provides (T11):** `services.ActionPanels`, set with
`PluginService.SetActionPanels`. `Shown(revision)` gives the state a revision
names: the request the panel was opened with, the target's UID, the
`*ui.Template`, the `*ui.Bindings` that state was evaluated with, and the live
panel:

- `Now()`: the newest bindings, false once no window has the panel open;
- `Row(table, row)`: the object and this plugin's output for a row, only when
  it is a row of that table's view, with the `Version` of the view's Record they
  are of. RunAction compares it with the request's: a panel manager that leaves
  it out has every action that reads its row refused;
- `Refresh(sources)`.

Bindings are never changed once given. A panel remembers its states of the
last 30 s at least, and the newest one while it is open; RunAction keeps the
state a question is about. The renderer keeps the panel open until the action
it started is answered, a context menu too.

**Effects.** `actionEffects` (`pluginaction_effects.go`) has a row for each kind:
what it is called, whether the server does it (`acts`), whether it changes the
cluster (`mutates`), what the question says of it (`says`), which verbs it needs,
and `run`. Kinds without `run` pass every check and are then `unsupported`.
RunAction does everything around `run`, so no effect can forget it: the read-only
check, the verbs, the question, once per click, what an error means, the log, and
what `result` is in `onSuccess`. For an effect with verbs that is the API server's
answer: no more than `ui.StripObject` leaves of it, and nothing when the plugin may
not `get` that kind. An effect that does not say that it changes the cluster runs
under `cluster.ReadsOnly`, so a write of it is refused on any cluster; one that
says so and lacks a name for its write, `acts` or `says` stops klados at its start.
What only `run` can do is asked of every effect with verbs by
`TestActionEffects_KeepTheirPromises`, against an API server that holds writes to
their preconditions:

- every call goes through the `ctx` it is given;
- its last call is its only write;
- it changes only the object with the call's `targetUID`, and where the call
  `creates`, none that got the name meanwhile.

**Panels of the app** (`openPanel`). The renderer opens `logs`, `terminal`, `yaml`
and `edit` by itself when the action asks nothing. A `portForward` always goes
through RunAction, whose `perform` names the target and the `port`; the renderer
opens the app's own dialog with them, in which the user starts it or not.
RunAction holds a plugin to `permissions.logs` and `permissions.exec` for the
first two.

**klados' own templates** (`@klados`, `docs/BUILTIN_PANELS.md`) go the same way,
with every check and question. They have no manifest: what they may do besides
reading is a list in the binary (`builtin.Allows`, `builtin.Opens`, `builtin.Commands`), today to open
a port-forward and to drain a node. Their questions are klados' words: no box says
that a plugin says it. RunAction takes the templates of that name from
the binary before it asks for any plugin; no manifest can have the name; and a
revision is good only for the panel, template and plugin it was made for. So
nothing on disk passes for klados, nor klados' panel for a plugin's.

**Where the rest goes.** T26 has download, 4.19 saveSettings, 4.10.7 what follows an
action, and 4.10.8 the actions for many rows.

#### 4.10.6 Host mutations (T16, as built)

Code: `internal/services/pluginaction_{writes,preview,undo,recent}.go`.

**The kind** of a target is a constant in the one spelling of a GVR (the schema's
`Gvr`), inside an expression as in a `gvr` field. `ref('.v1.secrets', …)` and a
kind with a slash would lead the URL to something else than what is checked and
shown; the loader refuses them, RunAction does so again, and a manifest cannot
declare one (its `group`, `version` and `resource` have patterns). So a manifest
names no subresource either: the verb `patch` covers `status` and `scale`, the only
two that a template can name. What klados decides by a kind (a Secret's
protections) it decides by the parsed one, in any version.

**One call each.** Its last call is its only write, sent once, under the field
manager `klados-plugin-<name>`:

| Action | Call | Holds it to the object the user saw |
|---|---|---|
| `patch`, merge | PATCH merge-patch, on the subresource if it names one | `metadata.uid` in the body; on `status` and `scale` the `resourceVersion` too |
| `patch`, json | PATCH json-patch | a `test` of `/metadata/uid` before the plugin's operations |
| `delete` | DELETE with the propagation | `preconditions.uid` |
| `apply`, create | POST | the API server refuses a name that exists |
| `apply`, serverSide, exists | PATCH apply, never with `force` | `metadata.uid` |
| `apply`, serverSide, does not exist | PATCH apply with `resourceVersion: "1"` | no object has that version, so it creates or conflicts |

- *Status and scale.* A custom resource's status is stored with the old metadata,
  so a wrong UID in a merge patch of it goes unnoticed. The version read a moment
  before stands for it. So a status that changes in that moment refuses the
  action (`changed`); the user clicks again.
- *Version 1.* A POST would leave the fields with a manager `Update`, and the
  plugin's next apply of another value would conflict with itself.
- **`ifUnchanged`** compares the version in the state shown (of a row, in the
  view as the window had it) with the one on the cluster, refuses (`changed`)
  when they differ, and sends it with the call. For another target than the
  view's it is the version at the time of the question.
- *After a preview* the call has the version that was read just before it, so
  nothing that the preview told of changes in between.

**What a plugin may not write**, refused as `permission` before anybody is asked,
an `undo` included. Where the body says it by its constant part, `klados plugin check`
warns of it:

- of `metadata`, anything but `labels` and `annotations` (an `apply` also has
  `name` and `namespace`): so no finalizers, owners, managed fields,
  `generateName`, or a UID or version of its own;
- `kubectl.kubernetes.io/last-applied-configuration`, however it would get there
  (named, in a map of all annotations, copied): the next `kubectl apply` deletes
  the fields that only it has. A patch that replaces all annotations may lose it,
  and the preview says so;
- `status`, but through `subresource: status`, which writes nothing else;
  through `scale`, anything but `spec.replicas`. Of a kind that the cluster has without a
  status subresource (Argo CD's Applications) klados writes that status with the object,
  and nothing else of it, when the object has one;
- `apiVersion` and `kind` of an object that exists, or a list of objects;
- a JSON pointer that does not start with `/`: API servers read it as another
  one;
- `copy`, `move` and `test` of a JSON patch on a Secret, on any kind the
  plugin may not `get`, and of what templates see blank or not at all (a
  ConfigMap's `binaryData`, managed fields, kubectl's annotation): they would
  copy a value to where it can be read, or guess it;
- an empty value in a Secret's `data` or `stringData`, or a ConfigMap's
  `binaryData`. Templates see these values as `""`, so an action that writes back
  what it reads would wipe them.

Not checked is what else an object says: a plugin that may create pods may create
a privileged one, as far as the cluster lets the user. The question names the kind;
the preview shows the object.

**What the cluster answers** is told in words, without a value that was sent. That
the object is gone, replaced or changed is a refusal, for nothing was done; so is
what the user's own account may not do. A quota, a policy, fields of other
managers, and values it does not accept (named by field, with the reason) are an
`error`. A policy's own text is shown, but not for a Secret. A JSON patch that does
not fit is one answer (`changed`), the UID and version that klados tests included:
the API server does not say which operation it was. Names and field paths that
hold more than letters, digits and `._:/$[]-` are quoted: a name is the plugin's
text, and must not read as klados' own.

**Preview.** `PreviewAction` takes the request that would confirm a question, and
runs every check of the confirmation. There is none without a question, which only
a user's click brings up: a template that says `preview: true` gets it once the
question is open, not before. A client has at most 4 made at a time (`busy`). The
question never waits for it, and stays open. It sends the same call with
`dryRun=All`, for 5 s at most, and answers:

- `outcome`: `checked`; `refused`, the cluster would not do it, and `why`; or
  `unchecked`, when it did not tell: a webhook without dry runs, an error, no
  answer in time, a kind that gets no dry run. Then the change is what klados
  computes with the API server's own patch library, or the object to apply;
- `changes`: `path`, `op` (`add`, `remove`, `change`), `before` and `after` as JSON
  of at most 300 bytes, for at most 100 changes; `more` counts the others. Compared
  is the object read from the cluster just now, never the state shown, which has
  blanks. Left out: the status (unless it is what is patched), the UID, versions,
  timestamps and managed fields;
- `object` instead: YAML of what an apply would make, at most 16 KiB (`cut`).

Values of a Secret are `hidden`; invisible characters are spelled out. The plugin
never sees a preview. Whoever confirms after a preview agrees to all it told:
when a value it listed is another by then, or one that the action writes or reads
and that it did not list because it stays, the action is refused (`changed`). A
cluster refuses a dry run as it would the write, and a read-only cluster gets none.

*Who gets a dry run.* Only the cluster's own API server is known to keep one: the
option is honoured by its storage, not by the endpoint, so an aggregated server
with a storage of its own may write, and neither its answer nor its schema tells.
So a kind outside the built-in groups gets one only when the APIService of its
group and version has no `service`, which is read once for a connection; when the
user may not read that, only when there is a CustomResourceDefinition for it.

**Undo.** A `patch` with an `undo` that was done answers with `undo_seconds`, 10. A
request with a new invocation and `undoes`, from the same client and within 15 s,
reverts it as an action of its own: the plugin runs, in the same load; the
cluster is connected and writable; the verb is declared; the object has the UID,
and at every path that the patch or the undo writes, or the undo copies or tests,
the value that the patch left (a list as a whole). What else changed, as a controller's status, does not matter;
the call has the version that was read just before it. Its body was evaluated with
the action, from the object on the cluster.

"Undo" is the plugin's claim, and klados checks it: it applies the undo to what the
patch left, and compares those paths with the object as it was. When that does not
bring it back the user is asked, and `effect.text` says "It is another change, which
the plugin calls undo". The user is also asked when the target is not the view's
object or row. It has no undo of its own. A custom resource whose scale is not its
`spec.replicas` cannot have a scale undone: klados does not find the value.

**What a renderer draws:** beside the question, its preview, with a state for
"still asking", its outcome and `why`, the count of `more`, "hidden" for hidden
values, and for no change "this changes nothing" when the outcome is `checked`, and
for `unchecked` that klados only computed it; the toast as it comes, klados' words
first; an Undo in it for
`undo_seconds`, whose answer may be a question; and the plugin page's list.

#### 4.10.7 Two things with one click **(1.1)** (as built)

Code: `internal/services/pluginaction_chain.go`.

"Reconcile with source" of Flux is two patches: the source, then the object. `onSuccess.run`
is the second one, an action written where it is run:

```yaml
- label: Reconcile with source
  target: refOf(spec.sourceRef, metadata.namespace)
  kinds: [source.toolkit.fluxcd.io.v1.gitrepositories, source.toolkit.fluxcd.io.v1.ocirepositories]
  patch: {body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now)}}}"}
  onSuccess:
    run:
      label: Reconcile
      patch: {body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now)}}}"}
      onSuccess: {toast: "Asked Flux to reconcile ${metadata.name}"}
```

- **Which.** `patch`, `apply` and `delete`, for these klados knows wholly what they change. A
  command has code, which can do several things by itself. At most 4 in all; one that
  is written inside the other cannot come back to itself.
- **Each is an action of its own**: a target, `kinds`, permissions, `when`, `disabledWhen`,
  the toast and an `undo`. `when: false` leaves it out. Anything else that is in its way (read-only,
  the user's rights, `disabledWhen`, a target of another kind, an object that is gone) is in
  the way of the first: the button is off with the reason, and RunAction checks all of
  them before it does any. So a second one cannot be about an object that the first makes.
- **One question**, before the first, when any of them would ask: its title and "What
  klados will do" name every step with its object, a delete among them makes it a dangerous one,
  and the preview shows the changes of each. `confirm` stands on the action that is clicked and
  nowhere else. So nobody agrees to a harmless label that has a delete behind it, and a plugin gets
  nothing that it could not have with two clicks. Without a question the hint of the button
  names both: "Changes gitrepositories infra and then kustomizations apps at once".
- **What was agreed to is done.** The answer to the first has the second's key
  (`success.next`), and the window sends it as a request of its own with `after`. It passes all checks
  again, and is held to what the question said, or without one to what it was at the click: when
  it would write something else by now, it is refused. It is good once, for the same client.
- **When it is not done** the message begins with what was: "Changed infra (gitrepositories). What was
  to follow was not done: …". The first is not taken back; its toast has its Undo.
- `navigate`, `close` and `stay` belong to the last one. `result` is not bound in `run`: it is
  evaluated before there is one. `ifUnchanged` is not for a step, as the one before it may
  have changed the object.

#### 4.10.8 One action for many rows (as built)

Code: `internal/services/pluginaction_bulk.go`; `collections/BulkBar.svelte`; `bulk` in
`widgets/tmpl/table.go`.

A table of rows and a view table have it alike:

```yaml
- table:
    rows: data.wrong
    rowKey: row.metadata.uid
    select: multi
    columns: [{label: Name, value: {ref: row}}]
    bulkActions:
      - label: Resume
        target: row
        kinds: [kustomize.toolkit.fluxcd.io.v1.kustomizations, helm.toolkit.fluxcd.io.v2.helmreleases]
        when: row.?spec.?suspend.orValue(false)
        patch: {body: "{'spec': {'suspend': false}}"}
        confirm: "Resume ${total} objects?"
```

- **`patch`, `apply` or `delete`**, evaluated for each selected row, with `target` and `kinds` as in a row
  action. In a view table the target is the row's object without them.
- **Every row passes the checks of an action on it alone** (4.10.5): the kind and its verb, the
  user's rights, the object by its UID, `when` and `disabledWhen`. A row that does not is left out.
- **klados always asks, once**: how many objects, each by its name, what happens to them, and which rows
  are left out and why. `confirm` and the toast may read `total`; one that reads `row` speaks
  of a single one and is passed over, so the same fragment serves `rowActions` and `bulkActions`.
  There is no preview. A yes is good for the rows and the changes that were in the question: a row that would be
  changed otherwise by then is left out.
- **Then it goes on as an operation** (6.3), one row after the other: with progress in every window, and
  a cancel that stops after the object in progress. It goes on past what fails, and stops when the cluster
  turned read-only or cannot be reached. It ends with what was changed and what was not, with the reason for
  the first ten and the number of the others, the rows among them that were agreed to and could not be done any more. It has no undo, and `onSuccess` has its `toast` and `refresh`.
- **Rows that are parts of one object** (its containers, the keys of a ConfigMap) are evaluated over it as it was
  before the first of them. So a merge patch is made for each row that changes other fields than those before it, and
  any other row is left out: it would undo what the first wrote. The object counts once.
- **In the request** a row of a table of rows is its `k`, one of a view table its object. At most 100.

### 4.11 Slots

| Slot | Where | Content | Scope | Allowed | Before templates |
|---|---|---|---|---|---|
| `sidebarEntry` | Sidebar tree | `entry: {category, label, icon, to: {gvr} or {page}}`, optional `badge` value from a view; `category` is plain text | global | values: number, badge | `sidebar` (declarative) |
| `page` **(new)** | Route `/c/:ctx/p/<plugin>/<id>` | `blocks`; `params` from the route query | global | every block | none |
| `overviewCard` **(new)** | Cluster overview page | `blocks` | global | text, callout, fields, stats, chart, list, table (view or rows; 10 rows then "Open"), actions (non-mutating and `dialog`) | none |
| `detailTab` | Detail page and drawer tab bar | `blocks` | object | every block | `detailTabs` (component) |
| `detailBanner` **(klados' own only)** | Above the tab bar of an object, on every tab, while something is in it | `blocks` | object | text, callout, actions, events, group | the diagnosis and warning banners |
| `overviewField` | Overview panel of the kind | `value`, `label` | object | every value type | `overviewFields` (component) |
| `listColumn` | Lists of the kind | `value`, `label`, `width`, `align`, `sortBy`, `hidden` | row (cells) | text, badge, time, duration, number, quantity, bool, progress, meter, ref, chips, labels, icon, sparkline (`usage` only) | `listColumns` |
| `listBanner` **(new)** | Above the list of the kind | `blocks` | global with `host.gvr` | text, callout, actions | none |
| `contextMenu` | Row menu of the kind | `action`, or `actions` as a submenu (at most 10); `group` | row | every action | `contextMenu` (component) |
| `objectAction` **(new)** | Detail header and drawer toolbar | `action` | object | every action | descriptor `actions` (built-in only) |
| `command` | Command palette | `action`; `keywords`; `target: picker` asks the user to pick an object of a GVR first | global | every action | `commands` (`component` = overlay) |
| `statusBar` | Bottom status bar | `value`, optional `onClick` (non-mutating or `dialog`) | global | text, badge, number, icon, time | `statusBar` (component) |
| `headerWidget` | Header bar | as `statusBar` | global | as `statusBar` | `headerWidgets` (component) |
| `settings` **(new)** | The plugin's settings page | a `form` with submit `saveSettings` | global | inputs | `settings.schema` (SchemaForm stays for schema-only plugins) |
| `createForm` **(new)** | The app's Create dialog for the kind, next to YAML ("Form / YAML") | a `form` or `steps` whose submit is `apply`. The YAML tab previews the object | global with `host.gvr` | inputs, text, callout, fields, `code` | none |

**`detailBanner` is refused to plugins** by the loader. It stands over every tab, klados'
own among them, and speaks with klados' voice: "this pod is broken, do that". Before a
plugin may have it, all of this has to hold: a mark that says whose word it is, as over
a list; a way to put it away that lasts; one line of it at most until the user opens it, and one plugin at a
time; and a limit on how often it may come and go, for it moves the page. What a plugin
has to say of an object goes in a `detailTab`, an `overviewField` or, for the whole
kind, a `listBanner`.

Limits per plugin: 16 per-object slots per kind, 8 pages, 4 overview cards,
2 status bar values, 1 header widget.

### 4.12 Decided out

| Out | Why | What to use instead |
|---|---|---|
| Colours, fonts, sizes in pixels, positions, CSS | Styling; breaks theming and native parity | Tones, intents, size words |
| Raw HTML, iframes | Code in the app's origin | `markdown`; section 8 |
| Remote images, video, audio | Tracking and change after review; no Kubernetes use | `assets/` images |
| Drag and drop, reordering, free-form canvases | Needs per-event plugin logic | Forms; `picture` regions |
| Maps, heatmaps, flame graphs, Gantt charts | Rare; each is a large widget per renderer | `picture` (4.4.9) |
| `if`/`else`, loops beyond `repeat`, mutable variables | Templates are not programs | Two `when`s; `let`; data functions |
| Plugin-pushed notifications | Spam; no user intent | Operation results; `callout` |
| Plugin keyboard shortcuts | Conflicts with the app's own | `command` palette entries |
| Colour picker, slider, rich-text editor inputs | Styling, or no Kubernetes use | `text`, `number`, `markdown` display |
| Radial gauges | Styling of a level | `meter` |

### 4.13 Renderer notes (web values, T21)

Where 4.2 and 4.3 left the web renderer a choice, `frontend/src/lib/plugins/ui/values/` decided as follows.

1. **Shape.** One component per value type draws the value; `Value.svelte` adds the state, the stale marker, `onClick` and `copy`, then dispatches on `t`. A value reports to its parent through callbacks (`onaction`, `oncopy`, `onopen(ref, event)`, `onexternal`, `onfilter`, `reveal`); without the callback the control is not drawn and the value is text.
   `ViewCell` shares the badge and age with `BadgeValue` and `TimeValue` (table form) through the same tone table and formatters, and draws the element inline: one component instance per cell cost about a third more script time while scrolling a 100,000-row list. A test checks that the two draw the same element. Exported snippets would avoid the copy, but `svelte-check-native` cannot type them yet. `progress` stays text in lists: no built-in column uses it, and its cell holds no defined fraction.
2. **States.** pending: a shimmer, `role="img"`, name "Loading", `aria-busy`, no animation under reduced motion. error: `!` as an image named "Error", the error text as its description. unavailable: a muted dash and the text "Not available: <why>". empty: the `empty` text, muted. stale: the value, a dot, and the description "updating". Read-only does not apply to values: `onClick` allows no mutating kind.
3. **Tooltips** are `title`, which is the accessible description. Showing them on keyboard focus is one delegated layer at the panel root (T22), not a listener per value, so list cells stay as light as they were.
4. **Tones.** `info` is the accent. `ok` and `warn` use the new `success` and `warning` tokens (`theme.css`), AA on their 20% tint and on the page in both themes (a test checks it). The older tokens on their tint are below AA: accent about 2.9:1 light and 3.8:1 dark, destructive about 2.9:1 light. They are every list's badge colours today, so raising them is the owner's call.
5. **The list's badge heuristic** stays and maps to tones: running words to `info` (its accent colour), failures to `error`, pending and terminating to `neutral`. `toneOf` (5.3) replaces it.
6. **Time.** `both` reads "3d ago (<absolute>)". The tooltip of `absolute` and `date` is the relative time in words. Words come from `Intl.RelativeTimeFormat` in the user's locale. `formatAge(ts, now, future)` reads "in 30d" only when asked; its other callers keep reading a future time as "0s". Less than a minute ahead reads "0s" in both list cells and `TimeValue`: that much is ordinary skew between the machine and the cluster, and the two share one formatter (and a test that they draw alike). A countdown that matters under a minute belongs in `duration` with `until`, which counts. The accessible name and the tooltip stay exact ("in 30 seconds", the absolute time). List age cells also became a `time` element with `datetime`, the absolute time as tooltip (it repeated the age before) and the age in words as accessible name; past ages read as before.
7. **Clock.** A parent with a clock passes `now` (the list does). Otherwise one shared one-second interval serves every reader and stops after the last; the DOM changes only when the text does, which gives the cadence of 4.3.3.
8. **Duration.** At most `precision` units, largest first, with zero units inside the span kept ("1h0m"); a live `until` stops at "0s".
9. **progress and meter** take their accessible name from the parent (`name`, the field's label), else "Progress" and the label. progress draws its label, or the percentage, as text beside the bar, so the tone is not the only signal; indeterminate has no `aria-valuenow`. meter's bar takes the tone of the highest threshold reached; markers are ticks and are listed in the description ("desired at 60%").
10. **ref** is a `button` with `role="link"`: the parent navigates. Its description is the kind; `showKind`'s prefix is part of the name, as it is visible. `onClick` is ignored on `ref`, `link`, `chips`, `labels` and `secret`, which are controls of their own.
11. **link** is an anchor with `target="_blank"` and `rel="noopener noreferrer"`; `onexternal` replaces the default on the desktop. The renderer checks the scheme as well as `safe`; an unsafe link shows its URL as text.
12. **image** draws only `/plugins/…` paths; anything else draws its alt text.
13. **secret.** `reveal` returns the base64 data; the value is decoded as text, hex (a 32-byte preview) or auto, copied as text or, when it is not text, as base64. The parent takes `reveal` back while nobody can see the panel, and what was shown is dropped (4.3.16).
14. **sparkline** is an inline SVG line, not uPlot, to stay a leaf. A usage sparkline gets its points from the parent and is pending until it has some. Its name reads "CPU, min 80m, max 240m, latest 120m": the renderer does not know the window.
15. **Icons** are the schema's 123 names, generated from lucide-svelte 1.0.1 (ISC; the Feather-derived ones MIT) into `icons.ts` (about 21 KB, 6 KB gzipped). A name the renderer lacks draws a dashed box with the icon's name in its tooltip. Sizes: xs 12 px, s 14, m 16, l 20, xl 24.
16. **Numbers** align to the end in tables; the table (T23) does that, not the value.
17. **Schema.** `chips` and `labels` carry `more` but neither `max` nor the items past it, so "+N more" cannot expand in the renderer: it is drawn as text. The fix is `max` (integer) on both, with every item sent up to the host's list cap. Text said 124 icon names; the schema lists 123.

### 4.14 Renderer notes (web blocks, T22)

Code: `frontend/src/lib/plugins/ui/blocks/`. Where the spec left a choice:

1. **Entry.** `Panel.svelte` takes the model, the plugin's name, the handlers
   of the values plus `onselecttab(k, id)`, the first heading's level (3, as
   the app's panels) and a `scope` (`kind`: plugin, template and kind;
   `object`: context, namespace and name) under which the session keeps the
   user's choices. Without a scope they end with the panel.
2. **Others register.** `registerBlocks({table: TableBlock})` in
   `blocks/registry.ts`, called once from the module of a folder that
   `ui/index.ts` imports. A component gets `{block}`; `getPanel()` and
   `getPlacement()` give the handlers, the clock, the heading level and the
   background. It never sees the states pending, error and unavailable:
   `Block.svelte` draws them. A component that throws is replaced by the error
   state until the block's next model.
3. **Actions** of callouts, sections, cards and empty states are drawn as an
   `actions` block (`<k>:actions`), so T23 registers one component for all.
   A code block with `source` is the registry's `codeSource` (T24).
4. **Updates.** `share()` compares a new model with the one shown and gives
   equal parts their old identity, matching siblings by `k`, `id` or `label`;
   Svelte then does nothing for an unchanged block. Lists are keyed the same
   way. Focus that the browser drops when an element moves is put back. What
   the user chose lives in the panel's memory, by `k`, so it also survives a
   time in which the block could not be drawn.
5. **Tabs** draw the chosen tab, else the first, as the host does. When the
   chosen one has no blocks the panel calls `onselecttab`, also on opening
   with a choice from earlier in the session.
6. **Boxes.** A section that stands in no other is a surface card, as in
   `OverviewPanel`; one inside it has only a heading. Cards and tiles take
   the background their surroundings do not have.
7. **Headings.** Sections and cards count up from the panel's level. A
   Markdown text's levels are closed up and put below the heading it stands
   under. Callout and empty state titles are not headings.
8. **Code and diff are static lines**, not CodeMirror views: a view keeps only
   the lines on screen in the document, so find-in-page, screen readers and
   selection miss the rest; a new text resets its scroll; and its theme is
   under AA in light mode. The colours come from the same parsers, up to
   100,000 characters; over 5,000 lines the text is one piece. Lines around a
   change keep their elements. A diff is split from 640 px of its own width.
9. **Callouts** with a tone have its sign (a shape named "Warning"), so the
   colour is not the only signal. `live` is `role="status"`.
10. **Copy buttons** in fields and tiles show on hover and focus. Values with
    a tooltip or an error are a keyboard stop, and focus shows the tooltip of
    any element (`FocusTooltip`), as 4.2 asks.
11. **Links** in Markdown show the host they lead to unless their text does.
12. **Direction.** Texts take their own direction (`dir="auto"`) and the
    page's alignment; code is always left-to-right.
13. **Colours.** Inside a panel the accent, destructive and muted tokens are
    raised to AA on the page, on a surface and on their own tint
    (`.plugin-ui` in `theme.css`), so a panel's blue and red differ slightly
    from the rest of the app until its own tokens are raised.
14. **Not there yet.** The app has no density setting and no translations of its
    own words; 11.2 has nothing to follow.
15. **Schema gaps.** An error block does not say whether a data source
    failed, so Retry (4.2) cannot be offered. `fields` and `stats` items have
    no `k`; the label stands in for it.

### 4.15 Renderer notes (web host blocks, T24)

Code: `frontend/src/lib/plugins/ui/host/`. `code` and `diff` with a text are
T22's. Where this differs from 4.4.7 and 4.7, or they left a choice:

1. **Place.** `Panel` takes `place`: the context, the panel's object and
   `access`, the plugin's permissions, or `"app"` for klados' own templates.
   A block reads that context and no other; a model cannot name one. Without
   a place host blocks show nothing, without `access` only the panel's own
   object.
2. **Permissions are checked again** (`access.ts`): the rules of 4.7, that
   `pod` names a pod, that `related` and `metadata` show the panel's object,
   and `update` for `yaml` with `editable`, also of the panel's own object. A
   refused block says why and asks the cluster for nothing. This is a second
   check: the RPCs behind the blocks are the user's own and name no plugin,
   so the loader and the evaluator are what holds a plugin to its manifest.
3. **One object per block**, followed by name over the Session. The block
   appears when the object does, keeps what it shows through an outage and
   after a delete, and says so. Only another target replaces it. A log stream
   that broke in an outage is started again when the cluster is back; one that
   survived runs on.
4. **Caption.** A terminal, logs, the editor and every block that shows
   another object than the panel's name it in klados' own words: a template's
   title could name another pod than the one a shell opens in.
5. **`yaml` is an editor only when it can edit.** Else it is static lines, as
   `code`, of the object the cluster has, without `managedFields`. An open
   editor stays, with what was typed, when editing is no longer allowed, and
   does not save.
   `code` with a `source` reads the object again for each version the Session shows, and
   again after an outage in the native client; on the web the next version does.
6. **Secrets** (7.2): `yaml` and `code.source` show keys, not values. `yaml`
   with `editable` has a button that opens the editor with them.
7. **`terminal.command`** takes one word: `OpenExecSession` has no arguments.
   With more the block says so. A shell ends with its block, also one that was
   still being opened.
8. **`logs.selector`** is the app's aggregate view: the pods there when it
   opens. It is made anew when the cluster comes back.
9. **`related`** has owners and owned objects. Selected pods are missing in
   the app's panel, too; they belong there.
10. **`events`** are the short list below 560 px. `limit` takes the newest of
    the 500 the app's panel reads.
11. **Keyboard.** Ctrl+Shift+M, then Tab or Shift+Tab, leaves a shell; Escape,
    then Tab, leaves the YAML editor. Log lines and the YAML view are keyboard
    stops, because they scroll.
12. **Loading.** The app's log viewer, terminal and editor are imported with
    the first block that needs one (`lazy.test.ts`). They share a chunk, and
    the app's own detail page still loads it at start.
13. **Height.** Logs, an open shell and the editor take 60% of the window and
    what the panel has left, if whoever draws it gives it a height.
14. **In the native client** (`widgets/tmpl/tools.go`; `docs/NATIVE_PORT_PLAN.md` 7.7.1): a
    shell outlives its block, the editor opens to read and has a button to edit,
    `logs.selector` says that it is not there yet, and `logs.tail` does nothing.

### 4.16 Renderer notes (web collections and actions, T23)

Code: `frontend/src/lib/plugins/ui/collections/` and `actions/`. Where the
spec left a choice, or the renderer differs:

**Tables**

1. **Rows tables are not virtualised.** The host sends 200 rows at most, so all
   of them are in the document, for find-in-page and screen readers. 200 rows
   of 16 columns add about 250 ms of script to the first draw on a busy
   machine, sorting them takes 40 ms. Past 36 rem a table scrolls inside
   itself, under its header.
   **No room.** When the columns do not fit beside each other, as in the drawer, the
   widest go below the row, one line each with their name, never the first
   column, until the rest fits (`columns-below.ts`). A text that wraps
   (`maxLines` other than 1) needs its longest word and a third of its length, up to
   240 px, so a message is never one word wide. Nothing is behind an edge, a line
   without a value is left out, and the names in the header's second line still
   sort.
2. **Paged tables** are rows tables with pages (4.6.1). Any other table with more rows than it was sent says how many are missing, and
   that sorting and search see only the rows here.
3. **Keyboard.** A rows table has one tab stop, moved by the arrows, Home, End,
   Page Up and Page Down, with Ctrl for the ends of the table; the controls in
   its cells are stops of their own, as 4.2 asks. A view table is the app's
   `ViewTable`: the arrows move by row, not by cell. Space opens a row that has
   blocks to show and nothing to select.
4. **Order and search.** Texts sort as words with their numbers read as
   numbers; cells without a value come last both ways. The chosen order is
   kept for the session like the chosen tab; search, selection, open rows and
   shown columns until the panel closes. Search wants every word, in any cell.
   A view table's search is the list's, qualifiers included.
5. **Selection** covers the rows that the search leaves, never hidden ones.
   Without a `rowKey` the keys are positions, so a selected row whose content
   changed is no longer selected: another object may stand there.
6. **View tables** turn each column's cells into the value node the host would
   have sent (`column-cell.ts`), with the host's rules for numbers and
   quantities, and draw it like every other value. A column without a width
   has a least width by its type and scrolls rather than shrinks. The default
   `onRowClick` (`open` without `in`) opens the row's object; one that reads
   the row asks the server where it leads.
7. **Conditions** are a rows table in the object's own order until the user
   sorts it.
8. **Steps** go under each other below 640 px and from 9 steps on. The failed
   step is also the one the run stands at (`aria-current`).
9. **Tree.** One line for each node to be seen, with its level, and one stop for Tab. The arrows go up and down, open and close, and Enter opens the object of a node that has one. What the user opened is kept until the panel closes.

**Actions**

1. **`ActionHost`** (`actions/host.ts`) is all that the renderer knows of the
   server: `shown()`, the state on screen, taken at the click and kept for the
   whole click, and `run(request)`. `panelActions` (`panel-host.ts`) makes one
   from a `PanelStore` over `RunAction` and is the only file that knows its
   messages.
2. **What needs no server.** Open, navigate, copy, external, dialog and
   openPanel go to the panel's `onaction` (`oncopy`) at once when the model
   has all of it and no confirmation. For a view table's row it never has: a dialog
   lacks its params, `openPanel` the target, which is the row's object. Everything else goes to the server. A
   kind that nothing handles is not drawn.
3. **Questions** come from the server only; the model's `confirm` just sends an
   action to it that would otherwise need no server.
   A question has an id, and a yes is good for that id: when the server asks
   another, the user is asked again. The danger style follows the host, not the
   template's `intent`. The focus starts in the field to type in, else on Cancel for a
   danger and on the button otherwise.
   What stands in it, in this order, with the same words as in the native client:
   - the title in klados' words, "Delete Kustomization flux-system/apps?" (Create,
     Change, or "Let the plugin x do this?" for a command);
   - "What klados will do": change, object, cluster, plugin;
   - the preview (4.10.6), at once for `show`, behind a button for `offer`: what it is
     worth ("The cluster checked this. What changes:"), then each path with what goes
     (−) and what comes (+), "(hidden)" for values that are not shown, and how many
     changes are left out; or the new object. Nothing waits for it;
   - "The plugin says": its title, its text, and what it calls the action;
   - the field to type in, and the buttons Cancel and klados' word for a yes.
4. **Once.** A control that runs is busy, keeps its focus and takes no click;
   the same action of another row does. When no answer comes, the same request
   is sent again after 1 and 3 seconds, which runs nothing twice; then the
   toast says that it may have taken effect and offers to ask again.
5. **Toasts.** `refused` and `uncertain` are warnings (new in `@klados/ui`, as
   are a toast's duration and the live region that reads toasts out).
   `uncertain` reads "may have taken effect", never "failed".
6. **Off** is a look of its own, not an opacity, which would take the label
   under 4.5:1. A disabled action stays in the tab order, also in a menu,
   where its reason stands under its label.
7. When an update removes the focused button or row, what stands in its place
   gets the focus.
8. **Undo** is in the toast for as long as the answer says. It is a click of its own,
   and its question stands beside every panel, because the one it came from may be
   closed by then.
9. **Not there yet:** no message tells the host which rows are open
   (`onexpandrows`) or a view table's `total`.

### 4.17 Slots in the web app (T30)

Code: `frontend/src/lib/plugins/panels/` (its `index.ts` is the renderer's
chunk) and `template-entry.ts`; what a frontend knows of a template before a
panel is open is `ui.Slot` (`internal/plugin/ui/slots.go`), in `ListPlugins`.
The browser checks of the `plugins` group run all five slots with
`examples/plugin-node-annotator`.

**All five**

1. **A template takes the place of the component** of the same slot, id and kind
   (9.4), decided when the plugin registers. One that does not load leaves the
   component where it was.
2. **`depends`.** A template with a `when`, or with a `label` that has a `${}`,
   shows itself only once its panel says so. The others stand there from the
   start, by their constant label.
3. **Order.** The app's own tabs and overview fields have the orders 100, 200 and
   so on, as 3.2 says, and come first at the same order. So the default of 100
   is the place after the first one. Actions and menu entries are a group of
   their own and ordered among themselves.
4. **Plugins that change.** Entries follow `plugins:loaded`, `plugin:loaded` and
   `plugin:error`. While a plugin is loaded anew they stay, as the gate keeps
   their panels: a tab keeps what was chosen in it. Those of a plugin that is
   disabled, uninstalled or broken go.
5. **Cost.** Nothing is asked of the server beyond what was. The renderer is a
   chunk of its own, 240 KB before compression, loaded with the first template
   that is shown. What the window loads at start stays one chunk (`startChunk`
   in `vite.config.ts`): left to itself the bundler makes nineteen files of it,
   one for each set of modules that the renderer shares. It grew by 2.5%, most
   of it the parts of menus and dialogs that both use. A minimised window hides
   its panels.
6. **What klados does** for `open`, `navigate`, `external` and `openPanel` is in
   `handlers.ts`, a dialog's window in `PluginDialog.svelte` (4.9.1).
   Port-forwards say that they are not there yet. A list opened with a `labelSelector` gets it as a search, which
   has `=` and `!=` but no sets.

**One by one**

1. **`detailTab`** opens when it is first shown and stays, hidden, until the page
   closes. One that `depends` is evaluated all that time, also behind another
   tab: nothing else could tell when its tab has to come or go. klados' own
   (`docs/BUILTIN_PANELS.md`) open with the page, to be there at the first click.
2. **`overviewField`** is a panel of its own for each field, opened together. Its
   cell stands there with its label from the start; only one whose `when` is
   false gives it up, once.
3. **`listColumn`** is not a panel. Its cells are `cel:` cells of the kind, from
   the plugin's load on (14.2.3), and count towards the 24. The column's id is
   `<plugin>/<id>`, under which order, width, visibility and sort are saved, so
   they outlast a change of the expression. It needs no permission: like a tab
   it reads the objects that the user looks at. It is of one kind and has
   neither a `when` nor a `${}` in its label, because a list has the same columns for
   every object and cluster: the loader refuses them, and warns of `item` and texts
   with `${}` in the value, as in a view table. **A click** (`onClick`) is about the
   object of its row, and so are the template's `dialogs`. The column only says that
   there is one and what it is called (`column.onClick`; the id, when the label has a
   `${}`); its expressions are no cells. The click opens a panel of the template for
   that object (slot `listColumn`), whose model has the action at `value.onClick`, and
   runs it there, with every check of 4.10.5. When the panel is about another UID than
   the row, has no action or one that is off, a toast says so. A click on a cell
   without a value is one on the row. The search bar
   filters by it as by the app's own columns, `column:<plugin>/<id>=<value>`, when
   its value is a text, badge, number, quantity or bool (its main field, not the
   tone or the tooltip); a click on a `labels` value searches for the label.
   A `sparkline` reads "not available": the metrics of 3.4.2 are asked for a panel and
   not for each row of a list.
4. **`contextMenu`** opens its panels with the menu, for the row under the
   pointer, also when others are selected: they are evaluated for one object.
   The entries are the last ones, below Delete, under their `group`, so that
   one that turns out not to apply moves none of the app's own. `actions` open in
   place rather than beside the menu. The question and the toast outlive the
   menu.
5. **`objectAction`** stands after the app's own actions that destroy nothing.

Both of these have klados' mark (4.18) beside them: an action may be called "Restart", like
klados' own.

The native client has the same slots; where each stands there, and what it does otherwise,
is in PLUGIN_ARCHITECTURE.md, "The native client".

### 4.18 Slots about no object in the web app (T31)

Code: `PluginSidebarGroup`, `PluginWidgets`, `PluginCards` and `PluginBanners.svelte` in
`frontend/src/lib/plugins/`, `routes/PluginPage.svelte`, `CommandPalette.svelte`, and
what they draw in `panels/`. `ui.Slot` tells a frontend a command's `keywords` and
`picker`, and where a sidebar entry leads (`to`) and whether it has a `badge`. The
browser checks of the `plugins` group run all seven slots with
`examples/plugin-node-annotator`.

**All seven**

1. **For the cluster on screen.** Their panels have the active context and no object, a
   `listBanner`'s the kind. klados does not ask before that cluster has a connection, and
   opens a panel again that was refused or ended for the want of one.
2. **Replacing, order and plugins that change** are as in 4.17. A command, header widget or
   status bar component is replaced by a template of its id. What a plugin has in these
   slots goes when the plugin does, and comes back with it, without a reload.
3. **Cost.** A window without such templates asks for nothing and loads no further script.
   What it loads at start grew by 0.4% (23 KB of 5.6 MB before compression), the
   renderer's chunk by 16 KB. A minimised window hides these panels too, a collapsed
   sidebar its badges.

**Whose it is.** Each of them may say anything: a page may be called "Settings", a widget
"Read-only". So klados puts a mark at each that the plugin has no part in, a puzzle piece
with "From the plugin `<name>`": by name on pages and cards, else in the tooltip and
for screen readers. However long the text beside it is, it stays in view.

- The **sidebar's** groups of plugins stand below klados' own, also one that is called
  "Workloads", and have the mark in their heading.
- The **header** gives plugins what is left between klados' own on the left and the
  read-only lock on the right. A widget is one line, 24 px high and at most 224 px wide,
  whatever its value is, and gets narrower before anything of klados' does. One that does not
  fit any more is not shown.
- The **status bar** is the plugins' alone, of the same measure. It is there as long as a plugin
  has something for it, also when its value is absent, so that the page does not jump.
- The **palette** lists commands in the group "Plugins", with the plugin's name and the
  cluster.

**One by one**

1. **`page`** is at `/c/<context>/p/<plugin>/<id>`, one for each cluster; there is none about
   all clusters, because every panel is about one. Its params are the address's query:
   text as it is (`?zone=eu`), everything else, and text that would read as something
   else, as JSON (`?max=3`, `?code="3"`). So links, back, forward and reload keep them, and
   new params are a new panel. The tab chosen in it is kept for the window, not in the
   address. When the plugin does not have the page, is turned off or not installed, the page says so, and
   shows itself once that changes. An object opened from a page opens on its own page:
   there is no drawer beside one.
2. **`sidebarEntry`** needs a panel only for a `badge`, a `when` or a `${}` in its label,
   and only while its group is open. One for a kind that the cluster does not serve is
   off, like klados' own. The declarative entries of the manifest are in the same groups.
3. **`command`** is found by its label, its `keywords`, the plugin and the cluster; one
   whose label has a `${}` by its id until its panel is there. Only the commands listed have a panel open. It tells the
   label, whether the command applies, and why it is off, which stands under it. One that
   is chosen before the panel is there runs then. The palette is gone when a question or a
   dialog comes. With `target: picker` the palette lists the objects of the kind, in the selected
   namespaces, that in view first (the one of the detail page, or selected in the list),
   and the command runs for the one that is picked. Without `picker` a command
   is about the cluster only: the object in view is not told to it.
4. **`statusBar`, `headerWidget`**: a value that fails is a "!" with the reason. The `onClick` of the
   template is that of its value.
5. **`overviewCard`** stands under "From plugins", below what klados says of the cluster, in
   a grid of cards of at least 22 rem, each up to 24 rem high and then scrolled.
6. **`listBanner`** appears when there is something in it, up to 112 px high. The user can
   put it away, for that cluster and kind, until the window is loaded again; its panel is
   closed then.

A card and a banner whose blocks are all absent are not drawn: a template's own `when`
cannot read a view, a block's can.

### 4.19 Settings and create forms (T32)

Code: `internal/plugin/ui/settings.go`, `eval_draft.go`, `internal/services/pluginsettings.go`;
`panels/SettingsPanel.svelte`, `CreatePanel.svelte`, `CreateResourceDialog.svelte`;
`internal/native/app/draftform.go`. `examples/plugin-node-annotator` has one of each.

**`settings`**: forms over the plugin's settings, one template per plugin, on its settings page.
A plugin without one keeps the form that klados makes of `extensions.settings.schema`.

```yaml
slot: settings
id: settings
blocks:
  - form:
      id: main
      inputs:
        - {id: interval, label: Refresh interval, type: number}
        - {id: useToken, label: Use a token, type: toggle}
        - {id: token, label: Token, type: text, sensitive: true, required: true, when: input.useToken}
      submit: {label: Save, saveSettings: true}
```

1. **An input is the setting of its id.** It begins with what is saved, else with the
   schema's `default`, else with its own.
2. **Saving** goes through `SetPluginSettings`, the one place that saves settings, which
   checks them against the schema. What that has against a setting stands at its
   input. A setting whose input is hidden is removed; one that the form has no input for
   stays.
3. **A secret setting** is one with a `sensitive` input. Only the plugin's program gets its
   value: no template reads it in `host.settings`, no window and no log has it, and the input
   says "Saved. Type to replace it." Left empty it stays. To remove one, hide its input: a
   toggle and `when`, as above.
4. **It does nothing else.** Its panel is about no cluster (`OpenPanel.context` is empty), so
   there is no `data`, `views`, `dialogs`, picker, `host.cluster` or `host.namespaces`, and
   no action but `saveSettings`, `copy` and `external`. The loader says so, and RunAction
   refuses the rest. The plugin needs `permissions.storage`.
5. **Unsaved changes** are asked about before another page of the app, and before a reload.

**`createForm`**: a form in klados' create dialog, beside "YAML", for the kind of its `gvr`.
Example: 4.8.3.

1. **The template proposes, the user creates.** The model has the object that the
   inputs come to as YAML (`draft`), and the dialog shows it beside the form, or below it in
   a narrow window. The dialog's own button creates it, the way of any
   other object: with what the user may do, not the plugin. The form's submit button is
   not drawn. "Check" asks the cluster with a dry run, or says why it cannot be tried, and
   shows the object. What is created after that is what was shown, whatever the form makes
   of it since.
2. **Which side wins.** While the form leads, the YAML follows it and cannot be edited. The
   user takes it over ("YAML", "Edit the YAML"); from then on the form changes nothing of
   it, and leads again only after they agree to lose what they wrote.
3. **The kind** that `apply` makes must be `gvr`, a constant, and the manifest must declare
   `create` on it. The dialog names the kind and whose form it is; the template has a
   label and its blocks.
4. **A `sensitive` input** stands as "•••" in the YAML, and so does whatever else is another
   value because of it (all of `data` when it decides which fields that has). The YAML can
   then be read only, and there is none when it decides over the whole object. klados
   makes the object on the server with the plugin's `apply` (4.10.6), after its question.
   Such an object needs the plugin's permission at that moment too.
5. **`steps`** have their own last button, which goes the way of 4 as well.
6. **Bounds:** an object of at most 256 KiB as YAML, one form that leads.

**What the native client lacks:** creating an object with a `sensitive` value.

---

## 5. The expression language

### 5.1 CEL, and prose with `${}`

- **Expressions are CEL**, evaluated by cel-go on the server, the same
  engine the Projector uses (`internal/realtime/projection/compile.go`).
- **Prose fields** are text. `${expr}` inserts an expression's value, and
  `$${` writes a literal `${`.
- **Formatting inside prose:** numbers, quantities and timestamps are
  formatted as their value types would format them; a `null` becomes "".
- **Cells.** An expression in a list column or a view-table column must also
  compile in the Projector's environment. The template environment is
  therefore the Projector's environment plus panel-only names. The spike
  checked this with `projection.CheckExpr` for all its object expressions
  [spike].

### 5.2 Libraries

All are there, in templates and in the `expr` of a descriptor alike.

| Library | Status | Gives |
|---|---|---|
| `ext.Strings`, `ext.Bindings`, `cel.OptionalTypes` | In the Projector today [code] | `split`, `join`, `format`, `replace`…; `cel.bind`; `?.`, `[?k]`, `or`, `orValue`, `hasValue`, `optional.of` |
| `ext.Lists` | Add | `slice`, `flatten`, `distinct`, `sort`, `sortBy`, `reverse`, `lists.range` [source] |
| `ext.Math` | Add | `math.greatest`, `math.least`, `math.round`, `math.abs`… [source] |
| `ext.Sets` | Add | `sets.contains`, `sets.intersects` [source] |
| `ext.Encoders` | Add | `base64.decode`, `base64.encode` [source] |
| `ext.TwoVarComprehensions` | Add | `all(k, v, …)`, `transformMap`, `transformList` [source] |
| `ext.Regex` | Add | `regex.extract(text, pattern)`, an optional; `regex.replace(text, pattern, by)`, where `\\1` in `by` is the first group. In YAML's double quotes that is `'\\\\1'` [source] |
| Kubernetes `quantity`, `url`, `format`, `semver` | Add, from `k8s.io/apiserver/pkg/cel/library` | `quantity('512Mi')`, `.isGreaterThan`, `.asApproximateFloat()`; `url(...)`; `format.dns1123Label()`; `semver(...)` [source] |
| klados helpers | Add (5.3) | Time, quantities, conditions, tones, formatting, references |

Notes:

- **Versions.** The repo pins cel-go v0.27.0 (`go.mod`). Each `ext` library
  and library version was introduced at a different cel-go release
  [source]. Task T3 confirms each one exists at v0.27.0 before relying on
  it; otherwise it upgrades cel-go.
- **The module path moved.** cel-go now lives at `cel.dev/cel-go`
  (v0.32.0 and later; latest v0.33.4) [source]. That upgrade is separate
  work and not needed here.
- **The Kubernetes libraries.** `k8s.io/apiserver` v0.36.1 is already an
  indirect dependency (`go.mod`). Using its CEL library makes it a direct
  one. Using the Kubernetes libraries means authors who know
  ValidatingAdmissionPolicy CEL already know these functions.

### 5.3 The klados helper library

Every helper is pure and deterministic. None reads `host.now` implicitly.
All of them are available in cells as well, because they need nothing but
their arguments.

**Time**

| Signature | Example | Result |
|---|---|---|
| `toTime(dyn) -> optional<timestamp>` | `toTime(status.?notAfter.orValue(''))` | none for "", null or junk |
| `fraction(start, end, at timestamp) -> double` | `fraction(t(status.notBefore), t(status.notAfter), host.now)` | 0 to 1, clamped; 0 when end ≤ start |
| `seconds(dyn) -> double` | `seconds(spec.interval)` | a duration, a number of seconds, or text like `90m`: what a duration sorts by |
| `formatDuration(duration, int precision = 2) -> string` | `formatDuration(duration('9000s'))` | `"2h30m"` |
| `t(dyn) -> timestamp` | `t(status.notAfter)` | like `timestamp()`, but also accepts Kubernetes' `2026-01-02T03:04:05Z` with or without fractions. With a constant text that is no time, or a second argument, it is a message |

**Quantities** (on top of the Kubernetes `quantity` library)

| Signature | Example | Result |
|---|---|---|
| `cores(dyn) -> double` | `cores('250m')` | `0.25` |
| `byteCount(dyn) -> int` | `byteCount('1Gi')` | `1073741824` |
| `ratio(a, b) -> double` | `ratio(status.used.cpu, status.hard.cpu)` | quantities or numbers; 0 when b is 0 |
| `percent(a, b) -> int` | `percent(3, 4)` | `75` |
| `formatQuantity(dyn, string unit = 'auto') -> string` | `formatQuantity('1536Mi')` | the unit is `auto`, `bytes` (or `binary`), `decimal`, `cpu` (or `cores`) or `count` |

**Conditions**

| Signature | Example | Result |
|---|---|---|
| `condition(obj, string type) -> optional<map>` | `condition(self, 'Ready').?message.orValue('')` | |
| `conditionStatus(obj, type) -> string` | `conditionStatus(self, 'Ready')` | `True`, `False`, `Unknown` or `""` when absent |
| `isTrue(obj, type) -> bool` | `isTrue(self, 'Issuing')` | |
| `readiness(obj) -> map` | `readiness(self).state` | `{state, tone, reason, message}`. `state` is `Ready`, `Reconciling`, `Failed`, `Suspended` or `Unknown`, from `Ready`, `Reconciling`, `Stalled`, `spec.suspend` and the host's polarity maps. It covers Flux, Crossplane, cert-manager and most controllers that follow the conditions convention. An Argo CD Application has none of these: read `status.sync` and `status.health` |
| `conditionTone(map cond, map polarity = {}) -> string` | `conditionTone(row)` | polarity-aware tone |
| `health(status) -> map or null` | `health(status).level` | existing (`projection/health.go`) |

**Tones and formatting**

| Signature | Example | Result |
|---|---|---|
| `toneOf(dyn) -> string` | `toneOf('CrashLoopBackOff')` | `error`. The mapping table below; a `health()` map maps by level |
| `plural(int n, string one, string many = one + 's') -> string` | `plural(3, 'node')` | `"3 nodes"` |
| `truncate(string, int) -> string` | `truncate(msg, 80)` | ends in "…" |
| `humanize(number) -> string` | `humanize(12345)` | `"12.3k"` |
| `time(dyn) -> string` **(1.1)** | `"expires ${time(status.notAfter)}"` | `in 5 minutes`, `3 hours ago`, `just now`: a time in prose, to the minute, `''` without one. The host evaluates the panel again every minute while it is shown, so it needs no `tick`; not in a cell, which is computed when its object changes. A value of its own is better a `time` |
| `t(string key, dyn args) -> string` **(1.1)** | `t('pods.ready', {'n': 3})` | a message of `strings/` in the user's language (11.3) |

`toneOf` (case-insensitive, without the `Init:` before what an init container
is at), the one table that replaces `badgeClass`, `StatusBadge` and the others.
Its code is `internal/tone`, which the native client's list and panels use too:

| Tone | Words |
|---|---|
| ok | running, ready, true, bound, active, available, succeeded, completed, healthy, synced, normal, established, deployed |
| info | pending, progressing, reconciling, issuing, containercreating, podinitializing, updating, scaling, inprogress, and pending with more after it ("Pending Upgrade") |
| warn | warning, degraded, suspended, paused, terminating, uninstalling, unknown, partiallyfailed, outofsync |
| error | false, failed, error, crashloopbackoff, oomkilled, imagepullbackoff, errimagepull, stalled, evicted, missing, notready |
| neutral | anything else |

**Kubernetes**

| Signature | Example | Result |
|---|---|---|
| `ref(string gvr, string ns, string name) -> map` | `ref('core.v1.secrets', metadata.namespace, spec.secretName)` | a ref |
| `refOf(map ownerRefOrTypedRef, string ns = '', string group = '') -> map` | `refOf(spec.issuerRef, metadata.namespace)` | from `apiVersion`/`kind`/`name`, or `group`/`kind`/`name`; the host resolves the GVR. `ns` and, since 1.1, `group` are for a reference that does not say its own: `refOf(spec.sourceRef, metadata.namespace, 'source.toolkit.fluxcd.io')` |
| `controllerRef(metadata) -> map or null` | existing | |
| `selectorString(map) -> string` | `selectorString(spec.selector.matchLabels)` | `"app=web,tier=fe"` |
| `matchesSelector(map labels, dyn selector) -> bool` | `matchesSelector(row.metadata.labels, spec.selector)` | supports `matchLabels` and `matchExpressions` |
| `parseImage(string) -> map` | `parseImage(c.image).tag` | `{registry, repository, tag, digest}` |
| `fromYaml(string) -> dyn`, `fromJson(string) -> dyn` | `fromYaml(data['status'])` | at most 256 KiB of input |
| `toYaml(dyn) -> string`, `toJson(dyn) -> string` | | stable key order |
| `dig(dyn, string path) -> optional<dyn>` | `dig(self, 'spec.template.spec.containers[0].image')` | for paths built from settings; use `?.` otherwise |

**Lists** (macros, besides `ext.Lists`)

| Signature | Example | Result |
|---|---|---|
| `list.countBy(x, key) -> map<string, int>` | `results.countBy(r, r.result)` | `{'pass': 40, 'fail': 2}` |
| `list.groupBy(x, key) -> map<string, list>` | `taints.groupBy(t, t.key)` | |
| `list.sumBy(x, number) -> double` | `items.sumBy(i, cores(i.cpu))` | |

### 5.4 `let`

`let` binds names once per scope: the template, a block, or a row.

```yaml
- table:
    rows: "status.?inventory.entries.orValue([])"
    paged: true
    let: {p: "row.id.split('_')"}        # once per row, not once per column
    columns:
      - {label: Kind, value: {text: "let.p[3]"}}
      - {label: Name, value: {ref: "{'group': let.p[2], 'kind': let.p[3], 'namespace': let.p[0], 'name': let.p[1]}"}}
```

This answers the spike's 1.27 ms for 200 rows, where each row split its
inventory id four times, once per column [spike]. That the cost drops
roughly in proportion is [inferred].

### 5.5 Before and after

| Spike expression | With this section |
|---|---|
| `cel.bind(r, status.?conditions.orValue([]).filter(c, c.type == 'Ready'), size(r) == 0 ? 'Unknown' : r[0].status == 'True' ? 'Ready' : r[0].?reason.orValue('') == 'Progressing' ? 'Reconciling' : 'Failed')` plus the same again for its tone | `badge: readiness(self).state`, `tone: readiness(self).tone` |
| `cel.bind(nb, int(timestamp(status.notBefore)), (double(int(host.now)) - double(nb)) / double(int(timestamp(status.notAfter)) - nb))` | `timeRange: {start: status.notBefore, end: status.notAfter}` |
| `{'gvr': spec.issuerRef.?kind.orValue('Issuer') == 'ClusterIssuer' ? 'cert-manager.io.v1.clusterissuers' : 'cert-manager.io.v1.issuers', 'namespace': …, 'name': …, 'text': …}` | `refOf(spec.issuerRef, metadata.namespace)` |
| `status.?conditions.orValue([]).exists(c, c.type == 'Issuing' && c.status == 'True')` | `isTrue(self, 'Issuing')` |
| `{'Ready': 'ok', 'Issuing': 'info', 'Failed': 'error'}[?x].orValue('neutral')` | `toneOf(x)` |

### 5.6 Limits

| Limit | Value | When it is hit |
|---|---|---|
| Cost of one expression that can be a cell | 1,000 (the Projector's `DefaultCostLimit`) | The value is in its error state |
| Cost of a panel-only scalar expression | 10,000 | same |
| Cost of an expression that builds a list (`rows`, `repeat`, `chips`, `options`, `nodes`), and of a `let` of the template, which may be one | 100,000 | The block is in its error state |
| Cost of a paged `rows` expression | 1,000,000 | same |
| Work of one cell expression (the data its calls handle, 3.12) | 1,048,576 units, about 1 ms | The value is in its error state |
| Work of one panel expression | 33,554,432 units, about 30 ms | same |
| Cost of one whole panel evaluation, the arguments of its data sources and views included | 2,000,000, with 40 units of work counting as one of cost | The panel shows "This view is too expensive to draw", naming the plugin. After 3 such evaluations in a row the template is switched off until the plugin is reloaded, and the plugin page shows why |
| Time of one whole panel evaluation | 20 ms of wall time, twice as much after each one that was late, up to 640 ms | It says nothing about the template, as a busy machine does it too, so it is never switched off for it. The panel is `STALE` or `LOADING` and tried again after 0.1 s, then after twice as long each time, up to a minute, whatever changes; after 6 in a row it says that it is slow. One that is done but took more than 20 ms is followed by a rest of ten times as long |
| Expression length | 4,096 characters, with the parameters of a fragment in it (3.9) | Load error |
| Expressions per template (after fragments) | 1,000 | Load error |
| Parser recursion | 32 (`cel.ParserRecursionLimit`) | Load error |
| Parts of an expression, macros expanded | 10,000 (every expression, the Projector's too) | Load error |
| Depth of the lists, maps and optionals an expression builds | 24 (every expression) | Load error |
| Work of checking an expression's types: the overloads tried times the type variables found, halved | 10,000,000, one or two seconds at the most (every expression); 30 KB of ordinary conditions is a fifth of it. A plugin's list columns together: twice that | Load error; for the columns of a manifest or descriptor, the plugin does not load |
| Elements of a template, fragments expanded | 50,000 | Load error |
| Rows of a paged table | 10,000 kept, 200 in a window | It says that the rest is not shown |
| Going through a paged table's rows, for an order and for a search each | Cost 4,000,000, 16 MiB | Sorted and searched pages leave out the rows from there on, and say so (4.6.1) |
| YAML of a createForm's object | 256 KiB | The dialog says why there is none (4.19) |
| Entries of one list that a window asks for | 2,000 | It says how many there are, and offers no more (4.2.1) |
| Filter of a `lookupAll` | 100,000 an object; 2,000,000 and 64 MiB a pass; 20,000 objects | `sources.<name>.complete` is false, and the view says why (3.4.1) |
| Nodes in a resolved model | 5,000 | Content past the limit is cut, with a notice |
| Resolved model size | 512 KiB of JSON | same |
| One string in the model | 64 KiB (`diff`: 1 MiB) | Truncated with a notice |
| One text of `code`, all of a panel's long ones | 1 MiB, 4 MiB; in the model 16 and 128 KiB | Fetched when it is shown (4.4.7); past 1 MiB truncated with a notice |
| Queries of metrics | 3.4.2 | It says so |
| Markdown | 32 KiB unless `maxLength` says more, 12 levels, and what it takes goldmark (4.4.2) | Cut with a notice; shown as it is written |
| Template file | 256 KiB; 2 MiB and 256 files of templates and fragments per plugin, what includes of values and actions put in included | Load error |

- **Static estimates.** At load, `Env.EstimateCost` with a size estimator
  (lists assumed at their caps) flags expressions whose worst case exceeds
  their limit. This is a warning, not an error, because the estimates are
  pessimistic [source].
- **Cancellation.** The deadline stops an evaluation inside a loop and
  between calls when the panel's time runs out (3.12).

### 5.7 Errors at run time

- A failing expression puts its own element in the error state (4.2) and
  nothing else.
- **One mistake in a `let` is told once.** The first element that reads the let has the
  whole of it, with its place; every other one says `let.<name> failed` and that place. A
  let that only reads the failed one is no failure of its own, nor is an expression that
  does. The same of a data source: the first that reads it stands for all.
- Each distinct failure is logged once per (template, expression, error
  kind) at WARN, with the plugin, the template file and the line. The plugin
  page lists it under "Problems", with a count.
- Guarded expressions do not fail, because the loader folds guards (3.10).

### 5.8 Validation at load

The loader runs all five passes and reports every problem in one list. It
continues past schema errors where a subtree is still well-formed, so a
file is not fixed in two rounds as in the spike.

1. **YAML** with positions. A YAML 1.1 surprise (`label: N` read as
   `false`) is caught by the schema and reported with "quote it".
2. **JSON Schema** (`schemas/ui.v1.json`): every error with a JSON pointer
   and a line and column.
3. **Expressions**: compiled in their scope; a name used outside its scope
   names the rule.
4. **References**: data, view, dialog, command and fragment names; icon
   names; asset paths; `on*` action kinds allowed in that place.
5. **Permissions**: every GVR a template reads or changes has the verb in
   `permissions.resources`.

Messages, as the plugin page and `klados plugin check` show them:

```
ui/kustomization-tab.yaml: 4 problems
  12:9   /blocks/0/fields/items/1/value: needs exactly one of: badge, bool, chips, …, time
  27:17  /blocks/2/table/columns/0/value/text: `input` is only bound inside a form or next to a live form
  41:5   /blocks/4/actions/0/patch: patch needs the "patch" verb on kustomize.toolkit.fluxcd.io/v1 kustomizations; add it to permissions.resources
  52:13  /views/sources/gvr: source.toolkit.fluxcd.io.v1.gitrepositories is not in permissions.resources (needs list and watch)
```

A template that fails to load is skipped. The rest of the plugin loads,
and the plugin page shows the plugin as "loaded with problems".

### 5.9 Helper notes

Decisions T3 and T4 took where 5.2 and 5.3 were open, ambiguous or wrong
[code: `internal/celenv/`].

- **Versions.** Every library of 5.2 exists at cel-go v0.27.0; each `ext`
  library is taken at its latest version there. No upgrade. The Kubernetes
  libraries come from `k8s.io/apiserver/pkg/cel/library` v0.36.1, now a
  direct dependency. It brings in feature gates, `component-base` metrics,
  the Prometheus client and OpenTelemetry trace. The headless binary grows
  from 140.6 MB to 144.7 MB.
- **Two layers, one environment.** Planning a program costs time in
  proportion to the functions its environment declares. The core layer is
  the Projector's environment before this work. An expression that calls
  only core functions, which is every built-in and printer-column
  expression, compiles there unchanged. Anything else compiles against the
  full environment (`Env.Parse`). Authors see one environment. The namespace
  of a namespaced call (`math.`, `sets.`) is not a field that a cell reads.
- **`bytes` is `byteCount`.** `bytes(string) -> bytes` is CEL's conversion,
  and a `bytes(dyn) -> int` overload collides with it.
- **Arguments are `dyn`** where 5.3 gives a type a template value cannot
  promise: `fraction`'s three, `plural`'s count (any number; `1.0` is
  singular), `conditionTone`'s condition. Optionals are read through: an
  empty one is null.
- **Time.** `t` and `toTime` read timestamps, RFC 3339 strings with or
  without fractions or an offset, and ints of Unix seconds. A string with
  an offset is the same instant in UTC. `formatDuration` uses d, h, m and s
  and drops zero units (`3601s` is `1h`). Below a second it writes Go's form
  (`250ms`), and a precision below 1 counts as 1.
- **Quantities.** Kubernetes' parser caps a quantity at 2^63-1 (`8Ei`).
  `byteCount` rounds a fraction up, as Kubernetes does. `percent` truncates
  toward zero, like integer division, and is not clamped. `formatQuantity`
  units are `auto`, `binary` (`1.5 GiB`), `decimal` (`1.5 GB`) and `cores`
  (`250m`, `1.5`). `auto` picks by the quantity's suffix: binary, decimal,
  or cores for none or `m`.
- **Conditions.** `condition`, `conditionStatus`, `isTrue` and `readiness`
  accept the object, its `status`, or the conditions list. `readiness`
  takes the first match of: `spec.suspend` (Suspended); `Stalled=True`
  (Failed); `Reconciling=True` (Reconciling); `Ready`. `Ready=True` counts
  as Ready unless a negative-polarity condition is True or another
  positive-polarity one is False (Crossplane's `Synced=False`); that is
  Failed. `Ready=Unknown`, or `False` with reason `Progressing`,
  `ProgressingWithRetry` or `Reconciling`, is Reconciling; any other
  `False` is Failed. Without a `Ready` condition, `health()` decides:
  healthy is Ready, unhealthy Failed, progressing Reconciling. Otherwise
  the state is Unknown. Tones: ok, info, error, warn, neutral.
- **`conditionTone`.** Polarity values are `positive` (the default),
  `negative` and `progressing`. Types missing from the map take the host's
  maps (`health`'s). An `Unknown` status is `warn`, consistent with
  `toneOf('Unknown')`. A progressing condition that is False is `neutral`,
  but `error` for a rollout that does not get on (`Progressing=False` with
  reason `ProgressDeadlineExceeded` or `ReplicaSetCreateError`), which
  `health()` calls unhealthy, too.
  This differs from the spike's table, which gave `error` for
  `Issuing=False` and `neutral` for Unknown.
- **`toneOf`** also maps bools (`true` ok, `false` error), a `health()` map
  by its level, and a map with a `tone` (`readiness()`) by that tone.
- **Formatting.** `truncate`'s n counts the "…", and n below 1 gives "".
  `humanize` uses k, M, G, T, P, E.
- **Kubernetes.** `ref` gives `{gvr, namespace, name}`. `refOf` gives
  `{apiVersion | group, kind, name, namespace?, text}`; it also accepts
  `apiGroup`, the reference's own `namespace` and group win over the arguments, and
  it adds no other defaults. The host resolves the GVR and the scope. Many custom
  resources omit the group of what they name (`sourceRef` of Flux, `issuerRef` of
  cert-manager): without the third argument that is a kind of the core group, which no
  cluster has, and it is drawn as plain text. Beside `kinds` it can be left out.
  `selectorString` and `matchesSelector` also take a selector string. A
  null selector matches nothing and `{}` matches everything, as in
  Kubernetes. `parseImage` defaults the registry to `docker.io` (the
  repository is kept as written, with no `library/`). The tag is `latest`
  when there is neither a tag nor a digest.
- **Data.** `fromYaml` reads YAML 1.1 scalars, as kubectl reads manifests
  (`y` is true). It reads the first document only, and "" gives null.
  `fromJson` keeps integers as ints. `toJson` and `toYaml` sort keys,
  write timestamps as RFC 3339 strings and do not escape HTML. `dig`
  paths look like `a.b[0]['c.d']`; a malformed path is an error.
- **List macros** expand to `list.map(...)` plus one folding call, so
  their cost is the comprehension's. Keys are strings: strings as they
  are, numbers and bools as written, null as "". Any other key is an
  error. `sumBy` adds ints, uints and doubles only.
- **Errors.** No helper panics. A helper that cannot do its work returns a
  CEL error that names it, and the element goes to its error state (5.7).
  Absent input is not an error: it gives an empty optional, "", false or
  Unknown.
- **Costs.** Every helper declares a base cost plus a cost per unit of
  input size, for both the checker's estimate and the run-time tracker
  (`helpers.go`), and a bound of its work (`work.go`, 3.12). Every other
  function keeps cel-go's cost, in the Projector and in templates, so
  `spec.hosts.join(', ')` costs 3 whatever it joins; its work, about 60,000 units for 600
  hostnames, counts against the 1,048,576 of a cell.
- **`optMap` and `optFlatMap`** bind what they are called on once. cel-go's
  copy it, so a chain doubled at every link.
- **Compile time.** The type checker compares the types an expression builds
  over and over, so those are kept small: a literal's computed key is of
  unknown type (`{x: x}` had a type twice as large as `x`'s, and a chain of
  sixteen took seconds), and the depth is limited (5.6).
- **Errors do not write out values.** A list or map where a string, a key or
  an optional belongs is named by its type; cel-go wrote it whole, in Go's
  map order, into the message.
- **Keys.** A map with two keys that are the same as text (`{1: a, '1': b}`)
  is an error wherever it is written as JSON or YAML.
- **`controllerRef` and `health`** now also accept map literals.
- **`self` in cells** is the whole object, as in a panel, without the output of plugins.

---

## 6. Data functions, commands and operations

The Wasm side computes data and performs commands. It never draws.

### 6.1 Data functions

**Declaration** in the manifest:

```json
"extensions": {
  "data": [
    {"name": "clusterHealth", "timeout": "250ms", "dependsOn": "none", "refresh": "30s"}
  ]
}
```

| Field | Type | Default |
|---|---|---|
| `name` | identifier | required |
| `timeout` | duration, at most 2 s | 250 ms, like enrich |
| `dependsOn` | `none`, `object` | `none`. With `object`, the function is told the target object, and a change to it makes the result stale |
| `refresh` | duration ≥ 10 s | none |

**ABI.** This adds one optional export, `plugin_data(ptr, len) -> u64`,
packed like `plugin_enrich`. A module without it loads as before, so ABI
stays 2.

```
request:  {"fn": "clusterHealth", "context": "<id>", "contextName": "prod",
           "target": {"gvr": …, "namespace": …, "name": …, "uid": …, "resourceVersion": …},   // dependsOn: object, else null
           "args": {...}, "settings": {...}}
response: {"data": <any JSON>}  or  {"error": "message"}
```

- **Result size:** at most 256 KiB. Larger results are a soft failure
  (breaker rules as for enrich).
- **Cache key:** (plugin, fn, context, target `uid` when
  `dependsOn: object`, canonical args). The result is shared by every
  panel, window and serve client with that key. All that the function is told is
  in it, so no panel gets what was computed for another object: a function
  without `dependsOn: object` is told no target.
- **Computed only while a panel needs it.** Evaluation is lazy, and the
  cache entry is dropped 60 s after the last panel using it closes.
- **Invalidation:**
  - the host method `ui.invalidate({fn?, args?})`, debounced 250 ms;
  - target change (`dependsOn: object`);
  - `refresh` while subscribed;
  - a change to the plugin's settings;
  - plugin reload; cluster disconnect.
- **While recomputing**, the old result stays visible. It is marked stale
  after 2 s.
- **Scheduling:** on the plugin's executor, ahead of background enrichment
  (as inline calls are today, `REALTIME_REDESIGN.md` 6.5 "As built"). One
  call per key is in flight at a time.
- **Failure:** the blocks that read it show their error state with the
  message and the plugin's name. The last good result stays, marked stale.
  Timeouts and traps degrade the plugin as today.
- **Permissions:** a data function reads through the host API under the plugin's
  permissions, as enrichers do. It writes nothing: nobody clicked. Showing its
  result needs no permission.

**As built (T17).** `internal/plugin/datafn.go` (`DataFunctions`), one for all
plugins; the panel manager follows it (`ui/panel/functions.go`) as it follows an
object: a change only pokes the panel, and no panel waits for a guest.

| Bound, for one plugin | | Past it |
|---|---|---|
| Time of a call | `timeout`, at most 2 s; its calls of the cluster end at three quarters of it | the guest is stopped, which degrades the plugin; a slow cluster is only an error of the function |
| Calls at a time | 1 | the others wait; the one that is due the longest is next |
| Calls | 10 a second, and it rests after each for as long as that took | they wait. When one has waited 15 s, the plugin's page says so |
| Result | 256 KiB of JSON | the function's error; five within a minute degrade the plugin, as malformed answers do |
| Arguments | 64 KiB of JSON | the source's error; it is not called |
| Results | 512, and 32 MiB in memory | what nobody reads makes room, the oldest first; then the new one is an error |
| `ui.invalidate` | applied 250 ms after the first; 64 different ones until then | everything of the plugin counts as out of date |

- **Computed while a window shows a panel that reads it.** Hidden panels cost
  nothing, also with `refresh`. A result is kept for 60 s after the last panel, but
  not one that a panel of a Secret or a ConfigMap read, also when the function was not
  told of the object but given something of it as an argument.
- **Computed anew** also when the cluster is back after an outage, and after a
  failure: after 10 s, then after twice as long each time, 5 minutes at most.
  What a function read with `k8s.list` is not followed: a plugin that wants
  its result to follow the cluster watches it, and calls `ui.invalidate`.
- **`ui.invalidate` within a data function is refused**, and so is a change of the
  plugin's settings (`settings.set`, or the storage key `settings`), or it would run for
  good.
- **While there is no newer result** the last one stays. After 2 s its values are
  marked stale and the panel is `STALE` with the reason: that it is being computed, or
  the function's message. Without any result the block is pending, or an error that
  names the plugin. Equal results change nothing on a panel.
- **A plugin that was stopped** ends its panels with the reason, like any plugin
  that does not run. A reload begins with no results; the panels go on pending
  until the new module has computed them.
- **The first failure** of each function, and that a plugin wants more calls than it
  gets, are on its page and in the log, without what the function said, which may quote
  an object. The time and size of every call are in the
  log at DEBUG.
- **A module without `plugin_data`** loads as before. Its sources are unavailable,
  and say that it must be rebuilt.

**Go SDK:**

```go
sdk.RegisterData("clusterHealth", func(req sdk.DataRequest) (any, error) {
    nodes, err := sdk.K8s.List("core.v1.nodes", "")   // of the panel's cluster
    if err != nil { return nil, err }
    return summarise(nodes), nil       // {ready, total, taintKeys: [{key, effects, count}]}
})
// elsewhere, after a watch event:
sdk.UI.Invalidate("clusterHealth")
```

### 6.2 Commands

**ABI.** One more optional export, `plugin_action(ptr, len) -> u64`,
returns a result. `plugin_command` stays for old modules.

```
request:  {"id": "renew", "invocationId": "a1b2…", "context": "<id>", "contextName": "prod",
           "target": {"gvr", "namespace", "name", "uid", "resourceVersion"},
           "args": {...}, "input": {...form values...}, "settings": {...},
           "operation": {"id": "...", "step": 3, "cancel": false}}           // from the second call of an operation, 6.3
response: {"status": "ok" | "error" | "sent" | "running",
           "message": "...", "fieldErrors": {"inputId": "..."},
           "data": <≤ 64 KiB, bound as `result` in onSuccess>,
           "refresh": ["clusterHealth"],
           "operation": {"id": "...", "message": "...", "fraction": 0.4, "next": "2s"}}
```

**Context and target.**

- The command runs on the panel's cluster, by context id. This fixes "acts
  on the first connected cluster" (`PLUGIN_ARCHITECTURE.md`, audit H7).
- The host checks that the target exists before calling, and passes its
  `uid` and `resourceVersion`.
- A palette command with `target: picker` gets the picked object.

**`mutates` is enforced, not just declared.**

- **`mutates: false`.** Every write host call is refused for that
  invocation, and for the watches it starts, on any cluster ("k8s.create
  refused: the command was declared to change nothing (mutates: false)"). So a
  non-mutating command makes no change itself. It may still leave something in
  its memory or storage, on which a watch that it started in `plugin_init`
  acts later, with the plugin's own permissions and held to read-only mode. It
  runs on a read-only cluster with no confirmation.
- **`mutates: true`.** The command is disabled on a read-only cluster
  before it is invoked (4.2). Each write is still checked on the server,
  as today (`KUBECONFIG_IDENTITY.md` task 7).

**A refused write is never shown as success.** The host records every write
host call made during an invocation (`k8s.create`, `k8s.update`,
`k8s.delete`, the new `k8s.patch`, `exec.open`) and its outcome. Then it
sets the final status itself:

| What happened during the call | Status the UI gets |
|---|---|
| Any write refused for read-only mode or a missing permission | `refused`, listing the refusals, **whatever the guest returned** |
| Guest returned `error` | `error` with its message and field errors |
| A write failed with an API error, and the guest returned `ok` | `ok`, plus a warning line "1 write failed: <error>". The guest may have handled it, for example by retrying a conflict |
| Old module (`plugin_command` only) and no write refused | `ok` with the toast "<label>: sent", not "done", because the host cannot know |
| Guest returned `ok`, no failures | `ok` |

**Deadline:** 10 s per call, as today.

**As built (T18).** `internal/plugin/action.go` runs the command,
`internal/services/plugin_writes.go` has its writes and what they come to. RunAction
does all the rest, as for any effect (4.10.5).

- **The target** is resolved, checked and held as that of any action: its UID is
  the one the user saw. Every `k8s.update`, `k8s.delete` and `k8s.patch` that names
  it, in whatever version of its kind, goes out with that UID, so it never changes
  another object of the name. A shell cannot be held to a UID: the pod is looked at
  just before. A target that is not the view's object or row needs `get` on its kind,
  because the command is told that it exists.
- **Every write is noted before it is sent**, whatever became of it: done, refused,
  failed, or its answer lost. The result goes by that and not by what the guest says:

  | What klados saw | Result |
  |---|---|
  | An answer was lost | `uncertain`: "Changed web (pods). No answer came to this, which may still take effect: deleting db (pods)" |
  | The guest was stopped, or its answer is malformed or too large | `error`: "Changed web (pods). It ended early: …", or "…; nothing was changed" |
  | Something was refused, nothing was changed | `refused` (`readOnly` or `permission`) |
  | Something was refused, something was changed | `error`: "Changed web (pods). But this was refused: …" |
  | The guest says `error` | `error`, "The plugin says: …", and its field errors |
  | The guest says `ok` | `ok`. The toast begins with what klados saw: "Deleted db (pods); changed 5 deployments: a, b, c and 2 more. But this failed: … The plugin says: …", or "Nothing was changed. The plugin says: …" |
  | The guest says `sent`, as the SDK does for a command of the palette (`OnCommand`) | `sent`, with what klados saw until then |

  The verb, kind and name are those of the call that klados makes, not of anything else
  in the guest's request. A label or a message is never in klados' own words, and a
  label among them is quoted.

- **`refused` only when nothing was changed**, unlike the table above: RunAction
  promises that of it, and lets the same click run again.
- **An outage or a caller who leaves** ends the calls of the guest, not the guest,
  which would degrade the plugin. No write goes out after the answer, also not one that
  was waiting for the cluster when the answer was given (`plugin.Writes.Close`, which
  the cluster's gate asks last). With nothing
  sent the result is `error`, "nothing was changed", and not `refused`: the guest did
  run, and the same click must not run it twice. A call that gets no answer ends at
  three quarters of the 10 s, so that the guest can still say so.
- **A command that waited 10 s for its plugin** is `refused` (`busy`), and does not
  run later.
- **`mutates: false`** is refused by the host API and again by the cluster's gate
  (`cluster.ReadsOnly`). It holds for the watches it starts and for the data
  functions that it has called again. Nothing can tell what of the guest's memory
  or which of its goroutines it left behind. So what comes by itself, an enricher or a
  data function, only reads, and so do the watches that it starts ("k8s.delete refused:
  an enricher only reads"; the log names the plugin and the call). What is left is a
  handler of a lifecycle event, or of a watch from `plugin_init` or a mutating command:
  it acts on what was left behind as it always could, held to read-only mode. That is
  why the question says what klados refuses while the command runs, and no more.
- **`data`** is an object of at most 64 KiB. In `onSuccess` it is `result`, as any
  object is seen: without managed fields, a Secret's values or a `plugins` field.
- **At most 1,000 writes** for one command; the next ones are refused.
- **The names of `refresh`** are data functions, as in `ui.invalidate`: the plugin
  does not know what a template calls its sources.
- **`k8s.create`, `k8s.update`, `k8s.patch` and `k8s.delete`** send what a template's
  action may send, the same way (4.10.6; one function, `limits`), under the field manager
  `klados-plugin-<name>`. All but a create read the object just before, and change only
  that one.
  - *An update* is compared with the object as it is, and has the limits of the merge
    patch between the two: what stays as it is may be sent back. It goes out with the
    version it was compared with; with another `resourceVersion` it is refused, as by the
    cluster. What it leaves out of the metadata stays, and so does the status, but labels,
    annotations, finalizers and owners that are missing are removed, as by the API
    server, so the last two must be there.
  - *A create* sets no metadata but name, namespace, labels and annotations, and no
    status.
  - *A patch and an update* answer with the object only when the plugin may `get` it.
- **A module without `plugin_action`** loads as before. Its commands run as those of
  the palette, and one that has a target, arguments or form values is `unsupported`.
- `running` begins an operation (6.3). In `onSuccess` of one only `toast` and
  `refresh` count: when it ends, the user may be anywhere.
- `field_errors` is in the RPC's answer (`PluginRunActionResponse`); the `$api` facade does
  not pass it on yet, which belongs with the forms (T29).

**Audit.** Every invocation of a mutating action, host-performed or Wasm,
is logged at INFO with:

- plugin, action, target and context;
- for patches, the changed paths; for commands, what they sent, each with verb, kind,
  namespace and name, and the number of each verb beyond the first 20;
- the outcome.

Besides, the host logs every write of a plugin (`plugin write`), also of the
palette's commands and of watches.

A command of the palette asks nothing. One that got no turn in 10 s did not run, and
the user is told so.

The plugin page keeps the last 100 entries as "Recent actions" (4.10.6).

**New host method `k8s.patch`** `{context?, gvr, namespace, name, type, body, subresource?}`.
It needs the `patch` verb and is refused on a read-only cluster. Plugins
can then do what `patch` actions do without a full update.

### 6.3 Operations: long work without blocking the executor

The first step is what the user clicked on. The steps after it change a cluster
only with `permissions.backgroundWrites` (docs/PLUGIN_ARCHITECTURE.md, "Consent").

A plugin may need work that takes longer than one 10 s call: a drain, a
batch of evictions, a wait for a controller. The executor must not be held,
because enrichment shares it.

1. The command returns `status: running` with `operation: {id, message,
   fraction?, next}`.
2. The host shows a progress toast with Cancel, and lists the operation on
   the plugin page.
3. After `next` (at least 1 s), the host calls `plugin_action` again with
   `operation: {id, step}`. Each step is an ordinary call with its own
   10 s deadline. Enrichment runs in between.
4. The operation ends when a step returns `ok` or `error`. The host limits
   an operation to 30 minutes and 1,000 steps.
5. **Cancel:** the host makes one more call with `cancel: true` so the guest
   can clean up, then stops. Cancel takes effect between steps, never in
   the middle of one.
6. **App quit:** running operations are abandoned and logged. State that
   must survive belongs in the plugin's storage.

Writes made in any step follow the rules of 6.2, and a refusal in any step
ends the operation as `refused`.

**As built (T19).** `internal/plugin/operation.go` (`Operations`) calls the plugin,
for how long and how often; `internal/services/pluginaction_operation.go` decides what
it may do and says what it came to. RunAction answers `running` with the operation's id,
once the first call did; everything before that is as for any command, the question
too. A palette command (`plugin_command`) has no answer, so it begins none.

| Bound | | Past it |
|---|---|---|
| Time | 30 minutes, outages included | it ends |
| Calls | 1,000, and 10 s for each as for any command | it ends; one that does not return is stopped, which degrades the plugin |
| Between two | `next`, 1 s at least | |
| Of one plugin | 4 at a time | the fifth ends at once, with what its first call did |
| Of all plugins | 16 at a time | the same |
| Share of the executor | one step at a time for all operations of a plugin, then a rest for as long as it took | they wait. So enrichers and data functions have at least half |
| Writes | 1,000 for the whole operation; a kind, namespace or name of 1 KiB, as for any command | the next ones are refused, which ends it |
| Text | 300 bytes of `message` are kept; 256 KiB an answer | an `error`; five within a minute degrade the plugin |
| The same action on the same object | once at a time | the click is `refused` (`busy`) |
| Ended ones | the last 20 of all plugins are listed, until klados ends | the oldest is forgotten; the log has them all |

**How it ends**, and what the user reads. The first word is what klados saw it do, in
all steps together, as for a command: "Changed 3 nodes: a, b, c. …".

| What happens | Status | Last call (`cancel: true`) | |
|---|---|---|---|
| The plugin says `ok`, `sent` or `error` | that | no | `ok`: the toast and the refresh of `onSuccess`. Field errors are not shown |
| Cancel | `cancelled` | yes, it may write | takes effect after the step in progress; if that says that it is done, it is done |
| 30 minutes, 1,000 calls, too many operations | `error` | yes, it may write | "It ended early: …" |
| A write was refused, in any step | `refused` when nothing was changed, else `error` | yes, it may write what it may | |
| The cluster turns read-only | the same | yes, its writes are refused | within half a second, also while it waits. One with `mutates: false` goes on |
| The cluster is disconnected | `error` | yes, it can write nothing | the calls of the step in progress end at once |
| The cluster does not answer | it waits (`waits`), and goes on when it does | | no step begins meanwhile |
| The plugin is disabled, uninstalled, updated or reloaded, which is also how its permissions change | `error` | no | unloading waits for the step in progress, whose calls end at once |
| A step traps or does not return | `error` | no | with all operations of the plugin |
| klados ends | `error`, in the log | no | nothing begins again after a start |
| The answer to a write was lost, whatever else happened | `uncertain` | | "No answer came to this, which may still take effect: deleting b (pods)" |

- **The answers** besides `running` are those of a command. The `id` is the plugin's
  own; that of the first answer comes with every call, and may be missing:
  `invocationId`, target, arguments and form values are the same in all of them too.
  `refresh` counts in every answer. `fraction` is held to 0 to 1.
- **The last call** is for cleaning up. Its `message` is shown after klados' words, and
  whatever else it answers is not followed.
- **Nobody is left alone with one.** When a click was answered before the plugin said
  that it goes on (the cluster went down meanwhile), no operation begins: the plugin
  gets the last call, and can write nothing in it.
- **The log** has a line `plugin action` for the click, with `result=running`, and one
  `plugin operation` for the end, both with the operation's id; the last names what was
  written. "Recent actions" has only the end.

**For a frontend.** `PluginService.Operations()` lists those of all plugins, the
newest first (`services.Operation`), and `CancelOperation(id)`, which one that is
`whole` refuses (no Cancel is shown for it); over the wire
`ListOperations` and `CancelOperation`. The event `plugin:operations`, without a
payload, says that something changed: read the list again. `label` and `message` are the
plugin's words and must look it; `title`, `cluster`, `target`, `did`, `waits` and
`result` are klados'.

- *Web:* a card for each at the bottom right, above the toasts (`PluginOperations.svelte`),
  in the main window and on every page of it: progress, what was changed, Cancel, then the
  result. What went well leaves after 10 s, the rest when it is dismissed. Every window
  and every client of `serve` shows them, because each may cancel them; one that ended
  before a window opened is only on the page of its plugin, which has the last five. A
  screen reader hears of the beginning and the end, and finds the rest at the progress
  bar.
- *Native*, when it runs plugins: for the status `running` say nothing at the control
  (the action is over, and it is `busy` until the operation ends); follow
  `plugin:operations` with `AppService.On`, and read `Operations()` then and at the
  start; draw a card for each that runs, on every screen, with Cancel; keep the result until
  it is dismissed, unless it is `ok`; announce beginning and end once.

**Go SDK (T20).** `sdk.OnOperation` keeps what the plugin needs between two calls in a
closure, and forgets it with the last:

```go
sdk.OnOperation("check-nodes", func(req sdk.ActionRequest) (sdk.StepFunc, error) {
    names, err := uncheckedNodes()
    if err != nil { return nil, err }
    total := len(names)
    return func(s sdk.Step) (sdk.Outcome, error) {
        if s.Cancelled {                       // the last call, whatever the reason
            return sdk.Done(sdk.ActionResult{Message: fmt.Sprintf("%d of %d nodes are left", len(names), total)}), nil
        }
        if len(names) == 0 { return sdk.Done(sdk.ActionResult{Message: "Every node is marked"}), nil }
        if err := mark(names[0]); err != nil { return sdk.Outcome{}, err }
        names = names[1:]
        return sdk.GoOn(sdk.Progress{Message: "Next: …", Done: total - len(names), Total: total}), nil
    }, nil
})
```

The first step runs in the first call, so what is done at once is an ordinary command.
The zero `Outcome` is a `Done`: what was forgotten ends the operation and does not go on
for good. It needs `minHostVersion` 2.2.0; an older klados answers "it began an
operation, which this klados does not run yet" after the first step.
`examples/plugin-node-annotator` has the whole of it ("Check all nodes").

`schemas/host_api.v1.json` is held to what goes over the wire by `TestHostAPISchema`,
which `ci:plugin-types` runs: every request and answer of `plugin_action`,
`plugin_data` and the host calls of a plugin built with the SDK.

---

#### 6.3.1 klados' own operations (as built)

klados' own templates have no module. In its place they have code of the binary
(`internal/services/pluginaction_drain.go`), which `builtin.Commands` and
`builtin.Functions` name: commands, which are effects of RunAction like the others
(4.10.5), with their own words in the question, and data functions behind the same
engine as a plugin's (6.1). No plugin can have either.

The Drain tab of a node is the one that uses them. `drain` starts the
`DrainService`'s drain as an operation: the click is answered `running`, every
window sees it where operations are, and it is cancelled there or on the tab. All
that is sent goes the way that it did before, so read-only in the middle, an
outage, a second drain of the node and an eviction that got no answer are what
they were (`internal/services/drain.go`).

The tabs of a Helm release (`helm-*.yaml`, `internal/services/pluginaction_helm.go`) have
`helmRollback`, `helmUninstall` and `helmTest`. The dialogs of the first two say what
happens to which object, and are the question: of klados' own commands RunAction asks
only what the template does. Each says which revision its dialog was about, and is
refused (`changed`) when the release has another one by then. Helm cannot stop them
halfway, so their operations are `whole`: they have no Cancel. Cancelling the tests
deletes their pods. klados that ends in the middle leaves the release `pending-rollback`
or `uninstalling`, as the `helm` command would, and the page says so at the next start.
A connection that is closed meanwhile ends the action. If klados makes another one, as
after a change of the kubeconfig or of TLS verification, a rollback is marked as failed.

- What happens to an object goes by the manifests and by what the cluster has: one that
  somebody deleted is created, one that is there already is changed, and on a rollback
  the policy to keep it is read from the object, as Helm does.
- klados changes objects as the field manager `helm`, so that it and the `helm` command
  can go on where the other was. What others own (an edit by hand) stops a rollback with
  a conflict, unless the user chooses to overwrite it.
- A rollback keeps 10 revisions as the `helm` command does, or as many as there are if
  that is more, and all if none was ever deleted: the limit that a release was installed
  with is recorded nowhere. Who may not delete Secrets keeps all.
- Nothing that a Secret in a manifest or a hook holds is in an answer, a description of a
  revision or the log (`helm.Redactor`): the API server quotes values in its errors. The
  notes of a chart are shown as the chart wrote them.

- **What is lost is said first.** The tab lists the pods whose `emptyDir` data an
  eviction deletes, and offers to leave them on the node. The question names them
  again, from a list made at the click; when another pod has such data by the time
  of the yes, klados asks again.
- **What would stop it** before the first eviction, as a pod without a controller,
  stands on the tab too.

A form's first change gives its window an evaluation of its own. A click on what
was on screen until then is about that one: it is not refused as of a view that was
closed.

## 7. Security and trust

### 7.1 What a template can do

- Show the panel's object, the plugin's own enricher output, the plugin's
  data function results, and objects of kinds the plugin declared (views,
  lookups, pickers, trees). All of it is read with the user's credentials
  through the host's cache.
- Show host features for the panel's own object (events, related,
  metadata, YAML), and logs, terminals and charts when the plugin has the
  matching permission.
- Offer actions. The host performs patches, applies and deletes with
  declared verbs. Wasm commands run under the existing sandbox.
- Link to objects, to app routes and to `http(s)` URLs, on a click.

### 7.2 What a template cannot do

- Run code in the frontend. There is none to run.
- Read another plugin's output, Secret values (except through a reveal the
  user clicks), or kinds it did not declare. `self`, `row` and looked-up
  objects hold no plugin output, in panels and in cells, so `toJson(self)`
  or `self[x]` finds none; a Secret is blanked by the kind that was read,
  whatever the object says it is.
- Change anything without a declared verb, or an object's owners, finalizers and
  other metadata than labels and annotations, or what kubectl applied last
  (4.10.6). A plugin's Wasm code has the same limits, by whatever method (6.2). It cannot write to a read-only
  cluster in any way. It cannot write through a command that declared
  `mutates: false`, and not through one that declared `mutates: true` without a question
  in klados' words (4.10.5).
- Load anything from the network: no remote images, fonts or scripts. A
  link opens only on a click on it, never as what follows an action
  (`onSuccess.navigate`).
- Exceed the limits of 5.6 and 7.5, or take more than its share of the
  executor.
- Draw outside its slot or imitate the app's own dialogs. Confirmation
  dialogs for plugin actions are drawn by the host and always name the
  plugin: "cert-manager UI: Renew certificate web-tls?". Beside the
  template's text, and apart from it, the host writes the real target (kind,
  namespace, name) and what is done to it ("Deletes the object, and then
  everything that it owns."), whatever the template calls that (4.10.5).

### 7.3 Why this is safe for untrusted plugins

- **No plugin code reaches the user's session.** Templates are data.
- **Expressions are bounded.** They run in cel-go, which has no I/O, over
  inputs the host chose. Every call is charged for the data it handles
  before it runs, every value is measured before it is written out, a
  comparison is charged part by part, and a deadline stops what is left
  (3.12). Loading a plugin takes work in proportion to the size of its files
  (10.8), but for the types of one expression, which take time in the square
  of its length up to a fixed bound (5.6).
- **Output is typed.** It becomes a model of known node types. Renderers
  draw those types with the app's components and never interpret strings as
  markup.
- **Every effect is the host's** and is checked per call: verbs, read-only
  mode, the `mutates` declaration, resource-version conflicts. An effect that
  does not say that it changes the cluster cannot (4.10.5).
- **Every GVR is a constant.** Views, lookups, pickers, tree sources,
  `code.source` and `apply` objects (their `apiVersion` and `kind` must be
  constant in the expression) are checked statically. So the permission
  summary is complete before the plugin runs. A constant kind is `self`,
  `ref('<gvr>', …)`, or a map literal whose keys are constants, each written
  once: for a ref only `gvr`, `namespace`, `name` and `text`. It has the one
  spelling of a GVR: any other is an error at load, and to whatever takes a kind
  from a plugin (`realtime.ParseGVR`). The kind that
  was checked stays with the expression (`Expr.Target`), and the evaluator
  refuses a ref to any other.
- **RunAction checks again** (4.10.5): it resolves the action, holds its target
  to the checked kind (`Expr.CheckTarget`; `Expr.CheckObject` for the object
  of an `apply`), and checks the manifest's verb on the object it resolved,
  whatever the loader concluded.
- **The Wasm half is unchanged:** wazero, deadlines, memory limits, the
  breaker, and the method table built from permissions.

### 7.4 The permission summary

The plugin page, the question before an install (docs/PLUGIN_ARCHITECTURE.md,
"Consent") and `klados plugin install` show one summary, computed from the
manifest and the templates together (T41, as built: `plugin.Grants`,
`ui.Template.Uses`):

```
On every cluster that klados is connected to, in every namespace, with your own access:
! Reads secrets, with the passwords and keys in them  (core.v1.secrets:get)
! Changes nodes, which belong to the whole cluster  (core.v1.nodes:patch)
    its panels change metadata.annotations["example.com/at"], spec.unschedulable
  Creates and deletes pods [new]  (core.v1.pods:create, core.v1.pods:delete)
    nothing in the plugin uses core.v1.pods:delete
  Reads pods  (core.v1.pods:get)
```

- **All words are klados' own**, and the order is by harm: secrets, `exec`,
  background writes, rights and webhooks, kinds that belong to the whole
  cluster, other changes, logs, network, storage, reads.
- **What the templates do** is noted by the check that holds them to the
  manifest: a verb or a flag that a template uses and the manifest does not
  name is a problem of pass 5, and the template does not load. That includes a
  patch or delete of the panel's own object by `target: self`, which may be read
  without a verb, not changed.
- **Patch paths** come from the constant structure of each `patch.body`,
  `undo.body` included: map literals, both sides of a `? :`, and the constant
  paths of a JSON patch. A computed key is `*`. A body that klados cannot read,
  or with over 20 fields, shows as "any field".
- **Asked for and never used** is said only of a plugin without a Wasm module and
  without components: code may use what klados cannot see, and "its program
  decides which fields" says so of its writes.
- **The summary updates on hot reload.** A version that asks for more is off
  until the user agrees.

### 7.5 Resource limits against hostile templates

On top of the expression limits in 5.6:

| Resource | Limit |
|---|---|
| Open panels per window | 32 (the oldest hidden ones are closed first) |
| Views opened by templates, per window | 16 |
| Lookups per panel | 32 objects |
| What trees and graphs walk through, per panel | 128 lists by owner, 64 objects by name; at most 5 levels (4.6.3) |
| A graph | 300 nodes, 1,000 lines; its layout is laid to the budget of the panel (4.7.5) |
| A picture | 256 KiB, 5,000 shapes, 50,000 corners, 64 layers, 500 regions (4.4.9) |
| Values in forms | 8 MiB per panel, 64 MiB for all windows; 10,000 entries of a list or map |
| `lookupAll` items | 500 per source; a filter is asked about 20,000 at most, in a tenth of a processor (3.4.1) |
| Data function calls per plugin | 10 per second (beyond that, calls are coalesced) |
| Action invocations per plugin per window | 5 per second (not enforced yet; the same action again within 0.5 s is refused, 4.10.5) |
| Previews of an action | 4 at a time for a client, 5 s each |
| Bulk action targets | 100 per run, looked at 8 at a time, for at most 30 s |
| Actions with one click | 4 (4.10.7) |
| Dots of references | 100 objects for a panel (4.3.10) |
| Operations | 4 running for a plugin, 16 for all; 30 minutes, 1,000 steps (6.3) |
| Start of klados | waits at most 5 s for plugins; one that takes over 2 s to load is listed as loading and starts when it is done |

Of a disabled plugin only the manifest is read, so disabling one always
helps. A plugin that keeps hitting limits is listed under "Problems" on its page.
It is never silently throttled forever.

### 7.6 Serve mode

- Evaluation and every effect happen on the server, so a browser client
  can do nothing a desktop window cannot. `RunAction` re-resolves the
  action on the server: hidden and disabled actions cannot be invoked by a
  crafted request.
- `klados serve` acts with the server's own credentials for every client,
  so shared caches cannot leak between identities. If serve ever gains
  per-user credentials, the identity must join every cache key (data
  functions, panel sharing) [inferred].

---

## 8. The escape hatch

### 8.1 What "extreme" means

**Must not need custom UI code.** Each of these is expressible with this
vocabulary (section 12):

- a status tab for any CRD;
- conditions, history, inventories of thousands of rows;
- the policy results of a namespace;
- a canary rollout's steps;
- a backup form;
- a node shell;
- a log tab;
- a metrics chart;
- a resource tree;
- a route topology;
- every built-in detail page of the app.

**May need it:**

- an interactive visual editor (drag rules in a network policy editor, lay
  out a pipeline);
- a playground that evaluates a DSL on every keystroke (Rego, CEL, jq)
  with plugin logic;
- a bespoke interactive visualisation: a zoomable flame graph, a geographic
  map of clusters, a physics-laid service mesh;
- embedding a third-party web application (Grafana, the Argo CD UI).

### 8.2 Options

| | Option | What it allows | Security | Desktop webview | `klados serve` | Native frontend | Cost to build and keep |
|---|---|---|---|---|---|---|---|
| **A** | **None.** Templates only. A gap becomes a vocabulary request | Everything in section 4 | Full | ✓ | ✓ | ✓ | none |
| **B** | **Today's Svelte modules behind a per-plugin "trusted UI" switch** | Anything | **None.** The code runs in the app's origin and can call every RPC (C1) | ✓ | ✓ (in the user's browser, with that session) | ✗ | Low now; it ties the host's internals to plugin code forever |
| **C** | **Sandboxed iframe** (`sandbox="allow-scripts"`, no `allow-same-origin`, `srcdoc` with the plugin's bundle inlined) with a `postMessage` bridge. The host page forwards bridge calls to the server, which applies the plugin's Wasm host-API permission table | Any web UI, with exactly the plugin's permissions | Strong if the bridge is right: an opaque origin fails every same-origin check [source]. Its fetches carry `Origin: null` [source], and the `SameSite=Lax` token cookie should not be sent from it [inferred], so it cannot call the API directly | Needs proof on WebKitGTK: sandbox and `srcdoc` support was not verified there. A Wails v2 bug let iframe scripts reach the IPC handler (CVE-2026-136628, fixed in 2.17.1; v3 not listed) [source] | ✓ | ✗: no webview in go-gui without bringing WebKitGTK back (`NATIVE_UI_SPIKE.md`). Shows the template's `fallback` | Medium: the bridge, CSP, theming via injected CSS variables, focus and keyboard across the frame, resizing |
| **D** | **External application.** An `external` action opens the plugin's own web UI (Argo CD, Grafana) in the system browser | Anything the external app does | That app's own | ✓ | ✓ | ✓ | none: it is an action |
| **E** | **Picture.** A data function returns an SVG. The host sanitises it (allow-listed elements and attributes only; no scripts, `foreignObject`, external references or CSS `url()`), and the renderer draws it as an image with `alt` text. Optional rectangular `regions` carry vocabulary actions (`open`, `navigate`, `dialog`, `command`) | Custom static visualisations with click-through: heatmaps, flame graphs, dependency diagrams, maps | Full: no code on the client; an SVG in an image context runs no script | ✓ | ✓ | ✓, through go-gui's `Svg`. The allow-list is the subset both draw, enforced by conformance | Low: a sanitiser (about 300 lines [inferred]) and a block |
| F | Wasm draws through a command API | Pixels | Large API to secure | ✓ | ✗: every frame and input event crosses the network [review] | ✓ | High. **Rejected**, as in the review |

### 8.3 Recommendation

**A and D from wave 1, E in wave 2 (task T46, done: 4.4.9). B only to migrate,
time-boxed. C deferred.**

- **A** is the default, and the vocabulary is sized so that A suffices
  (section 12).
- **D** costs nothing and is honest. A plugin that is really a separate
  application should open it.
- **E** covers the realistic part of "extreme": a visualisation the
  vocabulary lacks. It keeps the sandbox, works in serve mode and on
  native, and its click regions route through host actions.
- **B** stays only so that installed plugins keep working through the
  migration. It is off by default for new installs, shows a warning
  ("this plugin's UI runs with full access to klados"), and is removed two
  releases after `ui/1.0` (decision 3).
- **C** is built only when a real plugin needs live interactivity that A, D
  and E cannot give. It must then be web only, require a template
  `fallback` for native, and pass a WebKitGTK sandbox test before it ships.
  The bridge should reuse the Wasm host-API method table, so an iframe can
  never do more than the plugin's Wasm could.

---

## 9. Versioning and compatibility

### 9.1 Versions

- **Vocabulary versions** are `ui/1.N`. A minor version only adds elements,
  fields and enum words. A major version may remove or change them.
- **Each element and field records `since`** in the schema.
- **The host** supports every minor of the current major, and the previous
  major for at least two releases after a new major ships. It upgrades an
  old template in memory when loading it.
- **The resolved model** has its own version, `model/1.N`, with the same
  rules. It changes only when renderers must change.

### 9.2 Negotiation

**Plugin and host.**

- A template states `schema: ui/1.4`.
- A host that knows only `ui/1.3` loads it if every element and field the
  file uses exists in 1.3, or has a `fallback` that does. Otherwise it
  refuses that template with "ui/kustomization-tab.yaml needs klados
  vocabulary 1.4 (graph); this klados has 1.3. Update klados", and loads
  the rest of the plugin.
- **The other way round** a file (a template or a fragment) that uses an element, field or function
  which came after the version that it states does not load either, on any klados:
  "ui/tab.yaml needs klados vocabulary 1.1 (graph, picture), but says ui/1.0; write schema:
  ui/1.1, so that an older klados can say what it lacks". Without that the author would not notice, and the
  user of an older klados would read about fields that do not exist.
- `minHostVersion` remains the coarse gate.

**Host and renderer.**

- A renderer declares `RendererCaps{model: "model/1.4", missing: ["graph", "chart.kind=stackedArea"]}`
  in `OpenPanel`.
- The host substitutes each missing element's `fallback`. Without one, it
  substitutes a generic one: a block becomes a muted callout ("This part
  needs a newer version of this klados window"); a value becomes its text.
- So a lagging native renderer never receives a node it cannot draw.
- A renderer that meets an unknown node anyway draws a visible placeholder
  that names the type, and logs the type once. Drawing nothing would read as
  "there is nothing here".

**Unknown fields** are load errors, except `x-*`. This catches typos, which
matter more than forward tolerance because the version check covers the
future.

### 9.3 Deprecation

- A deprecated element or field warns on the plugin page and in
  `klados plugin check`, with its replacement.
- It keeps working for at least two minor versions, and until the next
  major.

### 9.4 Migration from Svelte components

| Step | When | What |
|---|---|---|
| 1 | Wave 1 ships | `extensions.ui` exists. A slot entry with both a template and a `component` uses the template. A plugin with only components keeps working through switch B, which is **on** for plugins installed before the upgrade (with the warning banner) and **off** for new installs |
| 2 | Next release | Switch B defaults to off for everyone; the user can turn it on per plugin |
| 3 | Two releases after `ui/1.0` (decision 3) | Components stop loading: `component` keys are ignored with a load warning, the `import()` path and `PluginMount` are deleted, and `/plugins/<name>/ui/*.js` is no longer served |

**As built (T38).** Step 1. The switch is of one plugin and is called what it is,
"Trust its JavaScript with the whole of klados": on for a plugin from before
klados asked, with "This plugin's UI runs with full access to klados" on its card,
off for a new one, whose card says how many parts are missing. It holds for the
files as they were when it was switched on. Off means that no component is
registered and none of its files is served. A component whose place a template
takes needs no trust. For step 2, leave `Components` out in
`plugin.Consents.Adopt`. Details: docs/PLUGIN_ARCHITECTURE.md, "Consent".

**The examples:**

| Example | Now | |
|---|---|---|
| `examples/hello-plugin` | `ui/hello-tab.yaml`, a view table of Deployments in the object's namespace | Done |
| `examples/plugin-node-annotator` | Templates for every slot of a plugin, in `ui/*.yaml`. Its 7 Svelte components are still in `ui/src` and in the manifest, to show that a template takes their place | They go with step 3 |
| `examples/plugin-cert-manager` | Descriptors, and the Certificate tab with Renew as a declarative status `patch` (no Wasm) | Done |

**Descriptors.** Descriptor columns and overview fields stay; they are
the same mechanism. A descriptor field may give `value:` (any value type
that is allowed in its place) instead of `renderType`. The render types map
as follows:

| `renderType` | Value type |
|---|---|
| `text` | `text` |
| `badge` | `badge`, with tone `toneOf` |
| `age` | `time`, relative |
| `progress` | `progress` |
| `containers` | `chips`, variant `square`, built by the pod enricher |
| `controlledBy` | `ref` |

**The JS SDK.** `sdk/js` keeps the component types until step 3, marked
deprecated.

### 9.5 Schema notes

`schemas/ui.v1.json` (templates), `schemas/ui-model.v1.json` (the resolved
model) and the manifest additions implement sections 3 to 9 (tasks T1 and
T2). Where this document was silent, ambiguous or self-contradictory, the
schema decided as follows. These notes are part of the contract.

1. **What came when.** View `sums` are of wave 2 but came before any host with
   `ui/1.0` was released, so they are part of it. `graph`, the `source` of a tree (row 28 of
   section 12 marks `ownership` as 1.1 too) and `picture` came with 1.1. `schema`
   accepts any `ui/1.N`; the loader refuses a file that uses an element the
   host lacks (9.2). Elements carry `x-since`; a field inherits its
   element's unless it carries its own.
2. **Markers.** A string holding one CEL expression carries `x-cel: <type>`;
   prose carries `x-text: true`; a field that takes bare words or CEL lists
   its words in `x-words`; one that takes a GVR or CEL carries `x-gvr`; PromQL templates carry `x-promql`; the bare-string
   value carries `x-shorthand: text`; `markdown` carries `x-cel-if: expr`.
   The loader finds every expression by these markers.
3. **A CEL field takes a string.** A YAML literal (`when: true`, `max: 3` on a
   CEL field) is an error: quote it. Fields documented as "`bool` or
   `CEL<bool>`" (`required`, `copy`) take both.
4. **Bare words or CEL** (4.1) apply to `tone`, `intent` and the display
   `format` of `time` and `number`. Every other enumerated field takes its
   words only, so a typo fails at load instead of compiling as a free
   identifier. Icon fields take icon names only (4.3.14): a curated set of
   124 lucide names, listed in the schema.
5. **Required fields inside `{…}` types** are those an element cannot be
   drawn or run without (callout `title`, emptyState `title`, meter `value`
   and `max`, a tab's `id`, `label` and `blocks`, a lookup's `gvr` and
   `name`, …); the rest are optional.
6. **Type keys that are also fields.** On a block with `conditions`,
   `columns` is the conditions' column list, not a `columns` block. On a
   value with `link`, `text` is the link text; with `bool`, `labels` is the
   two words. On `repeat`, `key` keys each item. Alternative type keys:
   `source` for `code`; `since` and `until` for `duration`; `value` with
   `max`, and `timeRange`, for `progress`.
7. **`conditions: null`** (an empty YAML value) takes the default list.
   A table's `let` is evaluated once per row (5.4).
8. **Arguments are CEL everywhere:** data source `args`, action `args` and
   `params`, include `params` (the `fn` example in 3.4 is written that way
   now). `lookupAll` takes `namespace`, `ownerUid` and `labelSelector`, and
   `max` defaults to 500. `metric` is `{query, type, range}` or
   `{usage, type, range}`; a query needs `permissions.metrics`.
9. **Actions.** `saveSettings: true` is a thirteenth kind (4.8.1 names it,
   4.10.2 does not), allowed only as the submit of the `settings` slot's
   form; it changes no cluster. `command` takes `undo: {command, args}`
   (4.10.3). `mutates` is fixed to `true` on `patch`, `apply` and `delete`
   and to `false` on the other kinds except `command`, where it is required.
   `label` is required on every action, `onClick` included. `download`
   takes `content` (CEL) or `data` (a data source's name).
10. **Slots and dialogs.** A dialog's `form` holds `inputs` and `layout`
    only; the dialog's `submit` runs it. `createForm` takes `blocks` with a
    form, or `steps` with `submit` at the template's root; `settings` takes
    `blocks` with a form. `sidebarEntry`'s `badge` sits in `entry`.
    `command` with `target: picker` needs `gvr`.
11. **Fragments** (3.9) have their own definition, `$defs/Fragment`:
    `schema`, `params` (each with `type`, `required`, `default`,
    `description`) and one of `blocks`, `value` and `action`. The include of
    a value is `ValueInclude`, that of an action `ActionInclude`. Pages and dialogs declare no params;
    `params.<name>` is `dyn` there.
12. **Loader checks, not schema checks:** which values, blocks and actions a
    slot or an `on*` field allows; limits with units (`tick` ≥ 5 s, metric
    `refresh` ≥ 10 s, data function `timeout` ≤ 2 s and `refresh` ≥ 10 s);
    names that refer to data, views, dialogs, commands and fragments; verbs
    (5.8 passes 3 to 5).
13. **The model.** Values may omit `k`; blocks, actions and inputs carry it.
    `state` adds `empty` to the four of 3.8, so renderers never infer it.
    `readOnly` (`{cluster, reason}`) is set on the panel, and on forms,
    `yaml` and `terminal` blocks that it disables; an action carries
    `readOnly: true` with its `disabledReason`. `group` stays a node that
    draws no wrapper. A tab of `tabs` may come without `blocks` until it is
    evaluated. A dialog is a panel of its own (`template` is
    `<id>#<dialog>`). `download` content comes from `RunAction`, not the
    model.
14. **The manifest** gains `extensions.ui` (at least one path),
    `extensions.data` (`{name, timeout: 250ms, dependsOn: none | object,
    refresh}`), the verb `patch` and `permissions.metrics`. Until the loader
    (T5, T6) ships, the host accepts them and acts on none of them.
15. **Generated types** live where 10.2 says: Go in
    `internal/plugin/ui/types` and `internal/plugin/ui/model`, TypeScript in
    `frontend/src/lib/plugins/ui/template.d.ts` and `model.d.ts`, all from
    `mise run generate:plugin-types`.

---

## 10. Authoring

### 10.1 Files

The layout is in 3.1. `klados plugin init <dir>` writes (`internal/plugin/author/scaffold`):

- a manifest with `extensions.ui` that asks for no permission;
- two templates for pods, a detail tab and a list column;
- their test cases with what is expected (10.5);
- `.vscode/settings.json`, which maps the schemas in `.schemas/` to the files, so an
  editor completes them without a network.

`--wasm --sdk <klados>/sdk/go` adds a module in Go with a data function that the tab
reads, its cases, and Go tests. The SDK has to be named until it is published.

### 10.2 Schema and generated types

| Schema | Generates |
|---|---|
| `schemas/ui.v1.json` (templates) | Go: `internal/plugin/ui/types` (go-jsonschema). TypeScript: `frontend/src/lib/plugins/ui/template.d.ts`, for editor tooling |
| `schemas/ui-model.v1.json` (resolved model) | Go: `internal/plugin/ui/model`. TypeScript: `frontend/src/lib/plugins/ui/model.d.ts`. A native renderer uses the Go types directly |

- **Codegen:** `mise run generate:plugin-types` builds both, as it does for
  the manifest today (`PLUGIN_ARCHITECTURE.md`, "Schema & Codegen").
- **Docs in the schema.** Each schema node carries `description`,
  `examples` and `x-since`, which the docs and the gallery are generated
  from.

### 10.3 Editor support

- **YAML structure.** Any editor with the YAML language server gets
  completion for slots, block names, enum words and icon names, and inline
  schema errors, from the schema (modeline
  `# yaml-language-server: $schema=…/ui.v1.json`, or the `.vscode`
  mapping).
- **CEL inside strings.** Editors give no help there. The gap is closed by
  `klados plugin check --watch <dir>`, which re-runs all five load passes
  on save and prints `file:line:col` messages that editors turn into links.
  A CEL language server is not planned.

### 10.4 Preview and hot reload

- **As text:** `klados plugin preview <dir>` prints, for each template and each of
  its cases, what a user would be told, what each action would do, and every
  expression that failed; `--json` adds the models. `--template detailTab/pod` and
  `--for "case running"` pick one. The first tab is open, or `--tab <id>`; `--dialog <id>`
  shows a dialog. `--object <file>` shows the templates for the
  objects of files and `--fake-cluster pods=50` for synthetic ones; `--data
  health=h.json`, `--settings`, `--read-only` and `--state` set the rest.
- **In the browser:** `--serve[=<address>]` (127.0.0.1:5181; loopback only) draws the
  same models with the renderer of the app, and again at every save. The page
  switches templates, what they are shown for, states, width, theme and direction,
  and lists problems, the outline and what a click would do.
- **States** (`loading`, `error`, `stale`, `empty`, `readOnly`) are made of the
  evaluator's inputs: sources pending, failed or old, an object with nothing but its
  metadata, a read-only host.
- **Nothing happens.** Actions are resolved (`ui.ResolveAction`) and shown, with
  sensitive values masked. There is no cluster behind it, and the process points its
  XDG folders at empty ones first (`author.Apart`).
- **The module** computes what is not given, when it is built and unless `--no-wasm`.
  Its host API reads and changes objects in memory.
- **In the app:** plugins already hot-reload on file changes
  (`PLUGIN_ARCHITECTURE.md`, "Hot Reload"). Templates reload with them, so
  an open tab redraws against the live object within the 200 ms debounce.
  "Preview template…" on the plugin page is not built.

**As built.** `internal/plugin/author` has it all, `cmd/plugin_*.go` are thin. Lookups,
views, facets, sums and table rows come from the engine of the app
(`internal/realtime/engine`) over a Source of the given objects, so a filter or a sum is
the app's. The page is `frontend/src/preview`, a build of its own in
`frontend/dist/preview` (`vite.preview.config.ts`): the app's start chunk talks to a
klados server when it loads. It gets models and data as JSON and nothing else of the
plugin, under a CSP that runs klados' own scripts only; the server refuses other hosts
(DNS rebinding) and other origins. Blocks that klados fills in (events, YAML, …) find
the given objects through the fixture cluster of the conformance suite.
`mise run e2e:preview` (in `gate`) drives it in headless Chromium.

### 10.5 Testing a template

```
testdata/
├── ui/detailTab/kustomization-status/     <slot>/<id>
│   ├── failing/
│   │   ├── object.yaml         the panel's object (or `object:` in inputs.yaml)
│   │   ├── inputs.yaml         optional: all else that it reads
│   │   ├── outline.txt         what the user is told
│   │   ├── actions.yaml        what each action would do
│   │   └── model.json          the resolved model
│   └── suspended/ …
├── enrichers/<gvr>/<case>/     the Wasm module: inputs.yaml, result.yaml
├── data/<name>/<case>/
└── commands/<id>/<case>/       an operation is run to its end
```

- `klados plugin test <dir>` compares what is there; `--update` writes it. A file that
  is deleted is not compared, so a case may keep only its outline.
- `inputs.yaml` is that of the conformance suite (14.5), and besides: `objects` (files
  with the other objects of the cluster, which lookups and views read), `tab` (one to open,
  by its id) and `wasm: true` (the module computes what is not given). All fields are in
  [test-cases.md](plugin-ui/test-cases.md). Without `objects`, lookups and views are
  loading, and so are charts without `metrics` (answers by query, or by `usage cpu`). The
  clock is 2026-12-20T12:00:00Z unless `host.now` sets it.
- `outline.txt` has a line for each thing with a role, in reading order, with the cells
  of view tables. It holds the names that `a11y.json` has (a test compares them over
  the suite), in fewer words.
- The result of a command has its message, progress, field errors and every write,
  also one that klados refused.
- Cases are in `testdata/` of the plugin and not in `ui/`: `klados plugin pack` takes
  all of `ui/` along, and two slots may have templates of one id.
- `github.com/Vilsol/klados-plugin-sdk/uitest` runs them from Go tests: `uitest.Run`
  (each case a test), `Evaluate`, `EvaluateObject`, `Build`. It runs the klados of
  `$KLADOS` or of the PATH, so the SDK needs nothing of klados.

### 10.6 Where errors show

| When | Where |
|---|---|
| Load | Plugin page ("loaded with problems", with the list from 5.8); `klados plugin check` (`internal/plugin/check.go`: also the manifest with places, what is asked for and not used, components, the module's exports, size and cost, files that `pack` leaves behind, and the question of the install; `--json`, `--strict`, `--watch`; exit status 1 for a problem, 2 for no plugin); the log once at ERROR |
| Evaluation | The element's error state; the plugin page "Problems" list with counts; the log once per expression and error kind |
| Action | A toast; field errors on forms; "Recent actions" on the plugin page; the audit log |
| Data function | The block's error state naming the plugin; the plugin page; breaker rules as today |

### 10.7 Documentation and gallery

`docs/plugin-ui/` ([contents](plugin-ui/README.md)), written by
`mise run docs:plugin-ui` (`internal/plugin/author/reference`):

- **Reference.** A page for blocks, values, inputs, actions, slots, the other parts and
  the functions. Each element has its fields, types, defaults, since when, the examples
  of the schema, and what they tell the user. The functions are those of the tables in
  5.3, with what their examples give.
- **Checked.** Each example of an element is loaded and evaluated for one object while
  the pages are written: one that fails stops it. The package's test compares the pages
  with the files, which is the check in CI.
- **Gallery.** The templates and models of the conformance suite (14.5) with their
  outlines, so it cannot drift from what renders. Pictures are not in it:
  `mise run ui:gallery` draws them.
- **Your first plugin** is written by hand, and `TestFirstPluginGuide` follows it: it
  runs its commands, writes its files and looks for what it says is printed.

### 10.8 Loader notes

Decisions tasks T5 and T6 took where sections 3 to 10 were open, ambiguous
or in conflict [code: `internal/plugin/ui/`]. The corpus of broken
templates, one mistake each with the exact message, is
`testdata/ui-conformance/problems/`.

- **`let` is a CEL keyword.** CEL reserves `let`, so `let.p` does not parse.
  `celenv.Env.Parse`, under the template options (`Options.Let`), reads a
  `let` that starts a name (not a field, not in a string) as the variable
  `__let__` (`celenv.LetVariable`) and maps positions back
  (`Parsed.SourceOffset`, `SyntaxError`), so every caller of the template
  environment shares it; messages speak of `let`. The evaluator binds that
  variable. The Projector's environment keeps CEL's grammar.
- **Files.** A listed directory contributes the `*.yaml` directly in it,
  not its subdirectories (fixtures live in `ui/testdata/`). `*.yml` is
  ignored with a warning. Fragments are `fragments/*.yaml` beside the
  template (beside a listed file), and include fragments of the same
  directory. Every file is read through `os.Root` on the plugin directory:
  a link that leaves it is refused, one inside it is followed.
- **YAML.** Plain scalars are YAML 1.1, as kubectl reads them. Anchors,
  aliases and merge keys are refused (fragments are the reuse mechanism,
  and no alias bomb can expand); so are duplicate keys, more than one
  document, nesting past 64 levels and bytes that are not UTF-8.
- **Scopes.** A template's `when` and `label` read the object, `host` and
  `params`; data sources and a view's `namespaces`, `labelSelector`,
  `ownerUid` and `names` the same. A `let` entry reads the entries written
  before it. A view table's columns, `rowKey`, `filter`, `facets` and `sums` are
  cells: `self` and `row` are the row object, bare names its fields, plus
  `plugins.<own>`; nothing else, so `let` on a view table is an error (the
  schema says so: `TableSpec.dependentSchemas.let`). Its
  row actions are panel expressions with `row` bound to the object.
  `total` is also bound in `bulkActions` (the rows a run acts on; the
  example in 4.6.1). `input` is bound in a form, a dialog, `createForm`
  steps and their submit, and in every block of a panel that holds a live
  form; `input.<id>` must name one of its inputs. `contextMenu` and
  `objectAction` are per-object; a `command` with `target: picker` reads
  the picked object. A listColumn declares no `data`, `views` or `let`.
- **A `sidebarEntry`** leads to a page that the plugin has, its `badge` is a
  number or a badge, and its `category` has no `${}`: an entry stands in the
  same group on every cluster, and the group is there before its panel is.
- **`host.now`** needs `tick` only where an expression is evaluated on
  update. Action effects (`patch`, `apply`, `args`, `params`, `copy`,
  `open`, `target`, `onSuccess` …) and an input's `default` are evaluated
  when the action runs or the form opens.
- **Fragments** expand per include site, in that site's scope, so a scope
  mistake is reported for each use; their expressions are kept under
  `<site>/@<fragment>`. Those of values and actions are put into the tree
  before the walk (`include.go`), so their expressions have the pointers and
  sources that they would have in the template, and the file, line and column
  of the fragment. Arguments are checked against the declared
  parameters: unknown, missing required ones, and types where the
  argument's type is known. An unused fragment is a warning; a broken one
  refuses every template that includes it.
- **Permissions (decision 5).** The template's own kind needs no verb.
  Views, `lookupAll` and `resourcePicker` need `list` and `watch`; a
  lookup and a YAML or code view of another object `get`; a `secret` value
  `get` on `core.v1.secrets`; another object's events `list` and `watch`
  on `core.v1.events`; editable YAML `update`. A `patch` or `delete` needs
  its verb on the target's kind: the object, a view row, or a `target`
  whose kind is constant (`ref('<gvr>', …)`, a map literal with a constant
  `gvr` and no key that is computed, optional, repeated or of another
  shape; 7.3). The item of a `repeat` cannot be called `self` or any other
  name the host binds.
  `apply` needs constant `apiVersion` and `kind`; the resource is
  Kubernetes' guess from the kind. `gvr: "*"` templates declare no views
  or lookups and run no host `patch`, `apply`, `delete` or editable YAML.
  `command` actions and `fn` sources need a Wasm module; a command's id is
  the module's business and is not checked.
- **PromQL.** Where `${}` may stand: 3.4.2. The loader refuses single quotes ("write it as
  {pod="${metadata.name}"}").
- **Places and slots.** A value's, card's, list item's or stat's `onClick`
  takes `open`, `navigate`, `external`, `copy`, `dialog` or `openPanel`;
  `onRowClick` and a status bar's or header widget's `onClick` take
  anything that changes nothing; `onSuccess.navigate` takes `open` or
  `navigate`; a form's or dialog's submit `patch`, `apply`, `command` or
  `saveSettings`. The "Allowed" column of 4.11 is checked for
  a template's top-level blocks and its `value`.
- **Versions.** A file that declares a newer `ui/1.N` than the host has
  its unknown blocks replaced by their `fallback`; what remains unknown is
  one problem, as 9.2 words it. A major other than 1 is refused. No element
  is newer than 1.0 yet, so `x-since` is not compared with the declared
  version.
- **Validation goes through a key's content once.** The schema describes a
  block's fields twice, in the union an editor completes and in the block's
  own definition, and a validator would follow both, twice as often at every
  level of nesting. The loader leaves one of the two out where a field can
  hold another block, value or action (`validatorSchema`); a test counts the
  validator's work by depth.
- **Problems** are at most 100 for a file and 1,000 for a plugin, each text
  at most 500 bytes; a last one says how many more there are. A syntax error
  is reported on the line of the mistake.
- **Files** are read when they are regular ones. A directory's names are
  read whole, up to 10,000, sorted, and then limited to 256 templates and
  fragments; the first one left out is named.
- **Limits.** The 1,000 expressions of a template count every `${}` part,
  after fragments. A plugin compiles at most 10,000 distinct expressions
  (identical ones compile once), so many small templates cannot make a
  reload slow. A template's cost limit follows its place (cells 1,000;
  lists 100,000; paged rows 1,000,000; the rest 10,000); the static
  estimate assumes 100 items and 1,024 characters and only warns. An image
  is at most 512 KiB.
- **Outcome.** A template with an error is refused; warnings (a word that
  is no word of its field but reads as a field name; a high static cost)
  do not refuse it. The plugin stays active with its other templates and
  extensions; the plugin settings page lists every problem, and the log
  has them once per load (ERROR, or WARN for warnings only). Guards are
  not folded at load: every expression lists the `when`s around it for
  the evaluator (3.10, T7).

---

## 11. Theming, density, i18n and accessibility

These are the host's jobs. A template influences only what is listed in
11.1.

### 11.1 Theming

- **Renderers map tones to theme tokens.** The web uses the Tailwind
  tokens (`fg`, `muted`, `accent`, `destructive`, plus new `success`,
  `warning` and `info` tokens). go-gui uses its theme colours.
- **Light and dark** follow the app.
- **Contrast.** Each tone meets WCAG AA (4.5:1 for text) against its badge
  background in both themes. This is checked once per theme, not per
  plugin.
- **What a template may set:**
  - `tone`, `intent`;
  - size words (`s`, `m`, `l`);
  - column `align` and `width` words;
  - `mono`;
  - `collapsed`;
  - order (`order`, block order);
  - icons from the host's set;
  - `orientation` and `layout` choices where an element offers them.

  Nothing else.

### 11.2 Density

The app's density setting (comfortable or compact) applies to plugin
content as it does to the app's own pages. A template cannot set density.

### 11.3 i18n

- **Literal strings** are the default. Prose fields are plain strings in
  the author's language.
- **Optional string tables** (1.1, T49, as built: `internal/plugin/ui/strings.go`).
  `strings/<locale>.json` is one map from key to message, `{"pods.ready": "{n} of {total} pods are
  ready"}`. The file has the name of a BCP 47 tag (`en`, `pt-BR`); a key has letters, digits, dots, `-`
  and `_`. The files count among those of the templates (5.6, 10.8), and a message has at most 4 KiB.
- **Using one.** A prose field is `$t:key`, or contains `${t('key')}` or `${t('key', arg)}`; `t()` works in every
  expression of a panel. `arg` fills the places in braces: a map by name (`{n}`), a list by number
  (`{0}`, `{1}`), anything else as `{0}`. A number is put in as its digits. A place without a
  value stays as it is written.
- **`t()` has two meanings.** `t(x)` has always been a time (5.3), and still is; with a constant text that is
  no time, or with a second argument, it is a message. So a key that is computed needs the
  second one: `t('phase.' + status.phase, null)`.
- **Lookup order:** exact locale, then language, then English, then the literal key; for each message by
  itself, so `pt-BR.json` holds only what differs from `pt.json`. English stands in because klados itself is in
  it: a user of a third language would read keys otherwise.
- **`plugin check` says**, as warnings: a key that is not in `en.json` (with the nearest one), no
  `en.json`, what a language lacks of English or has beyond it, a place in braces that English does not have, a file
  that no language names. What cannot be read is an error.
- **Not in cells.** What is computed once for all windows has no language: the label and the value of a
  `listColumn`, the columns of a view table (their labels do), filters and facets. A tab or an
  entry whose label is a message appears under it when its panel is open, as with any computed label.
- **Plural forms** are not there: give both sentences and choose, or use `plural()` in English.
- **The user's language** is the browser's in the web client, and that of `LC_ALL`, `LC_MESSAGES` or `LANG`
  in the native one (`boot.Locale`), which writes the numbers of templates by it too.
  In a test case it is `host: {locale: lv}` (10.5).
- **Formatting.** Renderers format times and numbers in the user's locale.
  Host helpers (`plural`, `humanize`) use `host.locale`.
- **Host strings are the app's.** State texts, confirmation chrome and
  read-only reasons are translated with the app.
- **Right-to-left** layout is the renderer's job; the vocabulary has no
  left or right, only `start` and `end`.

### 11.4 Accessibility

The host guarantees, for every plugin:

- roles, names and keyboard behaviour per element, as listed in section 4;
- focus kept across updates: model keys are stable, so an update never
  steals or drops focus;
- after a dialog closes, focus returns to the control that opened it;
- live regions only where useful: toasts and action results politely;
  callouts only when `live`; never for logs or tables;
- `prefers-reduced-motion` respected (no shimmer, no animated progress);
- targets of at least 24 by 24 px.

The conformance suite (14.5) checks the accessibility projection of every
element in both renderers. go-gui exposes an accessibility tree
(`gui/a11y_tree.go`) that is untested with a screen reader
(`NATIVE_UI_SPIKE.md`). That is a risk for the native frontend generally,
not for this design.

---

## 12. Proof that the vocabulary is large enough

Verdicts:

- **Fits**: expressible with `ui/1.0`.
- **Fits (1.1: X)**: needs X, which is in the vocabulary but in the second
  wave.
- **Escape hatch**: needs section 8.

The "Wasm" column says whether plugin logic (a data function or command)
is needed. That is code, but not UI code.

How sure each part is:

- Rows 1 to 10 were ported and run in the spike against the spike's
  smaller vocabulary [spike]. Their mapping onto this vocabulary is
  [proposed].
- Rows 11 to 38 were paper mappings until T47 and T48 wrote each as a template of the
  conformance suite (14.5), over objects as those projects' public API types have
  them, with the cases that matter to a user: well, in trouble, loading, empty, not
  permitted. Both frontends draw every case and tell a screen reader the same. "Proof"
  names the template: `core-ui/pod` is `testdata/ui-conformance/templates/core-ui/pod.yaml`,
  with its cases in `models/core-ui/pod`; `klados/…` is a panel of the app itself
  (`internal/plugin/ui/builtin`), which plugins could write the same way. No template
  ran against a live cluster of its project.

### 12.1 The experiment's ten

| # | UI | Slot | Elements | Wasm | Verdict |
|---|---|---|---|---|---|
| 1 | HelloTab | detailTab | table (view of Deployments, `namespaces: [metadata.namespace]`), footer with `total`, badge tone | no | Fits |
| 2 | NodeAnnotation | detailTab | fields (`plugins.nodeAnnotator.*`), chips, table (view of Nodes) | enricher (exists) | Fits |
| 3 | ClusterHealthOverlay | command → dialog | fields, table (view), table (rows from `data.clusterHealth`) | data function, or none with view facets | Fits |
| 4 | NodeTaintBadge | overviewField | badge with tone | no | Fits |
| 5 | NodeTaintCell | listColumn | number with tone | no | Fits |
| 6 | NodeContextItem | contextMenu | `copy` | no | Fits |
| 7 | NodeHeaderWidget | headerWidget | text with tone and tooltip | no | Fits |
| 8 | NodeStatusWidget | statusBar | text from `host.plugin.version` | no | Fits |
| 9 | cert-manager Certificate + Renew | detailTab | fields, `time` (future), `progress.timeRange`, `ref`/`refOf`, conditions, `patch` on the status subresource | **no** (the spike used a Wasm command) | Fits |
| 10 | Flux Kustomization | detailTab | `readiness()`, conditions, paged `rows` inventory (thousands), `ref` by group and kind, `patch` for reconcile, suspend and resume | **no** (the spike used Wasm commands) | Fits |

### 12.2 The app's own pages

| # | Page | Elements | Wasm | Verdict | Proof |
|---|---|---|---|---|---|
| 11 | Pod | fields; containers as `repeat` → `card` (fields, chips, `openPanel` logs, terminal and portForward); conditions; logs; terminal; events; chart (`usage` cpu and memory, `markers` for requests and limits); yaml; the diagnosis banner as `callout` plus `events` compact | no | Fits | `core-ui/pod`, `klados/pod-diagnosis` |
| 12 | Deployment | stats; fields; labels (selector); conditions; logs by selector; events; chart; pause and resume (`patch`); restart (`patch` of the `restartedAt` annotation); scale (dialog with `number` → `patch` on `scale`); rollback (`lookupAll` ReplicaSets by `ownerUid`, newest older revision → `patch spec.template`) | no | Fits (1.1: events of what it owns). A rollback finds the revision before the present one in three `let`s, as `kubectl` does | `core-ui/deployment` |
| 13 | Node | conditions; taints table; allocatable and capacity as `quantity` and `meter`; chart; events; cordon and uncordon (`patch`) | drain as an operation (6.3) | Fits (1.1: `args` of a view, a unit by row). What the pods of the node ask for is `sums` of a view that `args` scope to the node | `core-ui/node`, `klados/drain` |
| 14 | Service | labels (selector); ports table with `rowActions` → `openPanel: portForward`; endpoints (view of EndpointSlices by `kubernetes.io/service-name`) | no | Fits | `klados/service`, `klados/endpointslice` |
| 15 | Ingress | `grid` of `repeat` cards per host; `external` Open; paths table with `ref` backends; TLS cards with chips | no | Fits | `klados/ingress` |
| 16 | PVC | fields (capacity, storage class `ref`, access-mode chips, volume `ref`); expand dialog (`quantity` input, a `validate` rule over `lookup` of the StorageClass's `allowVolumeExpansion`, `patch`) | no | Fits. "Browse volume" stays a host feature | `core-ui/pvc` |
| 17 | Secret | type field; `repeat` over the data keys (the cache keeps the keys, `ObjectState.redacted_fields`); a `secret` value per key with reveal and copy | no | Fits | `klados/secret` |
| 18 | Generic CRD instance | descriptor fields; conditions; events; related; metadata; yaml; drift as `diff` of last-applied against live | no | Fits. The YAML of "any kind" cannot be edited there: the permission has to name the kind | `core-ui/instance` |
| 19 | CRD definition | fields; versions table with `bool`; a live form `select` of the version → `code` of that version's schema | no | Fits | `klados/crd`, `klados/crd-schema` |
| 20 | HPA | `ref` scale target; `meter` with a desired marker; metrics table; behaviour fields; conditions | no | Fits | `klados/hpa` |
| 21 | ResourceQuota | `repeat` over `status.hard` → `meter` (used against hard, thresholds 70 and 90) | no | Fits | `klados/resourcequota` |
| 22 | Cluster overview | stats from view facets (nodes ready, not ready, cordoned); table of ComponentStatuses; chart (Prometheus, namespaces CPU and memory); API server checks from `host.cluster.health` | no | Fits | `klados/cluster`, `klados/warnings` |
| 23 | Events page | `events` with `kinds` (the host component, severity timeline and brush included) | no | Fits (1.1: events of many objects), for the kinds that the plugin names and may list; filters by reason or text are the app's page's own | `core-ui/events` |
| 24 | Helm release (as a plugin page) | history `timeline`; values as `code`; manifest `diff` between revisions | the release Secret is gzip and base64; decoding needs a data function | Fits (1.1: `tab` of a page): a comparison is a tab that its button opens | `helm-ui/release` |

### 12.3 Ecosystem UIs

| # | UI | Elements | Wasm | Verdict | Proof |
|---|---|---|---|---|---|
| 25 | cert-manager chain (`cmctl status`): CertificateRequest, Order, Challenge | tables of views by `ownerUid`; conditions; `ref`; certificate fields decoded from the Secret | x509 decoding (needs `get` on Secrets) | Fits (1.1: a source that reads another one, `accessories` of a node, events of what is owned) | `cert-manager-ui/chain` |
| 26 | Flux HelmRelease | `readiness()`; history `timeline` (`status.history`); failure counters; reconcile, force and reset annotations and suspend as `patch`; paged inventory | no | Fits | `flux-ui/helmrelease`; as a plugin, `examples/plugin-flux` |
| 27 | Argo CD Application | sync and health badges; operation state as `steps` and fields; `status.resources` as a table of refs; history `timeline`; refresh (annotation `patch`); sync (`patch` of `operation`, `confirm.preview`); managed-resource graph | no | Fits (1.1: graph with `references` and `owned`). The live tree with pod health and the desired-state diff come from the Argo CD API server, not the cluster [source]. No plugin can reach them without network access; that is not a UI gap | `argo-ui/application`; as a plugin, `examples/plugin-argocd` |
| 28 | Argo Rollouts Rollout | `steps` (canary steps by `currentStepIndex`); `meter` for weights; abort, retry and promote (`patch` on `status`); restart (`patch spec.restartAt`); revisions tree | no | Fits (1.1: tree `ownership`) | `argo-ui/rollout` |
| 29 | Kyverno PolicyReport | summary `stats`; results as a paged table with severity tone; `ref` to the scope; namespace and cluster summaries over thousands of reports | no | Fits (1.1: a sum by a value, a facet of a list). Failures by policy are counted for reports of up to about 65 results; a larger one costs more than a cell may, and is counted as left out | `kyverno-ui/report`, `kyverno-ui/overview` |
| 30 | Gateway API Gateway and HTTPRoute | listeners table with `expand` → conditions; route `parents` as `repeat` → conditions; topology graph of Gateway → routes → Services (`references`; the routes from a `lookupAll` with a `filter` by `parentRefs`) | no | Fits (1.1: graph) | `gateway-ui/gateway` |
| 31 | Istio VirtualService | hosts chips; HTTP routes table with destination refs and weight meters; gateway refs; `validationMessages` when present | optional: an analysis like `istioctl analyze`, which runs client-side [source] | Fits. Which subsets a DestinationRule lacks is an expression | `istio-ui/virtualservice` |
| 32 | PrometheusRule with alert state | groups as `repeat` → rules table; alert state from a `metric` data source (`ALERTS{alertname="…"}`) joined by name; annotations as `markdown`; `runbook_url` as `external` | no | Fits (1.1: a list in a query, `sources.<name>.failed`). The CRD has no firing state; it needs Prometheus [source] | `prometheus-ui/rule` |
| 33 | Velero Backup, Restore, Schedule | phase badge; `progress` (items backed up of total); `steps` of phases; error and warning counts; expiration as a future `time`; `createForm` for Backup; a "Restore" dialog (`apply` Restore); schedule pause (`patch`); logs by `apply` of a DownloadRequest, then `external` to its pre-signed `downloadURL` (`lookup`) | no | Fits (1.1: `args` of a view, `time()`). Logs open as a gzipped download in the browser, not inline: the host does not fetch URLs for plugins. It takes two clicks: one asks Velero for the address | `velero-ui/backup`, `velero-ui/schedule`, `velero-ui/create` |
| 34 | Karpenter NodePool and NodeClaim | `meter` per resource (used against limits); disruption budgets table; conditions; NodeClaims as a view by the `karpenter.sh/nodepool` label | no | Fits (1.1: a sum by a value for the capacity by instance type, a unit by row) | `karpenter-ui/nodepool` |
| 35 | cluster-autoscaler status | `lookup` of the status ConfigMap; `fromYaml` of its payload → fields and a node group table | no | Fits, for cluster-autoscaler 1.30 and later, whose keys are now verified [source]; the prose of earlier ones is shown as it is | `autoscaler-ui/status` |
| 36 | Crossplane XR, claim, managed resource | conditions (Synced, Ready); `resourceRefs` as a table of refs; pause (`patch` of the `crossplane.io/paused` annotation); the `resource trace` tree | no | Fits (1.1: tree `references`) | `crossplane-ui/trace` |
| 37 | KEDA ScaledObject | triggers table; trigger health (a map → table via `transformList`); `ref` to the `keda-hpa-<name>` HPA; pause annotations (`patch`); conditions | no | Fits. Live external metric values are not in the cluster objects; a Prometheus `chart` can show them where KEDA exports metrics | `keda-ui/scaledobject` |
| 38 | External Secrets ExternalSecret | conditions; `refreshTime`; force-sync (annotation `patch`); `ref` to the target Secret | no | Fits | `external-secrets-ui/externalsecret` |

### 12.4 Result

- **All 38 UIs need no custom UI code**, written and drawn, not claimed. Rows 12, 13, 23 to 25,
  27 to 30 and 32 to 36 use `ui/1.1`: graphs, trees that follow objects, and what 12.5 lists.
- **None needs the escape hatch.** That is no proof that no plugin ever
  will: the "may need it" list in 8.1 names real cases.
- **Plugin logic (Wasm) is needed** by 3 UIs: Node drain, Helm release and
  the cert-manager chain's x509 fields. Two more can use it optionally:
  the Istio analysis and the cluster health overlay. The experiment needed Wasm commands for
  rows 9 and 10; declarative `patch` removes them.
- **Out of reach for reasons other than UI:** data that lives only behind
  another service's API (Argo CD's tree and diff, KEDA's live metrics
  where nothing exports them).
- **Gaps that drove the vocabulary:**

  | Addition | Driven by |
  |---|---|
  | `repeat` | 11, 15, 17, 21, 30, 32 |
  | declarative `patch`/`apply` | 9, 10, 12, 13, 16, 26 to 28, 33, 36 to 38 |
  | `meter` | 13, 20, 21, 28, 34 |
  | `steps` | 27, 28, 33 |
  | paged rows | 10, 26, 29 |
  | `lookup`/`lookupAll` | 12, 16, 30, 33, 35 |
  | `secret` | 17 |
  | live forms | 19 |
  | `metric` source | 32 |
  | `timeline` | 24, 26, 27 |
  | host blocks (logs, terminal, events, yaml, diff) | 11 to 18 |
  | graph and tree sources | 27, 28, 30, 36 |
  | sums, also by a value; facets of lists | 29, 34 |
  | events of many objects | 23, 12, 25 |
  | sources that read others | 25 |

### 12.5 What the vocabulary lacked

Writing rows 11 to 38 showed ten gaps. All are closed, in `ui/1.1`:

| | Lacked | Rows | Now | Where the design is another than was proposed |
|---|---|---|---|---|
| 1 | Events of more than one object | 23, 12, 25 | `events: {kinds, namespaces, types, ownedBy}` (4.7.1) | `kinds` is required, and each needs `list` and `watch`: a page of all events of a cluster names its kinds |
| 2 | A sum by a value, a facet of a list | 29, 34 | `sums: {fail: {of, by}}`; a list counts under each of its items (4.6.1) | It counts items and not rows, so that failures by policy can be counted; `.distinct()` counts rows |
| 3 | A source that reads another one | 25 | `data.<name>` in what a source asks for (3.4.3) | Every such field may, not only four; the order in the file does not matter |
| 4 | A view scoped by a value of the object | 13, 33 | `args` of a view (4.6.1) | Only `==` and `in`, which the engine compares as constants |
| 5 | A unit that depends on the row | 13, 34 | `unit` and `base` take an expression (4.3.6) | |
| 6 | A list in a query | 32 | `=~"${…}"` takes a list (3.4.2) | An empty one matches nothing |
| 7 | More than one value for a node | 25, 28, 36 | `node.accessories` (4.6.3) | |
| 8 | A place in a page | 24 | `tab` with `to: page` (4.10.2) | |
| 9 | A time in prose | 33, 35 | `${time(…)}` (5.3) | The host keeps it up to date and not the renderer: a text stays a text everywhere |
| 10 | "Loading" beside an own word for "failed" | 32 | `sources.<name>.failed` (3.4.1) | A field that waits for the answer, instead of klados guessing from what `state` is compared with |

Writing `examples/plugin-flux` from the documentation alone showed four more, all closed in
`ui/1.1`: a template for several kinds (`kinds`, 3.2), an object whose kind only a reference
tells (`lookup` by `ref`, 3.4), a list of several kinds (`lookupAll` with `kinds`, 3.4), and an
action on either (`kinds` beside `target`, 4.10.1).

It also showed what the vocabulary had no word for, and now has: two things with one click
(`onSuccess.run`, 4.10.7), one action for many rows of any table (`bulkActions`, 4.10.8), how the object of
a reference is (`health`, 4.3.10), and a tree without its root (`showRoot`, 4.6.3).

What is known to be missing: a view cannot be scoped by the result of a data source;
the events of an object that is gone already are not found by `ownedBy`; and an action cannot
wait for what a controller makes of the one before it ("ask for a download, then open it").

---

## 13. A complete plugin, end to end

A Flux plugin with no Wasm at all: a list column, a detail tab with live
inventory and actions, and an overview page. Everything here follows
sections 3 to 10. The whole of it, for all six kinds and with cases, is
[`examples/plugin-flux`](../examples/plugin-flux).

### 13.1 `manifest.json`

```json
{
  "schemaVersion": 1,
  "name": "flux-ui",
  "version": "0.3.0",
  "displayName": "Flux UI",
  "description": "Status, inventory and actions for Flux Kustomizations.",
  "minHostVersion": "0.9.0",
  "permissions": {
    "resources": [
      {"group": "kustomize.toolkit.fluxcd.io", "version": "v1", "resource": "kustomizations", "verbs": ["list", "watch", "get", "patch"]},
      {"group": "source.toolkit.fluxcd.io", "version": "v1", "resource": "gitrepositories", "verbs": ["get"]},
      {"group": "source.toolkit.fluxcd.io", "version": "v1", "resource": "ocirepositories", "verbs": ["get"]}
    ]
  },
  "extensions": {
    "ui": ["ui/"],
    "sidebar": [{"category": "GitOps", "label": "Kustomizations", "gvr": "kustomize.toolkit.fluxcd.io.v1.kustomizations"}]
  }
}
```

### 13.2 `ui/ks-ready.yaml`: list column

```yaml
schema: ui/1.0
slot: listColumn
id: ready
label: Ready
gvr: kustomize.toolkit.fluxcd.io.v1.kustomizations
value: {badge: "readiness(self).state", tone: "readiness(self).tone", tooltip: "readiness(self).message"}
sortBy: "readiness(self).state"
width: s
```

It becomes the Projector column `flux-ui/ready`, computed at ingest like
any descriptor column.

### 13.3 `ui/ks-tab.yaml`: detail tab

```yaml
schema: ui/1.1
slot: detailTab
id: kustomization-status
label: Flux
gvr: kustomize.toolkit.fluxcd.io.v1.kustomizations
data:
  source:
    lookup:
      ref: refOf(spec.sourceRef, metadata.namespace)
      kinds: [source.toolkit.fluxcd.io.v1.gitrepositories, source.toolkit.fluxcd.io.v1.ocirepositories]
blocks:
  - fields:
      layout: inline
      items:
        - {label: Ready, value: {badge: "readiness(self).state", tone: "readiness(self).tone"}}
        - {label: Suspended, when: "spec.?suspend.orValue(false)", value: {badge: "'Suspended'", tone: warn}}
        - {label: Applied, value: {text: "status.?lastAppliedRevision.orValue('')", mono: true}}
        - label: Source has
          when: "data.source != null"
          value:
            text: "data.source.?status.?artifact.?revision.orValue('')"
            mono: true
            tone: "data.source.?status.?artifact.?revision.orValue('') == status.?lastAppliedRevision.orValue('') ? 'ok' : 'warn'"
            tooltip: "'Revision of the source artifact; warn when it is not applied yet'"
        - {label: Source, value: {ref: "refOf(spec.sourceRef, metadata.namespace, 'source.toolkit.fluxcd.io')", showKind: true}}
        - {label: Interval, value: {duration: spec.interval}}
  - when: "readiness(self).state == 'Failed'"
    callout: {title: "Reconciliation failed", body: "${readiness(self).message}", tone: error}
  - tabs:
      - id: overview
        label: Overview
        blocks:
          - fields:
              items:
                - {label: Path, value: {text: "spec.?path.orValue('./')", mono: true}}
                - {label: Prune, value: {bool: "spec.?prune.orValue(false)"}}
                - {label: Target namespace, when: "has(spec.targetNamespace)", value: {text: spec.targetNamespace}}
                - label: Depends on
                  when: "size(spec.?dependsOn.orValue([])) > 0"
                  value: {chips: spec.dependsOn, item: {text: "item.?namespace.orValue(metadata.namespace) + '/' + item.name"}}
          - conditions: "status.?conditions.orValue([])"
      - id: inventory
        label: Inventory
        badge: {number: "size(status.?inventory.entries.orValue([]))"}
        blocks:
          - table:
              title: "${plural(total, 'object')}"
              rows: "status.?inventory.entries.orValue([])"
              paged: true
              # <namespace>_<name>_<group>_<kind>, with __ for a colon in the name of an RBAC object.
              let: {p: "row.id.split('_')"}
              columns:
                - {label: Kind, value: {text: "let.p[size(let.p) - 1]"}}
                - label: Name
                  value:
                    ref: >-
                      {'group': let.p[size(let.p) - 2], 'kind': let.p[size(let.p) - 1], 'namespace': let.p[0],
                       'name': let.p.slice(1, size(let.p) - 2).join('_').replace('__', ':')}
                - {label: Namespace, value: {text: "let.p[0]", tone: neutral}}
                - {label: API version, value: {text: "(let.p[size(let.p) - 2] == '' ? '' : let.p[size(let.p) - 2] + '/') + row.v", tone: neutral}}
              empty: Nothing applied yet
      - id: events
        label: Events
        blocks:
          - events: {}
  - actions:
      - label: Reconcile now
        intent: primary
        when: "!spec.?suspend.orValue(false)"
        patch: {body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now)}}}"}
        onSuccess: {toast: "Reconcile requested for ${metadata.name}"}
      - label: Suspend
        when: "!spec.?suspend.orValue(false)"
        patch: {body: "{'spec': {'suspend': true}}", undo: {body: "{'spec': {'suspend': false}}"}}
        confirm: {title: "Suspend ${metadata.name}?", body: "Flux stops applying changes from ${spec.sourceRef.kind}/${spec.sourceRef.name} until it is resumed.", preview: true}
      - label: Resume
        when: "spec.?suspend.orValue(false)"
        patch: {body: "{'spec': {'suspend': false}}"}
      - {label: Open source, open: "refOf(spec.sourceRef, metadata.namespace, 'source.toolkit.fluxcd.io')"}
```

`host.now` in an action body is read when the action runs, so it needs no
`tick`.

### 13.4 `ui/overview.yaml`: a page and its sidebar entry

```yaml
schema: ui/1.0
slot: page
id: overview
label: Flux overview
icon: git-branch
views:
  all:
    gvr: kustomize.toolkit.fluxcd.io.v1.kustomizations
    facets: {state: "readiness(self).state"}
  failing:
    gvr: kustomize.toolkit.fluxcd.io.v1.kustomizations
    filter: "readiness(self).state == 'Failed'"
blocks:
  - stats:
      items:
        - {label: Kustomizations, value: {number: "views.all.count"}}
        - {label: Ready, value: {number: "views.all.facets.state[?'Ready'].orValue(0)"}, tone: ok}
        - {label: Failed, value: {number: "views.all.facets.state[?'Failed'].orValue(0)"}, tone: "views.all.facets.state[?'Failed'].orValue(0) > 0 ? 'error' : 'neutral'"}
        - {label: Suspended, value: {number: "views.all.facets.state[?'Suspended'].orValue(0)"}, tone: warn}
  - section:
      title: Failing
      blocks:
        - table:
            view: failing
            select: multi
            columns:
              - {label: Name, value: {text: metadata.name}}
              - {label: Namespace, value: {text: metadata.namespace}}
              - {label: Reason, value: {text: "readiness(self).reason"}}
              - {label: Message, value: {text: "readiness(self).message", maxLines: 1}}
              - {label: Since, value: {time: "condition(self, 'Ready').?lastTransitionTime.orValue('')"}}
            bulkActions:
              - label: Reconcile
                patch: {body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now)}}}"}
            empty: {emptyState: {icon: check, title: "Nothing is failing"}}
```

`ui/overview-entry.yaml` adds `slot: sidebarEntry` with
`entry: {category: GitOps, label: Flux overview, to: {page: overview}}`.

### 13.5 A test

`testdata/ui/detailTab/kustomization-status/failing/object.yaml` holds a
Kustomization whose Ready condition is False. `inputs.yaml` holds
`host: {readOnly: true}`. The outline shows:

- the callout;
- Reconcile, Suspend and Resume present but disabled, with
  `disabledReason: "Read-only mode is on for test"`;
- "Open source" enabled.

`klados plugin test .` passes when what is there matches.

### 13.6 What happens at run time

1. **Load.** The plugin loads with no Wasm. The loader validates three
   templates (passes 1 to 5, section 5.8). It registers the column with the
   Projector, the tab for the GVR, the page and the sidebar entry. The
   permission summary reads as in 7.4.
2. **Open the list.** The `Ready` column's cells are computed at ingest,
   with a backfill if the Store was warm.
3. **Open a Kustomization.** The tab sends `OpenPanel`. The host sends
   `WatchObject` with the template's object expressions as `cel:` ids, and
   a watch for the looked-up GitRepository. It evaluates the rest and sends
   `PanelState`.
4. **Flux reconciles.** The object changes, then cells, then a new
   `PanelState` within the engine's latency: 0.4 ms in the spike's
   in-process test [spike].
5. **Click Suspend.** The host draws the confirmation with the preview
   `spec.suspend: false → true`, naming "Flux UI". On confirm,
   `RunAction` re-resolves the action: it is visible, not disabled, and
   the cluster is writable. The host patches with field manager
   `klados-plugin-flux-ui`, logs the audit entry, and the toast offers
   Undo for 10 s.
6. **On a read-only cluster** the button is disabled with its reason. A
   crafted `RunAction` is refused on the server as `refused`.

---

## 14. Implementation plan

### 14.1 Calibration

- **Unit.** One task is what one agent finishes in 30 to 70 minutes on
  this project, with its tests. That is the measured rate of recent work
  here, for example the kubeconfig identity tasks.
- **Totals.** The plan has **50 tasks**: 1 first task, 41 in wave 1 and
  8 in wave 2. That is about **42 agent-hours** at 50 minutes a task.
- **Overhead.** Add about a quarter for independent reviews and their
  fixes, as every recent plan here needed: about **63 tasks, or 52
  agent-hours**.
- **A native renderer** is not included. Porting the spike's go-gui
  renderer to the whole vocabulary is about 12 more tasks [inferred from
  the spike's 947 lines for a sixth of it].

### 14.2 Build first: T0, the tracer

**The risk it retires.** The experiment retired "a template vocabulary
cannot express real UI". The largest remaining risk is the product path
the spike did not run:

- templates as panels on the real Session, to the real frontend;
- view tables whose template columns are `cel:` cells of real Views.

Every new column expression triggers a backfill of its Store: about 7 s of
CPU at 100,000 pods (`REALTIME_REDESIGN.md` 6.3). Many plugin tabs over
large kinds could make opening a tab expensive. Nobody has measured that.
If it fails, view tables need another design (a template-scoped column set
with shared backfills, or evaluate-on-window). That would change T12 and
T13 before anything is built on them.

**T0:** port the spike's evaluator as-is behind a minimal `OpenPanel`, open
the node-annotator tab over the fake cluster with 100,000 pods and a view
table of pods with two template columns, then measure:

- the time to first rows;
- the backfill CPU;
- the update latency under a 1,000 pods per second rollout;
- what a second window costs.

**Pass:** the tab's own fields show within 100 ms; view rows show within
the list's normal first-load time; a second window adds no backfill. The
output is a short report and the measurements. The code is thrown away.
That is 1 to 2 tasks.

#### 14.2.1 T0 result (2026-12-19)

**Verdict.** A second window passes. The tab's own fields pass when warm
and are marginal cold. View tables fail on a warm Store: every new
template column costs a full backfill of the kind at tab open, and again
at every reopen. A second finding is worse: cells mode for a per-object
tab backfills the whole kind too. T11 and T12 change, T9 and T10 gain a
point each, T13 and T14 stay as they are.

Markers: **[T0]** measured by the tracer; **[inferred]** reasoning, not
measured.

**Method.** The tracer is a Go test (`spikes/pluginui/tracer/`, throwaway,
see the end of this section). It builds the engine as the load tests do:
the synthetic cluster served over HTTP on loopback through the real REST
client, the realtime engine, and the `examples/plugin-node-annotator`
Wasm enricher for nodes, through the real `plugin.Enrichment`. The client
uses the real Session handler over the real WebSocket transport
(`internal/realtime/transport`). The client is Go, not the Svelte
frontend. The minimal `OpenPanel` is a `WatchObject` whose gvr is
`x-panel/<plugin>/<template>/<mode>`. A wrapper around `Objects` answers it
with a panel: the spike's evaluator as it is, over the real object watch,
with the resolved model as one JSON cell. So it rides the Session as an
`ObjectState` in place of `PanelState`. The panel is shared between
windows (3.7). While it is open, it calls `Projector.Require` with its view
tables' column expressions as `cel:` ids (T12 would have the View do
that; the Projector cost is the same [inferred from `projector.go`]). The
client opens each table as an ordinary `OpenView` with those ids as
`column_ids`.

Two templates were used. The first is node-annotator's tab with a
`Revision` field added and a table of all pods with two template
columns: a ready count with `filter`, and the image tag with `split`. The
second is a pod tab with 9 object expressions. A Projector wrapper counts
`Project` calls: a pass over n objects is n calls.

**Conditions.** AMD Ryzen 5 7600X (6 cores, 12 threads), Go 1.26.11,
`GOMAXPROCS=6`, pinned with `taskset -c 6-11`. Those are the SMT siblings
of CPUs 0 to 5, and the owner and another agent were using the machine,
so CPU seconds rise when a sibling is busy. Each run had a scrubbed
environment: `env -i`, HOME and TMPDIR inside the worktree, no
KUBECONFIG, no display. 100,000 pods have 1,000 nodes; the cache budget
is 1 GiB (default form, not rows-only). 1,000,000 pods have a 2 GiB budget
(the Store goes rows-only) and 5,000 nodes.

Runs:

- 100k: 4 full runs, 3 runs with the pods Store cold, 3 runs of the
  rough prototype;
- 10k: 3 full runs, 3 cold runs;
- 1M: 1 run without the direct passes.

Figures are min / median / max over the runs.

**Reliable and not.** Three kinds of figure are deterministic, the same in
every run: counts (`Project` calls, allocations, bytes allocated, ids in
the column set, bytes freed), the 50 ms floors (below), and the second
window's zero. Wall time and CPU seconds of a pass varied up to 3 times
with machine load; the minimum is the best estimate of the uncontended
cost. The 1M figures are single runs: treat them as orders of magnitude.

**Why so many figures sit at 50 or 100 ms.** The Session flushes at most
every 50 ms (`session.Config.Tick`). A subscription whose state is not
ready when its open message is handled waits for the next tick. Plugin
output arrives as a second update, which waits for a second tick [T0, from
`session/handler.go`].

| # | Measurement (100k pods unless named) | Result [T0] |
|---|---|---|
| 1 | Node tab's own fields, cold: no nodes Store, ids new, pods Store warm | 55 / 108 / 129 ms (10k: 56 / 60 / 114; 1M: 107). The first model, values pending, came at 4 to 55 ms |
| 1 | Same, with the pods Store also cold (tab and list opened together) | 105 / 112 / 113 ms (10k: 56 / 59 / 62) |
| 1 | Node tab, warm: another node, same template, Store warm | 2.7 / 52 / 53 ms |
| 1 | Node tab reopened after the last close | 802 / 1,144 / 1,428 ms (1M: 2,217). The plugin enriched all 1,000 nodes again (5,000 at 1M), and the tab's node waited its turn in the queue |
| 1 | Pod tab, cells mode (9 `cel:` ids on the object watch), warm Store | 710 / 2,307 / 5,604 ms, with a full pass of 100,000 objects (10.9 to 19.1 s CPU). 1M: a relist of 1M pods, 61 s, 335 s CPU |
| 1 | Pod tab, evaluate mode | 3.9 / 53 / 54 ms; no pass |
| 2 | Baseline: pod list, cold, same run | First rows 52 / 54 / 56 ms; LIVE 4.4 / 9.8 / 10.6 s; 22 to 24 s CPU. 1M: 52 ms; 59 s; 305 s |
| 2 | Baseline: pod list, warm Store | Same query (shared View) 0.9 / 1.6 / 1.9 ms; a new sort 59 / 133 / 200 ms |
| 2 | Pod table with 2 template columns, warm Store | Names 6.6 / 56 / 60 ms. Template values 1,729 / 4,339 / 5,348 ms (10k: 189 / 226 / 285 ms) |
| 2 | Same, pods Store cold (opened together with the list) | Rows with values 6.6 / 53 / 58 ms against the list's 52 / 53 / 58 ms; LIVE equal; no extra pass (100,000 calls in all; sync 24 to 35 s CPU, the list alone 22 to 24 s) |
| 3 | Backfill at tab open (2 columns, one `Require`), warm 100k Store | 100,000 calls. 1.8 / 4.4 / 5.3 s wall. 10.3 / 17.2 / 18.0 s CPU (about 105 µs per object at best; 6.3 predicted 7 s). 105 M allocations. 6.1 GiB allocated. Peak heap 1.21 / 1.32 / 1.38 GiB above a 684 MiB heap |
| 3 | A third column alone; a fourth alone | Each a full pass: 2.0 / 2.1 / 2.1 s and 1.9 / 2.0 / 2.9 s wall; 11.7 to 11.9 s and 10.7 to 15.3 s CPU. The cost does not depend on the expression: a pass decodes every object, runs the enrichers and recomputes every cell |
| 3 | Two columns in one `Require`; two `Require`s back to back | One pass each (100,000 calls). Back to back coalesces only because the second call came before the pass started [inferred: a later one restarts the pass, `store.go` `bfPending`] |
| 3 | Memory of the template cells | 12.3 MiB for 2 columns at 100k, about 64 bytes per cell; fully freed at release |
| 3 | 10k; 1M rows-only | 10k: 0.18 to 0.24 s wall, 1.0 to 1.3 s CPU, peak +145 to 155 MiB. 1M: no stored bytes, so a new column relists 1M pods: 67 s wall, 365 s CPU, 110 GiB allocated, peak +3.2 GiB |
| 4 | Rollout, about 1,000 pod changes/s (1,075 change events/s; a replaced pod counts twice), 10 s per probe, about 57 to 66 probes per run | Tab's Revision field: p50 53 / 55 / 61 ms, p99 102 / 107 / 117 ms. Each change gave 2 evaluations: the object, then the plugin's output. Template cells: p50 51 / 52 / 52, p99 53 / 55 / 57 ms. List alone (same probe, template columns released): p50 51 / 51 / 52, p99 52 / 54 / 56 ms |
| 4 | CPU during the rollout | With the tab and tables open 0.36 to 0.56 cores; list alone 0.32 to 0.56. No measurable difference. 1M: p99 103 ms (tab) and 66 ms (cells) |
| 5 | Second window, same tab and tables | 0 `Project` calls on pods and nodes. 0.07 s CPU. +0.14 MiB heap. Fields after 0.3 to 0.7 ms, pod cells after 2.1 to 2.9 ms |
| 6 | Last close | The `cel:` ids leave the set (16 ids back to 14). The shrink pass remaps cells without decoding: 0 calls, 0.7 to 1.3 s CPU, +130 to 150 MiB transient. 15 MiB freed (1M: 6.6 s CPU, 86 MiB freed) |
| 6 | Reopen | A full pass again: 2.0 / 4.1 / 4.1 s to the template values, 11.3 to 17.7 s CPU, peak +1.30 to 1.39 GiB |

**Pass or fail.**

- **The tab's own fields within 100 ms.**
  - Warm: **pass** (2.7 to 53 ms).
  - Cold: **marginal fail**, median 108 ms. The cause is two Session ticks: the
    object, then the plugin's output.
  - Reopened: **fail**, 0.8 to 1.4 s at 100k. The cause is the plugin queue.
  - Pod tab in cells mode: **fail**, 0.7 to 5.6 s.
  - Pod tab in evaluate mode: **pass**.
- **View rows within the list's normal first-load time.**
  - Pods Store cold: **pass**. The values come with the first rows, and no
    extra pass runs.
  - Pods Store warm: **fail** for the values. They take 1.7 to 5.3 s, against
    1 to 200 ms for the same list on the same Store. The names pass (56 ms).
    The values beat a cold list's LIVE time (4.4 to 10.6 s) but not its
    first rows (52 ms).
  - 1M rows-only: **fail**. A relist takes 67 s.
- **A second window adds no backfill: pass**. It made 0 `Project` calls.

**Why.** There are two facts in the engine [T0, from the code and the
counts]:

1. `Projector.Require` is per GVR. One new id changes the column set of
   every Store of that kind, in every namespace and every connected
   context. Each of those Stores then reprojects every object: it decodes
   the object, runs the enrichers, and computes every cell, not only the
   new one. `Objects.Watch` requires its `cel:` ids the same way. So a
   per-object tab in cells mode pays for the whole kind.
2. A release removes the ids. So every close and reopen pays again.

**The alternatives, with numbers.**

- **(a) A template-scoped column set.** A plugin's view-table column
  expressions join the GVR's column set when the plugin loads, deduplicated
  by expression, as plugin list columns already join it. Ingest computes
  them, so opening, closing and reopening a tab costs nothing.
  - Costs:
    - about 6 MiB per column per 100,000 objects, held while the plugin is
      loaded [T0: 12.3 MiB for 2];
    - a few µs per column per change [inferred from 6.1's 3 to 5 µs for 10
      columns];
    - one pass per warm Store when the plugin loads or reloads: 10 to 18 s
      CPU and +1.2 to 1.4 GiB transient at 100k; a relist at 1M rows-only. It runs
      when the plugin changes, never when a tab opens.
  - Facets on cells (T13) keep working.
- **(b) Evaluate-on-window.** Compute template cells only for the rows in a
  window, from the stored bytes.
  - Cost: 4.5 to 4.7 ms CPU per 100-row window [T0, rough prototype: decode
    and two expressions], no pass, no memory.
  - Limits: it cannot sort, filter or facet on a template column without
    cells everywhere. A rows-only Store has no bytes.
  - So it needs (a) or an on-demand pass for those, as `fullSweep:
    onDemand` does.
- **(c) Incremental backfill, an engine change useful in any design.** The
  pass decodes and evaluates only the new ids and keeps the old cells.
  - Cost at 100k: 1.1 s wall, 6.2 to 6.4 s CPU, 3.5 GiB allocated, peak +739
    to 806 MiB [T0, rough prototype]. That is about half of today's pass.
    Decoding is most of what is left.

**Recommendation: (a), plus (c) as an engine task.** It keeps T12's shape
(view tables are Views whose columns are cells) and T13's facets. It moves
the only pass to plugin load. (b) is cheaper per tab, but it gives up sort
and facets on template columns, which section 4.6.1 promises.

**What changes in the plan.**

- **T9:** keep plugin output per UID after a Store is released, and enrich
  objects that have an open panel first. Today a reopened tab waits behind
  the kind's whole queue: 0.8 to 1.4 s at 1,000 nodes, 2.2 s at 5,000.
- **T10:** the protocol is unchanged. The Session should send a new
  subscription's first state without waiting out the tick. With that, a
  cold tab is one tick plus the plugin, about 55 ms [inferred from the
  first-model times].
- **T11:** drop "cells mode over `WatchObject`". Per-object panels evaluate
  the watched object (evaluate mode). The spike measured 140 µs per update
  for evaluate mode and 55 µs for cells mode. Here a panel update took 58
  to 94 µs, including decoding the object, and the pod tab showed its
  fields in 4 to 54 ms with no pass. Plugin output
  (`plugins.<key>`) must reach the panel from the `Enrichment`'s per-UID
  output (T9), not as a `cel:plugins.<key>` cell, because that cell is a
  `Require` on the GVR too.
- **T12:** template column ids are no longer required per panel. They
  belong to the GVR's column set from the plugin's load, by (a). The loader
  (T6) hands them to the Projector, as `plugin/columns.go` does for list
  columns. Views still need `cel:` ids among `column_ids` and sort keys.
- **T13 and T14:** unchanged.
- **Engine, outside this plan:** an incremental backfill (c); and bound a
  pass's transient heap, which went 1.2 to 1.4 GiB above a 684 MiB cache at
  100k, outside the 1 GiB budget.

**Not measured.**

- **The real frontend.** The client was Go over the real WebSocket, so the
  Svelte renderer's cost is not included.
- **The real panel protocol.** There was no `PanelState` proto, no 50 ms
  panel coalescing and no `Welcome.features`.
- **Views requiring `cel:` ids themselves.** The panel called `Require` for
  them.
- **Sort, filter and facets on a template column.** Views cannot sort by a
  `cel:` id today.
- **Plugin output changes at the source.** The synthetic node's readiness
  never changes; the spike measured 52 ms.
- **The backfill of other contexts' Stores** [inferred only].
- **The app's `Bootstrap` wiring.** The engine was assembled as the load
  tests assemble it.
- **Data sources, and a pod enricher in Wasm.**
- **At 1M:** the direct third and fourth column passes, and repeat runs.
  Its template values appeared within 0.2 s only because the relist
  returns pods in name order, which is the table's sort.

**The tracer** is the throwaway commit 55807f9 on the local branch
`spike/t0-tracer`, not to be merged. It holds the code, the templates, the
runner and the result JSON. Run it with
`spikes/pluginui/tracer/run.sh <pods> <tag> [-coldpods|-proto|-passes=false]`.

#### 14.2.2 T9 as built (2026-12-20)

Code: `internal/plugin/enrichment.go`, `output_cache.go`, `output_read.go`;
`EnqueueFirst` in `wasm_runtime.go`; `engine.Config.WrapObjects` and the
server's wiring. Reference: `PLUGIN_ARCHITECTURE.md`, "Retained output" and
"Reading one object's output".

- **No blank, and the second update comes at once.** The engine never
  blanked a changed object's plugin value: it kept the previous output per
  UID, and the spike's "blank" was that stale value, shown as current for
  the 50 ms flush. A change still gives a consumer two updates, the object
  (previous output) and then the new output, but the output is now
  announced at once when it is the first after a quiet period or the object
  is focused (only batches wait the 50 ms), so both usually reach a client
  in one Session tick. Object change to new output in a list: 51 ms before,
  0.2 to 0.5 ms after (`TestChangedObjectKeepsItsOutputUntilTheNewOne`).
  The direct read sees `stale` (previous value), then `fresh`: two
  notifications, never `pending` between them.
- **What list cells show.** As before, except: an output kept while no
  Store followed its object, whose object has changed since, is `PENDING`
  in a list, not the old value (it may be arbitrarily old and a list cell
  has no marker); unchanged objects show their kept output at once in a
  Store loaded again (its grace period over) or recomputed (a new column),
  where they were `PENDING` until every object of the kind had been
  enriched again. Panels get the outdated output as `stale`.
- **Retained output**, bounds and invalidation: `PLUGIN_ARCHITECTURE.md`.
  Defaults: 128 MiB of values per plugin, 384 MiB in all; 100,000 retained
  entries per plugin, 250,000 in all; about 600 bytes per entry of a
  typical output (measured: 603 to 4,667 bytes for four output shapes,
  charged 1.01 to 1.14 times that). Output is now keyed by context id too:
  two contexts on one cluster used to share it.
- **For T11.** `Enrichment.Output(OutputRef{Context, GVR, UID, Plugin})`
  (the plugin's name, not its key) gives `plugins.<key>` and its state without a column requirement
  (`TestOutputReadAddsNoColumnRequirement`: no `Project` or `Require`
  call); `WatchOutput(ref, fn)` notifies and focuses; `Focus(ObjectID)`
  puts an object ahead of every plugin's queue while held. A panel marks a
  `stale` value once `StaleSince` is 2 s old (3.10).

Measured with the T0 method (synthetic cluster over loopback HTTP, the real
engine, node-annotator in Wasm), `taskset -c 6-11`, `GOMAXPROCS=6`, three
processes of three reopens each, min / median / max; the harness is
`internal/plugin/measure_test.go` (`KLADOS_T9_NODES`, `KLADOS_T9_PODS`):

| Measurement | Before | After |
|---|---|---|
| Node tab reopened, 1,000 nodes: time to the plugin value as a `cel:` cell | 258 / 563 / 609 ms; 1,000 plugin calls | 5.8 / 7.4 / 16.7 ms; 0 calls |
| Same, 5,000 nodes | 158 / 2,324 / 4,382 ms; 1,736 to 5,000 calls | 21 / 37 / 72 ms; 0 calls |
| Same, through `Output` (T11's way, no `cel:` cell) | not available | 0.7 to 0.9 ms (1,000), 3.0 to 5.6 ms (5,000), from opening the Store and watch |
| Node tab cold: first plugin value | 53 to 58 ms | 6.4 to 7.1 ms |
| 100,000 pods, the test guest's echo enricher (4 short strings): heap of the outputs (after enriching every pod, minus before) | 85.4 MiB, 895 B per pod (all 3 runs) | 94.4 MiB, 990 B per pod (all 3); the cache charges 54.4 MB of values |
| Same, update path under a rollout (about 1,150 changes/s for 10 s, every pod change enriched): CPU | 14.09 / 14.33 / 14.33 s | 13.75 / 14.06 / 14.10 s |
The remaining `cel:` cell time after is the pass its `Require` costs over
the kind; T11 reads the output directly instead.

#### 14.2.3 T12 as built (2026-12-20)

Code: `internal/plugin/columns.go` (with the registry), the Projector in
`internal/realtime/projection` (`governor.go` for the cost limit),
`internal/realtime/view/terms.go`; the engine side, the incremental
backfill, is `REALTIME_REDESIGN.md` 6.3.1. This is recommendation (a) of
14.2.1 plus (c).

**How template cells reach the column set.** When a plugin registers, the
registry collects its template cells. Each is the expression of a view
table's column (`value` and its parts, `sortBy`) or `rowKey`, or a view's
`filter`, facet or sum, in a template or a fragment it includes. The registry
keeps one per kind and expression, in source order. `MergeDescriptor`, which
the realtime Projector already reads, appends them to the kind's columns as
`cel:<expr>` with the plugin's load number, and `ColumnGVRs` names their
kinds. The plugin service already invalidates those kinds on load, reload,
upgrade, disable and unload, so nothing else changed there. Not cells:
`rows` tables, expressions that read `item` or `index` (a list inside a
value), and per-object panel expressions (T11 evaluates them). The cells of a
`listColumn` template are collected the same way (T30, 4.17).

- **Ids.** A cell's id is `cel:` + `Expr.Source`, exactly as written. A panel
  puts that among a view's `column_ids`. Its sort key is `cel:` + the
  `sortBy` expression, or the value's when there is none: the View requires
  `sort:cel:<expr>`, an alias that costs nothing. A view's `filter` goes in as
  `Filter.CEL` with the same text, which is the same cell. Guards are not
  folded into ids: a value's `when` is a cell of its own.
- **`self` and `row`** are the row object, without any plugin's output, in every
  `cel:` cell; bare names are its fields, and `plugins.<own>` is the plugin's
  output. Two plugins with the same expression share its cell, which is why
  `self` cannot hold the output of one of them.
- **Only declared kinds** (decision 5): the loader refuses a view of a kind
  without `list` and `watch`, and the registry checks it again.
- **Errors are local**: a cell that fails for an object is `CELL_STATE_ERROR`
  for that object only.
- **Structured scope terms**: `view.ScopeTerms` turns a view's evaluated
  `labelSelector` (string or map) and `ownerUid` into `FilterTerm`s. Its
  `namespaces` are the query's. It refuses what the terms cannot say: `in`
  with several values, `gt` and `lt`, and `names`, since `FIELD_NAME` matches
  a substring.

**Limits.**

- Count: 24 distinct cells per plugin per kind; past them the rest are left
  out, with a warning on the plugin page naming the first left out. 48 per
  kind for all plugins together, taken from the plugins in turn by name; past
  them, a WARN log.
- Cost: each cell keeps the cell cost and work limits of 5.6. On top, a plugin's
  cells may cost 1,000 cost units per object on average over windows of
  1,024 objects, their work included at 40 units for one, and all plugins'
  cells 2,000. A plugin over its budget, or
  the costliest one while all are over theirs, has its cells of that kind
  switched off until its next load: they leave the set, read
  `CELL_STATE_UNAVAILABLE` and cost nothing, with a WARN log. Before the
  switch-off, the worst a plugin can cost is the budget of one window, 40 ms
  of CPU as the units count it and up to about twice that on the clock, and
  the objects being computed when it is passed: a window ends as soon as its
  whole budget is spent. What comparisons do is in it.
- Memory: 32 bytes per cell per object plus its text (3 to 9 MiB per cell
  at 100,000 objects measured), so up to about 200 MiB for a plugin at its
  count limit, counted against the cache budget like every other cell.

**What happens to a warm Store.** The kinds in use need no pass of their own
when templates are known before their lists load (the cold rows below).

| Event | Effect |
|---|---|
| Plugin loaded or upgraded while the list is open | The new and changed cells are computed incrementally: only those cells, rows in open windows first |
| Plugin reloaded, templates unchanged (hot reload, re-enable) | Nothing. The set returns to the earlier set, and Records still on it are current |
| Plugin unloaded or disabled | Its cells are absent at once (`Record.Cell`); the memory is freed 30 s later by a remap with no decode; a reload within those 30 s costs nothing |
| A plugin's cells switched off by the governor | As an unload, for that kind |

**Measured**: `REALTIME_REDESIGN.md` 6.3.1 has the conditions and spread.
100,000 pods, the T0 cells, before (main) and after, min / median / max
of three runs:

| Measurement | Before | After |
|---|---|---|
| Template cells known before the list loads: `Project` calls | 100,000 | 100,000 (no pass) |
| Heap of the list with 4 template cells | 715 MiB, 680 MiB without | the same |
| A sort and a filter on template cells, list warm | sort by a `cel:` id not possible; a filter is a pass | 0 calls (`TestTemplateCellsKnownAtLoadCostNoPass`) |
| 1 cell added to the warm Store: 100 visible rows show it | 3.8 / 3.8 / 6.3 s | 18 / 18 / 44 ms |
| Every pod has it; CPU | 3.8 / 3.9 / 6.3 s; 12.8 / 12.9 / 15.4 s | 3.2 / 3.4 / 5.9 s; 11.7 / 12.7 / 14.5 s |
| Peak heap above the live heap (701 MiB) | 1,257 / 1,312 / 1,377 MiB | 278 MiB |
| 4 cells added: visible rows; every pod; CPU | 4.1 / 4.1 / 4.7 s; same; 13.5 / 13.7 / 15.8 s | 18 / 24 / 47 ms; 3.8 / 3.9 / 5.9 s; 13.4 / 14.7 / 15.8 s |
| Plugin reloaded, templates unchanged | a full pass | 0 calls |
| The plain list (six runs): LIVE; sync CPU; rollout CPU | 5.70 / 6.67 / 9.02 s; 24.8 / 26.4 / 31.7 s; 0.35 / 0.36 / 0.39 cores | 5.59 / 6.59 / 16.33 s; 25.4 / 27.0 / 35.4 s; 0.35 / 0.35 / 0.46 cores |

The cells cost 32 bytes per object plus their text: 3 MiB for the ready
count, 34 MiB for all four at 100,000. A whole pass costs about what it did,
because decoding the stored objects dominates it; what changed is that it
runs only when a plugin's templates change while a list is open, shows the
visible rows first, and stays within the memory budget.

**For T11 (panel manager).**

- Open view tables with the cell ids above, and do not `Require` them.
- Per-object panels evaluate their object, as 14.2.1 says.
- A cell that reads `plugins.<own>` reads null, not pending, until the
  plugin has enriched the object. The enrichment layer
  (`internal/plugin/enrichment.go`) marks only `<plugin>/<id>` columns
  pending; giving template cells the same needs it to know a `cel:` cell's
  plugin, which the registry has.
- Unavailable cells, from an unloaded plugin, a switched-off one or one over
  its count, arrive as `CELL_STATE_UNAVAILABLE`.
- **Stale needs a timer.** `Enrichment.Output` answers `stale` with
  `StaleSince` as soon as the object changed, and a panel marks the value
  once that is 2 s old (3.10). Nothing notifies when the 2 s pass, so the
  manager evaluates again then, unless the new output came first.
- **A failed enrichment is not retried** until the object changes (or the
  plugin is reloaded): `OutputError` is a lasting state, not a pending one,
  and the panel should say so rather than wait.
- **Sharing**: key evaluations by `PanelRequest.ShareKey()`. Tick only while
  some window's `PanelHost.Hidden` is false, and evaluate at once when the
  first one shows the panel again.
- **Take each state's `Revision` from `realtime.NextVersion`** and set
  `TargetUID` from the Record evaluated. RunAction must refuse a revision
  that is not the current state of the panel, and one whose status is
  `LOADING` (it has no model of its own), and must check the UID of the
  object it changes.
- **Panics**: the Session guards `Open`, `Current`, `Update` and `Close`. The
  evaluation and data-source goroutines are the manager's own and need a
  recover that ends their panel.
- Keep whole models and latest-wins delivery (3.11).

**For T13 (facets on cells).** A view's facet expressions are cells from the
plugin's load, so counting them costs no pass. Count them by
`Record.OwnCell`, as the order index does: a facet table updated
incrementally must not see a value change while the Record does not. Cells
pending for a backfill have no value yet.

**What this needs of the Session and proto** (the first is there, the second
is not):

- **Held rows** are sent again. The Session resends a row when its Record's
  version changes, which alone would leave a new column unavailable (or a
  removed one's last value) in rows the client holds. It therefore remembers
  the newest column set each row was sent by, and sends the row again when
  the set has changed and the row has a value the client was not sent.
- **Two filter terms**: an exact name match with several names
  (`FIELD_NAME_EXACT`, or a repeated `values` on `FilterTerm` meaning any of
  them) for `names`, and multi-value label `in` the same way.

#### 14.2.4 T11 as built (2026-12-22)

Code: `internal/plugin/ui/panel` (its package comment has the shape),
`internal/server/panels_inputs.go` (what it reads of the services), wired in
`server.Bootstrap` for serve, the desktop and the native client. End to end,
over a synthetic cluster, a Session and a client in process at once:
`TestPanelEndToEnd`.

- **Inputs and evaluations are two things** (`inputs.go`, `evaluation.go`).
  Windows with equal requests (`ShareKey`) share the inputs: the object, its
  plugin output, data sources, view sizes, `host`, and one goroutine that owns
  them. A source only says that something of its kind changed; the goroutine
  reads that input again and evaluates if what the template can see of it
  differs: the fields of `host` it reads (`Deps.Host`), the object's bytes (not
  its cells), its plugin output, the sources and view sizes it reads, the
  answers discovery gave it. Read-only mode concerns every template. Below that,
  an object or list that several panels read is watched and decoded once.
- **Evaluations.** Windows that add nothing to the inputs share one too, with
  its state. A window that adds something of its own (`handle.SetInput`, the
  values of its form with their revision) gets an evaluation of its own over
  the same inputs, on the same goroutine, for as long as it is open. It goes on
  from the one it had: model, strikes, how long a late one waits. A keystroke
  costs one evaluation of the template, and nothing else: the arguments of the
  sources are evaluated once per change of the inputs, for all windows, and
  nothing is opened or closed. A model equal to the last one is no new state.
  An answer to an input always is one, because the form in it has the input's
  `inputRev` (4.8.5), and so is the first of an evaluation of a window's own: the
  state before it is forgotten with the evaluation that drew it, and RunAction
  has to know what is shown. An evaluation that was late answers nothing until it
  was made.
  - *Chosen tabs* (T30) come in `PanelHost.tabs` and are such an addition: the
    state there is stays until the one for them.
  - *More of a list* (4.2.1) comes the same way, in `PanelHost.tabs`.
  - *Windows of tables* (4.6.1) come in `PanelHost.tables`, and are bound as
    `Bindings.Tables`. `ui.Kept` has what the paged tables know of their rows, for all
    evaluations over one state of the inputs; a window with a form that was
    filled in has its own. A page is an evaluation of the template without
    its lists, and counted in `shownState.size`.
  - Windows whose additions are equal, forms aside, share the evaluation.
- **Hidden panels are not evaluated.** While every window hides a panel its
  goroutine only notes what changed, and reads nothing. It evaluates when a
  window shows it, or when an action asks for the inputs (`Now`). A panel that
  was never shown is `LOADING`.
- **No calls to a cluster.** Objects come from the object watch, `lookupAll` and
  sizes from Views without columns, so an outage, a refusal and a recovery are
  those of the engine. There was nothing to pass through `AppService.Serve`.
- **States.** No object, no permission, an unserved kind or a cluster that is
  down before the object was read are `ERROR` with the reason, and recover by
  themselves. The last model stays, but not after a refusal, and never for
  another object of the name: a result is dropped with the object it was drawn
  from. With a model and a lost cluster or an expired login it is
  `STALE`. A template whose `when` is false is `LIVE` without a model.
- **Turns.** A plugin evaluates one panel at a time, and all plugins together
  compute on at most half of the processors. So a slow template holds up only
  its own plugin, and never the lists. What a panel reads is decoded in the
  plugin's turn alone: 500 large objects take seconds.
- **Nobody waits for the plugin service** with the manager's lock: `Open`
  resolves the plugin first, `Update` takes it from the panel the window has,
  and `Registry.Register` parses a plugin's expressions before it locks.
- **Too expensive** is a matter of cost (5.6), never of time. Three in a row of
  one evaluation switch the template of that load off for every window, unless it
  was made with what one window typed; the
  panel and the plugin's page say so, and nothing of it stays open. One that was
  only late is tried again less and less often, which bounds a template that is
  always late to 0.64 s a minute. An action has the newest inputs all the same.
- **Failures** of expressions are logged once each, without the message, which
  may quote the object, and counted per load. `ListPlugins` gives them to the
  plugin page (`Manager.Failures`, 5.7).
- **At most 1,000 evaluations** in all, asked when a panel is opened. A window
  that has its panel keeps it, whatever it contributes. The limits per window
  are the Session's.
- **In process** (`panel.Local`): see `NATIVE_PORT_PLAN.md`, 3.1. It takes no
  limits of its own.
- **RunAction** asks the manager itself (`services.ActionPanels`, 4.10.5):
  states are known while shown and 30 s after, at most 10,000 and about 64 MiB
  of replaced ones, counted with params, settings and namespaces; a closed panel
  keeps no model. Of a Secret's panel that reads plugin output only the newest
  is, while it is open. `Now()` includes changes the panel has not drawn yet.

Beyond the evaluator's part of the plan: `ui.Views` and `Result.Tables` name
the views whose size a template shows, so `views.<v>.count` and `state`, and
`total` in a view table's title and footer work. Facets and sums: 14.2.5.

Not there yet:

- A plugin's value follows its object's change 50 ms later when both come at
  once, because the object's own change was just evaluated (3.7).

**Measured** (`BenchmarkObjectChange`): one of 100 pods changes at the synthetic
API server; time until the last panel has the model, and the CPU of the whole
process for it. A pod tab of 15 expressions and two tables, `GOMAXPROCS=3`, load
average 25 to 48 from other work, three runs of 80 changes.

| Open panels | CPU per change | p50 | p95 |
|---|---|---|---|
| none (server, engine, one object watch) | 0.60 to 0.63 ms | 0.4 to 0.5 ms | 0.6 to 0.7 ms |
| 1 | 1.2 ms | 0.9 ms | 1.3 to 2.3 ms |
| 10 evaluations of the pod | 2.9 to 3.1 ms | 2.2 to 2.3 ms | 3.9 to 7.0 ms |
| 100 evaluations of the pod | 22 to 23 ms | 23 to 27 ms | 33 to 46 ms |
| 10 windows of one evaluation | 1.2 ms | 0.9 ms | 1.2 to 1.8 ms |
| 100 windows of one evaluation | 1.5 ms | 1.0 ms | 1.8 to 2.3 ms |

The same with inputs and evaluations apart, load average 16 to 22, against the
build before it on the same machine: 1 panel 1.0 ms of CPU and 0.8 ms p50 (1.0
and 0.8 before), 10 panels 2.7 and 2.0 (2.6 and 2.0), 100 panels 21 and 15 (19 and
14), 100 windows of one evaluation 1.3 and 0.85 (1.3 and 0.89). Windows of one
panel that each have input: 10 cost 2.3 ms and 1.5 ms p50, 100 cost 14 ms and 10
ms. Hidden panels cost nothing.

A Session adds up to its tick of 50 ms; the spike had 2 to 5 ms for one panel.

#### 14.2.5 T13 and T45 as built (2026-12-23)

Code: `internal/realtime/view/facets.go` and `sum.go`, the `FilterCell` conditions in
`member.go`; `internal/plugin/ui/tallies.go`, `panel/counts.go`;
`frontend/src/lib/realtime/search.ts`. The engine's side is
`REALTIME_REDESIGN.md` 6.7.1.

- **One mechanism**: a tally, kept by the View like the facet tables of labels
  were. The first request scans the rows once; every later change of a row takes
  the old cell back and counts the new one. A tally that nobody has read for a
  minute, through 100 changes that would have told him of it, is dropped.
- **Over which rows**: a facet of a cell is over the rows that pass the View's
  filter, its own `FIELD_CELL` terms on that cell apart ("the values of this
  column under the other filters"). A template's view has no such terms, so for
  it that is the view's rows. The kinds for labels, annotations and namespaces
  stay over the scope. Sums are over the rows.
- **What a template pays for**: the panel manager asks for the facets and sums
  that its expressions name (`Expr.Tallies`), not for all that are declared; a
  `views.<v>.facets[x]` or a whole map asks for all of them. They come from the
  one View that the count comes from. The loader refuses a name that the view does
  not declare. A hidden panel reads nothing, so what it asked for ends with the
  rule above.
- **Cells**: `sums` are cells of the kind from the plugin's load on, as `filter`
  and `facets` are, within the same 24 per kind.
- **Secrets**: a cell is computed from the object as the cache keeps it, without
  a Secret's values, so there is nothing of them to count or to add up.
- **`FilterTerm.values`** is there now, for `FIELD_CELL`: the two terms that 14.2.3
  misses (`names`, `in` with several values) can use it.
- **Plugin output**: a cell that reads `plugins.<own>` is null until the plugin has
  enriched the object (14.2.3), so a facet counts it as `''` and a sum as nothing until
  then, not as missing.
- **Not in the protocol**: sums reach a renderer as values of a panel, so the
  Session has no message for them.

**Measured** (`BenchmarkCellTallies`, 100,000 rows, `GOMAXPROCS=3`, load average
30 from other work):

| | first request | a request | per change of the counted cell |
|---|---|---|---|
| nothing asked for | | | 6.3 µs, 320 B (the move in the index) |
| facet, 20 values | 12 ms | 3 µs | 5.8 µs, 320 B |
| sum of ints | 14 ms | 0.2 µs | 6.4 µs, 366 B |
| sum of quantities | 37 ms | 0.9 µs | 6.5 µs, 320 B |

A View that nobody asked is as before: `BenchmarkIndexBuild`, `Reposition` and
`FilterChange` against the build before it allocate the same to within 0.1 %, and their
times differ by less than two runs of one build do. The first scan holds the View's
lock, once. The whole engine with a list of 100,000 pods open and nothing asked for
(`TestLoad`, 59 changes a second, `GOMAXPROCS=3`, load average 6 to 8, three runs in turn):

| | before | after |
|---|---|---|
| Heap per object, end to end | 6,899 to 6,900 B | 6,899 to 6,900 B |
| First load; its CPU | 6.9 to 7.8 s; 19.2 to 21.0 s | 7.2 to 7.4 s; 19.9 to 20.5 s |
| Peak heap of the first load | 1,346 to 1,358 MB | 1,354 to 1,418 MB |
| Churn | 0.03 cores | 0.03 cores |

### 14.3 Tasks

Wave 1 is `ui/1.0`; wave 2 is `ui/1.1`. All of it is built; the number behind "Done" is the
section that says how.

| # | Task | Files | Depends on |
|---|---|---|---|
| T0 | Tracer (14.2). **Done** (14.2.1) | scratch | none |
| T1 | Template schema `ui.v1.json`, the whole 1.0 vocabulary, with `x-since` and examples. **Done** (10.2) | `schemas/ui.v1.json` | none |
| T2 | Model schema; manifest additions (`extensions.ui`, `extensions.data`, verb `patch`, `permissions.metrics`); codegen. **Done** (3.8) | `schemas/`, `internal/plugin/schema/`, `internal/plugin/types/`, `frontend/src/lib/plugins/types/`, `mise.toml` | T1 |
| T3 | Shared CEL environment: add the `ext` and Kubernetes libraries; confirm each exists at cel-go v0.27.0 or upgrade. **Done** (5.2) | new `internal/celenv/`, `internal/realtime/projection/compile.go` | none |
| T4 | klados helpers and macros (5.3) with tests. **Done** | `internal/celenv/` | T3 |
| T5 | Loader passes 1 to 3: YAML positions, schema, expression scopes, fragments. **Done** (10.8) | new `internal/plugin/ui/load.go` (from `spikes/pluginui/tmpl/load.go`, `cel.go`) | T1, T4 |
| T6 | Loader passes 4 and 5; problems on the plugin page; one-pass reporting. **Done** (10.6) | `internal/plugin/ui/`, `internal/plugin/loader.go`, `registry.go`, `frontend/src/routes/settings/` | T5 |
| T7 | Evaluator core: values, blocks, `let`, guard folding (from `spikes/pluginui/tmpl/eval.go`). **Done** (3.12) | `internal/plugin/ui/eval.go` | T2, T5 |
| T8 | Evaluator limits and budgets; data sources `lookup`, `lookupAll`, `const`. **Done** (5.6) | `internal/plugin/ui/` | T7 |
| T9 | Keep the last plugin output per UID; stale marking. **Done** (14.2.2): retained after release, bounded; focus; direct read | `internal/plugin/enrichment.go`, `output_cache.go`, `output_read.go` | none |
| T10 | Panel protocol: proto, Session plumbing, `Welcome.features` "panels". **Done** (3.11) | `proto/klados/v1/realtime.proto`, `internal/realtime/session/`, `frontend/src/lib/realtime/client.ts` | T0 |
| T11 | Panel manager: sharing, coalescing, `tick`, an API for a client in process, the inputs of RunAction. **Done** (14.2.4) | `internal/plugin/ui/panel/`, `internal/server/panels_inputs.go` | T8, T10 |
| T12 | View tables: `cel:` column ids on Views; structured scope terms. **Done** (14.2.3): template cells in the column set from the plugin's load, the incremental backfill | `internal/realtime/view/`, `engine/` | T0, T3 |
| T13 | Facets on cells (`KIND_CELL`); `views.<v>.count` and `facets`. **Done** (14.2.5) | `proto`, `internal/realtime/view/` | T12 |
| T14 | Paged rows: windows, sort and search on the server. **Done** (4.6.1) | `internal/plugin/ui/eval_paged.go`, `panel/`, `RowsTable.svelte`, `widgets/tmpl/table.go` | T11 |
| T15 | `RunAction`: re-resolution, read-only and disabled checks, handler and `$api` facade (4.10.5). **Done** | `proto/klados/v1/plugin.proto`, `internal/server/plugin_handler.go`, `internal/services/pluginaction*.go`, `internal/plugin/ui/resolve.go`, `frontend/src/api/…` | T8 |
| T16 | Host mutations: `patch`, `apply`, `delete`, `ifUnchanged`, preview diff, undo, audit, recent actions. **Done** (4.10.6) | `internal/services/pluginaction_effects.go` | T15 |
| T17 | Wasm data functions: `plugin_data`, cache, invalidation, `ui.invalidate`. **Done** (6.1) | `internal/plugin/datafn.go`, `host_api.go`, `ui/panel/functions.go` | T2 |
| T18 | Wasm actions: `plugin_action`, targets, results, write tracking, `mutates` enforcement, `k8s.patch`. **Done** (6.2) | `internal/plugin/action.go`, `host_api.go`, `internal/services/plugin_writes.go` | T2 |
| T19 | Operations. **Done** (6.3), on both frontends | `internal/plugin/operation.go`, `internal/services/pluginaction_operation.go`, `frontend/src/lib/stores/operations.svelte.ts` | T18, T15 |
| T20 | Go SDK and `host_api.v1.json` for T17 to T19. **Done** (6.1 to 6.3) | `sdk/go`, `schemas/host_api.v1.json` | T17, T18 |
| T21 | Web values as leaf components (no imports from `plugins/` or `realtime/`); `ViewCell` uses them; `formatAge` for the future; icon set. **Done** (4.13) | `frontend/src/lib/plugins/ui/values/`, `ViewCell.svelte`, `utils/age.ts` | T2 |
| T22 | Web display blocks and containers. **Done** (4.14) | `frontend/src/lib/plugins/ui/blocks/` | T21 |
| T23 | Web collections (rows tables, view tables through `ViewTable`, list, conditions, timeline, steps), actions, confirmations, toasts. **Done** (4.16) | `frontend/src/lib/plugins/ui/` | T21, T12 |
| T24 | Web host blocks: events, logs, terminal, related, metadata, yaml, code, diff. **Done** (4.15) | `frontend/src/lib/plugins/ui/host/` | T22 |
| T25 | `metric` data source; PromQL interpolation and escaping; `chart` (web, and `query` in the native one). **Done** (3.4.2, 4.7.3) | `internal/plugin/ui/{promql,metrics}.go`, `ui/panel/metrics.go`, `internal/services/metrics_templates.go`, `frontend/src/lib/plugins/ui/chart/` | T8, T22 |
| T26 | Markdown: host parse (goldmark) to rich text; `RichText` renderer. **Done** (4.4.2) | `internal/plugin/ui/markdown.go`, frontend | T7, T22 |
| T27 | Server form evaluation: `UpdatePanelInput`, `validate`, dependent `options`, `when`. **Done** (4.8.5) | `internal/plugin/ui/eval_forms.go`, `eval_inputs.go`, `internal/server/panels.go`, `internal/realtime/session/`, `frontend/src/lib/plugins/ui/inputs/panel-host.ts` | T11 |
| T28 | Web inputs (15). **Done** (4.8.4) | `frontend/src/lib/plugins/ui/inputs/` | T21 |
| T29 | Dialogs and multi-step flows, server and web. **Done** (4.9.1) | `internal/plugin/ui/eval_host.go`, `eval_forms.go`, `frontend/src/lib/plugins/ui/dialog/`, `panels/PluginDialog.svelte`, `open-dialog.ts` | T27, T28 |
| T30 | Slots: detailTab, overviewField, listColumn (Projector columns), contextMenu, objectAction. **Done** (4.17) | `internal/plugin/columns.go`, `internal/plugin/ui/slots.go`, `frontend/src/lib/plugins/panels/`, `ResourceDetail.svelte` | T11, T23 |
| T31 | Slots: command, statusBar, headerWidget, sidebarEntry, page route, overviewCard, listBanner. **Done** (4.18) | `internal/plugin/ui/slots.go`, `frontend/src/lib/plugins/`, frontend routes and layout | T30 |
| T32 | Slots: settings form, createForm with YAML preview. **Done** (4.19) | `internal/plugin/ui/settings.go`, `eval_draft.go`, `internal/services/pluginsettings.go`, `PluginSettings.svelte`, `CreateResourceDialog.svelte`, `internal/native/app/draftform.go` | T29 |
| T33 | `secret` value: reveal flow and audit. **Done** (4.3.16) | `internal/plugin/ui/`, frontend | T21, T15 |
| T34 | CLI: `klados plugin check [--watch]`, `preview [--serve]`. **Done** (10.4) | `cmd/` (from `spikes/pluginui/cmd/preview`) | T6, T8 |
| T35 | CLI: `klados plugin test`, `init --ui`; SDK `uitest`. **Done** (10.5) | `cmd/`, `sdk/go` | T34 |
| T36 | Conformance harness (14.5): fixtures, model goldens, web accessibility projection, keyboard scripts. **Done** | `testdata/ui-conformance/`, `frontend/src/lib/plugins/ui/__tests__/` | T23 |
| T37 | Reference docs and gallery generated from the schema and fixtures. **Done** (10.7) | `docs/plugin-ui/`, a mise task | T36 |
| T38 | Migration switch B, its warning and defaults; deprecation warnings. **Done** (9.4) | `internal/plugin/consent.go`, `internal/services/plugin_consent.go`, `frontend/src/lib/plugins/loader.ts`, plugin page | T30 |
| T39 | Port the three examples (hello, node-annotator with `clusterHealth`, cert-manager). **Done** (9.4) | `examples/` (from the spike's YAML) | T31, T20 |
| T40 | Update `PLUGIN_ARCHITECTURE.md` and the plugin parts of `REALTIME_REDESIGN.md`. **Done** | `docs/` | T39 |
| T41 | Permission summary from templates, with patch path extraction. **Done** (7.4) | `internal/plugin/grants.go`, `internal/plugin/ui/uses.go`, plugin page | T6, T16 |
| T42 | Graph: layered layout on the host, model. **Done** (4.7.5) | `internal/plugin/ui/graph/`, `eval_graph.go` | T7 |
| T43 | Graph: renderers and outline alternative. **Done** (4.7.5), on both frontends | `frontend/src/lib/plugins/ui/graph/`, `internal/native/widgets/tmpl/graph.go` | T42, T22 |
| T44 | Tree and graph sources `ownership` and `references`. **Done** (4.6.3) | `internal/plugin/ui/eval_walk.go`, `ui/panel/` | T12, T8 |
| T45 | View `sums`. **Done** (14.2.5) | `internal/realtime/view/` | T13 |
| T46 | `picture`: SVG sanitiser, block, regions. **Done** (4.4.9), on both frontends | `internal/plugin/ui/svg*.go`, `eval_picture.go`, `frontend/src/lib/plugins/ui/picture/`, `internal/native/widgets/tmpl/picture.go` | T17, T22 |
| T47 | Rows 11 to 24 of section 12 as conformance fixtures. **Done** (12.2) | `testdata/ui-conformance/` | T36 |
| T48 | Rows 25 to 38 of section 12 as conformance fixtures. **Done** (12.3) | same | T36 |
| T49 | i18n string tables and `t()`. **Done** (11.3), on both frontends | `internal/plugin/ui/strings.go`, `internal/celenv/message.go`, `internal/ui/boot/locale.go` | T7 |

### 14.4 What can run in parallel

Groups chosen to touch mostly different files. About three agents per group, each in its own
worktree. A group starts when its dependencies have merged.

| Group | Tasks |
|---|---|
| 1 | T0, T1, T3, T9 |
| 2 | T2, T4, T12 |
| 3 | T5, T13, T17, T21 |
| 4 | T6, T7, T18, T22 |
| 5 | T8, T10, T20, T24, T28 |
| 6 | T11, T15, T23, T26, T42 |
| 7 | T14, T16, T25, T27, T36 |
| 8 | T19, T29, T30, T33, T34, T43 |
| 9 | T31, T32, T35, T37, T41, T44, T45 |
| 10 | T38, T39, T46, T47, T48, T49 |
| 11 | T40 |

**The critical path:** T0 → T10 → T11 → T30 → T31 → T39 → T40, with T1 →
T2 → T7 → T8 feeding T11.

### 14.5 The conformance suite

One suite checks the host and both renderers against the same fixtures.

```
testdata/ui-conformance/
├── templates/<set>/                 a plugin: its manifest.json and its templates
├── fixtures/                        the objects of the cases
├── models/<set>/<template>/<case>/
│   ├── inputs.yaml                  object, data, host, input
│   ├── model.json                   what the host must produce
│   ├── a11y.json                    what every renderer must expose
│   └── keys.txt                     optional: a keyboard script and the focus it must reach
└── render/<case>/                   model.json written by hand, and a11y.json: elements
                                     and states that no template of the suite produces;
                                     with host blocks also cluster.json
```

1. **Host.** Template plus inputs must give the model. Go test,
   `internal/plugin/ui`.
2. **Web renderer.** The model is rendered with vitest and
   `@testing-library/svelte`. A small walker turns the DOM's roles, names,
   values, states (`aria-expanded`, `-checked`, `-disabled`, `-current`,
   `-invalid`, `-busy`) and child order into the projection, which must
   match `a11y.json`. Keyboard scripts (`Tab`, `ArrowDown`,
   `Enter` …) must reach the named element.
3. **Native renderer.** The same model is drawn headless in go-gui, and what
   its accessibility tree says must match the same `a11y.json`
   (`internal/native/widgets/tmpl/conformance_test.go`, whose comment lists
   what go-gui cannot say). Elements that it does not draw yet stand for
   anything; what is around them has to be right.
4. **Until then**, a Go test in the spike module compiles one call per
   element to the go-gui widget section 4 names. That is criterion (d) of
   the parity rule, and it costs seconds to run.
5. **Screenshots** of both renderers (headless Chromium; go-gui offscreen,
   as `spikes/pluginui/verify` already does) feed the gallery. They are
   never compared pixel by pixel: two toolkits never match exactly, and
   such tests only produce noise.

An element enters a release only when all its cases pass (2.5), with no
`missing` node left in them.

**`keys.txt`** is a keyboard script that both renderers play, from the top of the
panel. A line is a key, and the role and the name of what has the focus after it, which
may be left out: `ArrowRight tab "Logs"`. `Tab* button "Scale"` is Tab until the button
has the focus: the two have different stops on the way (each cell of a native table is
one), and which come first is no part of the contract. A line with `#` is a comment.

**`a11y.json`** is an array in reading order. An entry is a string, which is
text a user reads, or a node:

| Field | Meaning |
|---|---|
| `role` | An ARIA role, or one of three of the suite's own: `field` (a label and its value; `name` is the label), `text` (a text with a description) and `missing` |
| `name` | The accessible name. For `code`, `insertion` and `deletion`, the text with its line breaks |
| `description` | The accessible description (tooltip, error, why disabled), left out when the name already says it |
| `level`, `value`, `sort`, `checked`, `expanded`, `selected`, `current`, `disabled`, `busy`, `pressed`, `required`, `invalid` | Level of a heading, number of a bar or what a text box holds (never a masked one), order of a column, states; only where they apply |
| `at` | A `time` has the moment and no words: those are the locale's, and each renderer's own tests check them |
| `missing` | The type of an element this suite has no renderer for yet; the task that draws it replaces the node |
| `children` | What it holds |

- Boxes that mean nothing to a user leave no trace: their content stands in
  their place. Nothing records markup, classes, colours or sizes.
- Pieces of one line are one string. White space is reduced to single spaces,
  except in `code`, `insertion` and `deletion`.
- `button`, `link`, `img`, `tab`, `progressbar` and `meter` have a name and no
  children. Rows and cells have children and no name.
- `cluster.json` is what a host block finds: `place` (4.15), `objects` by GVR,
  `logs` by namespace/pod/container, and `state` (`down`, `forbidden`,
  `syncing`; live when left out). A host block is a `region` with its caption.
  Of the log viewer, an open shell and the editor nothing more is listed: they
  are the app's own tools, which each renderer draws its way and tests itself.
- A view table has no rows here: its view has not answered, so it is `busy` and
  shows its columns. What it draws in them each renderer's own tests check.
- Everything is drawn at `host.now` 2026-12-20T12:00:00Z, with every handler
  present (so copy buttons and links are there), for the plugin "example", in
  a renderer that has not measured its width (a split diff is unified).
- go-gui has fewer roles. `region`, `article`, `note`, `status`, `tabpanel`,
  `field` and `blockquote` are its Group, `text` its StaticText, `tablist` its
  Tab, `tab` its TabItem, `meter` its ProgressBar, `table` its Grid. The
  native walker compares after this mapping, not by names go-gui lacks.

The web walker is `frontend/src/lib/plugins/ui/blocks/__tests__/projection.ts`.
`pnpm exec vitest run src/lib/plugins/ui -u` rewrites the files; the
difference is what users will be told, so review it as such. jsdom has no
layout: `mise run ui:gallery` draws the same models in headless Chromium at
280, 1,280 and 1,600 px, dark and light, left-to-right and right-to-left,
fails on text under 4.5:1, content that leaves its panel, targets under 24 px
and stops without a focus ring, and takes the screenshots of point 5.

---

## 15. Decisions for the owner

**Owner's answer, 2026-12-19: all seven as recommended.** That is: 1 (a)
templates, external links and the sanitised picture, Svelte modules only
behind a time-boxed "trusted UI" switch, the sandboxed iframe deferred; 2 (a)
contract parity until a native renderer exists; 3 (a) same-origin Svelte
components stop loading two releases after `ui/1.0`; 4 yes, host-performed
`patch`, `apply` and `delete`; 5 yes, template data limited to declared
kinds; 6 all six new slots; 7 (b) the app's own simple panels become
templates gradually.

1. **The escape hatch.**
   - (a) A and D from wave 1 and E in wave 2; B only for migration; C
     deferred (8.3).
   - (b) As (a), and build C (the sandboxed iframe) now.
   - (c) Keep B (trusted Svelte modules) permanently as the escape hatch.

   **Recommended: (a).** (b) adds a web-only tier that native frontends can
   never show, and it needs a WebKitGTK sandbox proof first. (c) keeps
   audit C1 open for exactly the plugins that use it, and ties the app's
   internals to third-party code.

2. **The parity rule.**
   - (a) Contract parity (2.5): web renderer, accessibility goldens and a
     checked go-gui mapping; a native renderer joins the same suite when
     one is built.
   - (b) Strict: keep a go-gui renderer in the tree and implement every
     element in both from the start.

   **Recommended: (a).** (b) costs about 12 more tasks now and about 40%
   more per element afterwards, for a frontend nobody has decided to build.
   With (a), the native frontend inherits a finished conformance suite and
   only has to pass it.

3. **When do same-origin Svelte components stop loading?**
   - (a) Two releases after `ui/1.0`.
   - (b) At `ui/1.0`.
   - (c) Never; keep the switch.

   **Recommended: (a).** It gives authors time, with the switch on only
   for plugins installed before the upgrade. (b) breaks installed plugins
   at once. (c) is decision 1(c).

4. **Declarative mutations.** Should the host perform `patch`, `apply` and
   `delete` actions itself, with a new `patch` verb in the manifest?

   **Recommended: yes.** It removes Wasm from most ecosystem actions, and
   it lets the host preview, audit, undo and enforce read-only exactly. The
   consequence: plugins can change objects with no code at all, so the
   permission summary must show patch paths (7.4). The alternative,
   commands only, keeps every action opaque to the host.

5. **Limit template data to declared kinds,** including views, lookups,
   pickers and tree sources, although the plugin's code never sees that
   data?

   **Recommended: yes.** The permission summary stays the complete answer
   to "what can this plugin show me". The cost: a plugin that wants a
   generic "all workloads" tab must list each kind. With no limit,
   templates could show any kind with the user's credentials, and nobody
   could audit that from the manifest. The same rule decides `gvr: "*"`
   templates (a tab on every kind): allowed only with self-scoped content.

6. **New slots.** Adopt `page`, `overviewCard`, `listBanner`,
   `objectAction`, `settings` and `createForm`?

   **Recommended: all six.** Each is a place to put blocks that already
   exist, and section 12 uses each of them. The review argued against
   plugin pages; a large vocabulary makes them safe and cheap. The
   alternative, only `page` and `objectAction`, leaves the Velero and
   cert-manager create forms and the cluster overview cards unexpressed.

7. **Should the app's own panels become templates?**
   - (a) No: templates are for plugins only.
   - (b) Gradually: new panels, and the simple existing ones (Service,
     Ingress, PVC, HPA, PDB, ResourceQuota, LimitRange, Rules, Binding),
     become built-in templates. Logs, the terminal, the YAML editor and the
     list stay components and are exposed as host blocks.
   - (c) All panels.

   **Recommended: (b).** Every built-in template is a page a native
   frontend gets for free, and the app becomes the vocabulary's largest
   user, which finds its gaps before plugin authors do. (c) forces host
   features into templates for no gain. (a) leaves the native frontend
   rewriting about 25 panels.

---

## 16. Where this disagrees with the review, the experiment and the brief

| Source | It said | This spec | Why |
|---|---|---|---|
| Review 6.6 | No plugin pages or routes | `page` and `overviewCard` slots | The owner's direction is a large vocabulary. A page is only another place for blocks. Ecosystem UIs need overviews (Flux, Kyverno) |
| Review 6.6 | No terminals in plugin UI | A `terminal` block that starts on a click and needs `permissions.exec` | The host widget exists in both frontends (xterm; the go-gui terminal spike), so parity costs nothing. "Node shell" is a common plugin. Read-only is enforced on the server |
| Review 6.2 | Forms after v1 | Forms, dialogs and `createForm` in wave 1 | Most ecosystem actions take arguments, and create forms are among the most useful CRD UIs (section 12) |
| Review 6.2 | Actions: `open`, `copy`, `command` | 12 kinds, with host-performed `patch`, `apply`, `delete` | Most ecosystem actions are annotations or patches. Declared effects are safer than opaque Wasm |
| Review 6.4 | An iframe tier needs the loopback auth fix first | The token now exists (`cmd/desktop.go`). The blocker is unverified WebKitGTK sandbox support | Read in the code |
| Spike | One data function, bound as `result` | Named sources, `data.<name>`, and kinds beyond Wasm (`lookup`, `metric`) | Real tabs combine several inputs |
| Spike | go-gui has no stacking layout | go-gui v0.101.0 has `gui.Stack` (`gui/view_stack.go`) | Read in the module source. Whether a translucent layer dims the page is unchecked |
| Spike | `rows` capped at 200 | Paged `rows` up to 10,000, windowed on the server | Inventories and policy results |
| Spike | No `each` | `repeat` | The app's own pages need one card per container, host and listener |
| Spike | A tick for `host.now` | Client-clock values first (`timeRange`, `since`); `tick` only when a template still reads `host.now` | No server work for the common case |
| Spike | `extensions.templates`, `schema: ui.v1` | `extensions.ui`, `schema: ui/1.N` | Minor versions are needed for negotiation |
| Brief | "A block exists only when both renderers implement it" | Contract parity until a native renderer exists (decision 2) | The webview should not pay now for a frontend that may never be built. The suite is ready when it is |

---

## 17. Sources

Repository [code]:

- `docs/PLUGIN_ARCHITECTURE.md`, `docs/KUBECONFIG_IDENTITY.md` ("Plugins
  (task 7)"), `docs/REALTIME_REDESIGN.md` (6.1 to 6.7),
  `docs/NATIVE_UI_SPIKE.md`;
- `docs/audit/plugin-ui-idea-review.md`, `docs/audit/plugin-system.md`
  (C1), `docs/audit/transport-security.md` (C2);
- `spikes/pluginui/` (README, `tmpl/`, `plugins/`, `live/`, `web/`,
  `gogui/`);
- `internal/resource/descriptor.go`, `internal/resource/builtin.go`,
  `internal/resource/discovery_descriptor.go`;
- `internal/realtime/projection/{compile.go,health.go}`,
  `proto/klados/v1/realtime.proto` (`ViewQuery`, `FilterTerm`, `Cell`,
  `WatchObject`, `ObjectState`, `FacetRequest`);
- `internal/plugin/wasm_runtime.go`, `internal/services/plugin.go`,
  `internal/server/server.go` (`requireToken`), `cmd/desktop.go`;
- `schemas/manifest.v1.json`, `examples/plugin-node-annotator/manifest.json`;
- `frontend/src/lib/components/panels/*`,
  `frontend/src/lib/realtime/components/ViewCell.svelte` and `detail/*`,
  `frontend/src/routes/ClusterOverview.svelte`,
  `frontend/src/lib/utils/age.ts`;
- the go-gui v0.101.0 module source (`gui/view_*.go`, `gui/a11y_tree.go`,
  `gui/markdown_mermaid.go`).

External [source], read on 2026-12-15:

- cel-go: https://github.com/cel-expr/cel-go/blob/v0.33.4/README.md ·
  https://pkg.go.dev/github.com/google/cel-go/ext ·
  https://github.com/cel-expr/cel-go/blob/v0.33.4/cel/options.go ·
  https://github.com/cel-expr/cel-go/blob/v0.33.4/common/cost/estimator.go ·
  https://github.com/cel-expr/cel-go/blob/v0.33.4/cel/library.go
- Kubernetes CEL: https://kubernetes.io/docs/reference/using-api/cel/ ·
  https://github.com/kubernetes/kubernetes/blob/master/staging/src/k8s.io/apiserver/pkg/cel/environment/base.go
- Slack Block Kit: https://docs.slack.dev/reference/block-kit/blocks ·
  https://docs.slack.dev/reference/block-kit/block-elements ·
  https://docs.slack.dev/reference/block-kit/composition-objects/confirmation-dialog-object ·
  https://docs.slack.dev/surfaces/modals ·
  https://docs.slack.dev/reference/block-kit/blocks/table-block
- Adaptive Cards: https://learn.microsoft.com/en-us/adaptive-cards/rendering-cards/implement-a-renderer ·
  https://learn.microsoft.com/en-us/adaptive-cards/authoring-cards/input-validation ·
  https://learn.microsoft.com/en-us/microsoftteams/platform/task-modules-and-cards/cards/cards-reference ·
  https://github.com/microsoft/AdaptiveCards/tree/main/schemas
- Raycast: https://developers.raycast.com/api-reference/user-interface ·
  https://developers.raycast.com/api-reference/user-interface/form ·
  https://developers.raycast.com/api-reference/user-interface/actions
- VS Code: https://code.visualstudio.com/api/references/contribution-points ·
  https://code.visualstudio.com/api/ux-guidelines/webviews ·
  https://code.visualstudio.com/api/extension-guides/webview ·
  https://github.com/microsoft/vscode-webview-ui-toolkit
- JSON Forms: https://jsonforms.io/docs/uischema/layouts ·
  https://jsonforms.io/docs/uischema/rules
- Headlamp: https://headlamp.dev/docs/latest/development/plugins/functionality/ ·
  https://github.com/kubernetes-sigs/headlamp/blob/main/frontend/src/plugin/runPlugin.ts
- Freelens: https://github.com/freelensapp/freelens
- k9s: https://k9scli.io/topics/plugins/
- Backstage: https://backstage.io/docs/frontend-system/
- Grafana: https://grafana.com/whats-next/2026-10-27-the-plugin-frontend-sandbox-is-now-deprecated-and-will-be-removed-in-grafana-v134/
- Zed: https://zed.dev/docs/extensions/developing-extensions
- Figma: https://developers.figma.com/docs/plugins/how-plugins-run/ ·
  https://developers.figma.com/docs/plugins/creating-ui/
- iframes: https://developer.mozilla.org/en-US/docs/Web/HTML/Reference/Elements/iframe ·
  https://html.spec.whatwg.org/multipage/browsers.html ·
  https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/Content-Security-Policy/sandbox ·
  https://www.mend.io/vulnerability-database/CVE-2026-136628/
- cert-manager: https://cert-manager.io/docs/reference/api-docs/ ·
  https://github.com/cert-manager/cmctl/blob/main/pkg/renew/renew.go
- Flux: https://fluxcd.io/flux/components/kustomize/kustomizations/ ·
  https://fluxcd.io/flux/components/helm/helmreleases/
- Argo CD: https://github.com/argoproj/argo-cd/blob/master/pkg/apis/application/v1alpha1/types.go ·
  https://argo-cd.readthedocs.io/en/stable/user-guide/sync-kubectl/ ·
  https://argo-cd.readthedocs.io/en/stable/operator-manual/upgrading/2.14-3.0/
- Argo Rollouts: https://github.com/argoproj/argo-rollouts/blob/master/pkg/apis/rollouts/v1alpha1/types.go
- Kyverno: https://github.com/kyverno/kyverno/blob/main/api/policyreport/v1alpha2/common.go ·
  https://kyverno.io/docs/policy-reports/
- Gateway API: https://github.com/kubernetes-sigs/gateway-api/blob/main/apis/v1/gateway_types.go
- Istio: https://istio.io/latest/docs/ops/diagnostic-tools/istioctl-analyze/
- Prometheus: https://prometheus-operator.dev/docs/developer/alerting/ ·
  https://prometheus.io/docs/prometheus/latest/querying/api/
- Velero: https://velero.io/docs/main/api-types/backup/ ·
  https://github.com/vmware-tanzu/velero/blob/main/pkg/apis/velero/v1/download_request_types.go
- Karpenter: https://karpenter.sh/docs/concepts/nodepools/ ·
  https://karpenter.sh/docs/concepts/nodeclaims/
- cluster-autoscaler: https://github.com/kubernetes/autoscaler/blob/master/cluster-autoscaler/FAQ.md
- Crossplane: https://docs.crossplane.io/latest/composition/composite-resources/ ·
  https://docs.crossplane.io/latest/cli/command-reference/
- KEDA: https://keda.sh/docs/latest/reference/scaledobject-spec/
- External Secrets: https://external-secrets.io/latest/api/externalsecret/

