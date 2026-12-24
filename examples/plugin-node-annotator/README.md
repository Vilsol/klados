# node-annotator

Example klados plugin that enriches Kubernetes nodes with taint and readiness information.

## What it adds

### Enricher output

The Wasm enricher computes, per node, `{taintCount, readinessSummary, annotationPrefix}`. The host keeps it as `plugins.nodeAnnotator` for the node (it never changes the node itself) and runs it asynchronously, so the list shows the node at once and the plugin's cells fill in after.

The output is visible only to expressions that the server evaluates, which read it as `plugins.nodeAnnotator`: the templates in `ui/*.yaml`, the descriptor's column and its overview field. No object handed to a UI component carries it.

### Templates

`ui/*.yaml` are UI templates (docs/PLUGIN_UI.md): data that klados draws itself. Those with the id of a component in the manifest take its place; the components in `ui/src` are what they replace.

### List columns (Nodes view)

The descriptor replaces the default node columns:

| Column | Value |
|--------|-------|
| **Status** | `plugins.nodeAnnotator.readinessSummary`: `Ready`, `NotReady`, `NotReady:<reason>` or `Unknown` |
| **Age** | Node creation timestamp |

and `ui/node-taints.yaml` adds **Taints**: `plugins.nodeAnnotator.taintCount` as a badge, sorted by the number, with the readiness as its tooltip.

### Overview (node drawer)

The descriptor adds a **Readiness** overview field (`plugins.nodeAnnotator.readinessSummary`) after the built-in ones, and `ui/node-taint-field.yaml` a **Taint Count** badge among them, read from the node's `spec.taints`.

### Detail tab (node drawer → "Annotations")

Opens an **Annotations** tab on any node's detail drawer showing:

- **This Node** — its readiness and taint count from the enricher, and when it was last marked as checked
- **Usage** — what the node uses of its CPU and memory, with what its pods request: a PromQL query of the template, for which the manifest declares `permissions.metrics`. Without Prometheus the usage comes from metrics-server and the query says that it has no source.
- **Taints** — the node's taints
- **All Nodes** — a live table of every node in the cluster with its readiness and taint count

### Mark checked (node drawer, row menu)

`ui/node-check.yaml` and `ui/node-menu.yaml` set the annotation `klados.io/checked-at` with a patch that klados itself makes, which is why the manifest asks for `patch` on nodes. The button asks first. The row menu also has **Copy Node Name**.

### Check all nodes (page "Node overview")

`check-nodes` in `main.go` is an operation (`sdk.OnOperation`): it marks a few nodes with each step. klados shows how it goes at the bottom right, with **Cancel**, also when the user goes to another page.

### In the window

- **Header** — how many nodes are ready, which leads to the page below. **Status bar** — the plugin's version
- **Sidebar → Fleet → Node overview** — a page of the plugin, with the number of nodes as the entry's badge. `?checked=never` in its address shows the nodes that nobody has marked
- **Cluster overview** — a card with the nodes that were marked as checked and those that were not
- **Nodes list** — a notice above it as long as a node is cordoned, which the user can put away
- **Command palette** — **Cluster Health** opens a dialog with the readiness and the taints of all nodes, **Mark a node as checked** asks which one, and **Taint Report** writes to the log in the plugin's Wasm module

### Metric charts (node drawer → "Metrics")

When Prometheus is available, adds three charts below the built-in CPU/Memory graphs:

| Chart | Query | Unit |
|-------|-------|------|
| **Disk Available** | Root filesystem free ratio | ratio (0–1) |
| **Network Receive** | Inbound bytes/s across all non-loopback interfaces | bytes |
| **Pod Count** | Running pods on the node (from kubelet) | count |

These are declarative — no Wasm or UI code required, just the `metrics` field in `manifest.json`.

## Settings and a form for a new object

`ui/settings.yaml` is the plugin's settings page: a form over `extensions.settings.schema`. `ui/create-note.yaml` adds "Maintenance note" to klados' create dialog for ConfigMaps: klados shows the YAML that the form comes to, and creates it. The `Images` tab of a node is a `paged` table, which klados sorts and searches as a whole.

## Building

Requires [mise](https://mise.jdx.dev/).

```bash
mise run build:go   # dist/plugin.wasm, a WASI reactor (go build -buildmode=c-shared)
mise run build:ui   # ui/*.js (the templates need no build)
mise run build      # both
mise run check      # all that klados would say of it
mise run test       # its cases in testdata: templates, enricher and command
mise run preview    # its templates in the browser, over a fake cluster
mise run pack       # OCI archive for sideloading
```

They run the klados of this repository, `bin/klados` (`go build -tags headless -o bin/klados .`).

## Installing

**Dev (directory copy):**
```bash
cp -r . ~/.local/share/klados/plugins/node-annotator
```
klados asks on its plugins page before it runs it.

**Sideload (OCI archive):** run `mise run pack` then install `node-annotator-0.1.0.oci.tar.gz` on klados' plugins page, or with `klados plugin install`.

## Permissions

The plugin declares the following permissions in `manifest.json`:

- `resources`: `core/v1/nodes` — list, get, watch, and patch (the annotation of "Mark checked"); `core/v1/configmaps` — create (the maintenance note in the create dialog)
- `metrics`: the PromQL query of the detail tab
- `storage`: key/value storage (the annotation prefix and the last taint report)
- `events`: lifecycle events (`cluster:connected` is logged)

The enricher needs `get` on `core/v1/nodes`: without it the host refuses to hand it any nodes.
