# Kubeconfig context identity

Status: **approved by the owner on 2026-12-14, "all as recommended"** (decisions 1 to 7 at the end, option A). Tasks 1 to 3 are built (2026-12-15); "Contract as built" below is what tasks 4 to 9 build against. Stage D of `docs/DEFAULT_ENGINE_PLAN.md` has landed.

## Where things stand

This section describes the code before tasks 1 and 2; for what they changed,
see "Contract as built". Since the per-file loading fix
(`internal/cluster/kubeconfig_sources.go`):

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
| Cluster manager | **by id since task 1** (names still resolve, see "Contract as built"): connections, discovery, permissions, health | `internal/cluster/manager.go`, `health.go`, `permissions.go`, `realtime.go` |
| Config (`config.json`) | **by id since task 3** (the frontend still reads and writes by name through a translation, see "Config and session (task 3)"): `clusters.<ctx>` (prefs, metrics, column prefs, saved filters, realtime loading), `metrics.<ctx>`, `portForwards.<ctx>`, `startupCluster` | `internal/config/config.go`, `resolve.go`, `migrate.go` |
| Session (`session.json`) | **by id since task 3**, as config: `connectedClusters[]`, `lastActiveContext`, `activeNamespaces.<ctx>`, `openTabs[].clusterContext` | `internal/session/session.go`, `migrate.go` |
| Event topics | `status:{ctx}:connection`, `discovery:{ctx}:…`, `metadata:{ctx}:cluster`, `cluster:{ctx}:permissions`, `portforward:{ctx}:…` | `internal/cluster`, `internal/portforward`, frontend stores |
| RPCs | every request with a `context` field (cluster, resource, logs, exec, helm, metrics, port-forward, volume browser, drain, schema, realtime) | `proto/klados/v1/*.proto`, `internal/server/*_handler.go` |
| Realtime engine | `realtime.SourceKey.Context`, view keys | `internal/realtime/…`, `internal/server/realtime.go`, `internal/cluster/realtime.go` |
| Routes | `/c/:ctx/…` | `frontend/src/routes/routes.ts`, `frontend/src/lib/paths.ts` |
| Frontend state | `clusterStore` maps, tabs, panels, command palette | `frontend/src/lib/stores/*`, `frontend/src/lib/realtime/*` |
| Plugins | host API `context` argument and scope, cluster event payloads `{"context": …}`, watches | `internal/plugin/host_api.go`, `watch.go`, `internal/services/cluster.go`, `packages/` SDK types |
| Helm | `--kube-context` plus the context's source file | `internal/services/helm.go` (`getterFor`) |
| Fake cluster | context name written into its kubeconfig | `internal/realtime/synthetic/kubeconfig.go`, `cmd/fakecluster.go`, `e2e/` |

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
| 1 | **Done.** Context ids in the manager: ids on entries, lookup by id, shadowed contexts become normal entries, `KubeContext.id`, display label on collision, re-homing | `internal/cluster/context_id.go` (new), `kubeconfig_sources.go`, `manager.go`, `kubeconfig_watch.go`, `realtime.go`, `crd_watch.go` | 4 |
| 2 | **Done.** Stable import file names; `supersedes` keeps the replaced import's file | `internal/services/cluster.go` | 1 |
| 3 | **Done.** Config and session migration with `schemaVersion`, backups, legacy-state attachment, fixture tests from real old files; persist the id memory (`knownContexts`); switch every config and session read to ids | `internal/config/`, `internal/session/`, `internal/statefile/`, the readers listed under task 3 below | 5 |
| 4 | Service and handler layer: contexts resolved to ids at the handler boundary, hooks with ids, cluster event payloads with `contextName`, helm getter by id | `internal/services/*.go`, `internal/server/*_handler.go` | 3 |
| 5 | Realtime engine and hub topics keyed by id (mostly pass-through, tests); port-forwards and drain by id | `internal/realtime/`, `internal/server/realtime.go`, `internal/portforward/` | 3 |
| 6 | Frontend: routes by id, stores keyed by id, display names in header, sidebar, tabs, breadcrumbs, command palette, settings; old deep links resolved by unique name; the RPC lists every context | `frontend/src/routes/`, `frontend/src/lib/stores/`, `frontend/src/lib/realtime/`, `frontend/src/lib/paths.ts`, components; `ClusterService.listedContexts` | 6 |
| 7 | Plugins: id in host API and events, name accepted when unambiguous, SDK types, `docs/PLUGIN_ARCHITECTURE.md` | `internal/plugin/`, `internal/services/plugin.go`, `packages/` | 4 |
| 8 | Fake cluster and e2e helpers look contexts up by name, then use the id | `internal/realtime/synthetic/`, `cmd/fakecluster.go`, `e2e/` | 2 |
| 9 | Remove the "hidden context" reporting (keep file and context errors) and every transitional name-based entry point (list in "Contract as built") | `internal/cluster/`, `internal/services/cluster.go`, `frontend/src/lib/components/KubeconfigIssues.svelte`, `frontend/src/routes/settings/ClusterSettings.svelte`, `frontend/src/lib/stores/cluster.svelte.ts` | 2 |
| | **Total** | | **30** |

Tasks 1 to 3 are done; 4 to 8 can run in parallel; 9 last. The list pipeline that stage D
removed (`internal/watcher`, the frontend `ResourceStore`, client-side CEL)
is gone and needs no work here; per-file resolution, the kubeconfig issues
badge and split-kubeconfig borrowing are built and stay.

## Contract as built

Tasks 1 and 2 (2026-12-15). Code: `internal/cluster/context_id.go` (ids,
re-homing, labels), `manager.go`, `kubeconfig_sources.go`,
`kubeconfig_watch.go`, `realtime.go`; imports in
`internal/services/cluster.go`. Tests: `internal/cluster/context_id_test.go`,
`internal/services/kubeconfig_test.go`.

### The id

`cluster.ContextID` (a `string` type) is

    "k" + hex(sha256(canonicalSource + "\x00" + contextName))[:10]

for example `k3f2a91c04e`. It contains no `:`, is safe in URLs and topics, and
says nothing about the cluster. `canonicalSource(path)`:

- `filepath.Abs` against the process working directory (a relative path in
  `$KUBECONFIG` or the config means what client-go opens), then cleaned;
- symlinks resolved (`filepath.EvalSymlinks`); for a file that does not exist,
  the symlinks of its directory;
- `~` is not expanded: the path is opened as written, as kubectl does, so a
  `~` only reaches klados already expanded by a shell;
- `$KUBECONFIG`: every list element is a source of its own; their order does
  not matter to ids. A file reached by two paths (a symlink and its target,
  `a.yaml` and `./x/../a.yaml`, `$KUBECONFIG` and an added path) loads once,
  at its first position, with the path first listed as `sourcePath`;
- `~/.kube/config` when `$KUBECONFIG` is unset: client-go's
  `RecommendedHomeFile`;
- imports: the canonical path of the file under
  `$XDG_CONFIG_HOME/klados/kubeconfigs/`;
- split kubeconfigs: the file that defines the context entry. A borrowed
  cluster or user is not part of the id (decision 7).

The in-cluster context's id is `in-cluster`, its name.

Assignment, on every load (`assignContextIDs`), in this order:

1. A remembered (source, context name) keeps its remembered id. Once a
   context has an id it keeps it as long as it stays remembered, even if the
   derivation would give another.
2. Re-homing (below).
3. Otherwise the derived id. A derived id already taken (by a context of this
   load, a remembered context of a broken file, or a remembered context whose
   file is gone) grows by 6 hex digits (16, 22, ... 64) until it is free; the
   first context in load order keeps the short form. Real collisions of 40
   bits among one user's contexts are not expected; the rule exists so that
   the case is defined, and a lengthened id is remembered like any other.

Renaming a context inside its file is a new id (the old name's entry is
gone). A context name that happens to look like another context's id is
resolved as the id.

### Re-homing (decision 2)

Evaluated on every load: the first `LoadKubeconfigs`, and every
`ReloadKubeconfigs` (the kubeconfig watcher, `AddKubeconfigPath`,
`RemoveKubeconfigPath`, `ImportKubeconfigContent`).

- A source is **loaded** when it was read, **broken** when it is listed and
  exists but cannot be read or parsed, and **gone** otherwise (no longer
  listed, or the file does not exist). What is remembered of a broken source
  is kept as it is and its ids stay reserved: a file in the middle of a
  rewrite never loses its ids or gives them away.
- An **orphan** is a remembered context whose source is gone. A **new**
  context is a loaded (source, name) that is not remembered.
- An orphan and a new context **match** when the context name, the API server
  URL and the user are equal. The server is the one the context resolves to
  (its own file's cluster, or the borrowed one), and must not be empty. The
  user is the user entry's *name* (`contexts[].context.user`), not its
  credentials: a rotated token or certificate still matches.
- The new context takes the orphan's id only when they match one to one: the
  orphan matches no other new context and the new context no other orphan.
  On any ambiguity nobody is re-homed: the new contexts get derived ids and
  the orphan stays remembered (and its id reserved).
- A re-homed context reads its credentials from another file than its
  connection was made with, so a connected one is disconnected by the reload
  ("now defined by another file"); it reconnects on request. An import that
  replaces other imports reconnects their connected contexts itself.
- A context removed from a file that still loads is forgotten at once, so it
  is never re-homed later (it was deleted, not moved). A path the user removes
  (`RemoveKubeconfigPath`) is forgotten first (`Manager.ForgetSource`), so its
  contexts are never re-homed either: removal already deletes their settings.
- Orphans stay remembered until they are re-homed, forgotten, or their file
  comes back.

**Memory.** The Manager holds what it knows as `[]cluster.KnownContext`:

```go
type KnownContext struct {
	ID     ContextID `json:"id"`
	Source string    `json:"source"`           // canonical path
	Name   string    `json:"name"`
	Server string    `json:"server,omitempty"` // resolved API server URL
	User   string    `json:"user,omitempty"`   // user entry name
}

type ContextMemory interface {
	LoadKnownContexts() []KnownContext
	SaveKnownContexts([]KnownContext) error
}

func (m *Manager) SetContextMemory(mem ContextMemory) // before the first LoadKubeconfigs
func (m *Manager) ForgetSource(path string)
```

Every loaded context is remembered (not only re-homed ones: an orphan has to
be known from the run before), plus the orphans and the entries of broken
files. A load that changes the list calls `SaveKnownContexts`. Without a
memory set (tests), re-homing works within one process only.

It persists in **`config.json` as `knownContexts`**, an array of exactly the
JSON above. Ids are only meaningful together with the settings keyed by them,
which live in `config.json`; kept together, a copied or restored
`config.json` re-homes onto the new machine's files by name, server and user.
`internal/config` cannot import `internal/cluster` (the dependency runs the
other way), so it declares `config.KnownContext` with the same JSON;
`services.configMemory` (`internal/services/contextkeys.go`) adapts it to
`cluster.ContextMemory` (`SaveKnownContexts` through `Config.Update`), set in
`AppService.Startup` before `LoadKubeconfigs` (task 3).

### Imports (task 2)

- A re-import that supersedes earlier imports (`supersedes`: every context of
  the earlier import is in the new one with the same name, server and user) is
  written over the **first superseded file in config order**, atomically
  (temporary file in the same directory, then rename). Its source path, and
  so the ids of its contexts, stay. The other superseded files are removed
  from the config and from disk; their contexts move into the kept file and
  keep their ids by re-homing in the same reload.
- A new import is named, as before, `<first 8 hex digits of sha256(content)>.yaml`.
  The name is fixed at the first import; later re-imports keep it. A name
  taken by a file with other content gets `-2`, `-3`, ...; another file is
  never overwritten. A file with the same content is the same import.
- No existing file is renamed: an import's name already stays until it is
  replaced, and replacement now keeps it. Ids of already imported contexts are
  derived from their current file paths like any other source, so the
  migration needs no special mapping for them.

### Lookup and name resolution

Every Manager method that took a context name now takes a **context
reference** (`contextRef string`): an id, or, transitionally, a name. A
reference is resolved by `resolveLocked`: a loaded or connected id as it is;
else the context the name resolves to; else the string as it is (so unknown
contexts are reported missing, and test connections injected under any key
keep working). A name resolves to the only loaded context of that name, or,
when several files define it, to the first in load order, exactly the
context the name meant before ids ("first wins"). This covers `Connect`,
`Disconnect`, `Activate`, `Deactivate`, `IsActivated`, `GetConnection`,
`ServerURL`, `ResolvedClient`, `Get/SetMetricsCapability`, `ListNamespaces`,
`Create/DeleteNamespace`, `DiscoverResources`, `HasScaleSubresource`,
`CheckAccess`, the `RealtimeInfo` methods and `RealtimeConnector.API` and
`Changed`. `Connection` carries `ID` and `Name`.

```go
func (m *Manager) Resolve(ref string) (ContextID, bool)            // id or name -> id of a loaded or connected context
func (m *Manager) ResolveName(name string) (ContextID, NameMatch)  // NameUnique, NameAmbiguous (first in load order), NameUnknown
func (m *Manager) LookupContext(id ContextID) (KubeContext, bool)
func (m *Manager) ListContexts() []KubeContext                     // every context, load order
func (m *Manager) NameKeyedContexts() []KubeContext                // transitional: one per name, the one it resolves to
```

Load order: sources in precedence order (`$KUBECONFIG`'s list or
`~/.kube/config`, then the added paths and imports in config order), each
file's contexts by name; the in-cluster context last.

**Migration (task 3).** After the first `LoadKubeconfigs` of the new
version, for each name stored in `config.json` or `session.json`, call
`ResolveName(name)`. `NameUnique` and `NameAmbiguous` both return the id of
the context that owned the state before (the visible one under the old
rule), so the state moves to that id. `NameUnknown` keeps the state as legacy
state; on later loads it is attached only when `ResolveName` says
`NameUnique` (decision 4), never on `NameAmbiguous`. Built as described in
"Config and session (task 3)"; later loads reach it through
`Manager.OnLoad(func())`, which runs after every `LoadKubeconfigs` (the
first, the watcher reload and the three ClusterService mutations).

### What callers receive

`KubeContext` (JSON, from `Manager.ListContexts`):

| Field | |
|---|---|
| `id` | the `ContextID` |
| `name` | the kubeconfig context name |
| `displayName` | `name`, or `name · sourceLabel` when another loaded context has the same name (decision 3) |
| `sourceLabel` | only on collision: the shortest trailing part of `sourcePath` that differs from the other files defining the name (`work.yaml`, `x/config`) |
| `sourcePath` | the context's file, as listed (not canonical) |
| `isDefault`, `cluster`, `user`, `namespace`, `status`, `serverVersion`, `provider`, `clusterSourcePath`, `userSourcePath` | as before |

- **`ListContexts` RPC** (and the lists `AddKubeconfigPath`,
  `RemoveKubeconfigPath`, `ImportKubeconfigContent` return): transitionally
  `NameKeyedContexts`, one context per name, through
  `ClusterService.listedContexts`. The frontend still keys contexts by name;
  listing two `prod` entries that both lead to the first one would connect a
  user to another cluster than the one they clicked. Task 6 switches
  `listedContexts` to `ListContexts` when the frontend keys by id. No proto
  changed: the list rides as JSON bytes.
- **`kubeconfigs:updated`** (emitted by the watcher reload): the full
  `Manager.ListContexts()`. The frontend uses it only as a trigger.
- **`ListKubeconfigIssues`**: unchanged shape. `shadowed` now lists the
  contexts whose name resolves to an earlier file's context (`hiddenBy`):
  still true for the name-keyed frontend; removed by task 9. Errors are
  unchanged.
- **Event topics** the Manager emits (`status:{ctx}:connection`,
  `metadata:{ctx}:cluster`, `metrics:{ctx}:capabilities`,
  `discovery:{ctx}:resources`, `cluster:{ctx}:health`,
  `cluster:{ctx}:permissions`): published under the **id**, and also under
  the transitional key when it differs (`emitTopic`). A frontend can
  subscribe by id now.
- **Hooks** (`OnConnect`, `OnDisconnect`, `OnRecovery`, `OnInfoChange`):
  receive the transitional key. `RealtimeInfo` and `RealtimeConnector` use
  internal id hooks; `RealtimeInfo.OnChange` subscribers are called with the
  id and with the key, so a realtime engine keyed either way is notified.
- **`ReloadKubeconfigs`** and the watcher's `onChanged` return ids.

The **transitional key** of a context (`contextKeyLocked`) is its name while
the name resolves to it, else its id. It is fixed on the `Connection` when it
connects. A connection whose name comes to resolve to another context (the
load order changed) is disconnected by the reload, as before ids.

### Config and session (task 3)

Code: `internal/config/migrate.go`, `internal/session/migrate.go`,
`internal/statefile/` (ordered JSON objects, `KeepUnknown`, `Backup`),
`internal/services/contextkeys.go` (migration wiring and the transitional
translation). Tests: `internal/config/migrate_test.go` and
`internal/session/migrate_test.go` over the old-format fixtures in their
`testdata/`, `internal/services/contextkeys_test.go` (a real Manager over
fixture kubeconfigs), `internal/statefile/statefile_test.go`, and
`e2e/migration_test.go`, a `klados serve --fake-cluster` binary over old files
(`mise run e2e:migration`, not in ci).

**Formats.** Both files carry `schemaVersion` (`config.CurrentSchemaVersion`,
`session.CurrentSchemaVersion`, both 1); a file without one is version 0, the
format of `pre-one-pipeline` and `main`. Version 1 keys `clusters`,
`metrics`, `portForwards`, `startupCluster` (config) and
`connectedClusters`, `lastActiveContext`, `activeNamespaces`,
`openTabs[].clusterContext` (session) by context id. `config.json` also holds
`knownContexts` (the id memory, JSON as above). State kept under a name no
loaded context had is in `legacyContexts`, by that name, each value exactly as
it was stored:

```json
"legacyContexts": {"old-name": {"cluster": {...}, "metrics": {...}, "portForwards": [...], "startupCluster": true}}   // config.json
"legacyContexts": {"old-name": {"connected": true, "lastActive": true, "activeNamespace": "ns", "openTabs": [{...}]}}  // session.json
```

**When.** `AppService.Startup`: `SetContextMemory(configMemory)`, the first
`LoadKubeconfigs`, then `migrateContextState`, then `Manager.OnLoad` registers
the legacy attachment for later loads; the startup reconnect reads
`lastActiveContext` after the migration (an id; it connects by the id's
transitional key, as the frontend would). Each file migrates on its own:
`PendingContextKeys` lists the names a version-0 file stores; every one is
resolved before either file changes (outside their locks):

- a key that is already the id of a loaded context stays (a file an older
  version wrote after a downgrade has both);
- `ResolveName`: `NameUnique` and `NameAmbiguous` (first in load order) move
  to the returned id; `NameUnknown` becomes legacy state. The in-cluster
  context resolves only where it is available; elsewhere its state is legacy.
- When the id already has an entry in the same map (the downgrade case), that
  entry stays and the name's becomes legacy: nothing is overwritten.
- An open tab of a legacy name leaves `openTabs` for
  `legacyContexts.<name>.openTabs`; `activeTab` follows the tab it pointed at,
  or keeps its place (clamped) when that tab left. Tabs without a context stay.
- The keys move in the JSON itself (`statefile.Object`, members keep their
  order), so the migration never drops a member the structs do not know.

**Legacy attachment** (decision 4), at startup after the migration and after
every later load: a legacy name attaches only while `ResolveName` says
`NameUnique`. Map entries (`clusters`, `metrics`, `portForwards`,
`activeNamespaces`) attach only where the id has no entry, else they stay
legacy; `connected` appends the id; `startupCluster` and `lastActive` attach
only while the target is empty, else they are dropped as superseded (the user
chose another since). Tabs attach only at startup: a running frontend saves
its own tab list over the session, so on a reload they wait for the next
start. A pass that attaches nothing writes nothing.

**Backups and failures.**

- Before this process first rewrites a version-0 file, by the migration or by
  any earlier save (the id memory is saved by the first load, before the
  migration), the file as it is on disk is copied to `<file>.bak`, mode 0600.
  An existing backup is never overwritten: one with the same content is
  reused (a crash after the backup), one with other content (an earlier
  upgrade) leaves the copy to `<file>.bak.2`, `.3`, ...
- If the backup cannot be written (read-only directory, full disk), nothing
  is written to that file for the rest of the run: the process runs on the
  migrated state in memory, every config save returns an error naming the
  backup failure to its caller (an RPC error), session saves are skipped (the
  failure is logged once), and the next start tries again. The file is
  untouched.
- Writes are atomic (`statefile.Write`: temporary file in the same directory,
  sync, rename). A crash before the rename leaves the old file, which the next
  start migrates again; a crash between the two files leaves config at 1 and
  session at 0, and the next start migrates only the session. A second start
  over migrated files changes nothing.
- A file with a `schemaVersion` newer than this binary knows is loaded as far
  as this version understands it, never migrated, never attached to, never
  written: config saves return an error ("newer than this klados reads"),
  session saves are skipped (a warning at load says why), the id memory is
  not saved. Downgrading is
  therefore safe for the newer file; this version just cannot keep settings
  changes.
- Corrupt JSON and an empty file: set aside as `<file>.corrupt-<time>`, as
  before, and the run starts from defaults at the current version. A missing
  file: defaults at the current version, written at the first save. Neither
  needs a backup.
- Every save keeps the members of the file this version does not declare
  (`statefile.KeepUnknown`, at any depth of objects and maps; an array element
  keeps them while what this version knows of it is unchanged, since a
  reordered array may hold another element at that index). Map keys this
  version deleted stay deleted. The retired settings `experimental` and
  `contextualAutocomplete` are still dropped on save, on purpose
  (`config.retiredFields`).
- Logs: one info line per migrated file (`config migrated to context ids`,
  `session migrated to context ids`, with `moved`, `legacy` counts and
  whether it was saved), one per backup, one per attachment with the names
  attached. Nothing else of the files is logged.

**Downgrade.** A build from before task 3 reading migrated files: it does not
know `schemaVersion`, `knownContexts` or `legacyContexts` and looks state up by
name, so per-cluster settings, saved port-forwards, Prometheus URLs, the
startup cluster, active namespaces and open tabs appear missing until it is
upgraded again (a build from before task 1 also fails its startup reconnect,
since the stored last context is an id; tasks 1 and 2 resolve the id and
reconnect). Its first save drops `schemaVersion`, `knownContexts` and
`legacyContexts` (in the downgraded run, not in `.bak`) and keeps the id-keyed
entries. Upgrading again migrates that file again: id keys stay, names the
older build wrote move to their ids unless the id has an entry (then they
become legacy), and its backup goes to `.bak.2`; legacy state from the first
upgrade is lost unless restored from `.bak`, and ids are derived again from
paths (the same unless an id had been lengthened or re-homed). To go back for
good, copy `config.json.bak` and `session.json.bak` over the files.

**Other stored state.** Searched for anything else that embeds a context
name: `internal/config` and `internal/session` are the only state the backend
keeps per context. The OpenAPI schema cache is keyed by server URL,
`webkit-renderer.json` and plugin installs hold no context, and plugin storage
(`plugin-data/`, `plugins/<name>/`) is the plugin's own (task 7 documents that
plugins get ids). The frontend's localStorage is task 6.

**The name-keyed frontend.** Until task 6 the frontend sends and expects
context names. Rather than a second format on disk, the files hold ids and the
backend translates at one seam, using the Manager's transitional key:

- in: `Manager.StateKey(ref)` (the id `Resolve` finds, else `ref` as it is),
  through `AppService.stateKey`, at every service method that takes a
  context and touches config or session state (`ConfigService`
  per-cluster methods and `SetStartupBehavior`; `AppService.SaveUIState` tab
  contexts and `SetLastActiveContext`; `ClusterService` `Connect`,
  `Disconnect`, `SwitchNamespace`, `GetActiveNamespace`, `GetClusterInfo`;
  `MetricsService`; `VolumeBrowserService`; `Bulk`; `PluginService.InvokeCommand`);
- out: `Manager.ContextKey(id)` (the name while it resolves to that context,
  else the id) in `keyedConfig` and `keyedSession`, which rekey the
  `GetConfig` and `GetSession` snapshots;
- the port-forward manager, which hooks and the frontend still drive by name,
  stores and finds saved forwards through the same two methods (an optional
  `stateKeys` interface of its `ConnectionProvider`);
- `internal/server/realtime.go` gives the load plans each per-cluster loading
  override under the id and the transitional key, since views still name
  their context.

A reference that resolves to no context passes through unchanged, as the
Manager's own lookups do: a write for it is stored under that string (the
frontend only offers loaded contexts; task 4 makes it `CodeNotFound`). No
proto, handler or frontend file changed. The frontend's tabs of a legacy name
are not shown until they attach.

### Transitional name-based entry points

All in `internal/cluster` unless noted; the last task removes them:

1. The name branch of `Manager.resolveLocked` (every `contextRef`
   method above, `Resolve`).
2. `keyHook`: public hooks pass the key; flip to `string(id)` (task 4).
3. `contextKeyLocked`, `Connection.key` and the second publish in
   `emitTopic` (name-keyed topic aliases); removed once the frontend
   subscribes by id (after task 6).
4. The reload check that disconnects a connection whose name moved to another
   context (`reloadLocked`, `nameMoved`).
5. `Manager.NameKeyedContexts` and `ClusterService.listedContexts`
   (`internal/services/cluster.go`).
6. `KubeconfigIssues.Shadowed`, `ShadowedContext`, and the "name also used by
   an earlier file" log in `LoadKubeconfigs`.
7. Done in task 3: `Manager.Activate` reads `config.Metrics[id]`.
8. Done in task 3: `ClusterService.RemoveKubeconfigPath` forgets the state of
   every context from the path, by id (`ListContexts` by `SourcePath`).
9. `Manager.StateKey` and `Manager.ContextKey`, and their users:
   `AppService.stateKey`, `contextKey`, `keyedConfig` and `keyedSession`
   (`internal/services/contextkeys.go`) and every `stateKey` call in
   `internal/services` (once handlers pass ids, `StateKey(id)` is `id`; drop
   the calls and the outbound rekeying with task 6).
10. `portforward.Manager.configKey` and `contextName` (the `stateKeys`
    interface), until the package keys by id (task 5).
11. The second key of each loading override in `internal/server/realtime.go`
    (`loading`), until views key by id (task 5).

### Starting points

**Task 3, config and session migration.** Done; see "Config and session
(task 3)".

**Task 4, services and handlers.** Resolve every incoming `context` to an id
at the handler boundary (`internal/server/*_handler.go`) with
`Manager.Resolve`; an unknown reference is `CodeNotFound`. Config and session
state is already by id (task 3): with ids coming in, the `stateKey` calls in
`internal/services` become identity and can go (item 9), but `GetConfig` and
`GetSession` must keep their outbound rekeying until task 6. Services then
work in ids only: volume browser and helm caches (`HelmService.getterFor`
already works by id through `ResolvedClient`); `GetClusterInfo` via
`LookupContext` (it still matches by name). `forgetContexts` already forgets
by id. Flip `keyHook` to pass the id: after that `portforward` and `helm`
hooks receive ids, and `AppService.Startup`'s reconnect, which passes
`ContextKey(last)`, can pass the id. Plugin cluster events:
`{"context": id, "contextName": name}` (`ClusterService.forgetContexts`
disconnects by the key so that today's payload stays a name). Keep green:
handler tests, `internal/services/contextkeys_test.go`, and the frontend,
which still sends names until task 6 (`Resolve` takes both).

**Task 5, realtime and topics.** Resolve `SourceKey.Context` to an id where
a session opens a view (`internal/server/realtime.go`), so stores, sources
and view keys are per id; `RealtimeInfo` and `RealtimeConnector` already
take either and notify under both. `derived.Update` in
`internal/server/realtime.go` then sees ids. Port-forwards
(`internal/portforward/manager.go`): key by id, topics `portforward:{id}:…`;
saved forwards are already stored by id, so drop `configKey`/`contextName`
(item 10). Load plans: drop the transitional key in `loading` (item 11).
`deps.Drain.OnChange(contextName, node)`: ids. Keep green: the
`internal/realtime` and `internal/server/realtime_*` tests.

**Task 6, frontend.** Key `clusterStore` maps, tabs, panels, command palette
and `lib/realtime` stores by `id`; show `displayName`; send ids in every RPC
`context` field (accepted now); subscribe to `status:${id}:connection` and
the other manager topics by id (already published). Routes `/c/<id>/…` and
`/settings/clusters/<id>`; an old `/c/<name>/…` redirects when exactly one
listed context has that name. Then switch `ClusterService.listedContexts` to
`manager().ListContexts()` (one line, `internal/services/cluster.go`) so that
same-named contexts appear. Read `GetConfig` (`clusters`, `metrics`,
`portForwards`, `startupCluster`) and `GetSession` (`connectedClusters`,
`lastActiveContext`, `activeNamespaces`, `openTabs[].clusterContext`) by id
and send ids in `SaveUIState`, `SetStartupBehavior` and the per-cluster
config RPCs, then remove `keyedConfig`/`keyedSession` (item 9) in the same
change: the files are already by id. localStorage keys that embed a context
name need the id too. Keep green: `pnpm check`, `pnpm test`, the browser
checks (task 8 updates them).

**Task 7, plugins.** `internal/plugin/host_api.go` (`setScope`, every
`contextName` argument) and `watch.go`: resolve with `Manager.Resolve`; when
the reference is not an id (`ref != string(id)`), log a deprecation warning
naming the plugin. Events carry `context` = id and `contextName`.
`PluginService.activeContext` (`internal/services/plugin.go`) returns
`c.Name` of the first connected context; return the id, since
`ListContexts` can now hold two contexts of one name. SDK types in
`packages/`, `docs/PLUGIN_ARCHITECTURE.md`.

**Task 8, fake cluster and browser checks.** The fake cluster's context is
`FAKE-synthetic-cluster`, written by `synthetic.WriteKubeconfig` from
`cmd/fakecluster.go` into a temporary path, so its id differs per run.
With `--fake-cluster-state` the kubeconfig is `<state>/kubeconfig`, so the id
is stable per state directory. `e2e/browser.mjs` addresses it by name: `CTX`,
`LIST = /c/${CTX}/…` and the settings route; look the id up once (the
ListContexts RPC, by `name`) and use it in routes and topics once task 6
keys by id. The check that writes `clusters[CTX]` into `config.json` already
follows task 3: it writes the old format on purpose (so it exercises the
migration and the backup) and reads the override back under the id it finds
in `knownContexts`. Today the other checks pass on name resolution.

**Task 9, cleanup.** Remove the transitional entry points above; the
`shadowed` list of `ListKubeconfigIssues` and its frontend use
(`KubeconfigIssues.svelte`, `ClusterSettings.svelte`, `cluster.svelte.ts`
and their tests); keep file and context errors. Then names resolve nowhere:
an unknown reference is an error.

## Decisions for the owner

1. Identity: a stable opaque id per (source, context), with the context name for display only? **Recommended: yes (option A).**
2. When a kubeconfig file moves or is renamed, should its contexts keep their ids (and settings) by matching name, server and user against contexts whose source is gone? **Recommended: yes.**
3. How should two contexts with the same name be told apart in the UI? **Recommended: append the file name only when names collide (`prod · work.yaml`).**
4. State stored under a name that is not loaded at upgrade time: keep it and attach it when exactly one context of that name appears? **Recommended: yes; never attach on ambiguity.**
5. Plugin API: accept context names next to ids for one release? **Recommended: yes, with a deprecation warning.**
6. URLs: `/c/<id>/…` only, with old name URLs redirected while the name is unique? **Recommended: yes.**
7. Split kubeconfigs work when the reference is unambiguous (built: a cluster or user missing from the context's file comes from the only other file that defines it; ambiguity is an error). Keep it that way in the id design, with the id taken from the context's own file only? **Recommended: yes.**
