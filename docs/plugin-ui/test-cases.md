# Test cases

[Contents](README.md).

A case is a folder. What is read in it stands in `inputs.yaml`, what is expected in the
files beside it, and `klados plugin test <dir>` compares them. `klados plugin preview`
shows a template for each of its cases, too, so a case is also the way to look at a state
that is hard to have.

```text
testdata/ui/<slot>/<id>/<case>/      a template
    inputs.yaml     what it reads; may be left out where object.yaml is all of it
    object.yaml     the object, if inputs.yaml names none
    outline.txt     what the user is told, line by line
    actions.yaml    what each action would do
    model.json      all of it, down to the last copy button
testdata/enrichers/<gvr>/<case>/     a function of the Wasm module
testdata/data/<name>/<case>/
testdata/commands/<id>/<case>/
    result.yaml     what it answers, and every write
```

`--update` writes what is expected: read it, for it is what the user will see. A file that
is not there is not compared. `outline.txt` alone is a good test; `model.json` changes with
every change of the template.

## inputs.yaml of a template

Everything is optional. Files are named from the folder of the case, and have to be in the
plugin's.

| Field | What it is |
|---|---|
| `object` | The file of the object that the template is about. One file may serve many cases |
| `patch` | A JSON merge patch over it: `{status: {phase: Failed}}`, or `{status: null}` for an object without one |
| `objects` | Files with the other objects of the cluster, in which lookups and views look. `[]` is a cluster without any; without the field they are loading |
| `kinds` | What the cluster serves besides the kinds of klados and of these objects: `{example.com.v1.widgets: {kind: Widget, namespaced: true}}`. With it, a kind that is not named is not served |
| `host` | `readOnly`, `namespaces` (those selected), `now` (2026-12-20T12:00:00Z), `settings` (over the defaults of the manifest), `capabilities` (`[prometheus, metricsServer, portForward, exec]`), `version`, `locale`, `gvr`, `clusterName`, `clusterId`, `settingDefaults`, `secretsSaved` |
| `tab` | The id of a tab to open, in the first `tabs` block that has it. Otherwise the first tab is open, and the others are a line each |
| `dialog` | The id of a dialog: the case is about that, and not about the panel |
| `params` | The params of a page or a dialog |
| `forms` | What somebody typed, by the id of the form, with `""` for that of a dialog: `{"": {values: {revision: main}}}` |
| `input` | What an action submits |
| `data` | Results of data sources by name: `{health: {value: …}}`, or `{health: {state: error, error: …}}`; also `pending`, `unavailable`, `staleFor: 5m`, `incomplete: <why>` |
| `views` | Counts of views by name, when no `objects` are to give them: `{nodes: {count: 3, facets: {ready: {"true": 2}}}}`; also `sums`, `missing`, `state` |
| `metrics` | Answers of Prometheus by query, or by `usage cpu`: `{usage cpu: {series: [{values: [0.1, 0.2]}]}}`, a minute apart |
| `tables` | What somebody did in a table, by its key in `model.json`: `offset`, `count`, `sort`, `search`, `expanded` |
| `tabs` | The open tabs by the keys of their blocks in `model.json`, for tabs in tabs |
| `wasm` | `true`: the plugin's module computes what is not given here |
| `output`, `staleFor` | The state of the enricher's output: `fresh`, `stale`, `pending`, `error` or `unavailable`, and for how long it is stale |
| `missing` | Block types that the renderer lacks, to see a `fallback` |

```yaml testdata/ui/detailTab/application/history/inputs.yaml
object: ../../../../objects/healthy.yaml
patch: {metadata: {deletionTimestamp: "2026-12-20T11:59:50Z"}}
host: {readOnly: true}
tab: history
```

An expression that fails in a case is printed below it, whether it is expected or not. One
mistake is printed once, however many blocks read the `let` that has it: `outline.txt` has
the whole of it at the first block, and `let.<name> failed` with its place at the others.

The rows of a table over a view come from `objects`, 20 at the most. Where only `views`
says how many there are, the outline says that they are not known.

## inputs.yaml of a function

`object`, `patch`, `objects` and `kinds` are as above. Besides: `args` (of a data function or
a command), `gvr`, `input` (of a form), `settings`, `readOnly`, and `mutates: false` for a
command that is declared so.

## What makes a good set

One case each for: all is well; what the plugin is for (failed, degraded, out of date); an
object that was just created and has no status; every list empty, and one with as little in it
as the CRD allows; names and texts that are long and odd; the longest list that you know of;
`readOnly`. [`examples/plugin-argocd`](../../examples/plugin-argocd) has these.
