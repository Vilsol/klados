# Your first plugin

A plugin for pods: a tab that says what is wrong with their containers, a column in
the list, a number of your own and a button. It takes no program, no cluster and
none of your settings; what it does take is a `klados` on the PATH. A test of klados
follows this page step by step, so what it prints here is what you get.

## 1. A plugin that works

```sh
klados plugin init hello-pods
cd hello-pods
klados plugin check .
```

```text
hello-pods 0.1.0: 0 problems, 0 warnings
2 of 2 templates would load
It asks for no permissions.
```

`manifest.json` says who the plugin is. Each file in `ui/` is a template: it goes to
one slot of klados, here a tab of the detail page and a column of the list. An editor
that knows JSON schemas completes both kinds of file, by `.vscode` and `.schemas`.

## 2. Look at it

```sh preview
klados plugin preview . --serve
```

opens it on <http://127.0.0.1:5181/>, drawn as klados draws it. Choose what it is
shown for and the state it is in: loading, failed, out of date, empty, read-only.
Leave it open: it draws again whenever you save. The same as text:

```sh
klados plugin preview . --template detailTab/health --for "case crashing"
```

```text
detailTab "Health"
  callout "1 container not ready": error, web: CrashLoopBackOff
  table "Containers": Name | Ready | Restarts | Last exit | Exit code | At
    row: web | No | 7 | OOMKilled (error) | 137 | 2026-12-20T11:58:00Z
```

## 3. Its tests

```sh
klados plugin test .
```

```text
3 cases passed
```

A case is a folder in `testdata/ui/<slot>/<id>/`: `inputs.yaml` says what the template
reads, and `outline.txt` what it is to tell the user. [Test cases](test-cases.md) has all
that can stand in it: other objects of the cluster, an open tab or dialog, a read-only cluster.

## 4. A value of your own

The overview of a pod has fields. This one adds up the restarts of its containers:

```yaml ui/restarts.yaml
schema: ui/1.0
slot: overviewField
id: restarts
gvr: core.v1.pods
label: Restarts
value:
  number: "status.?containerStatuses.orValue([]).sumBy(c, c.restartCount)"
  format: integer
  tonne: "status.?containerStatuses.orValue([]).exists(c, c.restartCount > 5) ? 'error' : 'neutral'"
```

What stands in quotes is [CEL](https://cel.dev): it reads the pod, and `.?` with
`orValue` says what to take when a field is not there. There is a mistake in it:

```sh fails
klados plugin check .
```

```text
ui/restarts.yaml:9:3: /value/tonne: `tonne` is not a field of a number value; did you mean tone?
```

[Values](values.md#number) lists what a number can have. Put right:

```yaml ui/restarts.yaml
schema: ui/1.0
slot: overviewField
id: restarts
gvr: core.v1.pods
label: Restarts
value:
  number: "status.?containerStatuses.orValue([]).sumBy(c, c.restartCount)"
  format: integer
  tone: "status.?containerStatuses.orValue([]).exists(c, c.restartCount > 5) ? 'error' : 'neutral'"
```

A case for it takes the pod that is there already:

```yaml testdata/ui/overviewField/restarts/crashing/inputs.yaml
object: ../../../../crashing.yaml
```

```sh
klados plugin test . --update
cat testdata/ui/overviewField/restarts/crashing/outline.txt
```

```text
new  testdata/ui/overviewField/restarts/crashing  (outline.txt, actions.yaml, model.json)
4 cases passed
overviewField "Restarts"
  value: 7 (error)
```

Read what `--update` wrote: that is what a user will be told. `model.json` has all
that is drawn, down to the last copy button. Delete it if you do not want to keep it
up to date; what is not there is not compared.

## 5. A button

A pod that is stuck is often helped by deleting it. A button beside the name:

```yaml ui/start-anew.yaml
schema: ui/1.0
slot: objectAction
id: start-anew
gvr: core.v1.pods
action:
  label: Start anew
  icon: refresh-cw
  delete: {}
  confirm:
    title: "Delete ${metadata.name}?"
    body: "What made the pod makes a new one."
```

```sh fails
klados plugin check .
```

```text
ui/start-anew.yaml:8:3: /action/delete: core.v1.pods is not in permissions.resources (a delete action needs delete)
```

A plugin reads the object that it is shown for without asking. All else it asks for in
the manifest, and the user agrees to it at the install:

```json manifest.json
{
  "schemaVersion": 1,
  "name": "hello-pods",
  "version": "0.1.0",
  "displayName": "Hello pods",
  "description": "Says what is wrong with the containers of a pod.",
  "minHostVersion": "2.0.0",
  "permissions": {
    "resources": [{"group": "", "version": "v1", "resource": "pods", "verbs": ["delete"]}]
  },
  "extensions": {
    "ui": ["ui/"]
  }
}
```

```sh
klados plugin check .
klados plugin preview . --template objectAction/start-anew --object testdata/crashing.yaml
```

```text
hello-pods 0.1.0: 0 problems, 0 warnings
  Deletes pods  (core.v1.pods:delete)
  button "Start anew": delete, asks Delete web-7d9c?
"Start anew" would delete Pod shop/web-7d9c: {"delete":{"propagation":"background"}}
```

A preview only says what a button would do. `check` also warns about a permission that
nothing uses.

## 6. Into klados

```sh
klados plugin pack .
klados plugin install hello-pods-0.1.0.oci.tar.gz --allow core.v1.pods:delete
```

```text
Deletes pods  (core.v1.pods:delete)
installed hello-pods 0.1.0
```

Without `--allow` it asks. Now open a pod in klados.

### Without a cluster

klados can make up a cluster, and take the objects of your cases into it, whatever their
kinds are. So you see the lists, menus and buttons, too, and can click them. It keeps all
of it in a folder of its own, apart from your klados:

```sh
klados plugin install . --fake-cluster-state ../look --allow core.v1.pods:delete
```

```sh preview
klados --fake-cluster pods=5,objects=testdata --fake-cluster-state ../look
```

`klados serve` with the same shows it in the browser. A `CustomResourceDefinition` among the
objects says the columns, the names and the scope of a kind; without one klados takes the
usual plural.

## What trips people up

- **Quotes.** Inside `{ }` and `[ ]` an expression with a `?`, a comma or `: ` in it
  needs them: `{text: "status.?phase.orValue('')"}`. In double quotes `\n` is a line
  break already, so a CEL string takes `\\n`.
- **What may be missing.** `status.?a.?b.orValue('')`, also right after the create, when
  there is no status yet. End a `let` that picks one of a list with `.orValue({})`, or
  fields read from it with `.?` are never there. For no object a `ref` takes `{}`.
- **One line.** A text is cut after one line. Names, messages and whatever else has to
  be read whole take `maxLines: 0`, most of all in a table.
- **A source that fails** puts everything that reads it in the error state. To say it
  yourself, the expression that reads the data has to ask, not a `let` beside it:
  `sources.quota.state == 'ready' ? data.quota.hard : {}`.
- **Tones.** A badge knows the [usual words](functions.md#tones-and-formatting). For a
  word of your project give the `tone`, and for its conditions the `polarity`.
- **References.** An object is found by its group and kind. A `sourceRef` or `targetRef`
  without an `apiVersion` needs the group from you: `refOf(spec.sourceRef, metadata.namespace, 'example.com')`.
- **Several kinds.** The same column, tab or button for more than one kind is one file with
  `kinds: […]` instead of `gvr`. So is a [lookup](shapes.md#lookup) of an object whose kind only
  a reference tells, a [lookupAll](shapes.md#lookupall) over several, and the `target` of a
  [patch](actions.md#patch).
- **Cost.** `x in let.list` looks at the whole list for each row. `let.byName[?x]`, after
  a `groupBy`, does not. `check` reckons with lists of 100 items; have a case with the
  longest one that you know of. What many places read, and what walks a long list, goes
  into the `let` of the template.
- **Lists of a custom resource** have the printer columns of its CRD already. To have only
  yours there, add a [descriptor](../PLUGIN_ARCHITECTURE.md#descriptor-registration).
- **The same thing twice.** A value or an action that stands in several files is a
  fragment, `ui/fragments/health.yaml` with `params` and a `value`, and each place has
  `value: {include: health, params: {word: status.health.status}}`
  ([3.9](../PLUGIN_UI.md#39-fragments)).
- **Tabs and dialogs.** The preview as text has the first tab open: `--tab <id>` opens
  another, `--dialog <id>` a dialog.

## Further

- What templates cannot do, a Wasm module does: `klados plugin init --wasm` writes a
  plugin with a function in Go that a template reads, its cases, and Go tests that run
  them (`uitest`).
- [Templates and slots](templates.md) says where else a template can go: a page of its
  own, cards, menus, commands, the status bar.
- The [gallery](gallery.md) has whole templates to start from, and
  [`examples/plugin-argocd`](../../examples/plugin-argocd) is a whole plugin for the kinds of
  another project.
