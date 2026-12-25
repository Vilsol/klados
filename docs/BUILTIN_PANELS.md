# klados' own panels as templates

klados' simple detail panels are UI templates (`docs/PLUGIN_UI.md`), written
once for the web app and the native client: decision 4 of
`docs/NATIVE_PORT_PLAN.md`. This page is how to write one, for whoever moves
the next.

## 1. How they are shipped

- A template is one file, `internal/plugin/ui/builtin/<id>.yaml`, embedded in
  the binary. The `id` is the panel's name in a descriptor's `detailPanels`
  (`internal/resource/builtin.go`), which decides on which kinds, and in which
  place, its tab stands. The file's own `order` and `when` are not used, and
  `TestTemplates` refuses a `when`.
- The loader is the one of plugins. A template that does not load, or loads
  with a warning, fails `TestTemplates`; at run time only its own tab says that
  klados has no such template.
- The panel gate and manager are the ones of plugins, too, with the limits of
  5.6. klados is one more plugin to them, `@klados` (`ui.App`): it has no
  manifest, may read what the user may, cannot be disabled, and is there where
  plugins are off, as in the native client.
- **What they may do** besides reading what the user may is a list in
  `builtin.go` (`writes`, `panels`, `Commands`): now to patch labels and annotations
  (the overview, of any kind), to open the port-forward dialog, logs and a shell,
  to drain a node, and to roll back, uninstall and test a Helm release. Their actions run through RunAction with the checks and the
  question of a plugin's (`docs/PLUGIN_UI.md`, 4.10.5). A template that needs more
  adds a line there, which is what a reviewer looks at. A command, or a data
  function (`Functions`), is Go in `internal/services/pluginaction_drain.go` and
  `pluginaction_helm.go`, where a plugin has a module (`docs/PLUGIN_UI.md`, 6.3.1).
  A command that changes a cluster has a `confirm` or is the submit of a dialog:
  klados asks nothing more about its own.
- **Protection.** No manifest can have the name `@klados`, and the gate and
  RunAction ask klados' own set before anything on disk. A plugin's tab of the same `id`
  stands beside klados' own and never in its place. The rule of 9.4, by which a
  template replaces a component, holds within one plugin: decision 4 asks for
  one source of klados' panels, not for a way to change them.
- **What is no tab.** `cluster.yaml` is a `page`: the overview of a cluster, which the
  route `/c/:ctx` and the sidebar of the native client open. A `detailBanner`
  (`pod-diagnosis.yaml`, `warnings.yaml`) stands above the tabs of an object: that of
  its kind, else the one for every kind (`builtin.Banner`, and `ownBanner` in the web
  app). `fragments/` has what a template writes more than once.
- **In the web app** a panel named in `detailPanels` that has a label but no
  component in `ResourceDetail.svelte` is a template. Its panel opens with the
  page, before its tab is clicked, and is drawn at the click, so it is there in
  the same frame. Not so Related, which reads some ten lists of the namespace: it is
  open while it is on the screen (`ownTab`; `opened.leave` in the native client).

## 2. Moving a panel

1. **Write down what the old one shows**, first, as cases: its words, order,
   links and states for an ordinary object and for the odd ones: no status, no
   spec, empty lists, unknown types, values of another form.
   `testdata/ui-conformance/fixtures/klados/<kind>.json` is the object,
   `models/klados/<id>/<case>/inputs.yaml` a case: the object and a merge patch.
2. **Can the vocabulary say it?** Section 4 has what it cannot. Then leave the
   component and add the gap there; do not bend the template.
3. **Write the template**, and an object with 1,000 of everything for
   `TestBuiltinModels_ManyEntries`: a list shows its `max` and offers the rest
   (`docs/PLUGIN_UI.md`, 4.2.1). Give one that the old panel showed whole
   `max: 200`.
4. **Goldens.** Read each one, it is what the user is told:

   ```bash
   go test ./internal/plugin/ui/ -run TestBuiltinModels -update   # model.json
   cd frontend && pnpm exec vitest run src/lib/plugins/ui -u      # a11y.json
   ```

   Both renderers are held to `a11y.json`; `mise run native:test` is the native
   one, where what it does not draw yet stands for anything.
5. **Remove** the component, its import, its line in `panelComponents`, its
   branch in the markup and its tests. Its label stays; a test compares it with
   the template's.
6. **Look at it**, beside the old one: the page and the drawer (500 px), dark
   and light. What a table has no room for stands below each row
   (`docs/PLUGIN_UI.md`, 4.16): give a text that may be long `maxLines: 0`.
   `klados serve --fake-cluster pods=20,bare_kinds=2` serves the kinds with a
   panel, empty; `PATCH` a fixture into one (`panelChecks` in `e2e/browser.mjs`
   does). A kind that is missing there is a line in
   `internal/realtime/synthetic/cluster.go`.

## 3. What to know when writing one

- **A missing field.** Write `self.?status.?x.orValue(0)`, never
  `status.?x.orValue(0)`: where the object has no `status`, the name itself is
  missing, and the whole expression is null, not 0.
- **Maps** are iterated by sorted keys:
  `m.transformList(k, v, {'name': k, 'value': v})` makes rows of one.
- **`${n}` formats** a number for the user (`1,000`); `string(n)` does not.
- **Cost.** The loader warns by the worst case, with 100 entries in every list.
  Searching one list for each entry of another is what makes it large: put the
  search into the table's `let`, which runs for each row, and add keys of
  several maps with `+` and `countBy`, not with `flatten` and `distinct`.
- **Order.** A `rows` table stands in the order of its list until the user sorts
  it. `sortBy: cores(row.used)` sorts any quantity.
- **A meter's `tone`** is under its thresholds. `thresholds: []` leaves the bar
  with its own.
- **None, or not known.** A list from a `lookupAll` may be empty because not all
  was read. Say "none" when `sources.<name>.complete`, and else that it is not
  known (`serviceaccount.yaml`). Kinds that somebody may lack the right to read
  are better in a table each: the one that fails says why, the other still shows.
- **Size of a let.** A `let` costs 10,000 at most, a `repeat` or `rows` 100,000:
  what makes a list of 1,000 entries stands there.
- **Long texts.** `code` with a `title` has a header with the language, the size
  and Copy, and fetches what is long. `language: auto` goes by the title. A value
  that the cache blanks (`binaryData`) is a `source` in a collapsed section.
- **A value of a Secret** is a `secret` value: the template has its key, and the
  user's click its content (`docs/PLUGIN_UI.md`, 4.3.16). `layout: inline` puts it
  under its label with all of the width.
- **What the user chooses to see**, a version or a search, is a `form` with
  `live: true` (`crd-schema.yaml`). Compute with `input.<id>` in a `let`, so that a
  form that is not answered yet leaves nothing half drawn.
- **Boxes.** A section or card costs 32 px of a drawer; a wide table does
  better with its own `title`.
- **A `labels` value** that is not of the object's own labels needs
  `filterLink: false`: a click would search this kind for it.
- **A selector** has `matchExpressions` too, and one with nothing else is not
  empty: "all pods" was wrong for it. Ask `selectorString(sel) == ''`, and draw
  chips, one for each term that has to match, with the whole as their `copy`:

  ```yaml
  chips: "sel.?matchLabels.orValue({}).transformList(k, v, k + '=' + v) + sel.?matchExpressions.orValue([]).map(e, selectorString({'matchExpressions': [e]}))"
  copy: selectorString(sel)
  ```
- **A table that may be long** (rules, subjects, addresses) has `paged: true`, and a `rowKey`
  if its rows have a name: it is sorted and searched as a whole, a page at a time, and
  a page keeps its rows (`docs/PLUGIN_UI.md`, 4.6.1). It has a line to search in from 21
  rows on.
- **An empty list** is not in the object: the API server leaves it out. "Not
  written" and "none" are one case, and a NetworkPolicy's is a denial. A field
  that the API server fills in (`policyTypes`) needs its default in the template
  only for objects that have not been there.
- **An optional in a `let`** reads as empty through `.?`: keep the map,
  `let: {service: "x.?service.orValue({})"}`, and ask for its size.
- **`when`, `let` and values** have a tenth of the budget of `rows`, `repeat` and
  `chips`: a `filter` over 1,000 rules is too expensive in a `let` and is not in
  `rows`. So is work for each item: map the list first, then write the item.
- **A link needs no thought about scope:** pass the object's namespace on, and the
  host drops it for a kind without namespaces (a ClusterRole, a Node).
- **A link in a table** is a `ref`: a kind that the cluster does not serve, as the
  User of a binding, is plain text. A text with `onClick` looks like any other
  text on the web, and reads as another role in the native client.
- **A long word** (a URL) in `fields` wraps only without its copy button:
  `maxLines: 0, copy: false`.
- **Metrics come later.** Write what is known without them, and ask
  `sources.<name>.state == 'ready'` before `data.<name>`: else the whole field waits
  (`fragments/container.yaml`).
- **What is big and rarely read** (the variables of 50 containers) goes in a `tabs`
  block: only the chosen tab is evaluated and in the model. A collapsed section is there
  whole.
- **Counts of a whole kind** are facets and sums of a view (`cluster.yaml`). Write a facet
  as a column of the kind does (`status.statusDisplay`): then the engine has the cell
  already. Any other is computed from the first look at the template until klados ends
  (`ownCells`). A count leads to its rows with `search: "column:status=…"`, so the column
  has to exist, hidden if need be.
- **What is read on a click** (the values of a release in `helm-values.yaml`, a plan in
  `helm-history.yaml`) is a dialog with a data source that reads its `params`. In the
  panel itself they are empty, so the source has a `when`. A source cannot read the
  `input` of a live form: give it all that can be chosen, and choose in a `let` beside
  the form.
- **A dialog that is filled with a value of the object** keeps the one it was opened
  with, also one that the click before it has just changed. Its `validate` refuses to send
  that value back untouched once the object has another one (`overview.yaml`, the
  labels).
- **A table over a view** (`pods.yaml`) shows what a list of the app would: rows come and go,
  and there may be any number of them. A template of klados' own may have one though its `gvr`
  is `"*"`, which a plugin's may not. Its cells are computed for every object of the kind from
  the first look on. For one node of many, `filter` compares a cell with an argument: the list
  of all pods, once in klados, serves every node. `total` in its title opens the view
  with the page, before anybody looks at the tab.
- **What selects an object** (`related.yaml`) is a `lookupAll` whose filter asks
  `matchesSelector` for the labels in `args`. One `lookupAll` with `kinds` for all that is
  asked alike, also for a single kind: each that may not be read is then named below the
  view, and the others show. To ask whether a name is among many, give the filter a map
  of them (`countBy`): `in` a list costs its length.
- **`self` is the object as the store has it**, without what an enricher adds
  (`status.statusDisplay`): that is for cells.
- **The first of a list** with work in it: `repeat: "[?(…).first()]"` has the larger
  budget and an item to name (`crd.yaml`).
- **One block that holds everything**, as a `repeat` at the top, is dropped whole
  when the model is over 512 KiB: what is cut is cut by blocks of the top level.

## 4. What the vocabulary cannot say

| Panel | What is missing | What would do |
|---|---|---|
| any | More than 2,000 entries of a list, or than fit in a model (a ConfigMap of some 1,900 keys) | a window that moves |
| any | A `list` of a View; a filter over more than 20,000 objects of a kind | |
| any | A block shows one value only as a field with a label or in a tile: a lone row of chips has a label where the old panel had a heading | nothing; the label says the same |
