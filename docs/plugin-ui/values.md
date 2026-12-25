<!-- Written by `mise run docs:plugin-ui`; edit the schema instead. -->

# Values

[Contents](README.md). Sections named here are those of [PLUGIN_UI.md](../PLUGIN_UI.md).

A value stands in a field, a tile, a cell, a badge. Its type is the key that it has. One that stands in several places is a [fragment](shapes.md#fragment), and goes where a value goes: `value: {include: health, params: {word: status.health.status}}` ([ValueInclude](shapes.md#valueinclude)), since 1.1.

[text](#text) · [badge](#badge) · [time](#time) · [duration](#duration) · [number](#number) · [quantity](#quantity) · [bool](#bool) · [progress](#progress) · [meter](#meter) · [ref](#ref) · [link](#link) · [chips](#chips) · [labels](#labels) · [icon](#icon) · [image](#image) · [secret](#secret) · [sparkline](#sparkline)

## Fields of all

Fields on every value (section 4.2).

| Field | Type | Default | |
|---|---|---|---|
| `when` | CEL → bool | `"true"` | Hide the value, and its row in fields. |
| `tone` | `neutral` \| `ok` \| `warn` \| `error` \| `info` or CEL → string |  | Semantic colour. Default: none (toneOf(value) on badge). |
| `tooltip` | CEL → string |  | Extra description, reachable by hover and keyboard focus. |
| `empty` | text | `—` | Shown when the value is null, "" or an empty list. |
| `copy` | boolean or CEL → string |  | A copy button; true copies the displayed text. Default: true inside fields, false elsewhere. |
| `onClick` | [action](actions.md) |  | Makes the value a link. Only open, navigate, external, copy, dialog or openPanel (checked by the loader). |

## text

Plain text. Numbers are formatted by locale, lists joined with ", ", maps as compact JSON. Web: span. go-gui: Text. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `text` | CEL |  | The value: CEL<any>. |
| `mono` | boolean | `false` | Monospace, for machine identifiers: images, IPs, hashes. |
| `maxLines` | integer | `1` | Truncate after this many lines with an ellipsis and the full text in the tooltip; 0 wraps. |

```yaml
text: spec.containers[0].image
mono: true
```

```text
field "Value": registry.example.com/web:1.2
```

## badge

A short status word. Its tone defaults to toneOf(badge). Web: Badge. go-gui: Badge. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `badge` | CEL → string |  | The word. |
| `variant` | `pill` \| `dot` | `pill` | dot draws the list's health dot followed by the text. |

```yaml
badge: status.phase
```

```text
field "Value": Running (ok)
```

```yaml
badge: readiness(self).state
tone: readiness(self).tone
```

```text
field "Value": Failed (error)
```

## time

A point in time, past or future. Relative: "3d" in tables, "3d ago" elsewhere, "in 3d" ahead; the tooltip holds the absolute time. The renderer redraws it from its own clock. Web: formatAge. go-gui: Text. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `time` | CEL → timestamp |  | The time: a timestamp or an RFC 3339 string. |
| `format` | `relative` \| `absolute` \| `date` \| `both` or CEL → string | `relative` | relative, absolute, date or both. |

```yaml
time: status.notAfter
```

```text
field "Value": 2027-03-01T00:00:00Z
```

## duration

A span of time: a fixed duration, or a live one counted by the renderer from since or until. Exactly one of duration, since, until. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `duration` | CEL → duration |  | A duration, int seconds or a Go duration string. |
| `since` | CEL → timestamp |  | Count up from this time, live. |
| `until` | CEL → timestamp |  | Count down to this time, live. |
| `precision` | integer | `2` | Units shown: 2 gives 2h30m. |

```yaml
duration: spec.interval
```

```text
field "Value": 10m
```

```yaml
since: status.?startTimestamp.orValue(null)
```

```text
field "Value": —
```

## number

A number, formatted on the host. Aligns to the end in tables. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `number` | CEL → number |  | The number. |
| `format` | `integer` \| `decimal` \| `percent` \| `compact` or CEL → string |  | integer, decimal, percent or compact. Default: integer for ints, decimal for doubles. |
| `precision` | integer |  | Decimals. Default: 0 for integer, else 2. |
| `unit` | text |  | Appended with a thin space. |

```yaml
number: views.all.count
```

```text
field "Value": 1
```

```yaml
number: ratio(status.used.cpu, status.hard.cpu)
format: percent
```

```text
field "Value": 25%
```

## quantity

A Kubernetes quantity: CPU below a core reads 250m, above 1.5 cores; bytes read 1.5 GiB. The tooltip shows the raw quantity. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `quantity` | CEL → quantity |  | The quantity. |
| `unit` | `cpu` \| `bytes` \| `count` \| `auto` or CEL → string | `auto` | cpu, bytes, count or auto, or an expression that gives one of them. |
| `base` | `binary` \| `decimal` or CEL → string | `binary` | For bytes: KiB (binary) or kB (decimal), or an expression that gives one of them. |
| `of` | CEL → quantity |  | A total; draws "1.5 / 4 GiB". |

```yaml
quantity: status.allocatable.memory
```

```text
field "Value": 16 GiB
```

## bool

A check or cross icon plus a word. null draws empty. go-gui: Text with an icon. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `bool` | CEL → bool |  | The flag. |
| `labels` | list of text | `[Yes, No]` | The words for true and false. |

```yaml
bool: spec.?prune.orValue(false)
```

```text
field "Value": Yes
```

## progress

Completion of a task, or the part of a time range that has passed (computed by the renderer from its clock, no tick needed). Exactly one of progress, value with max, timeRange. Web: Progress. go-gui: ProgressBar. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `progress` | CEL → number |  | The fraction, 0 to 1. |
| `value` | CEL → number |  | The amount done. |
| `max` | CEL → number |  | The total. |
| `timeRange` | object |  | The range whose elapsed part is shown. |
| `timeRange.start` | CEL → timestamp |  | Required. The start. |
| `timeRange.end` | CEL → timestamp |  | Required. The end. |
| `label` | text |  | Drawn next to the bar; also its aria-valuetext. |
| `indeterminate` | CEL → bool | `"false"` | Work with no known fraction. |

```yaml
timeRange:
  start: status.notBefore
  end: status.notAfter
tone: "timestamp(status.renewalTime) < host.now ? 'warn' : 'ok'"
```

```text
field "Value": 2026-12-01T00:00:00Z to 2027-03-01T00:00:00Z (ok)
```

## meter

A level against a capacity, with thresholds and markers: quota used against hard, HPA replicas. Web: Meter. go-gui: ProgressBar with marker ticks. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `meter` | object |  | The level and its bounds. |
| `meter.value` | CEL |  | Required. The level. |
| `meter.max` | CEL |  | Required. The capacity. |
| `meter.min` | CEL |  | The floor; default 0. |
| `thresholds` | list of object | `[{at: 0.7, tone: warn}, {at: 0.9, tone: error}]` | The tone from each fraction on. |
| `thresholds[].at` | number |  | Required. A fraction. |
| `thresholds[].tone` | `neutral` \| `ok` \| `warn` \| `error` \| `info` or CEL → string |  | Required. The tone. |
| `markers` | list of object |  | Marks such as requests or desired replicas. |
| `markers[].at` | CEL |  | Required. Where, in the meter's units. |
| `markers[].label` | text |  | Required. What it marks. |
| `label` | text |  | Default: "<value> / <max>" formatted by unit. |
| `unit` | `cpu` \| `bytes` \| `count` \| `auto` or CEL → string | `auto` | As quantity.unit. |

```yaml
meter:
  value: status.currentReplicas
  min: spec.minReplicas
  max: spec.maxReplicas
markers:
  - at: status.desiredReplicas
    label: desired
```

```text
field "Value": 25% 2 / 5
```

## ref

A link to a Kubernetes object; a click opens the drawer. A kind the cluster does not serve draws plain text. Needs no permission. Web: ResourceLink. go-gui: Button styled as a link. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `ref` | CEL → ref |  | The object. |
| `showKind` | boolean | `false` | Prefix with the kind. |
| `health` | boolean | `false` | The dot that the list of the kind has: how the object is. klados reads it with the rights of the user and tells the plugin nothing of it, so the manifest needs no permission. Of a kind without a status there is none. At most 100 objects of a panel. Not in a view table or a listColumn. Since 1.1. |

```yaml
ref: refOf(spec.sourceRef, metadata.namespace, 'source.toolkit.fluxcd.io')
showKind: true
health: true
```

```text
field "Value": GitRepository/flux-system
```

## link

An external http(s) URL, opened only on a click; any other scheme draws plain text. The tooltip is the full URL. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `link` | CEL → string |  | The URL. |
| `text` | text |  | Default: the URL's host and path. |

```yaml
link: "'https://' + spec.rules[0].host"
text: Open site
```

```text
field "Value": Open site <https://web.example.com>
```

## chips

A list of short items; after max, a "+N more" button. Web: Chip. go-gui: Row of Badge. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `chips` | CEL → list |  | The items. |
| `item` | object |  | How each item draws, with item bound. Default: {text: item}. |
| `item.text` | CEL |  | Required. The chip's text. |
| `item.tone` | `neutral` \| `ok` \| `warn` \| `error` \| `info` or CEL → string |  | Its tone. |
| `item.tooltip` | CEL → string |  | Its tooltip; the accessible name of a square chip. |
| `item.ref` | CEL → ref |  | An object the chip links to. |
| `item.health` | boolean | `false` | With ref: the dot of the object, as of a ref value. Since 1.1. |
| `item.onClick` | [action](actions.md) |  | What a click on a chip without a ref does; takes what a value's onClick takes. |
| `max` | integer | `20` | Items before "+N more". |
| `variant` | `chip` \| `square` | `chip` | square draws small coloured squares and requires item.tooltip. |

```yaml
chips: spec.taints
item:
  text: item.key + ':' + item.effect
  tone: "item.effect == 'NoExecute' ? 'error' : 'warn'"
```

```text
field "Value": [dedicated:NoExecute] [spot:NoSchedule]
```

## labels

A label or annotation map, as key=value chips with copy. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `labels` | CEL → map |  | The map. |
| `max` | integer | `20` | Entries before "+N more". |
| `filterLink` | boolean | `true` | A click opens the list of this kind filtered by key=value. |

```yaml
labels: metadata.?labels.orValue({})
```

```text
field "Value": app=web tier=frontend
```

## icon

An icon from the host's set, with an accessible name. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `icon` | icon name |  | The icon. |
| `label` | text |  | The accessible name. |

```yaml
icon: lock
label: Read-only
```

```text
field "Value": Read-only
```

## image

A PNG, WebP or SVG from the plugin's assets/ (no remote URLs). Web: img. go-gui: Image, Svg. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `image` | string |  | The path under assets/. |
| `alt` | text |  | The text alternative. |
| `size` | `s` \| `m` \| `l` | `m` | s, m or l. |

```yaml
image: assets/logo.svg
alt: Flux
```

```text
field "Value": image Flux
```

## secret

A Secret value, masked until the user reveals it. The value is never bound to an expression nor in the model before the reveal. Needs get on core.v1.secrets. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `secret` | object |  | Which value. |
| `secret.key` | CEL → string |  | Required. The data key. |
| `secret.name` | CEL → string |  | The Secret. |
| `secret.namespace` | CEL → string |  | Its namespace. |
| `decode` | `text` \| `hex` \| `auto` | `auto` | auto: text if valid UTF-8, else a hex preview. |

```yaml
secret:
  key: "'tls.crt'"
  name: spec.secretName
```

```text
field "Value": •••
```

## sparkline

A small trend line. In view-table columns only usage is allowed. Web: Sparkline (uPlot). go-gui: DrawCanvas. Since ui/1.0.

| Field | Type | Default | |
|---|---|---|---|
| `sparkline` | any |  | The series. |
| `sparkline.metric` | [Ident](shapes.md#ident) |  | A metric data source of the template. |
| `sparkline.usage` | `cpu` \| `memory` |  | The object's metrics-server usage. |
| `sparkline.series` | CEL → list |  | A list of numbers. |
| `unit` | `cpu` \| `bytes` \| `count` \| `auto` | `auto` | As quantity.unit. |

```yaml
sparkline:
  usage: cpu
```

```text
field "Value": (loading)
```
