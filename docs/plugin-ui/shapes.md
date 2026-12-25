<!-- Written by `mise run docs:plugin-ui`; edit the schema instead. -->

# Data, views, dialogs and other parts

[Contents](README.md). Sections named here are those of [PLUGIN_UI.md](../PLUGIN_UI.md).

## Data sources

The map `data` of a template names them; expressions read `data.<name>`, and `sources.<name>` about them.

### Fn

A Wasm data function's JSON result (section 6.1).

| Field | Type | Default | |
|---|---|---|---|
| `fn` | [Ident](shapes.md#ident) |  | The function, declared in extensions.data. |
| `args` | map of name → CEL |  | Its arguments. |

```yaml
fn: clusterHealth
args:
  ns: metadata.namespace
```

### Lookup

Another object, stripped, or null.

| Field | Type | Default | |
|---|---|---|---|
| `lookup` | object |  | Which object. |
| `lookup.gvr` | [Gvr](shapes.md#gvr) |  | Its kind; needs get on it. |
| `lookup.namespace` | CEL → string |  | Its namespace; none for cluster-scoped kinds. |
| `lookup.name` | CEL → string |  | Its name. |
| `lookup.ref` | CEL → ref |  | Instead of gvr, namespace and name: the object that a reference names, as refOf(spec.sourceRef, metadata.namespace). Null for an empty one. Since 1.1. |
| `lookup.kinds` | list of [Gvr](shapes.md#gvr) |  | ref: the kinds that it may be of, each with get. A reference without a group is to the one of them that has its kind; to any other kind the source is unavailable. Since 1.1. |

```yaml
lookup:
  gvr: core.v1.secrets
  namespace: metadata.namespace
  name: spec.secretName
```

```yaml
lookup:
  ref: refOf(spec.sourceRef, metadata.namespace)
  kinds:
    - source.toolkit.fluxcd.io.v1.gitrepositories
    - source.toolkit.fluxcd.io.v1.ocirepositories
```

### LookupAll

A list of objects, at most max.

| Field | Type | Default | |
|---|---|---|---|
| `lookupAll` | any |  | Which objects. |
| `lookupAll.gvr` | [Gvr](shapes.md#gvr) |  | The kind. |
| `lookupAll.kinds` | list of [Gvr](shapes.md#gvr) |  | Instead of gvr: the objects of all of these, kind after kind. One that the cluster does not serve has none; one that cannot be read is said to be missing. Since 1.1. |
| `lookupAll.namespace` | CEL → string |  | Only this namespace. |
| `lookupAll.ownerUid` | CEL → string |  | Only objects this UID owns. |
| `lookupAll.labelSelector` | CEL |  | A label selector string or map. |
| `lookupAll.filter` | CEL → bool |  | Only objects for which this is true, before max. Reads the object as item, and args; nothing else. |
| `args` | map of name → CEL |  | What its filter reads as args. |
| `max` | integer | `500` | At most this many. |

```yaml
lookupAll:
  gvr: apps.v1.replicasets
  namespace: metadata.namespace
  ownerUid: metadata.uid
max: 100
```

### Metric

A Prometheus instant or range result, or metrics-server usage. Needs permissions.metrics for queries.

| Field | Type | Default | |
|---|---|---|---|
| `metric` | any |  | What to query. |
| `metric.query` | string |  | PromQL. ${...} may stand for a label's value in double quotes (of =~ and !~ too, where it is quoted, and a list of texts is any of them), for a duration in [...] or after offset, and for a number; the host writes it so that it cannot change the query. |
| `metric.type` | `instant` \| `range` | `instant` | instant: a list of {labels, t, v}. range: a list of {labels, points: [{t, v}]}. |
| `metric.range` | `15m` \| `1h` \| `6h` \| `24h` \| `7d` | `1h` | range: the window. |
| `metric.usage` | `cpu` \| `memory` |  | What the panel's object uses in all, from Prometheus or metrics-server, instead of a query. |
| `metric.by` | `container` |  | usage: a series for each container of the object, with its name as the label container, instead of the sum. |
| `refresh` | [Duration](shapes.md#duration) | `30s` | Re-query period, at least 10s. |

```yaml
metric:
  query: ALERTS{alertname="${spec.alert}"}
  type: instant
```

### Const

A literal.

| Field | Type | Default | |
|---|---|---|---|
| `const` | any |  | The value. |

```yaml
const:
  docs: https://fluxcd.io
```

## View

A host realtime View (section 4.6.1). Scope fields may read the panel's object and become constant filter terms; filter, facets and sums read only the row and are cells.

| Field | Type | Default | |
|---|---|---|---|
| `gvr` | [Gvr](shapes.md#gvr) |  | The kind; needs list and watch. |
| `namespaces` | CEL → list | `host.namespaces` | Namespaces to show. |
| `labelSelector` | CEL |  | A label selector string or map. |
| `ownerUid` | CEL → string |  | Only objects this UID owns. |
| `names` | CEL → list |  | Only these names. |
| `fieldSelector` | text |  | Only selectors the engine allow-lists, such as involvedObject.uid=${metadata.uid} for Events. |
| `filter` | CEL → bool |  | Rows to keep; reads the row only, and args in comparisons joined with &&: <value of the row> == args.x, or <value of the row> in args.x for a list. |
| `args` | map of name → CEL |  | Constants for the filter; they may read the panel's object. Since 1.1. |
| `facets` | map of name → CEL |  | Counts by value: views.<v>.facets.<name> is a map of value to count (top 50); views.<v>.missing.<name> is how many rows it leaves out. A list counts under each of its items, as often as it has it. |
| `sums` | map of name → CEL → quantity or object |  | Sums over the rows of a number or a quantity: views.<v>.sums.<name>, exact, a quantity when one of them is; views.<v>.missing.<name> is how many rows it leaves out. With by, a map of value to sum. |

```yaml
gvr: core.v1.nodes
facets:
  ready: conditionStatus(self, 'Ready')
```

## Column

A table column.

| Field | Type | Default | |
|---|---|---|---|
| `id` | [Id](shapes.md#id) |  | Default: the label, slugged. |
| `label` | text |  | The header. |
| `value` | [value](values.md) |  | The cell, row bound. |
| `align` | `start` \| `end` \| `center` |  | Default: end for number, quantity, duration and time; else start. |
| `width` | `xs` \| `s` \| `m` \| `l` \| `xl` \| `auto` | `auto` | The default width. |
| `sortBy` | CEL |  | The sort key. Default: the value. |
| `hidden` | boolean | `false` | Hidden until the user shows it. |

## Dialog

A dialog or multi-step flow that actions open (section 4.9). Values persist across steps; Next validates the current step on the host. Confirmations are not dialogs: use an action's confirm.

| Field | Type | Default | |
|---|---|---|---|
| `title` | text |  | The dialog's title. |
| `size` | `s` \| `m` \| `l` | `m` | Its size. |
| `blocks` | [blocks](blocks.md) |  | Content above the form. |
| `form` | [form](shapes.md#dialogform) |  | The inputs; the dialog's submit runs them. |
| `steps` | list of [step](shapes.md#dialogstep) |  | A multi-step flow, at most 8. |
| `submit` | [action](actions.md) |  | Required with form or steps. |
| `submitLabel` | text | `Apply` | The submit button's text, when it is to be another than the label of submit. |
| `cancelLabel` | text | `Cancel` | The cancel button's text; "Close" by default without a submit. |

```yaml
title: Scale ${metadata.name}
form:
  inputs:
    - id: replicas
      label: Replicas
      type: number
      min: 0
submit:
  label: Scale
  patch:
    body: "{'spec': {'replicas': input.replicas}}"
    subresource: scale
```

## DialogForm

A dialog's inputs: a form without its own submit.

| Field | Type | Default | |
|---|---|---|---|
| `id` | [Id](shapes.md#id) |  | The form's id. |
| `inputs` | list of [input](inputs.md) |  | At most 40. |
| `layout` | `stack` \| `grid` | `stack` | Input layout. |
| `validate` | list of [rule](shapes.md#validaterule) |  | Rules over several inputs, checked by the host. |

## DialogStep

One step of a flow.

| Field | Type | Default | |
|---|---|---|---|
| `id` | [Id](shapes.md#id) |  | Stable id. |
| `title` | text |  | The step's title. |
| `inputs` | list of [input](inputs.md) |  | Its inputs. |
| `blocks` | [blocks](blocks.md) |  | Content above the inputs. |
| `when` | CEL → bool |  | Skip the step. |
| `validate` | list of [rule](shapes.md#validaterule) |  | Checked on Next. |

## ValidateRule

A rule and the message shown when it is false.

| Field | Type | Default | |
|---|---|---|---|
| `rule` | CEL → bool |  | True when valid. |
| `message` | text |  | Shown when invalid. |

## Options

A constant list of at most 1,000 options, or one CEL expression yielding one (it may read input, for dependent selects).

List of string or object or CEL → list.

| Field | Type | Default | |
|---|---|---|---|
| `value` | string |  | The submitted value. |
| `label` | text |  | The shown text. |
| `description` | text |  | A second line. |

## Confirm

Prose, or a confirmation dialog.

Text or object.

| Field | Type | Default | |
|---|---|---|---|
| `title` | text |  | The dialog's title. |
| `body` | text |  | The dialog's text. |
| `confirmLabel` | text |  | What the plugin calls it. The button itself has klados' word for what is done (Change, Delete, Run); this stands above it. |
| `typeToConfirm` | CEL → string |  | Text the user must type to confirm. |
| `preview` | boolean | `false` | Show what will change: a patch's changed paths, an apply's YAML. |

## OnSuccess

What happens on success; result is bound.

| Field | Type | Default | |
|---|---|---|---|
| `toast` | text |  | Default: "<label>: done". |
| `refresh` | list of [Ident](shapes.md#ident) |  | Data sources to run again. |
| `navigate` | [action](actions.md) |  | A navigation afterwards. |
| `run` | [action](actions.md) |  | After a patch, an apply or a delete, another of them, with one click: at most 4 in all. Each keeps its target, permission, message and undo; the question comes once, before the first, and says all of them. klados begins only when it could do each, and a step that fails ends it. Since 1.1. |
| `close` | boolean |  | Close the dialog or panel. |
| `stay` | boolean |  | Keep the dialog open and show the result. |

## NavigateSpec

A place in the app.

| Field | Type | Default | |
|---|---|---|---|
| `to` | `list` \| `page` \| `overview` \| `events` \| `tab` |  | list of a kind, a page of this plugin, the cluster overview, the events page, or a tab of the panel's object. |
| `gvr` | CEL → string |  | list: the kind, or a CEL expression for it. |
| `namespaces` | CEL → list |  | list, events: namespaces to select. |
| `labelSelector` | CEL → string |  | list: a label filter. |
| `search` | text |  | list, events: search text. |
| `types` | list of `Normal` \| `Warning` |  | events: only those. |
| `page` | [TemplateId](shapes.md#templateid) |  | page: this plugin's page. |
| `params` | map of name → CEL |  | page: its params. |
| `tab` | [Id](shapes.md#id) |  | tab: the tab id. page: the tab of a tabs block to open it at (1.1). |

## SidebarEntry

A sidebar entry that opens a list of a kind or a page of this plugin.

| Field | Type | Default | |
|---|---|---|---|
| `category` | text |  | The sidebar group. |
| `label` | text |  | The entry's text. |
| `icon` | icon name |  | The entry's icon. |
| `to` | object |  | What the entry opens: {gvr} for a list, {page} for a page of this plugin. |
| `to.gvr` | [Gvr](shapes.md#gvr) |  | Required. A kind as group.version.resource; the core group is written core. |
| `badge` | [value](values.md) |  | A count or status shown next to the entry; only number and badge values, usually from a view. |

```yaml
category: GitOps
label: Flux overview
to:
  page: overview
```

## Fragment

A fragment file, ui/fragments/<name>.yaml (section 3.9): blocks, one value or one action with declared params, used as {include: <name>, params: {...}} where such a thing goes. Includes expand at load, at most 4 deep.

| Field | Type | Default | |
|---|---|---|---|
| `schema` | [SchemaVersion](shapes.md#schemaversion) |  | The vocabulary version the file needs: ui/1 or ui/1.N (section 9). The schema accepts any minor of major 1; the loader refuses a file that uses an element this host does not know, naming the version it needs. |
| `description` | string |  | What the fragment draws. |
| `params` | map of name → object |  | The parameters, read as params.<name>. |
| `blocks` | [blocks](blocks.md) |  | The blocks the include expands to. |
| `value` | [value](values.md) |  | Instead of blocks: the value that an include in the place of a value is. Since 1.1. |
| `action` | [action](actions.md) |  | Instead of blocks: the action that an include in the place of an action is. Since 1.1. |

```yaml
schema: ui/1.1
params:
  ref:
    type: map
blocks:
  - fields:
      items:
        - label: Source
          value:
            ref: refOf(params.ref, metadata.namespace, 'source.toolkit.fluxcd.io')
```

```yaml
schema: ui/1.1
params:
  word:
    type: string
value:
  badge: params.word
  tone: "params.word == 'Degraded' ? 'error' : toneOf(params.word)"
```

```yaml
schema: ui/1.1
params:
  of:
    type: map
action:
  label: Suspend
  target: params.of
  patch:
    body: "{'spec': {'suspend': true}}"
```

## Include

A fragment used as a block (section 3.9); expands at load. Sibling form.

| Field | Type | Default | |
|---|---|---|---|
| `include` | [FragmentName](shapes.md#fragmentname) |  | The fragment. |
| `params` | map of name → CEL |  | Its parameters. |

```yaml
include: source-ref
params:
  ref: spec.sourceRef
```

## ValueInclude

A fragment with a value, in the place of a value (section 3.9). It stands alone: what differs from place to place is a parameter.

| Field | Type | Default | |
|---|---|---|---|
| `include` | [FragmentName](shapes.md#fragmentname) |  | The fragment. |
| `params` | map of name → CEL |  | Its parameters. Each stands in the fragment's expressions as it is written here. |

```yaml
include: health
params:
  word: status.health.status
```

## ActionInclude

A fragment with an action, in the place of an action (section 3.9). It stands alone: what differs from place to place is a parameter.

| Field | Type | Default | |
|---|---|---|---|
| `include` | [FragmentName](shapes.md#fragmentname) |  | The fragment. |
| `params` | map of name → CEL |  | Its parameters. Each stands in the fragment's expressions as it is written here. |
| `id` | [Id](shapes.md#id) |  | Instead of the id that the fragment gives the action, where it stands twice. |

```yaml
include: sync
params:
  app: row
```

## Small types

### SchemaVersion

The vocabulary version the file needs: ui/1 or ui/1.N (section 9). The schema accepts any minor of major 1; the loader refuses a file that uses an element this host does not know, naming the version it needs. As `ui/1.0`.

### TemplateId

A template or page id: lowercase letters, digits and hyphens. As `kustomization-status`.

### Id

An id of an action, tab, column, form, step, dialog or command. As `reconcile`.

### Ident

A name expressions read (let, data, views, inputs, params, repeat variables): a CEL identifier. As `source`.

### FragmentName

A fragment: the file ui/fragments/<name>.yaml. As `source-ref`.

### Gvr

A kind as group.version.resource; the core group is written core. As `apps.v1.deployments`.

### GvrOrAny

A GVR, or * for every kind. As `core.v1.nodes`.

### Duration

A constant Go duration. As `30s`.

### Text

Prose with ${expr} interpolation; $${ writes a literal ${. As `Reconcile requested for ${metadata.name}`.

### Icon

An icon from the host's curated lucide set. An unknown name is an error.

`activity` `archive` `arrow-down` `arrow-left` `arrow-right` `arrow-up` `ban` `bell` `book` `book-open` `box` `boxes` `braces` `bug` `calendar` `calendar-clock` `chart-bar` `chart-line` `chart-pie` `check` `chevron-down` `chevron-right` `circle` `circle-alert` `circle-check` `circle-dashed` `circle-dot` `circle-pause` `circle-play` `circle-question-mark` `circle-stop` `circle-x` `clipboard` `clipboard-check` `clock` `cloud` `code` `cog` `container` `copy` `cpu` `database` `download` `external-link` `eye` `eye-off` `file` `file-code` `file-text` `flag` `folder` `funnel` `gauge` `git-branch` `git-compare` `git-fork` `git-merge` `git-pull-request` `globe` `hard-drive` `hash` `heart-pulse` `history` `hourglass` `info` `key` `key-round` `layers` `layout-dashboard` `layout-grid` `library` `link` `list` `list-checks` `list-tree` `loader` `lock` `lock-open` `memory-stick` `message-square` `minus` `monitor` `network` `package` `pause` `pencil` `play` `plug` `plus` `power` `refresh-cw` `rotate-ccw` `route` `save` `scale` `scroll` `search` `server` `settings` `shield` `shield-alert` `shield-check` `shield-off` `square-terminal` `tag` `tags` `terminal` `timer` `trash-2` `trending-down` `trending-up` `triangle-alert` `undo-2` `unlink` `upload` `user` `users` `waypoints` `webhook` `workflow` `wrench` `x` `zap`
