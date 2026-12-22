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
- **Protection.** No manifest can have the name `@klados`, and the gate asks
  klados' own set before anything on disk. A plugin's tab of the same `id`
  stands beside klados' own and never in its place. The rule of 9.4, by which a
  template replaces a component, holds within one plugin: decision 4 asks for
  one source of klados' panels, not for a way to change them.
- **In the web app** a panel named in `detailPanels` that has a label but no
  component in `ResourceDetail.svelte` is a template. Its panel opens with the
  page, before its tab is clicked, and is drawn at the click, so it is there in
  the same frame.

## 2. Moving a panel

1. **Write down what the old one shows**, first, as cases: its words, order,
   links and states for an ordinary object and for the odd ones: no status, no
   spec, empty lists, unknown types, values of another form.
   `testdata/ui-conformance/fixtures/klados/<kind>.json` is the object,
   `models/klados/<id>/<case>/inputs.yaml` a case: the object and a merge patch.
2. **Can the vocabulary say it?** Section 4 has what it cannot. Then leave the
   component and add the gap there; do not bend the template.
3. **Write the template**, and an object with 1,000 of everything for
   `TestBuiltinModels_ManyEntries`: a list shows 200 and says how many there
   are. Fewer than the old panel showed is a gap wherever a real object can
   have more.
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
   and light. A table wider than the drawer hides its last column.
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
- **An empty list** is not in the object: the API server leaves it out. "Not
  written" and "none" are one case, and a NetworkPolicy's is a denial. A field
  that the API server fills in (`policyTypes`) needs its default in the template
  only for objects that have not been there.
- **An optional in a `let`** reads as empty through `.?`: keep the map,
  `let: {service: "x.?service.orValue({})"}`, and ask for its size.
- **`when`, `let` and values** have a tenth of the budget of `rows`, `repeat` and
  `chips`: a `filter` over 1,000 rules is too expensive in a `let` and is not in
  `rows`. So is work for each item: map the list first, then write the item.
- **A link to a cluster-scoped object** (a ClusterRole, a Node) has to come
  without a namespace: nothing drops it, and the drawer finds nothing.
- **A link in a table** is a `ref`: a kind that the cluster does not serve, as the
  User of a binding, is plain text. A text with `onClick` looks like any other
  text on the web, and reads as another role in the native client.
- **A long word** (a URL) in `fields` wraps only without its copy button:
  `maxLines: 0, copy: false`.
- **One block that holds everything**, as a `repeat` at the top, is dropped whole
  when the model is over 512 KiB: what is cut is cut by blocks of the top level.

## 4. What the vocabulary cannot say

| Panel | What is missing | What would do |
|---|---|---|
| ConfigMap data (A05) | (a) More than 200 keys: `repeat` ends at 200, says "N more not shown", and nothing asks for them. (b) More than 512 KiB of values, of the 1 MiB that a ConfigMap may hold: the model is cut. (c) A value's language is found by looking at it, and `language` takes a constant only | (a) The message behind "Show N more" (4.5.7), as T14's window for tables. (b) `code.source` with a `path` for long texts, which the web draws already, or a text that the renderer fetches as it does a `source`. (c) `language: auto`, with the rules of `ConfigMapPanel.svelte` |
| ServiceAccount tokens and secrets (A11) | The role bindings of an account are found among all of them. `lookupAll` reads 500 at most, unfiltered, so in a big cluster "No bindings" could be false. A view's `filter` cannot read the panel's object | A `filter` on `lookupAll` that reads `self`, applied before `max` |
| CRD summary (A14) | "View Instances" leads to the list of a kind that the object names; the `gvr` of `navigate` is a constant | An expression for it. The rest of the panel is a table |
| Role binding (A10), RBAC rules (A09), Ingress rules (A04), EndpointSlice addresses (A17) | More than 200 subjects, rules, hosts or addresses, which are real: aggregated ClusterRoles, a binding with a subject for each namespace, an Ingress for the domains of customers, a mirrored slice of 1,000 | T14, for tables and for `repeat` |
| NetworkPolicy rules (A16) | More than 200 peers in one rule, as a list of CIDRs, show as "+N more". It is a template all the same: what the old panel said of a default deny was the opposite | A larger `max` for `chips`, or T14 for them |
| Webhook configurations (A22) | A card does not fold, as the old ones did | `collapsible` for `card` |
| Node conditions (A07), any `conditions` | In the drawer the message has the width of its longest word, beside a reason that does not break | A least width for the message in both renderers |
| any | "N more" of a table with more than 200 rows | T14 |
| any | A block shows one value only as a field with a label or in a tile: a lone row of chips has a label where the old panel had a heading | nothing; the label says the same |
