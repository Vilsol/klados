<!-- Written by `mise run docs:plugin-ui`; edit the schema instead. -->

# Templates and slots

[Contents](README.md). Sections named here are those of [PLUGIN_UI.md](../PLUGIN_UI.md).

A klados plugin UI template (docs/PLUGIN_UI.md, sections 3 and 4): one contribution to one slot, as data. The host evaluates every expression; renderers draw the result. Conventions: a string marked x-cel holds one CEL expression whose result has the named type; a string marked x-text is prose with ${expr} interpolation ($${ writes a literal ${). x-words lists the bare words a field also takes as constants (section 4.1). Unknown fields are errors, except x-* (section 9.2). Fields inherit x-since from their element unless they carry their own.

| Field | Type | Default | |
|---|---|---|---|
| `schema` | [SchemaVersion](shapes.md#schemaversion) |  | Required. The vocabulary version the file needs: ui/1 or ui/1.N (section 9). The schema accepts any minor of major 1; the loader refuses a file that uses an element this host does not know, naming the version it needs. |
| `slot` | `sidebarEntry` \| `page` \| `overviewCard` \| `detailTab` \| `detailBanner` \| `overviewField` \| `listColumn` \| `listBanner` \| `contextMenu` \| `objectAction` \| `command` \| `statusBar` \| `headerWidget` \| `settings` \| `createForm` |  | Required. Where the contribution goes (section 4.11). The slot decides which content key the template takes: blocks, value, action or entry. |
| `id` | [TemplateId](shapes.md#templateid) |  | Required. Unique per plugin and slot. |
| `label` | text |  | Tab title, column header, menu label or page title. Default: per slot. |
| `icon` | icon name |  | Shown where the slot shows icons. |
| `gvr` | [GvrOrAny](shapes.md#gvrorany) |  | The kind the contribution attaches to; required for per-object slots, listBanner and createForm. `*` means every kind and is allowed only with self-scoped content (decision 5): the object, and no data or views of others. |
| `kinds` | list of [Gvr](shapes.md#gvr) |  | Instead of gvr, in detailTab, overviewField, listColumn, listBanner, contextMenu and objectAction: the same for each of these kinds, as if the file stood there once for each. Since 1.1. |
| `when` | CEL → bool | `"true"` | Whether the contribution appears at all, for this object or page. |
| `order` | integer | `100` | Position among contributions to the slot; built-ins use multiples of 100. |
| `let` | map of name → CEL |  | Named values, evaluated once per update, readable everywhere below as let.<name>. |
| `data` | map of name → [data source](shapes.md#data-sources) |  | Inputs that are not the object itself, readable as data.<name> (section 3.4). At most 16. |
| `views` | map of name → [view](shapes.md#view) |  | Live lists of other objects, readable as views.<name> ({count, facets, sums, missing, state}) and usable as table and list sources (section 4.6.1). |
| `tick` | [Duration](shapes.md#duration) |  | Re-evaluate this often while visible, for templates that read host.now. At least 5s (checked by the loader). |
| `dialogs` | map of name → [dialog](shapes.md#dialog) |  | Dialogs and flows that actions of this template open (section 4.9). |
| `blocks` | [blocks](blocks.md) |  | The content of page, overviewCard, detailTab, listBanner, settings and createForm. |
| `value` | [value](values.md) |  | The content of overviewField, listColumn, statusBar and headerWidget. |
| `action` | [action](actions.md) |  | The content of contextMenu, objectAction and command. |
| `actions` | list of [action](actions.md) |  | contextMenu: a submenu of actions instead of one action. |
| `entry` | [entry](shapes.md#sidebarentry) |  | The content of sidebarEntry. |
| `steps` | list of [step](shapes.md#dialogstep) |  | createForm: a multi-step flow instead of blocks with a form; needs submit. |
| `submit` | [action](actions.md) |  | createForm with steps: the action that runs at the end, an apply. |
| `submitLabel` | text | `Apply` | createForm with steps: the label of the final button, when it is to be another than that of submit. |
| `sortBy` | CEL |  | listColumn: the sort key. Default: the value. |
| `width` | `xs` \| `s` \| `m` \| `l` \| `xl` \| `auto` | `auto` | listColumn: the default width. |
| `align` | `start` \| `end` \| `center` |  | listColumn: alignment. Default: end for number, quantity, duration and time; else start. |
| `hidden` | boolean | `false` | listColumn: hidden until the user shows it. |
| `group` | string |  | contextMenu: the menu group the entry is listed under. |
| `keywords` | list of string |  | command: extra words the palette matches. |
| `target` | `picker` |  | command: ask the user to pick an object of gvr first; the action targets it. |
| `onClick` | [action](actions.md) |  | statusBar, headerWidget: a non-mutating or dialog action run on click. |

## Slots

### sidebarEntry

Sidebar tree. Needs `entry`. Of the values only `number`, `badge`.

```yaml
schema: ui/1.0
slot: sidebarEntry
id: nodes
views:
  nodes: {gvr: core.v1.nodes, facets: {ready: "isTrue(self, 'Ready')"}}
let:
  ready: "views.nodes.facets.ready[?'true'].orValue(0)"
entry:
  category: Fleet
  label: Node overview
  icon: server
  to: {page: nodes}
  badge:
    badge: "string(let.ready) + '/' + string(views.nodes.count)"
    tone: "let.ready == views.nodes.count ? 'neutral' : 'error'"
```

### page

Route `/c/:ctx/p/<plugin>/<id>`. Needs `blocks`. At most 8 in a plugin.

```yaml
# A page of its own, at /c/<cluster>/p/node-annotator/nodes. "?checked=never"
# in its address shows only the nodes that nobody marked as checked.
schema: ui/1.0
slot: page
id: nodes
label: Node overview
icon: server
views:
  # One list, counted by the values of three cells, with two cells added up.
  nodes:
    gvr: core.v1.nodes
    facets:
      ready: "isTrue(self, 'Ready')"
      cordoned: "spec.?unschedulable.orValue(false)"
      checked: "'klados.io/checked-at' in metadata.?annotations.orValue({})"
    sums:
      cpu: "status.?capacity.cpu.orValue('')"
      memory: "status.?capacity.memory.orValue('')"
  unchecked:
    gvr: core.v1.nodes
    filter: "!('klados.io/checked-at' in metadata.?annotations.orValue({}))"
let:
  ready: "views.nodes.facets.ready[?'true'].orValue(0)"
blocks:
  - stats:
      items:
        - label: Ready
          value: {number: let.ready}
          sub: "of ${views.nodes.count}"
          tone: "let.ready == views.nodes.count ? 'ok' : 'error'"
        - {label: Cordoned, value: {number: "views.nodes.facets.cordoned[?'true'].orValue(0)"}}
        - label: Never checked
          value: {number: "views.nodes.facets.checked[?'false'].orValue(0)"}
          onClick: {label: Show them, navigate: {to: page, page: nodes, params: {checked: "'never'"}}}
        - {label: CPU, value: {quantity: views.nodes.sums.cpu, unit: cpu}}
        - {label: Memory, value: {quantity: views.nodes.sums.memory, unit: bytes}}
  - actions:
      # An operation: its Wasm module marks a few nodes with each step.
      - id: check-nodes
        label: Check all nodes
        icon: check
        command: check-nodes
        mutates: true
        args: {at: string(host.now)}
        disabledWhen: "views.nodes.facets.checked[?'false'].orValue(0) == 0"
        disabledReason: Every node is marked already
        confirm: {title: "Mark all nodes as checked?", body: "Each that nobody marked gets the annotation klados.io/checked-at.", confirmLabel: Check all nodes}
  - when: "params.?checked.orValue('') == 'never'"
    table:
      title: "Never checked (${total})"
      view: unchecked
      columns:
        - {label: Name, value: {text: metadata.name}}
        - {label: Age, value: {time: metadata.creationTimestamp}}
      empty: Every node was checked
      rowActions:
        - label: Mark checked
          icon: check
          patch: {body: "{'metadata': {'annotations': {'klados.io/checked-at': string(host.now)}}}"}
          onSuccess: {toast: "Marked ${row.metadata.name} as checked"}
        - {label: Edit YAML, openPanel: yaml}
  - when: "params.?checked.orValue('') != 'never'"
    tabs:
      - id: nodes
        label: Nodes
        blocks:
          - table:
              view: nodes
              columns:
                - {label: Name, value: {text: metadata.name}}
                - {label: Readiness, value: {badge: plugins.nodeAnnotator.readinessSummary, tone: "plugins.nodeAnnotator.readinessSummary == 'Ready' ? 'ok' : 'error'"}}
                - {label: Taints, value: {number: plugins.nodeAnnotator.taintCount}}
                - {label: Checked, value: {time: "metadata.?annotations['klados.io/checked-at'].orValue('')", empty: never}}
      - id: capacity
        label: Capacity
        blocks:
          - table:
              view: nodes
              columns:
                - {label: Name, value: {text: metadata.name}}
                - {label: CPU, value: {quantity: "status.?capacity.cpu.orValue('')"}}
                - {label: Memory, value: {quantity: "status.?capacity.memory.orValue('')"}}
```

### overviewCard

Cluster overview page. Needs `blocks`. Of the blocks only `text`, `callout`, `fields`, `stats`, `chart`, `list`, `table`, `actions`. At most 4 in a plugin.

```yaml
schema: ui/1.0
slot: overviewCard
id: nodes
label: Checked nodes
icon: list-checks
views:
  nodes: {gvr: core.v1.nodes, facets: {checked: "'klados.io/checked-at' in metadata.?annotations.orValue({})"}}
blocks:
  - fields:
      layout: inline
      items:
        - {label: Checked, value: {number: "views.nodes.facets.checked[?'true'].orValue(0)"}}
        - {label: Never, value: {number: "views.nodes.facets.checked[?'false'].orValue(0)"}}
  - actions:
      - {label: Show those never checked, navigate: {to: page, page: nodes, params: {checked: "'never'"}}}
```

### detailTab

Detail page and drawer tab bar. Needs `gvr` or `kinds`, `blocks`.

```yaml
# Takes the place of the manifest's detailTabs entry of the same id.
schema: ui/1.0
slot: detailTab
id: node-annotator-info
label: Annotations
icon: tag
gvr: core.v1.nodes
order: 250
blocks:
  - section:
      title: This Node
      blocks:
        - fields:
            layout: inline
            items:
              - label: Readiness
                value:
                  badge: plugins.nodeAnnotator.readinessSummary
                  tone: "plugins.nodeAnnotator.readinessSummary == 'Ready' ? 'ok' : 'error'"
              - label: Taint Count
                value: {number: plugins.nodeAnnotator.taintCount}
              - label: Checked
                value:
                  time: "metadata.?annotations['klados.io/checked-at'].orValue('')"
                  empty: never
  - section:
      title: Usage
      blocks:
        - chart:
            kind: area
            series:
              - {label: CPU, usage: cpu}
              # Needs permissions.metrics. The name cannot change the query, whatever is in it.
              - {label: Requested, query: 'sum(kube_pod_container_resource_requests{resource="cpu",node="${metadata.name}"})', unit: cpu}
            markers:
              - {value: "quantity(status.allocatable.cpu)", label: allocatable, tone: warn}
        - chart:
            height: s
            series:
              - {label: Memory, usage: memory}
  - tabs:
      - id: taints
        label: Taints
        badge: {number: "size(spec.?taints.orValue([]))"}
        blocks:
          - table:
              rows: "spec.?taints.orValue([])"
              columns:
                - {label: Key, value: {text: row.key, mono: true}}
                - {label: Value, value: {text: "row.?value.orValue('')", mono: true}}
                - label: Effect
                  value: {badge: row.effect, tone: "row.effect == 'NoExecute' ? 'error' : 'warn'"}
              empty: This node has no taints
      - id: images
        label: Images
        badge: {number: "size(status.?images.orValue([]))"}
        blocks:
          - table:
              title: "Images (${total})"
              rows: "status.?images.orValue([])"
              paged: true
              rowKey: "row.names[0]"
              columns:
                - {label: Name, value: {text: "row.names[?size(row.names) - 1].orValue('')", mono: true}}
                - {label: Size, value: {quantity: row.sizeBytes, unit: bytes}}
              defaultSort: {column: size, desc: true}
              empty: The node tells of no images
      - id: nodes
        label: All Nodes
        blocks:
          - table:
              title: "All Nodes (${total})"
              view: {gvr: core.v1.nodes}
              columns:
                - {label: Name, value: {text: metadata.name}}
                - label: Readiness
                  value:
                    badge: plugins.nodeAnnotator.readinessSummary
                    tone: >-
                      plugins.nodeAnnotator.readinessSummary == 'Ready' ? 'ok'
                      : plugins.nodeAnnotator.readinessSummary == 'Unknown' ? 'neutral' : 'error'
                - {label: Taints, value: {number: plugins.nodeAnnotator.taintCount}}
              empty: No nodes found
```

### detailBanner

klados' own: `check` refuses it in a plugin. What there is to say of an object goes into a `detailTab`, an `overviewField` or, for the whole kind, a `listBanner`.

### overviewField

Overview panel of the kind. Needs `gvr` or `kinds`, `value`.

```yaml
schema: ui/1.0
slot: overviewField
id: node-taint-overview
label: Taint Count
gvr: core.v1.nodes
order: 500
value:
  badge: "plural(size(spec.?taints.orValue([])), 'taint')"
  tone: "size(spec.?taints.orValue([])) > 0 ? 'error' : 'neutral'"
```

### listColumn

Lists of the kind. Needs `gvr` or `kinds`, `value`. Also takes `sortBy`, `width`, `align`, `hidden`. Of the values only `text`, `badge`, `time`, `duration`, `number`, `quantity`, `bool`, `progress`, `meter`, `ref`, `chips`, `labels`, `icon`, `sparkline`.

```yaml
# Takes the place of the manifest's listColumns entry of the same id.
schema: ui/1.0
slot: listColumn
id: taints
label: Taints
gvr: core.v1.nodes
width: s
value:
  badge: "plural(plugins.nodeAnnotator.taintCount, 'taint')"
  tone: "plugins.nodeAnnotator.taintCount > 0 ? 'error' : 'neutral'"
  tooltip: plugins.nodeAnnotator.readinessSummary
  # A click is about the node of the row.
  onClick: {label: Show the taints, dialog: taints}
sortBy: plugins.nodeAnnotator.taintCount
dialogs:
  taints:
    title: "Taints of ${metadata.name}"
    blocks:
      - table:
          rows: spec.?taints.orValue([])
          empty: No taints
          columns:
            - {label: Key, value: {text: row.key, maxLines: 0}}
            - {label: Value, value: row.value}
            - {label: Effect, value: {badge: row.effect, tone: neutral}}
```

### listBanner

Above the list of the kind. Needs `gvr` or `kinds`, `blocks`. Of the blocks only `text`, `callout`, `actions`.

```yaml
# Above the list of nodes, as long as one is cordoned.
schema: ui/1.0
slot: listBanner
id: cordoned
gvr: core.v1.nodes
label: Cordoned nodes
views:
  cordoned: {gvr: core.v1.nodes, filter: "spec.?unschedulable.orValue(false)"}
blocks:
  - when: views.cordoned.count > 0
    callout:
      tone: warn
      title: "${plural(views.cordoned.count, 'node')} cordoned: no new pods are scheduled there"
```

### contextMenu

Row menu of the kind. Needs `gvr` or `kinds`, `action` or `actions`. Also takes `group`, `actions`.

```yaml
# Takes the place of the manifest's contextMenu entry of the same id.
schema: ui/1.0
slot: contextMenu
id: node-copy-name
gvr: core.v1.nodes
action:
  label: Copy Node Name
  icon: copy
  copy: metadata.name
```

### objectAction

Detail header and drawer toolbar. Needs `gvr` or `kinds`, `action`.

```yaml
# A button of the detail page: it sets an annotation, which the tab shows.
schema: ui/1.0
slot: objectAction
id: node-check
gvr: core.v1.nodes
action:
  label: Mark checked
  icon: check
  patch: {body: "{'metadata': {'annotations': {'klados.io/checked-at': string(host.now)}}}"}
  confirm: {title: "Mark ${metadata.name} as checked?", body: "Its annotation klados.io/checked-at gets the present time.", confirmLabel: Mark checked}
  onSuccess: {toast: "Marked ${metadata.name} as checked"}
```

### command

Command palette. Needs `action`. Also takes `keywords`, `target`.

```yaml
# The palette asks which node first.
schema: ui/1.0
slot: command
id: check-node
gvr: core.v1.nodes
target: picker
keywords: [annotate]
action:
  label: "Node Annotator: Mark a node as checked"
  icon: check
  patch: {body: "{'metadata': {'annotations': {'klados.io/checked-at': string(host.now)}}}"}
  onSuccess: {toast: "Marked ${metadata.name} as checked"}
```

### statusBar

Bottom status bar. Needs `value`. Also takes `onClick`. Of the values only `text`, `badge`, `number`, `icon`, `time`. At most 2 in a plugin.

```yaml
# Takes the place of the manifest's statusBar entry of the same id.
schema: ui/1.0
slot: statusBar
id: node-annotator-status
label: Node Annotator
value: {text: "'Node Annotator v' + host.plugin.version"}
```

### headerWidget

Header bar. Needs `value`. Also takes `onClick`. Of the values only `text`, `badge`, `number`, `icon`, `time`. At most 1 in a plugin.

```yaml
# Takes the place of the manifest's headerWidgets entry of the same id.
schema: ui/1.0
slot: headerWidget
id: node-annotator-header
label: Nodes ready
views:
  nodes: {gvr: core.v1.nodes, facets: {ready: "isTrue(self, 'Ready')"}}
let:
  ready: "views.nodes.facets.ready[?'true'].orValue(0)"
value:
  text: "string(let.ready) + ' of ' + string(views.nodes.count) + ' nodes ready'"
  tone: "let.ready == views.nodes.count ? 'neutral' : 'error'"
onClick:
  label: Open the node overview
  navigate: {to: page, page: nodes}
```

### settings

The plugin's settings page. Needs `blocks`. Of the blocks only `form`, `text`, `callout`. At most 1 in a plugin.

```yaml
# The plugin's settings page. Values, defaults and rules are those of
# extensions.settings.schema in the manifest; an input is a setting by its id.
schema: ui/1.0
slot: settings
id: settings
label: Settings
blocks:
  - form:
      id: settings
      inputs:
        - {id: refreshInterval, label: Refresh interval, type: number, help: "Seconds between two looks at a node"}
        - {id: showTaintCount, label: Show the taint count, type: toggle}
        - id: healthThreshold
          label: A node is healthy when it is
          type: select
          style: radio
          options:
            - {value: any, label: There}
            - {value: ready, label: Ready}
            - {value: ready-no-pressure, label: "Ready, and under no pressure"}
        - {id: highlightColor, label: Highlight color, type: text, placeholder: "#22c55e"}
      submit: {label: Save, saveSettings: true}
```

### createForm

The app's Create dialog for the kind, next to YAML ("Form / YAML"). Needs `gvr`. Also takes `steps`. Of the blocks only `form`, `text`, `callout`, `fields`, `code`.

```yaml
# A form in klados' create dialog, for ConfigMaps. The plugin proposes the object;
# the user sees its YAML, and klados creates it.
schema: ui/1.0
slot: createForm
id: maintenance-note
label: Maintenance note
gvr: core.v1.configmaps
blocks:
  - text: A note for whoever looks at the nodes while you work on them.
  - form:
      id: note
      inputs:
        - {id: name, label: Name, type: text, format: dns1123Subdomain, required: true, default: "'maintenance'"}
        - {id: namespace, label: Namespace, type: namespacePicker, required: true, placeholder: Where}
        - {id: note, label: Note, type: textarea, required: true, maxLength: 500}
        - {id: urgent, label: Urgent, type: toggle}
      submit:
        label: Create note
        apply:
          object: >-
            {'apiVersion': 'v1', 'kind': 'ConfigMap',
             'metadata': {'name': input.name, 'namespace': input.namespace, 'labels': {'node-annotator.klados.io/note': 'true'}},
             'data': {'note': input.note, 'urgent': string(input.urgent)}}
```
