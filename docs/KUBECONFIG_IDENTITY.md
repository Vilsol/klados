# Kubeconfig context identity

Status: **approved by the owner on 2026-12-14, "all as recommended"** (decisions 1 to 7 at the end, option A). Not implemented yet. Scheduled after stage D of `docs/DEFAULT_ENGINE_PLAN.md`, because it changes the same routes, stores and settings that stage D removes old copies of.

## Where things stand

Since the per-file loading fix (`internal/cluster/kubeconfig_sources.go`):

- Every kubeconfig file is resolved on its own. A context uses the cluster and
  user of the file that defines it, so two files can both say `admin` or
  `default` safely; a same-named definition in another file never overrides
  the context's own.
- Split kubeconfigs work when the reference is unambiguous: a cluster or user
  that the context's file does not define is taken from the only other loaded
  file that defines it (its relative paths resolve against that file, and
  refreshed auth-provider tokens are written there). The context's settings
  page shows where it came from and the info log says "context X in A uses
  user Y from B". Defined in no file, or in several other files, the context is
  listed with an error naming the candidates; a connected context in that state
  is disconnected, never reconnected with another definition.
- The **context name is still the app's key**. When two files define the same
  context name, the first file in load order (`$KUBECONFIG` or
  `~/.kube/config`, then the added paths and imports in config order) wins and
  the other context is hidden. The hidden one is reported in the
  `ListKubeconfigIssues` RPC, in the cluster list's "kubeconfig problems" badge,
  on the visible context's settings page and in the info log.
- A context whose name moves to another file (the file that hid it is removed)
  is disconnected, and removing a path deletes the settings and session state
  of the contexts that came from it, so a name never carries one cluster's
  settings onto another.

A user with two `prod` contexts (two EKS accounts, a work and a home k3s, two
kind clusters copied around) can use only one of them. The durable fix is an
identity that includes the source.

## What is keyed by context name today

| Area | Keys | Files |
|---|---|---|
| Cluster manager | connections, discovery, permissions, health, `KubeContext.Name` | `internal/cluster/manager.go`, `health.go`, `permissions.go`, `realtime.go` |
| Config (`config.json`) | `clusters.<ctx>` (prefs, metrics, column prefs, saved filters, realtime loading), `metrics.<ctx>`, `portForwards.<ctx>`, `startupCluster` | `internal/config/config.go`, `resolve.go` |
| Session (`session.json`) | `connectedClusters[]`, `lastActiveContext`, `activeNamespaces.<ctx>`, `openTabs[].clusterContext` | `internal/session/session.go` |
| Event topics | `status:{ctx}:connection`, `watch:{ctx}:…`, `discovery:{ctx}:…`, `metadata:{ctx}:cluster`, `cluster:{ctx}:permissions`, `portforward:{ctx}:…` | `internal/cluster`, `internal/watcher`, `internal/portforward`, frontend stores |
| RPCs | every request with a `context` field (cluster, resource, logs, exec, helm, metrics, port-forward, volume browser, drain, schema, realtime) | `proto/klados/v1/*.proto`, `internal/server/*_handler.go` |
| Realtime engine | `realtime.SourceKey.Context`, view keys | `internal/realtime/…`, `internal/server/realtime.go`, `internal/cluster/realtime.go` |
| Routes | `/c/:ctx/…` | `frontend/src/routes/routes.ts`, `frontend/src/lib/paths.ts` |
| Frontend state | `clusterStore` maps, tabs, panels, command palette | `frontend/src/lib/stores/*`, `frontend/src/lib/realtime/*` |
| Plugins | host API `context` argument and scope, cluster event payloads `{"context": …}`, watches | `internal/plugin/host_api.go`, `watch.go`, `internal/services/cluster.go`, `packages/` SDK types |
| Helm | `--kube-context` plus the context's source file | `internal/services/helm.go` (`getterFor`) |
| Fake cluster | context name written into its kubeconfig | `internal/realtime/synthetic/kubeconfig.go`, `e2e/` |

## Options

### A. Stable id per (source, context), display name separate

Each loaded context gets an opaque id, for example `k` + 10 hex characters of
`sha256(canonical source, context name)`. Imports get a stable source: the
import keeps its file name when it is replaced (today the file name is a hash of
the content, so it would change on every re-import). Everything that is keyed
by context name today is keyed by id. `KubeContext` gains `id` and keeps `name`
for display; a name that appears in more than one file is displayed with a short
file label (`prod · work.yaml`).

- Breaks: every stored key, URL and event topic, plugin calls that pass names,
  e2e helpers that address the fake cluster by name, and anyone reading
  `config.json` by hand.
- Migration: on the first start of the new version, each visible context (the
  one that wins under today's rule) takes over the state stored under its name:
  `clusters`, `metrics`, `portForwards`, `startupCluster`, `connectedClusters`,
  `lastActiveContext`, `activeNamespaces` and `openTabs[].clusterContext` are
  renamed from name to id. State under a name that is not loaded at that moment
  stays as legacy state and is attached the first time exactly one context of
  that name appears. A `schemaVersion` field in both files marks the migration;
  the old files are copied to `*.bak` first.
- Plugins: the host API and events carry `context` = id plus a new
  `contextName`. For one release the host API also accepts a name when exactly
  one loaded context has it, and logs a deprecation warning.
- Extra benefit: ids contain no `:`; topics built from EKS ARN context names
  (`arn:aws:eks:…`) stop mixing the context into the topic separator.
- Cost: a file that moves gets new ids, unless ids are re-homed (decision 2).
- Split kubeconfigs: the id is (file of the context entry, context name). A
  borrowed cluster or user is not part of the identity, the same way
  credentials are not: when the borrowed definition moves to another file the
  id stays, and the context is disconnected and reconnects only on request (as
  now). State is never keyed by the borrowed file.

### B. Context name stays the key; collisions get a derived name

The first context keeps `prod`; later ones are keyed and shown as
`prod@work.yaml`.

- Breaks: little at first; no migration for users without collisions.
- But the key depends on load order and on which other files exist. Remove the
  first file and `prod@work.yaml` becomes `prod`, inheriting the other
  cluster's settings and forwards: the cross-wiring this work removed, moved
  into the preferences. Names may contain `@`, so derived keys can collide with
  real names. Not recommended.

### C. Rename on import only

Imports whose context names collide get renamed in the stored copy
(`prod-2`). Files added by path and `$KUBECONFIG` cannot be rewritten, so the
collision stays for them, and the stored copy no longer matches what the user's
other tools see. A stopgap at best.

## Recommendation

Option A, with ids re-homed when a source disappears and a context with the same
name, server and user appears in another source (decision 2), and stable import
file names. Do it in one release with the migration; keep name-accepting plugin
calls for one release.

## Task breakdown

| # | Task | Files | Agent-hours |
|---|---|---|---|
| 1 | Context ids in the manager: ids on entries, lookup by id, shadowed contexts become normal entries, `KubeContext.id`, display label on collision, re-homing | `internal/cluster/kubeconfig_sources.go`, `manager.go`, `kubeconfig_watch.go`, `realtime.go` | 4 |
| 2 | Stable import file names; `supersedes` keeps the replaced import's file | `internal/services/cluster.go` | 1 |
| 3 | Config and session migration with `schemaVersion`, backups, legacy-state attachment, fixture tests from real old files | `internal/config/`, `internal/session/` | 4 |
| 4 | Service and handler layer: contexts passed as ids, cluster event payloads with `contextName`, helm getter from id to (source, name) | `internal/services/*.go`, `internal/server/*_handler.go` | 3 |
| 5 | Realtime engine and hub topics keyed by id (mostly pass-through, tests) | `internal/realtime/`, `internal/server/realtime.go`, `internal/watcher/`, `internal/portforward/` | 3 |
| 6 | Frontend: routes by id, stores keyed by id, display names in header, sidebar, tabs, breadcrumbs, command palette, settings; old deep links resolved by unique name | `frontend/src/routes/`, `frontend/src/lib/stores/`, `frontend/src/lib/paths.ts`, components | 6 |
| 7 | Plugins: id in host API and events, name accepted when unambiguous, SDK types, `docs/PLUGIN_ARCHITECTURE.md` | `internal/plugin/`, `packages/` | 4 |
| 8 | Fake cluster and e2e helpers look contexts up by name, then use the id | `internal/realtime/synthetic/`, `e2e/` | 2 |
| 9 | Remove the "hidden context" reporting (keep file and context errors) | `internal/cluster/`, `frontend/src/lib/components/KubeconfigIssues.svelte` | 1 |
| | **Total** | | **28** |

Tasks 1 to 3 come first; 4 to 8 can run in parallel after them; 9 last.

## Decisions for the owner

1. Identity: a stable opaque id per (source, context), with the context name for display only? **Recommended: yes (option A).**
2. When a kubeconfig file moves or is renamed, should its contexts keep their ids (and settings) by matching name, server and user against contexts whose source is gone? **Recommended: yes.**
3. How should two contexts with the same name be told apart in the UI? **Recommended: append the file name only when names collide (`prod · work.yaml`).**
4. State stored under a name that is not loaded at upgrade time: keep it and attach it when exactly one context of that name appears? **Recommended: yes; never attach on ambiguity.**
5. Plugin API: accept context names next to ids for one release? **Recommended: yes, with a deprecation warning.**
6. URLs: `/c/<id>/…` only, with old name URLs redirected while the name is unique? **Recommended: yes.**
7. Split kubeconfigs work when the reference is unambiguous (built: a cluster or user missing from the context's file comes from the only other file that defines it; ambiguity is an error). Keep it that way in the id design, with the id taken from the context's own file only? **Recommended: yes.**
