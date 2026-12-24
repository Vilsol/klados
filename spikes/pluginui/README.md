# Plugin UI templates: an experiment

> **A spike of December 2026, kept as a record**; `mise run spike:check` still builds and tests it. The product's templates are `internal/plugin/ui` ([PLUGIN_UI.md](../../docs/PLUGIN_UI.md)).

Question: is a small declarative vocabulary of templates, evaluated by the
host, enough for real plugin UI in both frontends (Svelte and go-gui)? The
starting point was the "improved proposal" of
`docs/audit/plugin-ui-idea-review.md` (section 6). Templates only; no
custom-component tiers.

**Verdict: passed. All 10 UIs fit the final vocabulary; 0 of 10 need
anything outside it.** 3 fit the starting vocabulary as it was. 7 needed one
or more of 6 small additions. Each addition is an attribute of an element
that already existed; none adds a block type, `each`, forms, custom layout
or code. If every one of those attributes counted as "a feature outside the
vocabulary", 7 of 10 would count and the experiment would fail under that
reading. I read the fail line as the review wrote it ("`each`, forms, or
layout the vocabulary lacks"); under that reading the count is 0.

Markers: **[ran]** measured or executed here; **[inferred]** reasoning, not
checked.

## Run it

```sh
mise run spike:pluginui:test    # vet, resolve -check, go test -race (evaluator, schema, gallery, live e2e)
mise run spike:pluginui:build   # bin/klados-pluginui-demo, bin/pluginui-guest.wasm, web/dist
mise run spike:pluginui         # native demo: 13 gallery entries + 2 live entries over the fake cluster
READ_ONLY=1 mise run spike:pluginui
mise run spike:pluginui:web     # Svelte harness on http://127.0.0.1:5180 (PORT to change)

# Screenshots (into screenshots/), from the repository root:
nix develop "path:$PWD/spikes/nativeui#verify" -c spikes/pluginui/verify/offscreen.sh "$PWD/bin/klados-pluginui-demo"
nix develop "path:$PWD/spikes/nativeui#verify" -c spikes/pluginui/verify/xvfb.sh "$PWD/bin/klados-pluginui-demo"
nix develop "path:$PWD/spikes/nativeui#verify" -c spikes/pluginui/verify/live-xvfb.sh "$PWD/bin/klados-pluginui-demo" "$PWD/bin/pluginui-guest.wasm"
(cd spikes/pluginui/web && ./shoot.sh)      # headless Chromium

# Plugin author tools:
(cd spikes/pluginui && mise exec -- go run ./cmd/preview -object obj.yaml plugins/cert-manager-ui/ui/certificate.yaml)
(cd spikes/pluginui && mise exec -- go run ./cmd/resolve -check)
```

In the native demo, `n`/`p` (or Down/Up) step through the entries. The two
`live.*` entries boot klados in process against the synthetic cluster, which
takes a few seconds. Renew there runs the plugin's Wasm command. A loop
plays cert-manager: it completes a renewal 8 s later, with a new revision and
new dates.

## Layout

| Path | What |
|---|---|
| `tmpl/` | Template types, `schema/ui.v1.json`, loader (schema validation, then every expression compiled in its scope), the evaluator (template + inputs → view model), fixture Views. One evaluator, used by both renderers and the live wiring |
| `plugins/` | The four plugins: `hello-plugin`, `node-annotator` (ports of `examples/`), `cert-manager-ui`, `flux-ui` (written for this spike). Manifests list `extensions.templates`. `fixtures/` and `gallery.go` pair each UI with synthetic objects |
| `cmd/resolve`, `cmd/preview` | Dump every resolved view model as JSON (the web harness's input); preview one template against an object |
| `live/` | The end-to-end wiring: a small CRD server in front of the synthetic cluster, klados booted with `server.Bootstrap`, the `cert-manager-ui` plugin loaded by the real loader with a Wasm guest (`live/guest`), a detail tab on the realtime object watch, actions through `PluginService.InvokeCommand` |
| `web/` | Svelte 5 renderer (`src/render`) and harness. No workspace package and no lockfile change: `node_modules` is a symlink to `frontend/node_modules` |
| `gogui/` | go-gui renderer (`render/`) and the native demo, on the native spike's patched go-gui v0.102.0 |
| `verify/` | Offscreen and Xvfb screenshot scripts |
| `screenshots/` | `web-*` (headless Chromium), `gogui-offscreen-*` (go-gui CPU renderer, no display), `gogui-xvfb-*` (virtual display, driven with xdotool), `gogui-xvfb-live-*` |

## The format

```yaml
schema: ui.v1
slot: detailTab                 # detailTab | overviewField | listColumn | contextMenu
                                # | headerWidget | statusBar | commandOverlay
id: node-annotator-info
label: Annotations
gvr: core.v1.nodes              # per-object slots only
data: {fn: clusterHealth}       # optional Wasm data function, bound as `result`
blocks:
  - section:
      title: This Node
      blocks:
        - fields:
            inline: true
            items:
              - label: Readiness
                value:
                  text: plugins.nodeAnnotator.readinessSummary
                  tone: "plugins.nodeAnnotator.readinessSummary == 'Ready' ? 'ok' : 'error'"
        - when: "size(spec.?taints.orValue([])) > 0"
          fields:
            items:
              - label: "Taints:"
                value: {chips: spec.taints, item: {text: "item.key + ':' + item.effect"}}
  - table:
      title: "All Nodes (${total})"
      view: {gvr: core.v1.nodes}            # a host realtime View
      columns:
        - {label: Name, value: {text: metadata.name}}
        - {label: Taints, align: end, value: {text: plugins.nodeAnnotator.taintCount}}
```

- Keys that compute values (`text`, `badge`, `tone`, `when`, `rows`, ...)
  are CEL. Keys that are prose (`label`, `title`, block `text`, `confirm`,
  `disabledReason`, `empty`, `footer`) are text with `${expr}`.
- CEL environment: the Projector's own libraries (`ext.Strings`,
  `ext.Bindings`, optional types), the same cost limit (1,000) for scalar
  expressions, and 100,000 for `rows` and `chips` expressions.
- Names, as in descriptors: any free identifier is a top-level field of the
  object (`metadata`, `spec`, `status`, `plugins`). The host binds `host`
  (`cluster`, `readOnly`, `now`, `namespaces`, `plugin.name/version`) and
  `result`. Inside a scope it also binds `row` (rows tables), `item` (chips)
  and `total` (table title and footer).
- Scopes are checked at load. A global slot reads only `host` and
  `result`. A `view` table's columns, filter and sort read only the row
  object: they are cells of a realtime View, as descriptor columns are.
  `row`, `item`, `total` and `result` are refused outside their scope.
- Every object-scope expression of the ten UIs compiles in the realtime
  Projector unchanged (`projection.CheckExpr`, in a test) [ran]. That means
  the product can compute them as `cel:` cell ids on the existing object
  watch.

## Verdict per UI

The review counted 8 UI components in `examples/`. I checked them: there are
8 Svelte components. 7 are in `plugin-node-annotator/ui/src` and 1 is
`hello-plugin/src/HelloTab.svelte`. The `node-annotator-taint-report` command
has no component (it only writes logs and storage). `plugin-cert-manager`
ships descriptors only. Every component was ported in full; what was
dropped is listed.

| # | UI (slot) | Result | Vocabulary changes it needs | Not ported, or different |
|---|---|---|---|---|
| 1 | HelloTab (detail tab) | fits with changes | tone on text (Ready column red/green), table `footer` with `total` ("7 deployments total"), column `align` | `ctx.k8s.list` once → a live host View. The spinner and error box are the host's. The hint line that names `ctx.k8s.list` is reworded. Names are not monospace |
| 2 | NodeAnnotation (detail tab) | fits with changes | tone on text, `when` on blocks (taint chips only when tainted), table `title` with `total` ("All Nodes (5)"), `align` | Readiness and taint count now read `plugins.nodeAnnotator` instead of recomputing them in JS: the review's "detail-tab gap" is closed |
| 3 | ClusterHealthOverlay (command overlay) | fits with changes | tone on text, `when` on blocks, `align`; Wasm data function (in the review's design, but no such export exists today) | The modal frame and close button are the host's. Aggregates (ready count, taint keys with effects) come from `clusterHealth`, written in Go in `gallery.go` because no `plugin_data` export exists (see product changes) |
| 4 | NodeTaintBadge (overview field) | fits as is | none | none |
| 5 | NodeTaintCell (list column) | fits as is | none | none |
| 6 | NodeContextItem (context menu) | fits as is | none | Closing the menu is the host's |
| 7 | NodeHeaderWidget (header widget) | fits with changes | tone and tooltip on text (muted "◈ Annotator" with a tooltip) | none |
| 8 | NodeStatusWidget (status bar) | fits with changes | tone on text (muted) | The version comes from `host.plugin.version` instead of being hard-coded |
| 9 | cert-manager Certificate + Renew (detail tab, synthetic) | fits with changes | future `age` ("in 30d"), `ref` with a display `text`, `when`, `align`, tone on text | none; written against `cmctl status`/`cmctl renew` |
| 10 | Flux Kustomization status (detail tab, synthetic) | fits with changes, one limit | `ref` by group and kind (inventory ids have no resource name; the host resolves through discovery), table `title` with `total`, `when`, tone on text | The inventory is a `rows` table capped at 200 rows: 260 entries show as "Showing 200 of 260". Real inventories reach thousands; that needs a virtualised, uncapped rows source (see "What does not fit well") |

Variants in the gallery: Certificate with read-only on, Certificate during
a renewal, Kustomization suspended and failing.

## The vocabulary as it ended up

Values: `text`, `badge`, `age`, `progress` (plus a `label`), `ref`, `chips`
(with a per-`item` text, tone and tooltip). Each value can have `tone`
(neutral, ok, warn, error, info) and `tooltip`.
Blocks: `section`, `fields` (`inline`), `table` (`view` or `rows`, `title`,
`empty`, `footer`, column `align`), `text` (+`tone`), `actions`. Every block
and field can have `when`.
Actions: `open`, `copy`, `command` (required `mutates`, `confirm`). Each has
`when` and `disabledWhen` + `disabledReason`. A mutating action is disabled
with "Read-only mode is on for this cluster" by the host, before the
template's own condition is checked.

Additions to the starting vocabulary, each with the UIs that forced it:

| Addition | Forced by | Note |
|---|---|---|
| `tone` and `tooltip` on every value, not only badges | 1, 2, 3, 7, 8, 9, 10 | The review's 6.1 already says "on any render type"; the brief's list had them on badge only |
| `when` on blocks and fields (not only actions) | 2, 3, 9, 10 | The originals' `{#if}`. Hiding is all they need: no `else` |
| Table `title` and `footer` text with `total` bound | 1, 2, 10 | The count of a View is host state; a template cannot reach it otherwise |
| Column `align: start / end` | 1, 2, 3, 9, 10 | Numbers right-aligned, as every original table does |
| `age` of a future time ("in 30d") | 9 | `formatAge` clamps the future to "0s" |
| `ref` by `{group, kind}` resolved by the host, and an optional display `text` | 9, 10 | Flux inventories and owner references name kinds, not resources |

Format choices that are not vocabulary: `${}` interpolation in prose; the
`host` binding; command actions must declare `mutates`.

Nothing was added for `each`, forms, markdown, images, charts, colours,
sizes or fonts. `font-mono` for names (in 1, 2 and 3) was dropped on
purpose.

## Measurements [ran]

Conditions: AMD Ryzen 5 7600X (6 cores, 12 threads), Go 1.26.11, cel-go
v0.27.0, no `-race`, `GOMAXPROCS=6`. The machine was shared with other
agents' tests, so treat the numbers as orders of magnitude.

Evaluation of one template (`plugins/plugins_test.go`, `BenchmarkEvaluate`):

| UI | Time per evaluation | Allocs |
|---|---|---|
| Context menu, header, status bar | 0.7 to 1.0 µs | 21 to 33 |
| Overview badge, list cell | 2.2 to 2.5 µs | 54 to 60 |
| Node tab (fields, chips, 5-row view table) | 16 µs | 409 |
| Hello tab (7-row view table) | 22 µs | 598 |
| Cluster health overlay | 24 µs | 558 |
| Certificate tab, about 40 expressions (the "small tab" case) | 32 µs | 642 |
| Flux tab, the 200-row table (inventory 200 × 4 columns, plus conditions) | 1.27 ms | 27,096 |

The 200-row table costs 14 times the review's 0.09 ms estimate. Each row
splits its inventory id four times, once per column (`row.id.split('_')`).
A per-row `let` binding would cut that [inferred]. It is still 5 times
cheaper than the review's Wasm-built table (6.4 ms).

Live path (`live/live_test.go`; Certificate tab, real Wasm enricher, 10
changes at the source):

| Step | p50 | max |
|---|---|---|
| PUT at the source → the tab shows the new value (evaluate mode) | 0.38 ms | 0.75 ms |
| same, cells mode (`cel:` ids computed by the Projector) | 0.47 ms | 0.52 ms |
| PUT → the tab shows the plugin's new output (`plugins.certManagerUi`) | 52 ms | 53 ms |
| Tab work per update, evaluate mode (JSON decode of the stored object + evaluation) | 140 µs | 314 µs |
| Tab work per update, cells mode | 55 µs | 128 µs |
| Renew clicked → "Issuing" shown, through Wasm command, PUT, watch, enricher (with `-race`) | 62 ms | |

Each change produces **2 updates**. The first has the new object while the
plugin's output is still pending, and the second has the output. A value
that reads `plugins.<key>` is therefore blank for about 50 ms on every
change (the enricher's batch). That flicker is a product issue, not a
template one (see product changes).

End to end against the fake cluster, in process [ran]:
- (a) The Certificate tab follows the realtime object watch, the plugin's
  enricher output included, in both modes.
- (b) With read-only on, Renew is disabled with its reason, a click does
  nothing, and a forced call is refused by `PluginService.InvokeCommand`
  with `ErrReadOnly`; the object is unchanged. With read-only off, the
  command runs in the Wasm guest (`k8s.get`, then `k8s.update`). The tab
  shows Issuing, and Renew is disabled with "A renewal is already in
  progress".
- The same flow runs on screen in the native demo (`gogui-xvfb-live-*.png`).

## The renderers

| | Svelte (`web/src/render`) | go-gui (`gogui/render`) |
|---|---|---|
| Renderer lines | 390 | 947 |
| Harness lines (chrome, app) | 236 | 257 (`main.go`) + live entry |
| Reused | `app.css` tokens, `formatAge` (wrapped for future times), from `packages/ui`: `Button`, `ConfirmDialog`, `Notification`, `copyText`, `SectionHeader` | The native spike's patches, dark tokens, `VirtualList` table technique; go-gui `Badge`, `ProgressBar`, `WithTooltip`, `Dialog`, `Toast`, clipboard |

The review's target was under about 600 lines per renderer. Svelte meets it;
go-gui is 58% over. Most of the go-gui excess is explicit styling and layout
that CSS gives the web for free [inferred from reading both].

What did not work or was awkward [ran]:
- **ViewCell could not be reused** in Svelte. Importing it pulls in
  `PluginCell` and `plugins/slots.svelte.ts`. At import time that file
  subscribes to `EventService`, calls 8 `PluginService` RPCs, and pulls the
  `@klados/ui` barrel (CodeMirror, xterm, shiki). The bundle grew from 251 KB
  to 1.33 MB. Even without that, ViewCell guesses badge colour from the text
  and cannot draw tone, a tooltip, future ages, progress, links or chips.
  `Value.svelte` copies its classes instead.
- **go-gui:** a container's `Opacity` fades only its own fill, not its
  children (`view_container.go`), so the overlay backdrop is faked with dim
  colours. There is no stacking layout: the modal is a `Float` container.
  `Dialog` and `Toast` need their colours set by hand, and the dialog does
  not dim the page. `WithTooltip` keys hover state on the tip's text unless
  given an ID (`view_tooltip.go`), so every tooltip needs a unique path ID.
  A `VirtualList` inside a scrolling panel needs a fixed height.
- **Both:** the view model has no column widths, so the renderers guess
  from text length. `ok` cannot be the app's accent colour, which is blue
  like `info`; both renderers use green. The renderers must treat "no tone"
  and `neutral` differently (default colour versus muted).
- Nothing that go-gui could not draw at all.

## What does not fit well

- **Large derived lists.** A `rows` table is capped at 200 rows. Flux
  inventories, PolicyReport results and Argo resource trees can hold
  thousands. Needed: a rows source that the host virtualises and evaluates
  per window, still from one object, or a Wasm data function that pages.
- **Time-based values.** An `age` is relative on the client and stays
  current. A value computed from `host.now` (the Certificate's "lifetime
  used" bar) is only recomputed when the object changes [ran: the live demo
  shows 0% just after a renewal and keeps that value until the next change].
  The host would need a re-evaluation tick for templates that read
  `host.now`.
- **Guarded expressions as cells.** In cells mode the Projector computes
  every object expression for every object, ignoring `when`. An expression
  that relies on its guard, like
  `status.conditions.filter(...)[0].message`, then fails and logs WARN
  ("column evaluation failed: index out of bounds") [ran]. Authors must
  write total expressions (`?.`, `orValue`); the spike's Certificate
  template was fixed this way.

## The plugin author's experience

- **Errors at load** list every problem with a JSON pointer, in one pass
  [ran: `cmd/preview` on a broken file]:
  ```
  bad.yaml: 4 problem(s)
    /blocks/1/fields/items/0/value: additional properties 'colour' not allowed
    /blocks/2/table/columns/1/label: got boolean, want string
    /blocks/3/actions/0: missing property 'mutates'
    /id: 'Broken_Tab' does not match pattern '^[a-z0-9][a-z0-9-]*$'
  ```
  A value with two kinds says "needs exactly one of: age, badge, chips,
  progress, ref, text". Scope errors name the rule: "`row` is only bound in
  the columns of a rows table", "a global slot has no object". CEL syntax
  errors come with their column. Schema problems are reported before
  expression problems, so fixing a file can take two rounds.
- **Preview without a cluster:** `cmd/preview -object obj.yaml
  template.yaml` prints the resolved view and lists every expression that
  failed. `cmd/resolve -check` does the same for the whole gallery. Neither
  runs the guest. Templates hot-reload through the existing watcher
  [inferred].
- **Traps** [ran]:
  - YAML 1.1 reads `label: N` as `false`; the schema reports it.
  - A constant tone must be quoted twice (`tone: "'neutral'"`).
  - A misspelt field (`stauts.phase`) is not an error: every free
    identifier is an object field, so the value is just empty. Only a
    preview against a fixture shows it.
  - The cost limit shows up only at run time, as an error state.
  - Missing fields need `?.` and `orValue` to stay total.

## Changes the product would need

Rough sizes are [inferred] from the spike's own code.

| Change | Files | Size |
|---|---|---|
| `schemas/ui.v1.json` and `extensions.templates` in `schemas/manifest.v1.json` (the real schema refuses the key today [ran]), regenerated types | `schemas/`, `internal/plugin/schema/`, `internal/plugin/types/`, `frontend/src/lib/plugins/types/` | ~250 lines of schema |
| Load, validate and compile templates with the plugin; show the problems as the plugin's load error | `internal/plugin/loader.go`, `registry.go`, new `internal/plugin/ui/` (port `tmpl/load.go`, `cel.go`) | ~700 |
| The evaluator on the server, over the object watch with the template's `cel:` ids (Require exists; no Projector change), streamed to clients as a resolved view (a new Session subscription or a JSON cell) | new `internal/plugin/ui/eval.go`, `internal/realtime/session/`, `proto/klados/v1/realtime.proto` | ~800 + proto |
| `view` tables as realtime Views whose columns are template expressions (`cel:` column ids on Views) | `internal/realtime/view/`, `engine/` | ~150 [inferred: Views require sort and filter cells only today] |
| Commands: a target ref and arguments in the `plugin_command` payload (the spike passes them through storage), a result back to the UI, and `RunPluginAction` honouring `mutates` (a non-mutating command allowed in read-only) | `internal/plugin/wasm_runtime.go`, `internal/services/plugin.go`, `sdk/go`, proto + handler + `$api` facade | ~250 |
| Read-only checked in the host's `k8s.create/update/delete` (review section 1) | `internal/plugin/host_api.go` | ~20 |
| Wasm data functions (`plugin_data` export, cache, `ui.invalidate`) | `internal/plugin/`, `sdk/go`, `schemas/host_api.v1.json` | ~250 |
| Keep a plugin's previous output while it re-enriches a changed object (or mark it stale), to remove the 50 ms blank | `internal/plugin/enrichment.go` | ~50 |
| A re-evaluation tick for templates that read `host.now` | evaluator | ~30 |
| Frontend: a template renderer (from `web/src/render`), slot registration of templates next to `PluginMount`, ViewCell with `tone`/`tooltip` inputs and no plugin-host import in the leaf, `formatAge` for future times, progress/ref/chips render types | `frontend/src/lib/plugins/`, `frontend/src/lib/realtime/components/ViewCell.svelte`, `frontend/src/lib/utils/age.ts` | ~600 |
| `klados plugin preview` (from `cmd/preview`) | `cmd/` | ~100 |
| Port the examples to templates | `examples/` | 10 YAML files (they are here) |

Seen in passing, not caused by this spike: `frontend`'s own `vite build`
failed in this worktree with "Tsconfig not found
@tsconfig/svelte/tsconfig.json". `packages/ui/tsconfig.json` extends that
file, but `packages/ui/package.json` does not declare the dependency. The
harness works around it in `web/vite.config.ts`.
