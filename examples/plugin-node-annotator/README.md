# node-annotator

Example klados plugin that enriches Kubernetes nodes with taint and readiness information.

## What it adds

### Enricher output

The Wasm enricher computes, per node, `{taintCount, readinessSummary, annotationPrefix}`. The host stores it as `plugins.nodeAnnotator` next to the node (it never changes the node itself) and runs it asynchronously, so the list shows the node at once and the plugin's cells fill in after.

### List columns (Nodes view)

The descriptor replaces the default node columns:

| Column | Value |
|--------|-------|
| **Status** | `plugins.nodeAnnotator.readinessSummary`: `Ready`, `NotReady`, `NotReady:<reason>` or `Unknown` |
| **Age** | Node creation timestamp |

and `listColumns` adds **Taints**, rendered by `ui/NodeTaintCell.js` with `value` = `plugins.nodeAnnotator.taintCount` and the input `readiness`.

### Detail tab (node drawer → "Annotations")

Opens an **Annotations** tab on any node's detail drawer showing:

- **This Node** — readiness status and taint count for the selected node, with individual taint badges (`key=value:effect`)
- **All Nodes** — a table of every node in the cluster with their readiness and taint count

### Metric charts (node drawer → "Metrics")

When Prometheus is available, adds three charts below the built-in CPU/Memory graphs:

| Chart | Query | Unit |
|-------|-------|------|
| **Disk Available** | Root filesystem free ratio | ratio (0–1) |
| **Network Receive** | Inbound bytes/s across all non-loopback interfaces | bytes |
| **Pod Count** | Running pods on the node (from kubelet) | count |

These are declarative — no Wasm or UI code required, just the `metrics` field in `manifest.json`.

## Building

Requires [mise](https://mise.jdx.dev/).

```bash
mise run build:go   # dist/plugin.wasm, a WASI reactor (go build -buildmode=c-shared)
mise run build:ui   # ui/*.js
mise run build      # both
mise run test       # builds the plugin and runs its enricher against a stub host
mise run pack       # OCI archive for sideloading
```

## Installing

**Dev (directory copy):**
```bash
cp -r . ~/.local/share/klados/plugins/node-annotator
```

**Sideload (OCI archive):** run `mise run pack` then install `node-annotator-0.1.0.oci.tar.gz` via the klados Plugin Management page.

## Permissions

The plugin declares the following permissions in `manifest.json`:

- `resources`: `core/v1/nodes` — list, get, watch (used by the detail tab to load all nodes)
- `storage`: key/value storage (the annotation prefix and the last taint report)
- `events`: lifecycle events (`cluster:connected` is logged)

The enricher needs `get` on `core/v1/nodes`: without it the host refuses to hand it any nodes.
