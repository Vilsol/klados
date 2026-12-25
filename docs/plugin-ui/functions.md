<!-- Written by `mise run docs:plugin-ui`; edit the schema instead. -->

# Functions

[Contents](README.md). Sections named here are those of [PLUGIN_UI.md](../PLUGIN_UI.md).

Expressions are [CEL](https://cel.dev). They have its standard library, optionals (`?.`, `orValue`), the extensions for strings, lists, math, sets, encoders, regular expressions and two-variable comprehensions, the Kubernetes functions for quantities, URLs, formats and semantic versions, and the helpers of klados below, since ui/1.0. None of them reads the clock: pass `host.now`.

## Time

| Function | Example | Gives | |
|---|---|---|---|
| `toTime(dyn) -> optional<timestamp>` | `toTime(status.?notAfter.orValue(''))` | `"2027-03-01T00:00:00Z"` | none for "", null or junk |
| `fraction(start, end, at timestamp) -> double` | `fraction(t(status.notBefore), t(status.notAfter), host.now)` | `0.21666666666666667` | 0 to 1, clamped; 0 when end ≤ start |
| `seconds(dyn) -> double` | `seconds(spec.interval)` | `600` | a duration, a number of seconds, or text like `90m`: what a duration sorts by |
| `formatDuration(duration, int precision = 2) -> string` | `formatDuration(duration('9000s'))` | `"2h30m"` |  |
| `t(dyn) -> timestamp` | `t(status.notAfter)` | `"2027-03-01T00:00:00Z"` | like `timestamp()`, but also accepts Kubernetes' `2026-01-02T03:04:05Z` with or without fractions. With a constant text that is no time, or a second argument, it is a message |

## Quantities

| Function | Example | Gives | |
|---|---|---|---|
| `cores(dyn) -> double` | `cores('250m')` | `0.25` |  |
| `byteCount(dyn) -> int` | `byteCount('1Gi')` | `1073741824` |  |
| `ratio(a, b) -> double` | `ratio(status.used.cpu, status.hard.cpu)` | `0.25` | quantities or numbers; 0 when b is 0 |
| `percent(a, b) -> int` | `percent(3, 4)` | `75` |  |
| `formatQuantity(dyn, string unit = 'auto') -> string` | `formatQuantity('1536Mi')` | `"1.5 GiB"` | the unit is `auto`, `bytes` (or `binary`), `decimal`, `cpu` (or `cores`) or `count` |

## Conditions

| Function | Example | Gives | |
|---|---|---|---|
| `condition(obj, string type) -> optional<map>` | `condition(self, 'Ready').?message.orValue('')` | `"The certificate is not there yet"` |  |
| `conditionStatus(obj, type) -> string` | `conditionStatus(self, 'Ready')` | `"False"` | `True`, `False`, `Unknown` or `""` when absent |
| `isTrue(obj, type) -> bool` | `isTrue(self, 'Issuing')` | `true` |  |
| `readiness(obj) -> map` | `readiness(self).state` | `"Failed"` | `{state, tone, reason, message}`. `state` is `Ready`, `Reconciling`, `Failed`, `Suspended` or `Unknown`, from `Ready`, `Reconciling`, `Stalled`, `spec.suspend` and the host's polarity maps. It covers Flux, Crossplane, cert-manager and most controllers that follow the conditions convention. An Argo CD Application has none of these: read `status.sync` and `status.health` |
| `conditionTone(map cond, map polarity = {}) -> string` | `conditionTone(row)` | `"error"` | polarity-aware tone |
| `health(status) -> map or null` | `health(status).level` | `"unhealthy"` |  |

## Tones and formatting

| Function | Example | Gives | |
|---|---|---|---|
| `toneOf(dyn) -> string` | `toneOf('CrashLoopBackOff')` | `"error"` | `error`. The mapping table below; a `health()` map maps by level |
| `plural(int n, string one, string many = one + 's') -> string` | `plural(3, 'node')` | `"3 nodes"` |  |
| `truncate(string, int) -> string` | `truncate(msg, 80)` | `"a message"` | ends in "…" |
| `humanize(number) -> string` | `humanize(12345)` | `"12.3k"` |  |
| `time(dyn) -> string` **(1.1)** | `"expires ${time(status.notAfter)}"` | `expires in 2 months` | `in 5 minutes`, `3 hours ago`, `just now`: a time in prose, to the minute, `''` without one. The host evaluates the panel again every minute while it is shown, so it needs no `tick`; not in a cell, which is computed when its object changes. A value of its own is better a `time` |
| `t(string key, dyn args) -> string` **(1.1)** | `t('pods.ready', {'n': 3})` | `"3 pods are ready"` | a message of `strings/` in the user's language (11.3) |

| Tone | Words |
| --- | --- |
| ok | running, ready, true, bound, active, available, succeeded, completed, healthy, synced, normal, established, deployed |
| info | pending, progressing, reconciling, issuing, containercreating, podinitializing, updating, scaling, inprogress, and pending with more after it ("Pending Upgrade") |
| warn | warning, degraded, suspended, paused, terminating, uninstalling, unknown, partiallyfailed, outofsync |
| error | false, failed, error, crashloopbackoff, oomkilled, imagepullbackoff, errimagepull, stalled, evicted, missing, notready |
| neutral | anything else |

## Kubernetes

| Function | Example | Gives | |
|---|---|---|---|
| `ref(string gvr, string ns, string name) -> map` | `ref('core.v1.secrets', metadata.namespace, spec.secretName)` | `{"gvr":"core.v1.secrets","name":"web-tls","namespace":"shop"}` | a ref |
| `refOf(map ownerRefOrTypedRef, string ns = '', string group = '') -> map` | `refOf(spec.issuerRef, metadata.namespace)` | `{"group":"cert-manager.io","kind":"Issuer","name":"letsencrypt","namespace":"shop","text":"Issuer/letsencrypt"}` | from `apiVersion`/`kind`/`name`, or `group`/`kind`/`name`; the host resolves the GVR. `ns` and, since 1.1, `group` are for a reference that does not say its own: `refOf(spec.sourceRef, metadata.namespace, 'source.toolkit.fluxcd.io')` |
| `controllerRef(metadata) -> map or null` |  |  |  |
| `selectorString(map) -> string` | `selectorString(spec.selector.matchLabels)` | `"app=web"` |  |
| `matchesSelector(map labels, dyn selector) -> bool` | `matchesSelector(row.metadata.labels, spec.selector)` | `true` | supports `matchLabels` and `matchExpressions` |
| `parseImage(string) -> map` | `parseImage(c.image).tag` | `"1.2"` |  |
| `fromYaml(string) -> dyn`, `fromJson(string) -> dyn` | `fromYaml(data['status'])` | `{"a":1}` | at most 256 KiB of input |
| `toYaml(dyn) -> string`, `toJson(dyn) -> string` |  |  | stable key order |
| `dig(dyn, string path) -> optional<dyn>` | `dig(self, 'spec.template.spec.containers[0].image')` | `"registry.example.com/web:1.2"` | for paths built from settings; use `?.` otherwise |

## Lists

| Function | Example | Gives | |
|---|---|---|---|
| `list.countBy(x, key) -> map<string, int>` | `results.countBy(r, r.result)` | `{"fail":1,"pass":2}` |  |
| `list.groupBy(x, key) -> map<string, list>` | `taints.groupBy(t, t.key)` | `{"dedicated":[{"effect":"NoExecute","key":"dedicated"}],"spot":[{"effect":"NoSchedule","key":"spot"}]}` |  |
| `list.sumBy(x, number) -> double` | `items.sumBy(i, cores(i.cpu))` | `1.25` |  |
