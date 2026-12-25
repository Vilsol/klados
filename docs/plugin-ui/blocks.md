<!-- Written by `mise run docs:plugin-ui`; edit the schema instead. -->

# Blocks

[Contents](README.md). Sections named here are those of [PLUGIN_UI.md](../PLUGIN_UI.md).

A block is a part of a panel, one under the other. Its type is the key that it has.

[text](#text) · [markdown](#markdown) · [callout](#callout) · [emptyState](#emptystate) · [fields](#fields) · [stats](#stats) · [code](#code) · [diff](#diff) · [section](#section) · [group](#group) · [tabs](#tabs) · [columns](#columns) · [grid](#grid) · [card](#card) · [repeat](#repeat) · [table](#table) · [list](#list) · [tree](#tree) · [conditions](#conditions) · [timeline](#timeline) · [steps](#steps) · [events](#events) · [logs](#logs) · [chart](#chart) · [picture](#picture) · [graph](#graph) · [terminal](#terminal) · [related](#related) · [metadata](#metadata) · [overview](#overview) · [yaml](#yaml) · [form](#form) · [actions](#actions)

## Fields of all

Fields on every block (section 4.2).

| Field | Type | Default | |
|---|---|---|---|
| `when` | CEL → bool | `"true"` | Draw the block only when true. Expressions inside compile as guarded by it (section 3.10). |
| `let` | map of name → CEL |  | Names scoped to the block. |
| `key` | CEL |  | A key that stays the same across updates, for blocks inside repeat. |
| `fallback` | [block](blocks.md) |  | A block used by a renderer that lacks this one (section 9.2). |

## text

A paragraph. Sibling form. Accessibility: a paragraph. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `text` | text |  | The prose. |
| `tone` | `neutral` \| `ok` \| `warn` \| `error` \| `info` or CEL → string |  | Its tone. |

```yaml
text: "Issuing: ${condition(self, 'Issuing').?message.orValue('a new certificate is being issued')}"
tone: info
```

```text
text: Issuing: The issuer was asked
```

## markdown

Rich text: CommonMark plus GFM tables, parsed on the host into a rich-text model. Raw HTML is escaped, links follow the link rules, images must come from assets/. Sibling form. Web: RichText. go-gui: RichText. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `markdown` | text |  | The Markdown, as prose with ${expr}; with expr: true, one CEL expression yielding it. |
| `expr` | boolean | `false` | markdown is one CEL expression. |
| `maxLength` | integer | `32768` | Longer input is cut with a notice. |

```yaml
markdown: metadata.?annotations['description'].orValue('')
expr: true
```

```text
text: The web site
```

## callout

A banner, like the pod diagnosis banner. Object form. Accessibility: role note, or status when live. go-gui: Column with a tone border. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `callout` | object |  | The callout. |
| `callout.title` | text |  | Required. The headline. |
| `callout.body` | text or object |  | Prose, or {markdown: <prose>}. |
| `callout.body.markdown` | text |  | Required. Prose with ${expr} interpolation; $${ writes a literal ${. |
| `callout.tone` | `neutral` \| `ok` \| `warn` \| `error` \| `info` or CEL → string |  | Its tone. |
| `callout.icon` | icon name |  | Its icon. |
| `callout.actions` | list of [actions](actions.md) |  | Buttons in the callout. |
| `callout.live` | boolean | `false` | Announce it politely when it appears after the panel opened. |

```yaml
when: conditionStatus(self, 'Ready') == 'False'
callout:
  title: Not ready
  body: ${condition(self, 'Ready').message}
  tone: error
  actions:
    - label: Events
      navigate:
        to: tab
        tab: events
```

```text
callout "Not ready": error, The certificate is not there yet
  button "Events": navigate
```

## emptyState

An empty state: on its own, and as the empty of tables, lists and trees. Object form. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `emptyState` | object |  | The empty state. |
| `emptyState.icon` | icon name |  | Its icon. |
| `emptyState.title` | text |  | Required. The headline. |
| `emptyState.body` | text |  | More text. |
| `emptyState.action` | [action](actions.md) |  | One button. |

```yaml
emptyState:
  icon: check
  title: Nothing is failing
```

```text
empty "Nothing is failing"
```

## fields

Label and value pairs, like the overview panel. Object form. Accessibility: a description list; help describes the label. go-gui: Row or Column of Text pairs. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `fields` | object |  | The fields. |
| `fields.items` | list of object |  | Required. At most 40. |
| `fields.items[].label` | text |  | Required. The label. |
| `fields.items[].value` | [value](values.md) |  | Required. The value. |
| `fields.items[].when` | CEL → bool |  | Hide the row. |
| `fields.items[].help` | text |  | A description of the label. |
| `fields.layout` | `grid` \| `stack` \| `inline` | `grid` | grid: 1 to 3 columns by width; inline: a stat row. |

```yaml
fields:
  layout: inline
  items:
    - label: Ready
      value:
        badge: conditionStatus(self, 'Ready')
    - label: Interval
      value:
        duration: spec.interval
```

```text
field "Ready": False (error)
field "Interval": 10m
```

## stats

Stat tiles, like the deployment panel and the cluster overview. Object form. Accessibility: a group; each tile is named "label: value, sub". go-gui: Row of Column. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `stats` | object |  | The tiles. |
| `stats.items` | list of object |  | Required. At most 8. |
| `stats.items[].label` | text |  | Required. The label. |
| `stats.items[].value` | [value](values.md) |  | Required. The value. |
| `stats.items[].sub` | text |  | A line under the value. |
| `stats.items[].tone` | `neutral` \| `ok` \| `warn` \| `error` \| `info` or CEL → string |  | The tile's tone. |
| `stats.items[].sparkline` | any |  | A trend under the value. |
| `stats.items[].sparkline.metric` | [Ident](shapes.md#ident) |  | A metric data source of the template. |
| `stats.items[].sparkline.usage` | `cpu` \| `memory` |  | The object's metrics-server usage. |
| `stats.items[].sparkline.series` | CEL → list |  | A list of numbers. |
| `stats.items[].onClick` | [action](actions.md) |  | Makes the tile a link. |

```yaml
stats:
  items:
    - label: Kustomizations
      value:
        number: views.all.count
```

```text
field "Kustomizations": 1
```

## code

Read-only code or YAML, at most 1 MiB. Sibling form, exactly one of code or source. Web: CodeBlock (CodeMirror, read-only). Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `code` | CEL |  | A string, or any value serialised as YAML with stable key order. |
| `source` | object |  | Another object, live; needs get on its kind. |
| `source.ref` | CEL → ref |  | Required. The object. |
| `source.path` | CEL → string |  | A path in it. |
| `title` | text |  | What the text is, above it: a file name, a key. |
| `language` | `yaml` \| `json` \| `toml` \| `shell` \| `ini` \| `text` \| `log` \| `auto` |  | Default: yaml for objects, else text. auto goes by the end of title, then by the text. |
| `maxLines` | integer | `30` | Lines before "Show all". |
| `wrap` | boolean | `false` | Wrap long lines. |

```yaml
code: spec.template
maxLines: 20
```

```text
code: yaml
  | spec:
  |   containers:
  |   - image: registry.example.com/web:1.2
  |     name: web
```

## diff

Two texts or objects side by side; objects are serialised as YAML. Sibling form. Web: DiffView. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `diff` | object |  | The two sides. |
| `diff.left` | CEL |  | Required. Before. |
| `diff.right` | CEL |  | Required. After. |
| `leftLabel` | text | `Before` | The left title. |
| `rightLabel` | text | `After` | The right title. |
| `mode` | `split` \| `unified` | `split` | Renderers switch to unified when narrow. |
| `language` | `yaml` \| `json` \| `toml` \| `shell` \| `ini` \| `text` \| `log` | `yaml` | The syntax. |

```yaml
diff:
  left: fromJson(metadata.annotations['kubectl.kubernetes.io/last-applied-configuration'])
  right: "{'spec': spec}"
leftLabel: Last applied
rightLabel: Live
```

```text
diff: Last applied → Live
  before
    | spec:
    |   replicas: 2
  after
    | spec:
    |   containers:
    |   - image: registry.example.com/web:1.2
    |     name: web
    |   interval: 10m
    |   issuerRef:
    |     group: cert-manager.io
    |     kind: Issuer
    |     name: letsencrypt
    |   maxReplicas: 5
    |   minReplicas: 1
    |   prune: true
    |   replicas: 3
    |   resourceRefs:
    |   - kind: ConfigMap
    |     name: web
    |   - kind: Service
    |     name: web
    |   rules:
    |   - host: web.example.com
    |   secretName: web-tls
    |   selector:
    |     matchLabels:
    |       app: web
    |   sourceRef:
    |     kind: GitRepository
    |     name: flux-system
    |   strategy:
    |     canary:
    |       steps:
    |       - setWeight: 20
    |       - pause: {}
    |       - setWeight: 100
    |   taints:
    |   - effect: NoExecute
    |     key: dedicated
    |   - effect: NoSchedule
    |     key: spot
    |   template:
    |     spec:
    |       containers:
    |       - image: registry.example.com/web:1.2
    |         name: web
    |   values:
    |     replicas: 3
```

## section

A titled region, optionally collapsible. Object form. Accessibility: a region with a heading whose level follows nesting. go-gui: ExpandPanel or Column. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `section` | object |  | The section. |
| `section.title` | text |  | The heading. |
| `section.description` | text |  | A line under it. |
| `section.collapsible` | boolean | `false` | The user can collapse it. |
| `section.collapsed` | CEL → bool | `"false"` | The initial state only; the user's choice is kept per template and kind. |
| `section.actions` | list of [actions](actions.md) |  | Buttons in the header. |
| `section.blocks` | [blocks](blocks.md) |  | Required. The content. |

```yaml
section:
  title: Failing
  blocks:
    - text: None
```

```text
section "Failing"
  text: None
```

## group

No visual: puts one when or let on several blocks. Object form. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `group` | object |  | The group. |
| `group.blocks` | [blocks](blocks.md) |  | Required. The blocks. |

```yaml
when: has(status.inventory)
group:
  blocks:
    - text: Inventory
```

```text
text: Inventory
```

## tabs

Tabs; one level inside a slot that is itself a tab (deeper is a load error). Selection is kept per template and object. Sibling form. go-gui: TabControl. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `tabs` | list of object |  | At most 12. |
| `tabs[].id` | [Id](shapes.md#id) |  | Required. Stable id. |
| `tabs[].label` | text |  | Required. The tab's title. |
| `tabs[].badge` | [value](values.md) |  | A count or status next to the title. |
| `tabs[].when` | CEL → bool |  | Hide the tab. |
| `tabs[].blocks` | [blocks](blocks.md) |  | Required. The content. |

```yaml
tabs:
  - id: events
    label: Events
    blocks:
      - events: {}
```

```text
tab "Events": open
  events: of Widget shop/web
```

## columns

2 to 4 side-by-side columns that stack under 640 logical pixels. Sibling form. go-gui: Row. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `columns` | list of object |  | 2 to 4 columns. |
| `columns[].width` | integer | `1` | Relative width. |
| `columns[].blocks` | [blocks](blocks.md) |  | Required. The content. |

```yaml
columns:
  - width: 2
    blocks:
      - text: Left
  - blocks:
      - text: Right
```

```text
text: Left
text: Right
```

## grid

Auto-fills cards in rows, usually from a repeat. Object form. go-gui: Row with wrap. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `grid` | object |  | The grid. |
| `grid.minWidth` | `s` \| `m` \| `l` | `m` | The smallest cell width. |
| `grid.blocks` | [blocks](blocks.md) |  | Required. The cells. |

```yaml
grid:
  minWidth: m
  blocks:
    - card:
        title: web
```

```text
card "web"
```

## card

A card with a title, badge, body and footer actions. Object form. Accessibility: an article with a heading. go-gui: Column with a border. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `card` | object |  | The card. |
| `card.title` | text |  | Required. The heading. |
| `card.subtitle` | text |  | A line under it. |
| `card.icon` | icon name |  | Its icon. |
| `card.badge` | [value](values.md) |  | Drawn in the header. |
| `card.onClick` | [action](actions.md) |  | A non-mutating action; makes the title a link. |
| `card.collapsible` | boolean | `false` | The user can collapse it to its header. |
| `card.collapsed` | CEL → bool | `"false"` | The initial state only; the user's choice is kept per object. |
| `card.actions` | list of [actions](actions.md) |  | Buttons in the footer. |
| `card.blocks` | [blocks](blocks.md) |  | The body. |

```yaml
card:
  title: ${rule.?host.orValue('*')}
  actions:
    - label: Open
      external: "'https://' + rule.host"
      when: has(rule.host)
```

```text
card "web.example.com"
  button "Open": external
```

## repeat

Blocks once per list item, with the item bound under as and index bound too. Nesting depth 2 at most. Sibling form. On repeat, key is the key of each item, not of the repeat block. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `repeat` | CEL → list |  | The list. |
| `as` | [Ident](shapes.md#ident) | `item` | The item's name. |
| `key` | CEL | `index` | Each item's key; give one when items reorder. |
| `max` | integer | `50` | Items before "Show N more". |
| `blocks` | [blocks](blocks.md) |  | Blocks per item. |
| `empty` | text or an [emptyState](blocks.md#emptystate) |  | Shown when the list is empty. |

```yaml
repeat: spec.rules
as: rule
blocks:
  - card:
      title: ${rule.host}
```

```text
card "web.example.com"
```

## table

A table with exactly one source: view (a live, virtualised realtime View whose columns are cells), rows (a list, at most 200, sorted by the renderer) or rows with paged (up to 10,000, windowed, sorted and searched on the host). Object form. Accessibility: role grid. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `table` | any |  | The table. |
| `table.view` | [Ident](shapes.md#ident) or [view](shapes.md#view) |  | The name of a declared view, or an inline view. |
| `table.rows` | CEL → list |  | A list; row is bound in columns. |
| `table.paged` | boolean | `false` | Keep the rows on the host and serve windows (rows only). |
| `table.let` | map of name → CEL |  | Names evaluated once per row (section 5.4). |
| `table.columns` | list of [column](shapes.md#column) |  | Required. At most 16. |
| `table.title` | text |  | Above the table; total is bound. |
| `table.footer` | text |  | Below the table; total is bound. |
| `table.empty` | text or an [emptyState](blocks.md#emptystate) | `Nothing to show` | Shown with no rows. |
| `table.defaultSort` | object |  | The initial sort. Default: the first column of a view; rows stand in the order of their list. |
| `table.defaultSort.column` | [Id](shapes.md#id) |  | Required. A column id. |
| `table.defaultSort.desc` | boolean | `false` | Descending. |
| `table.search` | boolean |  | A search box. Default: true for a view, and for a paged table of more than 20 rows. |
| `table.select` | `none` \| `single` \| `multi` | `none` | Row selection. |
| `table.rowKey` | CEL |  | Default: metadata.uid for views, else index. |
| `table.max` | integer | `200` | rows without paged: how many are shown first; "Show N more" has the rest. |
| `table.onRowClick` | [action](actions.md) |  | A non-mutating action, row bound. Default for views: open the row object. |
| `table.rowActions` | list of [action](actions.md) |  | Per-row actions, row bound; two inline, the rest in a menu. |
| `table.bulkActions` | list of [actions](actions.md) |  | patch, apply or delete, once for each selected row, at most 100; needs select: multi. row is bound, also of a table of rows, where target says which object of which kind (or kinds) a row is. klados always asks, one question for all, and names each object in it. confirm and the toast of onSuccess may read total; one that reads row is for a single row, and left out here, so that a fragment serves a row and several. A row whose when is false or whose action is off is left out, and named with the reason. |
| `table.expand` | object |  | Blocks shown when a row opens, row bound (rows and paged sources). |
| `table.expand.blocks` | [blocks](blocks.md) |  | Required. The blocks. |

```yaml
table:
  title: Conditions
  rows: status.?conditions.orValue([])
  columns:
    - label: Type
      value:
        text: row.type
```

```text
table "Conditions": Type
  row: Ready
  row: Issuing
```

```yaml
table:
  view:
    gvr: example.com.v1.widgets
  select: multi
  columns:
    - label: Name
      value:
        text: metadata.name
  bulkActions:
    - label: Suspend
      patch:
        body: "{'spec': {'suspend': true}}"
      confirm: Suspend ${total} widgets?
```

```text
table: Name
  rows: of example.com.v1.widgets
  row: web
  button "Suspend": patch, asks Suspend
  button "Open": open
when empty: Nothing to show
```

## list

A compact list for narrow places: popovers, cards, the drawer. Items follow Raycast's list item. Exactly one of items or view. Object form. go-gui: Listbox or Column. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `list` | any |  | The list. |
| `list.items` | CEL → list |  | The items. |
| `list.view` | [Ident](shapes.md#ident) |  | A declared view. |
| `list.item` | object |  | Required. How each item draws, item bound. |
| `list.item.title` | text |  | Required. Its title. |
| `list.item.subtitle` | text |  | A second line. |
| `list.item.icon` | icon name |  | Its icon. |
| `list.item.accessories` | list of [value](values.md) |  | Values at the end. |
| `list.item.ref` | CEL → ref |  | An object the item opens. |
| `list.item.onClick` | [action](actions.md) |  | What Enter or a click does. |
| `list.item.actions` | list of [actions](actions.md) |  | Item actions. |
| `list.max` | integer | `50` | Items shown. |
| `list.empty` | text or an [emptyState](blocks.md#emptystate) |  | Shown with no items. |

```yaml
list:
  items: spec.?containers.orValue([])
  item:
    title: ${item.name}
    subtitle: ${item.image}
```

```text
item "web": registry.example.com/web:1.2
```

## tree

A tree from an expression: roots, and children per node; or of what klados finds: the fields of a schema, or objects that belong together (ui/1.1). Object form. Accessibility: tree and treeitem. go-gui: Tree. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `tree` | any |  | The tree. |
| `tree.source` | any |  | What klados makes the nodes of. |
| `tree.source.schema` | CEL → map |  | The fields of an OpenAPI schema, as in a CustomResourceDefinition, with their types, those of a list or a map being those of what it holds. Below expandDepth they are read when the user opens the field above. |
| `tree.source.search` | CEL → string |  | With schema: only the fields with this in their name, or at the end of their path, in the fields around them. |
| `tree.source.ownership` | object |  | An object, what it owns, and what that owns. |
| `tree.source.ownership.root` | CEL → ref |  | Required. The object it begins with. Another than self needs get on its kind, which has to be a constant. |
| `tree.source.ownership.kinds` | list of [Gvr](shapes.md#gvr) |  | Required. The kinds of what is owned, in the order in which they are drawn. Each needs list and watch. |
| `tree.source.ownership.depth` | integer |  | Levels below the root; as many as there are kinds when left out, at most 4. |
| `tree.source.references` | object |  | An object, those it names, and those that they name. |
| `tree.source.references.root` | CEL → ref |  | Required. The object it begins with. Another than self needs get on its kind, which has to be a constant. |
| `tree.source.references.follow` | CEL → list |  | Required. The refs of the objects that belong below the object that is item. |
| `tree.source.references.owned` | list of [Gvr](shapes.md#gvr) |  | Also what each object owns, of these kinds, as of ownership. Each needs list and watch. |
| `tree.source.references.depth` | integer | `5` | Levels below the root. |
| `tree.roots` | CEL → list |  | The top-level nodes. |
| `tree.children` | CEL → list |  | A node's children, item bound. |
| `tree.node` | object |  | How each node draws, item bound. Of ownership and references, item is the object; without a node its kind and name are drawn, and it opens the object. |
| `tree.node.label` | text |  | Required. Its label. |
| `tree.node.value` | [value](values.md) |  | A value after the label. |
| `tree.node.accessories` | list of [value](values.md) |  | More values, after value. Since 1.1. |
| `tree.node.icon` | icon name |  | Its icon. |
| `tree.node.ref` | CEL → ref |  | An object it opens. |
| `tree.node.tone` | `neutral` \| `ok` \| `warn` \| `error` \| `info` or CEL → string |  | Its tone. |
| `tree.showRoot` | boolean | `true` | Of ownership and references: whether the root is a node. false for the page of the root itself: the tree begins with what is below it. Since 1.1. |
| `tree.expandDepth` | integer | `1` | Levels open at first. |
| `tree.maxNodes` | integer | `500` | Nodes drawn at most. |
| `tree.empty` | text or an [emptyState](blocks.md#emptystate) | `Nothing to show` | Shown with no rows. |

```yaml
tree:
  roots: spec.?resourceRefs.orValue([])
  node:
    label: ${item.kind}/${item.name}
```

```text
node "ConfigMap/web"
node "Service/web"
```

## conditions

Kubernetes conditions with a polarity-aware tone per type; draws as a table. A positive condition that is True is ok, False error; a negative True is warn or error; Unknown is neutral. Sibling form: here columns is the list of condition columns, not a columns block. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `conditions` | CEL → list or null | `status.?conditions.orValue([])` | The conditions; null (an empty value) means status.?conditions.orValue([]). |
| `polarity` | object |  | positive, negative or neutral by condition type, on top of the host's maps (Ready, Synced, Healthy positive; Stalled, Drifted negative): a negative one is bad when it is True, as FetchFailed. |
| `show` | `all` \| `problems` | `all` | Show only conditions that are not in their good state. |
| `columns` | list of `type` \| `status` \| `reason` \| `message` \| `lastTransitionTime` \| `lastUpdateTime` \| `observedGeneration` | `[type, status, reason, message, lastTransitionTime]` | The columns shown. |

```yaml
conditions: status.?conditions.orValue([])
```

```text
condition "Ready": False, Issuing, The certificate is not there yet, 2026-12-20T11:00:00Z
condition "Issuing": True, Requested, The issuer was asked, 2026-12-20T11:00:00Z
```

```yaml
conditions: null
show: problems
```

```text
condition "Ready": False, Issuing, The certificate is not there yet, 2026-12-20T11:00:00Z
```

## timeline

Ordered history: Helm and Argo CD history, operation results. Object form. Accessibility: an ordered list, each entry with a time element. go-gui: Column with a drawn rail. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `timeline` | object |  | The timeline. |
| `timeline.items` | CEL → list |  | Required. The entries. |
| `timeline.item` | object |  | Required. How each entry draws, item bound. |
| `timeline.item.time` | CEL → timestamp |  | Required. When. |
| `timeline.item.title` | text |  | Required. What. |
| `timeline.item.body` | text |  | More text. |
| `timeline.item.tone` | `neutral` \| `ok` \| `warn` \| `error` \| `info` or CEL → string |  | Its tone. |
| `timeline.item.icon` | icon name |  | Its icon. |
| `timeline.item.ref` | CEL → ref |  | An object it links to. |
| `timeline.order` | `desc` \| `asc` | `desc` | Newest first, or oldest first. |
| `timeline.max` | integer | `50` | Entries shown. |

```yaml
timeline:
  items: status.?history.orValue([])
  item:
    time: item.lastDeployed
    title: Revision ${item.version}
```

```text
entry "Revision 2": 2026-12-19T10:00:00Z
entry "Revision 1": 2026-12-01T00:00:00Z
```

## steps

Progress through known steps: canary steps, Velero phases. Sibling form. Accessibility: a list; the current step has aria-current=step. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `steps` | CEL → list |  | The steps. |
| `item` | object |  | How each step draws, item bound. Default: the label is item. |
| `item.label` | text |  | Required. Its label. |
| `item.detail` | text |  | A second line. |
| `item.state` | CEL → string |  | done, current, pending, failed or skipped. |
| `current` | CEL → int |  | Sets the states when item.state is absent. |
| `failed` | CEL → bool | `"false"` | Marks the current step failed. |
| `orientation` | `horizontal` \| `vertical` | `horizontal` | Renderers switch when narrow. |

```yaml
steps: spec.strategy.canary.steps
current: status.?currentStepIndex.orValue(0)
item:
  label: "${has(item.setWeight) ? 'Weight ' + string(item.setWeight) + '%' : 'Pause'}"
```

```text
step "Weight 20%": done
step "Pause": current
step "Weight 100%": pending
```

## events

The host's events list, from a View of core.v1.events. Another object's events need list and watch on core.v1.events. With kinds, the events of many objects, newest first, under a timeline. Object form. Web: LiveEventsPanel. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `events` | object |  | The events list. |
| `events.for` | CEL → ref | `self` | The object. |
| `events.kinds` | list of [Gvr](shapes.md#gvr) |  | Instead of for: the events of all objects of these kinds, with a timeline. Each needs list and watch, as core.v1.events does. Since 1.1. |
| `events.namespaces` | CEL → list | `host.namespaces` | kinds: only these namespaces; [] is all. Since 1.1. |
| `events.ownedBy` | CEL → ref |  | kinds: only of this object and of what it owns, by metadata.ownerReferences, up to 4 levels deep. Another object than self needs get on its kind, which has to be a constant. Since 1.1. |
| `events.types` | list of `Normal` \| `Warning` |  | Default: both. |
| `events.limit` | integer |  | Default: none (virtualised); with compact, 5; with kinds the newest 200, at most 500. |
| `events.compact` | boolean | `false` | A short list for banners. |

```yaml
events: {}
```

```text
events: of Widget shop/web
```

```yaml
events:
  types:
    - Warning
  compact: true
```

```text
events: of Widget shop/web
```

```yaml
events:
  ownedBy: self
  kinds:
    - apps.v1.replicasets
    - core.v1.pods
```

```text
events: loading
```

## logs

The host's log viewer, with search, wrap, download and pop-out. Always needs permissions.logs. Object form. Accessibility: role log. Web: LogViewer. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `logs` | any |  | Whose logs. |
| `logs.pod` | CEL → ref |  | One pod. |
| `logs.selector` | object |  | Pods by label. |
| `logs.selector.namespace` | CEL → string |  | Required. Their namespace. |
| `logs.selector.labels` | CEL → map |  | Required. Their labels. |
| `logs.container` | CEL → string |  | Default: the first container; the user can switch. |
| `logs.follow` | boolean | `true` | Follow new lines. |
| `logs.previous` | boolean | `false` | The previous container's logs. |
| `logs.timestamps` | boolean | `false` | Show timestamps. |
| `logs.tail` | integer | `500` | Lines to start with. |

```yaml
logs:
  pod: self
  tail: 200
```

```text
logs: of Widget shop/web
```

## chart

A metrics chart. PromQL queries need permissions.metrics; usage needs nothing. Object form. Accessibility: role img with a summary and a "Show as table" toggle. Web: MetricsChart (uPlot). Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `chart` | object |  | The chart. |
| `chart.series` | list of any |  | Required. At most 8. |
| `chart.series[].label` | text |  | Required. The legend text. |
| `chart.series[].query` | string |  | PromQL; ${...} where metric.query takes it. Several results are several lines, named by the labels that differ. |
| `chart.series[].usage` | `cpu` \| `memory` |  | What the panel's object uses in all, from Prometheus or metrics-server. |
| `chart.series[].data` | CEL → list |  | Points as a list of {t, v}. |
| `chart.series[].unit` | `cpu` \| `bytes` \| `count` \| `auto` | `auto` | This series' unit. |
| `chart.kind` | `line` \| `area` \| `stackedArea` \| `bar` | `line` | The chart kind. |
| `chart.unit` | `cpu` \| `bytes` \| `count` \| `auto` \| `ratio` | `auto` | As quantity.unit, or ratio. |
| `chart.range` | `15m` \| `1h` \| `6h` \| `24h` \| `7d` | `1h` | The user can change it when Prometheus is present. |
| `chart.markers` | list of object |  | Request and limit lines. |
| `chart.markers[].value` | CEL |  | Required. Where. |
| `chart.markers[].label` | text |  | Required. What. |
| `chart.markers[].tone` | `neutral` \| `ok` \| `warn` \| `error` \| `info` or CEL → string |  | Its tone. |
| `chart.min` | `zero` \| `auto` | `zero` | The y axis floor. |
| `chart.height` | `s` \| `m` \| `l` | `m` | The chart's height. |

```yaml
chart:
  series:
    - label: CPU
      usage: cpu
  kind: area
```

```text
chart: area, auto, 1h
  series "CPU": 0 points, loading
```

## picture

A drawing that the plugin computes as SVG, for what no other block shows, with regions that can be clicked. klados reads shapes and texts out of the SVG and writes them anew; what it does not draw is said below the view. Accessibility: an image named by alt, and a group of the regions with one stop for Tab, the arrows going from region to region. Web: img. go-gui: Svg. Since ui/1.1.

| Field | Type | Default | |
|---|---|---|---|
| `picture` | CEL → map |  | {svg, alt, regions?}, as a rule the result of a data function: data.<name>. svg is the source of an SVG of at most 256 KiB. alt says in words what it shows, and is required. regions is a list of {x, y, w, h, label, action}, rectangles in the coordinates of the SVG's viewBox: label is the name of one, action the id of what it does; at most 500. |
| `size` | `m` \| `l` \| `full` | `l` | How large it is drawn, never wider than its place: m and l in its own size and at most 240 and 480 pixels high, full as wide as its place and at most 2,000 pixels high. |
| `regions` | list of [actions](actions.md) |  | What a click on a region does, or Enter: a region names one of these by its id, and is item in it. Only open, navigate, external, copy, dialog, openPanel and a command that does not mutate (checked by the loader). |

```yaml
picture: "{'svg': '<svg width=\"120\" height=\"40\"><circle cx=\"20\" cy=\"20\" r=\"15\"/></svg>', 'alt': 'One node, web-0', 'regions': [{'label': 'web-0', 'action': 'pod', 'x': 5, 'y': 5, 'w': 30, 'h': 30}]}"
regions:
  - id: pod
    label: Open ${item.label}
    open: ref('core.v1.pods', 'shop', item.label)
```

```text
picture "One node, web-0": l
  region "web-0"
    button "Open web-0": open
```

## graph

Things and the lines between them, in layers along the direction of the lines. klados lays it out, so it is the same everywhere. Object form. Accessibility: the arrows go from node to node, Enter opens the object of one, and a button shows the graph as a list of the nodes with their lines. Web: SVG. go-gui: DrawCanvas. Since ui/1.1.

| Field | Type | Default | |
|---|---|---|---|
| `graph` | any |  | The graph. |
| `graph.nodes` | CEL → list |  | What there is. |
| `graph.node` | object |  | How each node draws, item bound. Of a source, item is the object; without a node its kind and name are drawn, and it opens the object. |
| `graph.node.id` | CEL → string |  | What edges call it. Of several nodes with one id the first is drawn. |
| `graph.node.label` | text |  | Required. Its label. |
| `graph.node.group` | text |  | Small text above the label: what kind of thing it is. |
| `graph.node.badge` | [value](values.md) |  | A value beside the group. |
| `graph.node.ref` | CEL → ref |  | An object it opens. |
| `graph.node.tone` | `neutral` \| `ok` \| `warn` \| `error` \| `info` or CEL → string |  | Its tone. |
| `graph.edges` | CEL → list |  | The lines: a list of {from, to, label?}, by the ids of the nodes; at most 1,000. |
| `graph.source` | any |  | The objects that klados finds, with a line to each from what it was found by. |
| `graph.source.ownership` | object |  | An object, what it owns, and what that owns. |
| `graph.source.ownership.root` | CEL → ref |  | Required. The object it begins with. Another than self needs get on its kind, which has to be a constant. |
| `graph.source.ownership.kinds` | list of [Gvr](shapes.md#gvr) |  | Required. The kinds of what is owned, in the order in which they are drawn. Each needs list and watch. |
| `graph.source.ownership.depth` | integer |  | Levels below the root; as many as there are kinds when left out, at most 4. |
| `graph.source.references` | object |  | An object, those it names, and those that they name. |
| `graph.source.references.root` | CEL → ref |  | Required. The object it begins with. Another than self needs get on its kind, which has to be a constant. |
| `graph.source.references.follow` | CEL → list |  | Required. The refs of the objects that belong below the object that is item. |
| `graph.source.references.owned` | list of [Gvr](shapes.md#gvr) |  | Also what each object owns, of these kinds, as of ownership. Each needs list and watch. |
| `graph.source.references.depth` | integer | `5` | Levels below the root. |
| `graph.layout` | `layered-lr` \| `layered-tb` | `layered-lr` | The direction of the lines: to the right, or down. |
| `graph.maxNodes` | integer | `150` | Nodes drawn at most. |
| `graph.empty` | text or an [emptyState](blocks.md#emptystate) | `Nothing to show` | Shown with no nodes. |

```yaml
graph:
  nodes: "[{'id': 'gateway'}, {'id': 'route'}]"
  node:
    id: item.id
    label: ${item.id}
  edges: "[{'from': 'gateway', 'to': 'route'}]"
```

```text
node "gateway"
  line to "route"
node "route"
```

## terminal

A shell in a container; starts only on a click on Connect. Needs permissions.exec; a read-only cluster refuses it on the server. Object form. Web: Terminal (xterm). Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `terminal` | object |  | Where. |
| `terminal.pod` | CEL → ref |  | Required. The pod. |
| `terminal.container` | CEL → string |  | The container. |
| `terminal.command` | list of string |  | The command, constant. Default: the host's shell. |

```yaml
terminal:
  pod: self
  command:
    - /bin/sh
```

```text
terminal: of Widget shop/web
```

## related

The host's related panel: owners, owned objects and selected pods, grouped by kind. Object form. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `related` | object |  | Always the panel's object. |
| `related.for` | `self` | `self` | Only self is allowed. |

```yaml
related:
  for: self
```

```text
related: of Widget shop/web
```

## metadata

The host's metadata view: labels, annotations, the owner chain, finalizers. Object form. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `metadata` | object |  | Always the panel's object. |
| `metadata.for` | `self` | `self` | Only self is allowed. |

```yaml
metadata: {}
```

```text
metadata: of Widget shop/web
```

## overview

The host's overview: the owner chain, and the overview fields that the kind has from klados and from plugins. Object form. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `overview` | object |  | Always the panel's object. |
| `overview.for` | `self` | `self` | Only self is allowed. |

```yaml
overview: {}
```

```text
overview: of Widget shop/web
  button "Shop shop": open
```

## yaml

The host's YAML view; editing goes through the host's editor and save flow, needs update on the kind, and is off in read-only mode. Another object needs get on its kind. Object form. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `yaml` | object |  | The object. |
| `yaml.for` | CEL → ref | `self` | The object. |
| `yaml.editable` | boolean | `false` | Allow editing. |

```yaml
yaml:
  editable: true
```

```text
yaml: of Widget shop/web
```

## form

Inputs and a submit action (section 4.8). The renderer checks declarative constraints; the host re-evaluates when, options, disabledWhen and validate on change and validates again on submit. A live form has no submit; its values are bound as input.<id> for the panel's other blocks. Object form. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `form` | object |  | The form. |
| `form.id` | [Id](shapes.md#id) |  | Required. The form's id. |
| `form.inputs` | list of [input](inputs.md) |  | Required. At most 40. |
| `form.submit` | [action](actions.md) |  | patch, apply, command or saveSettings. Required unless live. |
| `form.submitLabel` | text | `Apply` | The submit button's text, when submit has no label of its own. |
| `form.validate` | list of [rule](shapes.md#validaterule) |  | Rules over several inputs, checked by the host once each input is valid. |
| `form.live` | boolean | `false` | No submit; values are bound as input.<id> for the panel. |
| `form.layout` | `stack` \| `grid` | `stack` | Input layout. |

```yaml
form:
  id: filter
  live: true
  inputs:
    - id: warningsOnly
      label: Warnings only
      type: toggle
```

```text
form "filter"
  input "Warnings only": toggle
```

## actions

A row of buttons: the first three as buttons (a primary one first), the rest in a More menu. Hidden actions are absent; disabled ones stay visible with their reason. Sibling form. Web: Button and DropdownMenu. go-gui: Button and Menu. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `actions` | list of [action](actions.md) |  | At most 12. |
| `align` | `start` \| `end` | `start` | Where the row sits. |

```yaml
actions:
  - label: Open source
    open: refOf(spec.sourceRef, metadata.namespace, 'source.toolkit.fluxcd.io')
```

```text
button "Open source": open
```
