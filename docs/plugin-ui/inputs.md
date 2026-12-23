<!-- Written by `mise run docs:plugin-ui`; edit the schema instead. -->

# Inputs

[Contents](README.md). Sections named here are those of [PLUGIN_UI.md](../PLUGIN_UI.md).

An input of a form or a dialog. `type` says which; expressions read it as `input.<id>`.

[text](#text) · [textarea](#textarea) · [number](#number) · [quantity](#quantity) · [duration](#duration) · [datetime](#datetime) · [select](#select) · [multiSelect](#multiselect) · [toggle](#toggle) · [resourcePicker](#resourcepicker) · [namespacePicker](#namespacepicker) · [keyValue](#keyvalue) · [stringList](#stringlist) · [code](#code) · [file](#file)

## Fields of all

Fields on every input (section 4.8.1).

| Field | Type | Default | |
|---|---|---|---|
| `id` | [Ident](shapes.md#ident) |  | Bound as input.<id>. |
| `label` | text |  | The visible label tied to the control. |
| `help` | text |  | The input's description. |
| `placeholder` | text |  | Placeholder text. |
| `default` | CEL |  | Evaluated once when the form opens. Default: the type's zero. |
| `required` | boolean or CEL → bool | `false` | A value is needed. |
| `when` | CEL → bool | `"true"` | Hide the input; a hidden input is dropped from the submitted values. |
| `disabledWhen` | CEL → bool |  | Disable the input. |
| `disabledReason` | text |  | Why it is disabled. |
| `validate` | list of [rule](shapes.md#validaterule) |  | Rules reading input and self, checked by the host. |
| `sensitive` | boolean | `false` | Masked, and never logged or kept in session state. |

## text

One line of text; value: string. Web: Input. go-gui: Input. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `text` |  | text. |
| `minLength` | integer |  | Shortest. |
| `maxLength` | integer | `1024` | Longest. |
| `pattern` | string |  | An RE2 pattern. |
| `format` | `dns1123Label` \| `dns1123Subdomain` \| `labelKey` \| `labelValue` \| `email` \| `url` |  | A Kubernetes format name. |

```yaml
id: name
label: Name
type: text
format: dns1123Subdomain
required: true
```

```text
input "Name": text, required, This field is required.
```

## textarea

Several lines of text; value: string. Web: Textarea. go-gui: multiline Input. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `textarea` |  | textarea. |
| `maxLength` | integer | `65536` | Longest. |
| `rows` | integer | `4` | Visible rows. |

```yaml
id: reason
label: Reason
type: textarea
```

```text
input "Reason": textarea
```

## number

A number; value: int or double. Web: NumberInput. go-gui: InputNumeric. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `number` |  | number. |
| `min` | number |  | Lower bound. |
| `max` | number |  | Upper bound. |
| `step` | number | `1` | The step. |
| `integer` | boolean | `true` | Whole numbers only. |

```yaml
id: replicas
label: Replicas
type: number
min: 0
default: spec.replicas
```

```text
input "Replicas": number, 3
```

## quantity

A Kubernetes quantity such as "512Mi"; value: string. Web: number plus a unit select. go-gui: InputNumeric and Select. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `quantity` |  | quantity. |
| `unit` | `cpu` \| `bytes` \| `any` | `any` | Which units. |
| `min` | string |  | Lower bound, a quantity. |
| `max` | string |  | Upper bound, a quantity. |

```yaml
id: memory
label: Memory limit
type: quantity
unit: bytes
min: 64Mi
```

```text
input "Memory limit": quantity
```

## duration

A duration such as "10m"; value: string. Web: Input with a parser. go-gui: Input. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `duration` |  | duration. |
| `min` | [Duration](shapes.md#duration) |  | Lower bound. |
| `max` | [Duration](shapes.md#duration) |  | Upper bound. |

```yaml
id: ttl
label: Keep for
type: duration
default: "'720h'"
```

```text
input "Keep for": duration, 720h
```

## datetime

A date and time; value: an RFC 3339 string. Web: date and time inputs. go-gui: DatePicker. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `datetime` |  | datetime. |
| `min` | CEL → timestamp |  | Lower bound. |
| `max` | CEL → timestamp |  | Upper bound. |
| `dateOnly` | boolean | `false` | No time of day. |

```yaml
id: at
label: Run at
type: datetime
min: host.now
```

```text
input "Run at": datetime
```

## select

One choice; value: string. Options may read input for dependent selects. Web: Combobox, RadioGroup. go-gui: Select, Combobox, Radio. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `select` |  | select. |
| `options` | [options](shapes.md#options) |  | The choices. |
| `style` | `dropdown` \| `radio` \| `segmented` | `dropdown` | How it draws. |
| `allowCustom` | boolean | `false` | Allow a value not in options. |

```yaml
id: scope
label: What to back up
type: select
style: radio
options:
  - value: all
    label: Whole cluster
  - value: ns
    label: Some namespaces
```

```text
input "What to back up": select
```

## multiSelect

Several choices; value: list. Web: multi Combobox, checkboxes. go-gui: Listbox. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `multiSelect` |  | multiSelect. |
| `options` | [options](shapes.md#options) |  | The choices. |
| `style` | `dropdown` \| `checkboxes` | `dropdown` | How it draws. |
| `allowCustom` | boolean | `false` | Allow values not in options. |
| `minItems` | integer |  | Fewest. |
| `maxItems` | integer |  | Most. |

```yaml
id: effects
label: Effects
type: multiSelect
options:
  - NoSchedule
  - PreferNoSchedule
  - NoExecute
```

```text
input "Effects": multiSelect
```

## toggle

On or off; value: bool. Web: Switch, Checkbox. go-gui: Switch, Toggle. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `toggle` |  | toggle. |
| `style` | `switch` \| `checkbox` | `switch` | How it draws. |

```yaml
id: snapshots
label: Snapshot volumes
type: toggle
default: "true"
```

```text
input "Snapshot volumes": toggle, true
```

## resourcePicker

Picks objects of a declared kind from a host View with search; value: a ref or a list of refs. Needs list and watch. Web: ViewTable in a popover. go-gui: VirtualList in a popover. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `resourcePicker` |  | resourcePicker. |
| `gvr` | [Gvr](shapes.md#gvr) |  | The kind. |
| `namespaces` | CEL → list |  | Namespaces to list. |
| `labelSelector` | CEL → string |  | A label filter. |
| `multi` | boolean | `false` | Pick several. |

```yaml
id: issuer
label: Issuer
type: resourcePicker
gvr: cert-manager.io.v1.clusterissuers
```

```text
input "Issuer": resourcePicker
```

## namespacePicker

Picks namespaces; value: string or list. Web: the namespace Combobox. go-gui: Combobox. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `namespacePicker` |  | namespacePicker. |
| `multi` | boolean | `false` | Pick several. |

```yaml
id: namespaces
label: Namespaces
type: namespacePicker
multi: true
when: input.scope == 'ns'
```

```text
input "Namespaces": namespacePicker
```

## keyValue

A map of keys to values; value: map. Web: KeyValuePairEditor. go-gui: rows of Input. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `keyValue` |  | keyValue. |
| `keyFormat` | `labelKey` \| `any` | `any` | The keys' format. |
| `valueFormat` | `dns1123Label` \| `dns1123Subdomain` \| `labelKey` \| `labelValue` \| `email` \| `url` \| `any` | `any` | The values' format. |
| `maxEntries` | integer | `64` | Most entries. |

```yaml
id: labels
label: Labels
type: keyValue
keyFormat: labelKey
valueFormat: labelValue
```

```text
input "Labels": keyValue
```

## stringList

A list of strings; value: list. Web and go-gui: rows of Input. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `stringList` |  | stringList. |
| `itemFormat` | `dns1123Label` \| `dns1123Subdomain` \| `labelKey` \| `labelValue` \| `email` \| `url` \| `any` | `any` | Each item's format. |
| `maxItems` | integer | `64` | Most items. |

```yaml
id: hosts
label: Hosts
type: stringList
itemFormat: dns1123Subdomain
```

```text
input "Hosts": stringList
```

## code

An editor for YAML, JSON or text; value: string. A schema (a GVR's OpenAPI schema or an inline JSON Schema) drives completion and validation. Web: YAMLEditor. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `code` |  | code. |
| `language` | `yaml` \| `json` \| `text` | `yaml` | The syntax. |
| `schema` | [Gvr](shapes.md#gvr) or object |  | A GVR, or an inline JSON Schema. |
| `maxLength` | integer | `1048576` | Longest. |

```yaml
id: values
label: Values
type: code
schema:
  type: object
```

```text
input "Values": code
```

## file

A file's content; value: string. Web: a file input. go-gui: the native dialog. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `type` | `file` |  | file. |
| `accept` | list of string |  | Extensions, such as .pem. |
| `maxSize` | integer | `1048576` | The largest file in bytes. |
| `as` | `text` \| `base64` | `text` | How the content is passed. |

```yaml
id: cert
label: Certificate
type: file
accept:
  - .pem
  - .crt
```

```text
input "Certificate": file
```
