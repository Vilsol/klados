<!-- Written by `mise run docs:plugin-ui`; edit the schema instead. -->

# Actions

[Contents](README.md). Sections named here are those of [PLUGIN_UI.md](../PLUGIN_UI.md).

What a button, a menu entry or a click does. Its type is the key that it has. One that stands in several places is a [fragment](shapes.md#fragment), and goes where an action goes: `rowActions: [{include: sync, params: {app: row}}]` ([ActionInclude](shapes.md#actioninclude)), since 1.1.

[open](#open) · [navigate](#navigate) · [copy](#copy) · [external](#external) · [download](#download) · [refresh](#refresh) · [dialog](#dialog) · [openPanel](#openpanel) · [command](#command) · [patch](#patch) · [apply](#apply) · [delete](#delete) · [saveSettings](#savesettings)

## Fields of all

Fields on every action (section 4.10.1).

| Field | Type | Default | |
|---|---|---|---|
| `id` | [Id](shapes.md#id) |  | Default: the label, slugged. |
| `label` | text |  | The button or menu text. |
| `icon` | icon name |  | Its icon. |
| `intent` | `default` \| `primary` \| `danger` or CEL → string |  | Default: danger for delete, else default. |
| `when` | CEL → bool | `"true"` | Hides the action. The host checks it again on every invocation. |
| `disabledWhen` | CEL → bool |  | Disables the action; checked after read-only mode. |
| `disabledReason` | text |  | Shown as the disabled control's tooltip and description. |
| `confirm` | [confirmation](shapes.md#confirm) |  | A confirmation the host draws, naming the plugin. |
| `target` | CEL → ref |  | Default: the panel's object; row in row actions. |
| `mutates` | boolean |  | Whether it changes the cluster: required on command, true for patch, apply and delete, false for the rest. |
| `onSuccess` | [on success](shapes.md#onsuccess) |  | Default: a toast "<label>: done". |

## open

Opens an object in the drawer or on its page. Needs nothing. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `open` | CEL → ref |  | The object. |
| `in` | `drawer` \| `page` | `drawer` | Where. |
| `mutates` | `false` |  | Never mutates. |

```yaml
label: Open source
open: refOf(spec.sourceRef, metadata.namespace, 'source.toolkit.fluxcd.io')
```

```text
button "Open source": open
```

It does this:

```yaml
in: drawer
ref:
  group: source.toolkit.fluxcd.io
  kind: GitRepository
  name: flux-system
  namespace: shop
  text: GitRepository/flux-system
```

## navigate

Moves within the app; a page must be this plugin's. Needs nothing. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `navigate` | [place](shapes.md#navigatespec) |  | Where. |
| `mutates` | `false` |  | Never mutates. |

```yaml
label: Events
navigate:
  to: tab
  tab: events
```

```text
button "Events": navigate
```

It does this:

```yaml
navigate:
  tab: events
  to: tab
```

## copy

Copies text to the clipboard; toast "Copied". Needs nothing. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `copy` | CEL → string |  | The text. |
| `mutates` | `false` |  | Never mutates. |

```yaml
label: Copy node name
copy: metadata.name
```

```text
button "Copy node name": copy
```

It does this:

```yaml
text: web
```

## external

Opens an http(s) URL in the system browser (desktop) or a new tab (serve), on a click only. Needs nothing. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `external` | CEL → string |  | The URL. |
| `mutates` | `false` |  | Never mutates. |

```yaml
label: Open
external: "'https://' + spec.rules[0].host"
```

```text
button "Open": external
```

It does this:

```yaml
url: https://web.example.com
```

## download

Saves a file: the native save dialog on the desktop, a blob download in serve. There is no download from a URL. Needs nothing. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `download` | any |  | The file. |
| `download.content` | CEL → string |  | The file's text. |
| `download.data` | [Ident](shapes.md#ident) |  | A data source whose result is the file. |
| `download.filename` | text |  | Required. The suggested name. |
| `download.mime` | string | `application/octet-stream` | Its media type. |
| `mutates` | `false` |  | Never mutates. |

```yaml
label: Download values
download:
  content: toYaml(spec.values)
  filename: ${metadata.name}-values.yaml
  mime: application/yaml
```

```text
button "Download values": download
```

It does this:

```yaml
download:
  content: |
    replicas: 3
  data: ""
  filename: web-values.yaml
  mime: application/yaml
```

## refresh

Runs data sources again. Needs nothing. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `refresh` | `true` or names of data sources |  | Which sources. |
| `mutates` | `false` |  | Never mutates. |

```yaml
label: Refresh
refresh:
  - health
```

```text
button "Refresh": refresh
```

It does this:

```yaml
refresh:
- health
```

## dialog

Opens a dialog of this template, with params. Needs nothing. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `dialog` | [Id](shapes.md#id) |  | A key of dialogs. |
| `params` | map of name → CEL |  | Read in the dialog as params.<name>. |
| `mutates` | `false` |  | Opening never mutates; the dialog's submit may. |

```yaml
label: Scale
dialog: scale
params:
  replicas: spec.replicas
```

```text
button "Scale": dialog
```

It does this:

```yaml
dialog: scale
params:
  replicas: 3
```

## openPanel

Opens the host's own panel for the target: logs (needs permissions.logs), terminal (permissions.exec), portForward (desktop only), yaml or edit. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `openPanel` | `logs` \| `terminal` \| `portForward` \| `yaml` \| `edit` |  | The panel. |
| `container` | CEL → string |  | The container, for logs and terminal. |
| `port` | CEL → int |  | The port, for portForward. |
| `mutates` | `false` |  | Opening never mutates. |

```yaml
label: Logs
openPanel: logs
container: "'manager'"
```

```text
button "Logs": openPanel
```

It does this:

```yaml
container: manager
panel: logs
target:
  gvr: example.com.v1.widgets
  kind: Widget
  name: web
  namespace: shop
```

## command

Runs a Wasm command with a target and a result (section 6.2). mutates is required and enforced: a non-mutating command's writes are refused. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `command` | [Id](shapes.md#id) |  | The command id the module handles. |
| `args` | map of name → CEL |  | Its arguments. |
| `mutates` | boolean |  | Whether it writes to the cluster. |
| `undo` | object |  | A command that reverts it. |
| `undo.command` | [Id](shapes.md#id) |  | Required. The command. |
| `undo.args` | map of name → CEL |  | Its arguments. |

```yaml
label: Renew
command: renew
mutates: true
confirm: Renew certificate ${metadata.name}?
```

```text
button "Renew": command, asks Renew certificate web?
```

It does this:

```yaml
command: renew
```

## patch

The host patches the target. Needs the patch verb on its GVR; refused in read-only mode. With undo, the toast offers Undo for 10 s. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `patch` | object |  | The change. |
| `patch.body` | CEL |  | Required. A map (merge) or list (json). Constant map structure gives the permission summary its paths. |
| `patch.type` | `merge` \| `json` | `merge` | Merge patch or JSON patch. |
| `patch.subresource` | `` \| `status` \| `scale` | `""` | The subresource. |
| `patch.ifUnchanged` | boolean | `false` | Refuse when the object changed since the panel saw it (a test of metadata.resourceVersion). |
| `patch.undo` | object |  | The patch that reverts this one; offered for 10 s. |
| `patch.undo.body` | CEL |  | Required. The reverting body. |
| `kinds` | list of [Gvr](shapes.md#gvr) |  | The kinds that target may be of, each with the verb, where its kind is not a constant: a reference from the object, a row of a list with several kinds. The button is off for a target of another kind. Since 1.1. |
| `mutates` | `true` |  | Always mutates. |

```yaml
label: Suspend
patch:
  body: "{'spec': {'suspend': true}}"
  undo:
    body: "{'spec': {'suspend': false}}"
confirm:
  title: Suspend ${metadata.name}?
  preview: true
```

```text
button "Suspend": patch, asks Suspend web?
```

It does this:

```yaml
patch:
  body:
    spec:
      suspend: true
  type: merge
  undo:
    spec:
      suspend: false
```

```yaml
label: Reconcile with source
target: refOf(spec.sourceRef, metadata.namespace)
kinds:
  - source.toolkit.fluxcd.io.v1.gitrepositories
  - source.toolkit.fluxcd.io.v1.ocirepositories
patch:
  body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now)}}}"
onSuccess:
  run:
    label: Reconcile
    patch:
      body: "{'metadata': {'annotations': {'reconcile.fluxcd.io/requestedAt': string(host.now)}}}"
```

```text
button "Reconcile with source": patch, then patch Reconcile
```

It does this:

```yaml
patch:
  body:
    metadata:
      annotations:
        reconcile.fluxcd.io/requestedAt: "2026-12-20T12:00:00Z"
  type: merge
```

## apply

The host creates or server-side applies an object. Needs create (and patch for serverSide) on its GVR. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `apply` | object |  | The object. |
| `apply.object` | CEL → map |  | Required. The object. |
| `apply.mode` | `create` \| `serverSide` | `create` | create needs create; serverSide needs create and patch. |
| `mutates` | `true` |  | Always mutates. |

```yaml
label: Create backup
apply:
  object: "{'apiVersion': 'velero.io/v1', 'kind': 'Backup', 'metadata': {'name': input.name, 'namespace': 'velero'}}"
```

```text
form "example"
  input "Name": text, nightly
  button "Create backup": apply
```

It does this:

```yaml
apply:
  mode: create
  object:
    apiVersion: velero.io/v1
    kind: Backup
    metadata:
      name: nightly
      namespace: velero
hasInput: true
input:
  name: nightly
```

## delete

The host deletes the target; always confirms. Needs delete on the GVR. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `delete` | object |  | How. |
| `delete.propagation` | `background` \| `foreground` \| `orphan` | `background` | Propagation policy. |
| `kinds` | list of [Gvr](shapes.md#gvr) |  | The kinds that target may be of, each with the verb, where its kind is not a constant: a reference from the object, a row of a list with several kinds. The button is off for a target of another kind. Since 1.1. |
| `mutates` | `true` |  | Always mutates. |

```yaml
label: Delete
delete: {}
```

```text
button "Delete": delete, asks Delete web?
```

It does this:

```yaml
delete:
  propagation: background
```

## saveSettings

Saves the form's values as the plugin's settings, validated against extensions.settings.schema. Only as the submit of the settings slot's form. Changes no cluster. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `saveSettings` | `true` |  | Always true. |
| `mutates` | `false` |  | Writes the plugin's settings, not the cluster. |

```yaml
label: Save
saveSettings: true
```

```text
form "example"
  input "A": text
  button "Save": saveSettings
```

It does this:

```yaml
hasInput: true
input:
  a: ""
```
