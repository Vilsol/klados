# Kubeconfig context identity

Status: **approved by the owner on 2026-12-14, "all as recommended"** (decisions 1 to 7 at the end, option A). Tasks 1 to 3 are built (2026-12-15), and the findings of their independent review of the same day (B1, M1 to M12, doc mismatches D1 and D2) are fixed; tasks 4, 5 and 7 are built (2026-12-15, "Services, handlers and realtime (tasks 4 and 5)", "Plugins (task 7)"); tasks 6 and 8 are built (2026-12-15, "Frontend (task 6)", "Fake cluster and browser checks (task 8)"); task 9, the cleanup, is built (2026-12-15, "Transitional name-based entry points"), with the last review's leftovers (D1, G1, the stray-hold log line, the model's oracle, display names in errors, read-only exec on the server). **All tasks are built**; "Contract as built" below describes the code. One review fix narrows an approved decision and is marked **owner may reverse** ("Legacy attachment"). Stage D of `docs/DEFAULT_ENGINE_PLAN.md` has landed.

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
| Cluster manager | **by id since task 1**; names resolve nowhere since task 9: connections, discovery, permissions, health | `internal/cluster/manager.go`, `health.go`, `permissions.go`, `realtime.go` |
| Config (`config.json`) | **by id since task 3** (a held name keeps its state under the name, see "Held names"): `clusters.<ctx>` (prefs, metrics, column prefs, saved filters, realtime loading), `metrics.<ctx>`, `portForwards.<ctx>`, `startupCluster` | `internal/config/config.go`, `resolve.go`, `migrate.go` |
| Session (`session.json`) | **by id since task 3**, as config: `connectedClusters[]`, `lastActiveContext`, `activeNamespaces.<ctx>`, `openTabs[].clusterContext` | `internal/session/session.go`, `migrate.go` |
| Event topics | **published under the id since tasks 1, 4 and 5**, and only under the id since task 9: `status:{ctx}:connection`, `discovery:{ctx}:…`, `metadata:{ctx}:cluster`, `cluster:{ctx}:permissions`, `portforward:{ctx}:…`, `drain:{ctx}:…`, `metrics:{ctx}:capabilities`, `volumebrowser:orphans:{ctx}` | `internal/cluster`, `internal/services`, `internal/portforward`, frontend stores |
| RPCs | **checked at the handler boundary since task 4**; a name is `CodeNotFound` since task 9: every request with a `context` field (cluster, resource, logs, exec, helm, metrics, port-forward, volume browser, drain, schema, realtime) | `proto/klados/v1/*.proto`, `internal/server/contextref.go`, `internal/server/*_handler.go` |
| Realtime engine | **by id since task 5**: `realtime.SourceKey.Context`, view keys | `internal/realtime/…`, `internal/server/realtime.go`, `internal/cluster/realtime.go` |
| Routes | **by id since task 6**: `/c/<id>/…`, `/settings/clusters/<id>`; an old name URL redirects while one listed context has the name | `frontend/src/lib/components/ContextGate.svelte`, `frontend/src/lib/stores/context-refs.ts` |
| Frontend state | **by id since task 6**: `clusterStore` maps, tabs, panels, command palette, topics, plugin hosts | `frontend/src/lib/stores/*`, `frontend/src/lib/realtime/*`, `frontend/src/lib/plugins/*` |
| Plugins | **by id since task 7** (an unambiguous name accepted for one release, with a warning): host API `context` argument and scope, cluster event payloads `{"context": id, "contextName": …}`, watches | `internal/plugin/host_api.go`, `contexts.go`, `watch.go`, `internal/services/plugin.go`, SDK types |
| Helm | `--kube-context` plus the context's source file | `internal/services/helm.go` (`getterFor`) |
| Fake cluster | context name written into its kubeconfig; **the browser checks look the id up since task 8** | `internal/realtime/synthetic/kubeconfig.go`, `cmd/fakecluster.go`, `e2e/` |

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
| 4 | **Done.** Service and handler layer: contexts resolved to ids at the handler boundary, hooks with ids, cluster event payloads with `contextName`, helm getter by id | `internal/services/*.go`, `internal/server/*_handler.go` | 3 |
| 5 | **Done.** Realtime engine and hub topics keyed by id (mostly pass-through, tests); port-forwards and drain by id | `internal/realtime/`, `internal/server/realtime.go`, `internal/portforward/` | 3 |
| 6 | **Done.** Frontend: routes by id, stores keyed by id, display names in header, sidebar, tabs, breadcrumbs, command palette, settings; old deep links resolved by unique name; the RPC lists every context | `frontend/src/routes/`, `frontend/src/lib/stores/`, `frontend/src/lib/realtime/`, `frontend/src/lib/paths.ts`, components; `ClusterService.listedContexts` | 6 |
| 7 | **Done.** Plugins: id in host API and events, name accepted when unambiguous, SDK types, `docs/PLUGIN_ARCHITECTURE.md`; with it, read-only mode refuses plugin writes | `internal/plugin/`, `internal/services/plugin.go`, `sdk/`, `schemas/` | 4 |
| 8 | **Done.** Fake cluster and e2e helpers look contexts up by name, then use the id | `internal/realtime/synthetic/`, `cmd/fakecluster.go`, `e2e/` | 2 |
| 9 | **Done.** Remove the "hidden context" reporting (keep file and context errors) and every transitional name-based entry point (list in "Contract as built") | `internal/cluster/`, `internal/services/cluster.go`, `frontend/src/lib/components/KubeconfigIssues.svelte`, `frontend/src/routes/settings/ClusterSettings.svelte`, `frontend/src/lib/stores/cluster.svelte.ts` | 2 |
| | **Total** | | **30** |

Tasks 1 to 9 are done. The list pipeline that stage D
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
   derivation would give another. An id is handed out once per load: a
   memory that holds one id twice (hand-edited, merged or restored
   `config.json`) keeps the first entry and drops the others.
2. Re-homing (below).
3. Otherwise the derived id. A derived id already taken (by a context of this
   load, or by a remembered context that is kept: of a held file, retired, or
   an orphan) grows by 6 hex digits (16, 22, ... 64) until it is free; the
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
  listed, or the file does not exist).
- A source is **held** when it is broken, or when it loaded but none of the
  contexts remembered of it loaded (read empty, or half written, in the
  middle of a rewrite: `clientcmd` reads an empty file as an empty config,
  without error). What is remembered of a held source is kept as it is and
  its ids stay reserved, so a file read empty or unparsable in the middle of
  a rewrite never loses its ids or gives them away. A rewrite read half
  written that still parses and still holds some of the remembered contexts
  is not held: the missing ones are retired (below), so they get their ids
  back when they reappear in that file, but a retired context is never
  re-homed. The hold ends with the first load in which any remembered
  context of the file loads. A context kept while its file loads without it
  is marked `emptied`: if the file then goes away (the user emptied it on
  purpose and deleted it), its contexts were deleted, not moved, and are
  retired instead of becoming orphans. A file the user empties and keeps
  empty keeps its contexts remembered for as long as it stays empty.
- An **orphan** is a remembered context, not retired, whose source is gone.
  A **new** context is a loaded (source, name) that is not remembered.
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
- A context removed from a file that still loads (not held) is **retired**:
  never re-homed later (it was deleted, not moved), and remembered only while
  settings or session state is stored under its id (`ContextMemory.StoredIDs`),
  so that its id stays reserved. Another context whose derived id it is (one
  that appears at the path a re-homed id was derived from) gets a lengthened
  id instead of the deleted context's settings. Settings are never deleted
  automatically; a retired context whose state is gone is forgotten. A path
  the user removes (`RemoveKubeconfigPath`) is retired first
  (`Manager.ForgetSource`), so its contexts are never re-homed either: removal
  already deletes the settings of its loaded contexts. A path whose file is
  still listed another way (a symlink, `a.yaml` and `./x/../a.yaml`,
  `$KUBECONFIG` and an added path) stays loaded, so removing it forgets
  nothing (`cluster.KubeconfigListed`, by canonical source).
- Orphans stay remembered until they are re-homed or their file comes back,
  with one exception that keeps the memory from growing with every
  fake-cluster run and temporary kubeconfig: an orphan nobody claims is
  forgotten when nothing is stored under its id and the id is the one its own
  (source, name) derives (if that file comes back, it derives the same id;
  nothing is lost). Orphans with stored state, and re-homed or lengthened
  ones, never expire. While a name is held, every remembered context of that
  name counts as having stored state (`StoredIDs`), so that a missing file's
  context of the name stays remembered and the name stays pinned to it
  (review N1, "Held names").
- **Risk (decision 2, approved).** Re-homing matches by name, server URL and
  user entry name, which distinct clusters can share: every k3s and Rancher
  Desktop install is `https://127.0.0.1:6443` with user `default` and context
  `default`, and minikube uses a fixed triplet too. When such a file
  disappears and another such cluster's file appears, even months later, the
  new cluster takes the old one's id and settings (prefs, read-only guard,
  saved port-forwards, the startup cluster). An orphan is not re-homed on any
  ambiguity, and a re-homed connected context is disconnected, but nothing
  else tells the two apart. Owner's call whether to give orphans a last-seen
  time and an expiry, or to re-home saved port-forwards disabled as legacy
  attachment does.

**Memory.** The Manager holds what it knows as `[]cluster.KnownContext`:

```go
type KnownContext struct {
	ID      ContextID `json:"id"`
	Source  string    `json:"source"`            // canonical path
	Name    string    `json:"name"`
	Server  string    `json:"server,omitempty"`  // resolved API server URL
	User    string    `json:"user,omitempty"`    // user entry name
	Retired bool      `json:"retired,omitempty"` // removed, kept only to reserve its id
	Emptied bool      `json:"emptied,omitempty"` // kept while its file loads without it
}

type ContextMemory interface {
	LoadKnownContexts() []KnownContext
	SaveKnownContexts([]KnownContext) error
	StoredIDs() map[ContextID]bool // ids that config.json or session.json keeps state under
}

func (m *Manager) SetContextMemory(mem ContextMemory) // before the first LoadKubeconfigs
func (m *Manager) ForgetSource(path string)           // retires the file's contexts
func (m *Manager) SourceContexts(path string) []ContextID
func (m *Manager) Remembers(id ContextID) bool
func (m *Manager) Blockers(name string) []FailedSource // failed listed files before name's first definer
func (m *Manager) Pin(name string) (id ContextID, loaded, ok bool) // the context a held name belongs to
func (m *Manager) SetHeldNames(held func(name string) bool)
func KubeconfigListed(path string, extraPaths []string) bool
```

Every loaded context is remembered (not only re-homed ones: an orphan has to
be known from the run before), plus the orphans, the entries of held files
and the retired contexts, within the limits under "Re-homing". A load that
changes what is remembered (in any order: a reorder alone saves nothing)
calls `SaveKnownContexts`; `StoredIDs` is read before each load, outside the
Manager's lock. Without a memory set (tests), re-homing works within one
process only, and every id counts as having stored state.

It persists in **`config.json` as `knownContexts`**, an array of exactly the
JSON above. Ids are only meaningful together with the settings keyed by them,
which live in `config.json`; kept together, a copied or restored
`config.json` re-homes onto the new machine's files by name, server and user.
`internal/config` cannot import `internal/cluster` (the dependency runs the
other way), so it declares `config.KnownContext` with the same JSON;
`services.configMemory` (`internal/services/contextkeys.go`) adapts it to
`cluster.ContextMemory` (`SaveKnownContexts` through `Config.Update`;
`StoredIDs` from `clusters`, `metrics`, `portForwards`, `startupCluster`,
the session's `connectedClusters`, `lastActiveContext`, `activeNamespaces`
and tab contexts, and the remembered contexts of every held name), set in `AppService.Startup` before `LoadKubeconfigs` (task
3). `GetConfig` never returns `knownContexts` or `legacyContexts`: they hold
kubeconfig paths and API server URLs and are not the frontend's.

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

Every Manager method that took a context name takes a **context id**
(`contextRef string`; since the cleanup, task 9): `Connect`, `Disconnect`,
`Activate`, `Deactivate`, `IsActivated`, `GetConnection`, `ServerURL`,
`ResolvedClient`, `Get/SetMetricsCapability`, `ListNamespaces`,
`Create/DeleteNamespace`, `DiscoverResources`, `HasScaleSubresource`,
`CheckAccess`, the `RealtimeInfo` methods and `RealtimeConnector.API` and
`Changed`. A context name resolves nowhere: it is an unknown reference,
reported missing like any other (test connections injected under any key
keep working). Names are looked up only by the migration, held names,
legacy attachment and the plugin host's deprecated name input, with
`ResolveName` (a name means the first context of that name in load order,
exactly the context it meant before ids) or by listing. `Connection`
carries `ID` and `Name`.

```go
func (m *Manager) Resolve(ref string) (ContextID, bool)            // is ref the id of a loaded or connected context
func (m *Manager) ResolveName(name string) (ContextID, NameMatch)  // NameUnique, NameAmbiguous (first in load order), NameUnknown
func (m *Manager) LookupContext(id ContextID) (KubeContext, bool)
func (m *Manager) ListContexts() []KubeContext                     // every context, load order
func (m *Manager) StateKey(id string) string                       // the id, or its held name ("Held names")
func (m *Manager) ContextOfStateKey(key string) (ContextID, bool)  // the reverse: an id, or a held name's first context
func (m *Manager) NameOf(id string) string                         // the kubeconfig name (plugin payloads)
func (m *Manager) DisplayName(id string) string                    // KubeContext.DisplayName, for messages
```

Load order: sources in precedence order (`$KUBECONFIG`'s list or
`~/.kube/config`, then the added paths and imports in config order), each
file's contexts by name; the in-cluster context last.

**Migration (task 3).** After the first `LoadKubeconfigs` of the new
version, for each name stored in `config.json` or `session.json`, call
`ResolveName(name)`. `NameUnique` and `NameAmbiguous` both return the
first context of that name in load order, the one that owned the state
before ids, so the state moves to that id. That holds only if no file that
the old version loaded *ahead of* that context is missing now: a listed file
that did not load (or loaded empty) and comes before the name's first
definer may define the name and be its owner (`Manager.Blockers`). Such a
name is **held**: its state stays under the name, in effect for the context
the name resolves to, exactly as before ids, until nothing blocks it (see
"Held names"). A failed file after the first definer cannot have owned the
name, so it never holds it. `NameUnknown` keeps the state as legacy state;
on later loads it is attached only when `ResolveName` says `NameUnique`
(decision 4), never on `NameAmbiguous`.
Built as described in "Config and session (task 3)"; later loads reach it
through `Manager.OnLoad(func())`, which runs after every `LoadKubeconfigs`
(the first, the watcher reload and the three ClusterService mutations).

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
  `RemoveKubeconfigPath`, `ImportKubeconfigContent` return): every context,
  `Manager.ListContexts`, in load order (`ClusterService.ListContexts`).
  No proto changed: the list rides as JSON bytes.
- **`kubeconfigs:updated`** (emitted by the watcher reload): the full
  `Manager.ListContexts()`. The frontend uses it only as a trigger.
- **`ListKubeconfigIssues`**: `{"errors": [...]}`. The `shadowed` list
  (contexts whose name resolved to an earlier file's context) is gone with
  the cleanup: every context is listed, none is hidden. Errors are as
  before, except that a listed file that did not load says so while it
  holds context state back ("Holds in the issues report").
- **Event topics** the Manager emits (`status:{ctx}:connection`,
  `metadata:{ctx}:cluster`, `metrics:{ctx}:capabilities`,
  `discovery:{ctx}:resources`, `cluster:{ctx}:health`,
  `cluster:{ctx}:permissions`): published under the **id** only
  (`emitTopic`); the name-keyed aliases are gone. The services' topics too.
- **Hooks** (`OnConnect`, `OnDisconnect`, `OnRecovery`, `OnInfoChange`):
  receive the **id** (`idHook`). `RealtimeInfo` and `RealtimeConnector` use
  internal id hooks; `RealtimeInfo.OnChange` subscribers are called with the
  id.
- **`ReloadKubeconfigs`** and the watcher's `onChanged` return ids.

A load that changes which context a name means (the load order changed)
leaves connections alone: they are keyed by id, and nothing addresses them
by name. The exception is a context whose held state moves away ("Held
names", review X1): it is disconnected.

**Reloads and connections.** A load takes every connection it drops out of
the Manager in the same critical section that puts the new contexts in
place, and only then runs their disconnect hooks: no lookup in between
reaches a connection whose id is gone or whose context, cluster or user now
comes from another file. `Connect` checks after dialling, under the lock,
that the context still has the definition it dialled with; a reload in
between makes it dial again (up to three times, then an error). The startup
reconnect (`AppService.reconnectLast`) retries by the stored key: an id, or
a held name's (the session's last context of a held name is the name),
which connects the first context of the name through
`Manager.ContextOfStateKey`, as before ids.

### Config and session (task 3)

Code: `internal/config/migrate.go`, `internal/session/migrate.go`,
`internal/statefile/` (ordered JSON objects, `KeepUnknown`, `Backup`),
`internal/services/contextkeys.go` (migration wiring and the held-name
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
loaded context had is in `legacyContexts`, by that name, each value exactly
as it was stored; a held name keeps its state under the name in the maps
themselves, and `config.json` lists the held names, for both files, in
`heldContextNames`:

```json
"legacyContexts": {"old-name": {"cluster": {...}, "metrics": {...}, "portForwards": [...], "startupCluster": true}}   // config.json
"legacyContexts": {"old-name": {"connected": true, "lastActive": true, "activeNamespace": "ns", "openTabs": [{...}]}}  // session.json
"heldContextNames": ["prod"]                                                                                           // config.json
```

**When.** `AppService.Startup`: `SetContextMemory(configMemory)`, the first
`LoadKubeconfigs`, then `migrateContextState`, then `Manager.OnLoad` registers
the legacy attachment for later loads; the startup reconnect reads
`lastActiveContext` after the migration and attachment (an id; it connects
by the id). Each file migrates on its own: `PendingContextKeys` lists the
names a version-0 file stores; every one is resolved before either file
changes (outside their locks):

- a key that is already the id of a loaded context stays (a file an older
  version wrote after a downgrade has both); so does a key of an id's form
  (`cluster.LooksLikeID`: `k` and 10, 16, ... 64 hex digits) that no loaded
  context has as its id or name: an id whose context's file is missing at
  that start, after an older build dropped the id memory (review D1). It is
  inert until a context has that id again;
- `ResolveName`: `NameUnique` and `NameAmbiguous` (first in load order) move
  to the returned id, unless the name is blocked (`Manager.Blockers`: a
  listed file that did not load, or loaded empty mid-rewrite, comes before the name's
  first definer); a blocked name is held (below) and a warning names it.
  `NameUnknown` becomes legacy state. The in-cluster context resolves only
  where it is available; elsewhere its state is legacy.
- When the id already has an entry in the same map (the downgrade case), that
  entry stays and the name's becomes legacy: nothing is overwritten.
- An open tab of a legacy name leaves `openTabs` for
  `legacyContexts.<name>.openTabs`; `activeTab` follows the tab it pointed at,
  or keeps its place (clamped) when that tab left. Tabs without a context stay.
- The keys move in the JSON itself (`statefile.Object`, members keep their
  order), so the migration never drops a member the structs do not know.

**Held names** (`services.AppService.migrateContextState` and
`settleContextState`; review finding S1). A **failed source**
(`cluster.FailedSource`) is a listed kubeconfig (an added path, an import, a
`$KUBECONFIG` entry, a broken `~/.kube/config`) that is missing, cannot be
read, or loads **empty** (no contexts, clusters or users) in the middle of a
rewrite: while contexts of it are remembered (the id memory keeps them as
`emptied`), or right after a load found it missing or broken (a file
created by truncating and writing; review N1, R3). A missing
`~/.kube/config` while `$KUBECONFIG` is unset is not one, and neither is a
file that is simply empty (a touched `~/.kube/config`): it holds nothing and
is no kubeconfig problem. That makes an empty file at the very first start a
limit, like an unlisted one below: nothing is remembered of it yet.
`Manager.Blockers(name)` lists the failed sources before the name's first
loaded definer in load order (every failed source for a name no file
defines).

- What a held name keeps: everything keyed by it stays under the name in
  both files, unmoved and uncopied (`clusters`, `metrics`, `portForwards`,
  `startupCluster`; `connectedClusters`, `lastActiveContext`,
  `activeNamespaces`, tab contexts). Held-ness is one fact: `config.json`
  lists every held name in `heldContextNames`, written in the config
  migration's own atomic write (for the names either file stores state
  under; review F1), the services keep it as the lock-free set `StateKey`
  consults, and both files release by it (review R1: a list per file let a
  write land in a file that never listed the name, and stay there).
- Self-healing (review F1, F2): on every load, before anything else, state a
  migrated file keeps under a key that is neither a context id (loaded or
  remembered) nor a held name (`config.ContextKeys`, `session.ContextKeys`:
  the per-context maps, `connectedClusters`, `lastActiveContext`; not the
  free-text startup cluster or the frontend's tabs; a key of an id's form
  counts as an id) is added to the held list, and the normal rule then
  holds or releases it. An interrupted first start, a failed write, or a
  `config.json` restored from `.bak` or replaced by an older copy can leave
  such state; it is never ignored, so the guards and the settings page
  always read the same entry. Tested with the name in both files
  (`TestCrash_NameKeyedStateWithoutAList`) and in `config.json` alone
  (`TestCrash_NameKeyedStateInTheConfigAlone`, review G1, which kills
  mutant R04: reconciling the session's keys only).
- The session never runs ahead of the list: `session.json` migrates only
  once `config.json` has durably recorded the migration (`Config.Writable`;
  else it stays at version 0 and migrates at a later start), and a release
  writes `config.json` first and `session.json` only after; a config release
  that cannot be saved changes nothing, in memory either. A crash between
  writes therefore leaves either nothing done or the config ahead, which the
  next start completes. Tested by cutting the first start and a release
  before each of their writes (`statefile.SetBeforeWrite`,
  `TestCrash_EveryWriteOfTheFirstStartAndARelease`) and with a config
  directory that cannot be written (`TestF2_*`).
- Pinned (review N1): a held name belongs to one context, the one it is
  **pinned** to (`Manager.Pin`): the name's context in the first listed file
  known to define it, a file that loads by what it defines now, a file that
  failed (missing, broken, emptied mid-rewrite) by the id memory, which keeps
  every remembered context of a held name (above, "Re-homing"). A failed
  file the memory knows nothing of (never loaded by this build) is passed
  over, as before. So a file caught half-written, missing or empty never
  hands the name on to the next file that defines it: before this fix
  `[a.yaml missing, b.yaml prod, c.yaml prod]` with b.yaml caught
  half-written placed prod's held state on c, and prod's enabled forward,
  set up for b's cluster, started against c when c connected. Now the name
  waits, pinned to b's context, which is not loaded, and is in effect for
  no context until b loads again or the hold ends. The pin moves only when
  what is listed changes: an earlier file loads and defines the name (then
  the hold ends), a file loads without it, or the list is reordered or
  edited; each is a kubeconfig change, which the disconnect rule below
  covers. When nothing blocks the name any more, the pin is the name's first
  context in load order, so the release goes to the context the name was
  pinned to.
- In effect by name: `Manager.StateKey` (given, through
  `Manager.SetHeldNames`, the context each held name's state is in effect
  for, a lock-free map the services keep, `AppService.placeHeld`) returns
  the name, not the id, for that context (the held name itself passes as it
  is). After every load the services place each held name on the context
  it is pinned to, while that context is loaded and **unless it has settings
  of its own under its id** in `config.json` (cluster preferences, a
  Prometheus URL, saved forwards, the startup cluster): a context the user
  configured on its own keeps its own settings (review R1). Session state
  (namespace, connection) does not count as settings of its own: a release
  a crash cut between the two files leaves the session's part under the id,
  and the held settings, read-only included, must still apply. A held name
  placed on no context is in effect for none: its state waits for the
  release, and nothing starts from it: no saved forward, no startup
  reconnect (it connects only the context the name is placed on, else
  fails), no startup cluster (nothing acts on that one).
  Where it is placed, every reader sees the held entry for that context, as
  the old build did: the read-only guard (with the context's own setting,
  next point), `GetResolvedPrefs`, `GetConfig` and `GetSession` (the name passes out as itself;
  `heldContextNames` in `GetConfig` lists only the held names placed on a
  context, so the frontend reads the same entry the guards do), saved
  port-forwards (the port-forward manager keys by `StateKey` and maps back
  with `ContextOfStateKey`), the Prometheus URL (`Manager.Activate` reads by
  `StateKey`), loading overrides and the startup reconnect (the session's
  last context is the name, which connects the name's context through
  `ContextOfStateKey`). Every write for that context goes to the held entry
  (`writeKey` returns the name), so an edit made during the hold is part of
  what moves when it ends, in whichever file it lands; a context with
  settings of its own is written by id.
- Placed at once (review N3): the services place the held names again
  after every state write (`Manager.OnStateWrite`, which runs after
  `WriteState` and outside its lock, `AppService.replaceHeld`), not only
  after a load. So when the user resets the settings of the context a held
  name is pinned to (`DeleteClusterPrefs`, removing its last saved
  forward), the held state is in effect for it from that moment, and never
  at some later, unrelated kubeconfig reload, which before this fix also
  disconnected it with a notice blaming the kubeconfig. Placing changes no
  guard (next point), so nothing is disconnected and no notice is sent;
  nothing starts either (saved forwards start on connect).
- The guard during a hold (review N2): **the context a held name is pinned
  to is read-only whenever its own settings or the held entry resolve to
  read-only; every other context follows its own settings alone.**
  `AppService.ReadOnly` is `own || held` for the pinned context, whether the
  held state is in effect for it or it keeps settings of its own (before
  this fix a context with any setting of its own, even a display name,
  dropped the held flag until the release). Own resolves the context's
  entry under its id with the global setting as default, so a held entry's
  explicit `readOnly: false` no longer lifts the global setting during a
  hold; it applies when it moves in at the release (and a connected context
  that the release leaves writable is disconnected, below). The guard does
  not depend on where the held state is in effect, so no change of
  placement changes it. Every guard reads it (the server's interceptor,
  bulk, plugins, exec, the volume browser), and `GetResolvedPrefs` returns
  it, so the header's lock and every write button agree with the server;
  the cluster settings page still shows the context's own toggle. The old
  promise "no setting is less protective during a hold than in the old
  build" is not true any more, and is not claimed: the old build applied a
  held entry to the first context of the name that loaded, and this build
  does not when that is not the context the name is pinned to (a file
  before it failed), so that context runs under its own settings only.
- Serialised: every state write computes its key and writes under it inside
  `Manager.WriteState` (the services' `writeState` and `inState`, the
  port-forward manager's saved forwards), and the end of a hold (both files
  and the held set) and the forgetting of a removed file's state run inside
  `Manager.ChangeHeldState`; so no write lands under a name between the
  move and the held set's change (review R4). Lock order: the state lock,
  then a file's lock; never the reverse.
- When it ends: after every load, a held name that nothing blocks any more
  (its earlier failed files load, or the user removes the path) is released
  (`releaseHeld`) to the first context of the name in load order, file by
  file. In a file where that context has no state of its own, the held
  entry moves in by the migration's full rule: startup cluster, connection,
  last active context, tabs and enabled forwards included (it ran under the
  held entry during the hold). In a file where it has state of its own, it
  keeps its own and the held entry becomes legacy state under the name,
  which attaches by decision 4 (only into what the id lacks, forwards
  disabled, never a startup cluster or a connection); the held entry's
  read-only flag carries over first (`config.CarryReadOnly`), so nothing
  protective is lost (review S-c). Before R1 the held entry always won and
  the id's went to legacy state, which could turn a context's own read-only
  setting off. Per file, so that a release a crash cut between the two
  files completes at the next start. A name no file defines becomes legacy
  state. Its name leaves `heldContextNames` (once: a released name is never
  moved again). Each name ends on its own, when its own blockers clear.
- A connection never outlives the guard it was made under (review X1, made
  symmetric for R1). After every load, `settleContextState` compares, for
  every connected context, the read-only guard before the load's changes to
  what is held with the guard after them (and after legacy attachment); a
  context that was read-only and no longer is (its held name came to be
  pinned to another context, a release moved a writable setting in, legacy
  state attached a writable setting; a writable held state coming to apply
  cannot lower it, N2) is disconnected through
  `ClusterService.Disconnect` (session, klados's volume browser pod,
  plugins' `cluster:disconnected`), with a warning log and an `app:notice`
  event the frontend shows as a toast naming the cluster. A context the
  load made read-only stays connected, and work in progress on it stops
  (below, "Turning read-only on stops work in progress"). It reconnects on
  request, under the state that applies now. Tests:
  `TestHold_ConnectedContextLosingTheHeldStateDisconnects`,
  `TestHeld_ReloadThatLowersTheGuardDisconnects` (both directions),
  `TestHeld_OwnStateIsNeverShadowed`, `TestHeld_OwnWritableStateIsNotTakenOver`,
  `TestHeld_ReleaseKeepsOwnStateAndCarriesReadOnly`,
  `TestHeld_DisconnectGoesThroughTheClusterService`; the pin, the guard and
  the placement after writes: `TestHeld_PinnedToItsFile` (half-written and
  missing), `TestHeld_StartupReconnectOnlyToThePinnedContext`,
  `TestHeld_ReadOnlyIsOwnOrHeld`, `TestHeld_ResetPlacesTheHeldStateAtOnce`,
  `TestIssues_LegacyStateOfANameTwoFilesDefine`.
- Removing a file in the app (`RemoveKubeconfigPath`) deletes, besides its
  contexts' state by id, the held state of a name that means one of its
  contexts (the name's first context, placed or not), from both files and the list, as
  the old build deleted the name's settings: it never passes to the next
  context of that name (review R2).
- A hold can last forever (a stale `$KUBECONFIG` entry or added path ahead
  of the name). That is harmless: the state is in effect by name, as in the
  old build. The issues report explains it (below).
- Limit (review N1): a file the old build loaded but that is **not listed at
  all** in this launch (`$KUBECONFIG` set in a shell, klados started from
  the desktop launcher) cannot be detected at the first start: there is no
  memory of it yet. Its names migrate to the first context that loads, as
  if it never existed. The same holds for a first file that is empty at the
  very first start (above). `config.json.bak` and `session.json.bak` hold
  the state as it was.
- Checked by a model: `internal/services/contextstate_model_test.go` drives
  the real services through seeded random sequences: kubeconfig files in
  added paths and in `$KUBECONFIG` appearing, disappearing, emptied,
  broken, reordered, moved (re-homed) and gaining or losing names;
  restarts; a restart after one state file lost a step's writes; writes for
  a name's visible context and for any context, by id (read-only,
  Prometheus URL, forward, namespace, startup cluster), and by a held name
  itself; removal in the app; older-build runs that write by name. Its
  oracle is the old name-keyed build (maps by name, first in load order
  wins): after every step, what the frontend observes for each name's
  visible context (`GetConfig` and `GetSession` under its state key, and
  the effective read-only, Prometheus URL, forward and namespace the
  backend acts on) must equal the old build's. Where ids deliberately
  differ, it asserts what the design says instead of skipping: when a name
  comes to mean another context, that context shows exactly the state it
  had when last observed (every context's own state is recorded at each
  check), the previous context keeps its own, and the oracle continues
  from there; when a hold ends, the fields the held entry lacks show the
  id's own values; after an older build's run, this build shows the id's
  state again; legacy state that attaches shows as it attached (a forward
  disabled). What it still skips, each recorded where it starts:
  conservative legacy attachment, an older build's edit yielding to the
  id's entry, an id an older build made re-derive (re-homed or lengthened
  ids), and a config.json older than session.json; and the startup
  cluster when its name moves to another context. That is 3.6% of the
  old-build comparisons in a default run, 3.4% over 2000 sequences
  (before the review of 2026-12-15: 42%, most under "state follows its
  context" and "an older build cannot see state by id", which hid D1: the
  stronger oracle fails seeds 18, 50 and 193 without the D1 fix). It found
  no other fault in the code; it found gaps of the model itself (legacy
  state attaching to a name's new context, a hold's end lost in a crash),
  whose seeds stay as regression cases. It also checks the stored
  state exactly against a reference of the design (no key outside ids,
  held names and legacy state), ids against their derivation (re-homing
  and lengthening included), the failed sources against its own
  empty-file rule, the settings page against the guards, and the issues
  report against the held names. 300 sequences in every test run (about
  80 s), `-model.runs=N` for more (2000 pass); failing seeds stay as
  regression cases. Since R1 a second generator (its regression seeds;
  the older ones keep the first, `-model.seed=N` runs one with each) also
  connects contexts and makes the first file of a held name that another
  file defines fail to load or drop the name and come back, in either
  order, and asserts the promise directly after every kubeconfig change: a
  connected context is never left writable when it was connected
  read-only, a notice names only such a context, and a context with
  settings of its own keeps them (read-only may only turn on, an enabled
  forward never attaches). 2500 sequences pass. It found one fault of the
  first R1 rule, which counted session state as a context's own: after a
  release a crash cut between the two files, the session's part under the
  id kept the held read-only setting from applying (seed 843); placement
  now counts settings in `config.json` only. Since the third review a third
  generator (every random sequence; the second's regression seeds keep the
  second) also lets that file go missing or empty and resets a context's
  settings and forward (preferring a context a held name is pinned to but
  not in effect for), and the model mirrors the pin (N1), places held names
  again after every write (N3), and asserts after every step, by
  construction: only the context a held name is pinned to reads held state,
  a held name addresses no other context, and every context's guard is its
  own setting or, for the pinned context, the held entry's too (N2). The
  old-build comparison of read-only then leaves out the pinned flag, which
  is asserted on its own. Seeds 2882, 3443 and 4341, which failed at 5000
  runs, were a gap of the model, not a fault (N8): a namespace set by id on
  a context that then ran under a held name is the context's own session
  state, which the per-file release keeps, while the old build shows the
  held entry's none; the model now asserts that a released context shows
  its own values where the held entry had none, and continues from them.
  4341 reached that only through a half-written file handing the name on,
  which the pin removed. Seeds 1 to 10000 of the third generator (`-model.from` splits a
  run across processes) then failed nine sequences, all at a reset: its
  first write can put the held state in effect for the context at once, so
  its second removes the held forward, which the model's step did not
  follow (a gap of the model; the nine are regressions now). After that
  fix, 10000 sequences ran with no sequence failing. It does not generate tabs, `connectedClusters` and
  `lastActiveContext`, `~/.kube/config` and the in-cluster context,
  imports, symlinks and a file listed twice, a newer `schemaVersion`, an
  unwritable config.json (unit tests), or writes racing a reload
  (`TestHold_WriteDuringTheReleaseWaits`).

**Legacy attachment** (decision 4), at startup after the migration and after
every later load: a legacy name attaches only while `ResolveName` says
`NameUnique` and no failed source comes before that context (it may define
the name too, and may be its owner). Map entries (`clusters`, `metrics`,
`portForwards`, `activeNamespaces`) attach only where the id has no entry,
else they stay legacy. Tabs attach only at startup: a running frontend saves
its own tab list over the session, so on a reload they wait for the next
start. A pass that attaches nothing writes nothing.

**Attaching never starts anything (owner may reverse).** For legacy state
only, not for held names (which move by the migration's rule). The
conservative reading of decision 4, chosen after the review: attached state
never makes
klados connect to a cluster or open a port-forward on its own, since the
context that takes a name's state may be a cluster the user never opened
under it. So `connected` and `lastActive` (session) and `startupCluster`
(config) never attach: they are dropped when their name attaches. Saved
port-forwards attach with `enabled: false` (every other member as it was);
the user turns them on again. Settings, Prometheus URLs, active namespaces
and tabs attach as before. Reversing it is local to `config.AttachLegacy`
and `session.AttachLegacy`. Re-homing (decision 2) is unchanged and does
carry all of a context's state, see the risk under "Re-homing".

**Holds in the issues report.** For each failed source that blocks a held
name, or a legacy name whose one context comes after it,
`ListKubeconfigIssues` adds to that file's error (`services.holdNote`): the
held names ("It may define prod, dev, so their settings stay keyed by name,
as before context ids, and apply to the context each name means now"), the
legacy names that wait to attach, and what ends it: "let the file load, or
remove it from the kubeconfig list" for an added path or import; "let the
file load, or remove it from $KUBECONFIG and restart klados" for a
`$KUBECONFIG` entry; "let the file load" for `~/.kube/config`. A missing
`$KUBECONFIG` entry (which kubectl ignores) or an empty file is listed only
while it blocks something ("file not found", "the file is empty"); a
missing `$KUBECONFIG` entry after every definer is never reported. The
cluster list's issues badge shows it with no frontend change. Removing the
path reloads, and the reload ends the hold.

Legacy state of a name that two or more loaded files define never attaches
(decision 4 attaches to one context of the name only): held state that a
release turned into legacy state (the context had settings of its own),
or state of a name no file defined at the migration that two files define
now. `ListKubeconfigIssues` reports each such name (review N4) as an issue
of its first definer's file with the name as its context: "settings kept
for it from before context ids are applied to no context, since 2
kubeconfig files define "prod" (prod · b.yaml, prod · c.yaml). Keep the
name in one file only (rename the context in the others, or remove a file
from the list): they then apply to that context where it has no settings
of its own, with saved port-forwards turned off". Nothing is deleted
meanwhile; the read-only flag of a released held entry has already carried
over.

**Backups and failures.**

- Before this process first rewrites a version-0 file, by the migration or by
  any earlier save (the id memory is saved by the first load, before the
  migration), the file as it is on disk is copied to `<file>.bak`, mode 0600.
  An existing backup is never overwritten: one with the same content is
  reused (a crash after the backup), one with other content (an earlier
  upgrade) or one that cannot be read (root-owned after a `sudo klados`)
  leaves the copy to `<file>.bak.2`, `.3`, ...
- `config.json` and `session.json` keep the mode they have; a new one is
  created 0600 (before: always rewritten 0644, which widened a user's 0600).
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
  not saved. Nothing is reconciled beside it: state under a name in a
  current `session.json` cannot be held (the list is in the newer file), so
  it is left as it is, and no load logs that it holds it
  (`Config.CanHold`, `TestReconcile_NewerConfigHoldsNothing`). Downgrading is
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
paths (the same unless an id had been lengthened or re-homed). State under
an id whose context's file is missing at that upgrade stays under the id
(it has an id's form, so it is never taken for a name), and the context
gets it back, read-only guard included, when its file returns
(`TestMigrateContextState_DowngradeThenUpgradeWithFileMissing`, review D1;
before the fix it became legacy state under the id string and was lost to
the context). The model check found what the lost memory means for a
re-homed context: the old build drops the
id memory, so after the next upgrade the context gets the id its current
path derives, and a context now at its old path gets its old id, and with
it its state (one cluster's state can land on another after a downgrade, a
re-homing and an upgrade). Owner's call whether to keep the id memory in a
file older builds do not rewrite. To go back for good, copy
`config.json.bak` and `session.json.bak` over the files.

**Edits made in the old build after a downgrade.** The old build shows a
context's settings as missing, so a user who sets them again there writes
them under the name while the id still has the settings from before the
downgrade. At the next upgrade the id's entry wins and the name's, the
user's newest edits, goes to `legacyContexts.<name>`, where it never attaches
(legacy state attaches only where the id has no entry). Nothing is lost: it
stays in the file, and in `.bak.2`, and can be copied over by hand, but the
app shows the pre-downgrade settings. Changes made in the old build for a
context the id had no entry for (a context first configured there) move to
the id as usual. `internal/services/contextkeys_test.go`
(`TestMigrateContextState_DowngradeThenUpgrade`) pins this.

**Other stored state.** Searched for anything else that embeds a context
name: `internal/config` and `internal/session` are the only state the backend
keeps per context. The OpenAPI schema cache is keyed by server URL,
`webkit-renderer.json` and plugin installs hold no context, and plugin storage
(`plugin-data/`, `plugins/<name>/`) is the plugin's own (task 7 documents that
plugins get ids). The frontend's localStorage is task 6.

**The seam between references and stored keys.** Until task 6 the frontend
sent and expected context names; since task 6 it sends ids (and, for a held
name's context, still the id: `StateKey` maps it to the name). The files
hold ids, and the backend translates at one seam:

- in, reads: `Manager.StateKey(ref)` (the id, or the name while that name
  is held and the id is its first context, else `ref` as it is), through `AppService.stateKey`, at every service method that takes
  a context and reads config or session state (`ConfigService`
  `GetResolvedPrefs`, `GetClusterPrefs`, `DeleteClusterPrefs`;
  `AppService.SaveUIState` tab contexts; `ClusterService` `Connect`,
  `Disconnect`, `GetActiveNamespace`, `GetClusterInfo`;
  `MetricsService.RedetectSources`; `VolumeBrowserService`; `Bulk`;
  `PluginService.InvokeCommand`);
- in, writes: `AppService.writeKey(ref)`: the `StateKey` of a loaded
  context (its id, or its held name), a held name as it is, or a remembered
  id as it is (`Manager.Remembers`: state the frontend read from `GetConfig`
  for a context not loaded right now); any other reference, such as the
  name of a context that is not loaded, is a `services.UnknownContextError`
  and nothing is stored (since the cleanup, a loaded context's name too).
  Used by `ConfigService` `SetClusterPrefs`,
  `UpdateClusterSettings`, `SetClusterSavedFilters`,
  `MetricsService.SetPrometheusEndpoint`, `ClusterService.SwitchNamespace`
  and `AppService.SetLastActiveContext` (a non-empty context; it now returns
  the error). The handlers answer it with `CodeNotFound`
  (`internal/server/resource_handler.go`, `emptyResponse`), the message
  `context "x" is not loaded`. `SetStartupBehavior` is the exception
  (review N4): it stores its value as given, never refused. Since task 6
  the page is a picker of listed contexts that sends ids. Nothing acts on
  the startup cluster today; a future consumer must resolve a value that is
  not a key by name, and only when one context has it;
- out: since task 6, `GetConfig` and `GetSession` go out as stored
  (`keyedConfig`, `keyedSession` and `contextKey` are gone): per-context
  entries under ids, a held name's under the name, and `heldContextNames`
  in `GetConfig` says which keys are held names. The frontend reads a
  context's entry under its `stateKey` ("Frontend (task 6)");
- the port-forward manager (by id since task 5) stores saved forwards under
  `StateKey(id)` and maps a stored key back to the id with
  `ContextOfStateKey` (an optional `stateKeys` interface of its
  `ConnectionProvider`);
- `internal/server/realtime.go` gives the load plans each per-cluster loading
  override under the id; a held name's override, stored under the name, goes
  under the id it resolves to (`ContextOfStateKey`), over an entry of the id
  itself (never shadowed). It refreshes the plans after every kubeconfig load
  (`Manager.OnLoad`), since a load can change which context a held name
  means.

Where the frontend can meet `CodeNotFound`: when it writes for
a context that is not loaded at that moment, i.e. during a kubeconfig
rewrite, after the context's file went away, or from a stale tab or settings
page; since task 4 also when any other call names such a context (see
"Services, handlers and realtime"). `UpdateClusterSettings` (cluster settings page: toast and rollback),
`SwitchNamespace` (logged) and `SetLastActiveContext` (logged) catch it;
`SetClusterSavedFilters` now does too (`SavedFilterDropdown.svelte`: a toast,
the save form stays open; `settings/FilterSettings.svelte`: a toast and the
stored filters shown again), the one frontend change of the review fixes.
`SetStartupBehavior` no longer refuses (above). Tab contexts in `SaveUIState` still pass through unchanged (a tab of
a gone context is the frontend's to show as an error; refusing the whole
save for one tab would lose the others); a list holds no colliding keys. No
proto changed. The frontend's tabs of a legacy name are not shown until they
attach.

### Plugins (task 7)

Code: `internal/plugin/contexts.go` (the `plugin.Contexts` directory, name
policy, read-only guard, `NormalizeEventPayload`), `host_api.go`,
`wasm_runtime.go`; the directory over the Manager is `pluginContexts` in
`internal/services/plugin.go`. Tests: `internal/plugin/host_api_context_test.go`,
`readonly_test.go`, `internal/services/plugin_contexts_test.go`.

- **What plugins receive.** Every `context` the host hands a plugin is an
  id: `plugin_enrich` (the engine's context, an id), `plugin_command` (plus
  `contextName`), lifecycle events (`{"context": id, "contextName": name}`,
  plus `namespace` for `namespace:changed`). A command runs on the context
  id its caller sends with `InvokeCommand` (the cluster on screen when the
  command palette opened; required, `invalid_argument` without one); a host
  call without a context acts on the enricher's, command's or event's
  cluster, and fails outside those: there is no "first connected" guess any
  more (`PluginService.activeContext` and `HostAPIDeps.GetActiveContext` are
  gone). Events are normalised in
  `PluginService.EmitClusterEvent` (`NormalizeEventPayload` fills
  `contextName` from the id), for Wasm and UI plugins alike; an id that is
  no longer loaded fills a missing `contextName` itself.
- **What plugins may pass.** An id; or, for one release, a name that
  exactly one loaded context has, logged at WARN with the plugin, the name
  and the id at most once per plugin and name per 10 minutes. This is the
  one place a context name still resolves: `Manager.Resolve` takes ids
  only, so the host looks a name up itself (`plugin.Contexts.ByName`, the
  ids of the listed contexts with that name). An ambiguous name and an
  unknown reference are errors the plugin sees; nothing is called. The
  host's own references (the scope of an enricher, command or event, the
  context of a UI plugin's object stream, which comes from the app) are ids, used without a warning; a UI plugin's object stream of a
  name or of an unknown id is `CodeNotFound`. Wasm `k8s.watch` and UI
  object streams acquire the Store under the id, and share it with list
  views of the same kind and cluster.
- **Read-only.** `pluginContexts.ReadOnly(id)` is `AppService.ReadOnly(id)`
  (`Config().ResolveForCluster(stateKey(id)).ReadOnly`), so a held name's
  entry is in effect. The host refuses `k8s.create`, `k8s.update`,
  `k8s.delete` and `exec.open` on a read-only target, per call;
  `InvokeCommand` no longer refuses commands (it refused all of them, reads
  included, and checked only the active cluster, not the one a write
  targets). Without a directory (`HostAPIDeps.Contexts` nil, tests only)
  every write is refused.
- **ABI.** Unchanged (2): the payloads are the same JSON documents with a
  different string in `context` and an added `contextName`; installed
  modules load and run as before. The command target is a compatible addition on
  the app's side (`PluginInvokeCommandRequest.context`): `plugin_command`
  already carried `context`, which now names the cluster on screen instead
  of the first connected one. Installed plugins need no rebuild; one that
  made host calls from `plugin_init` without a context gets `no cluster
  context` instead of the first connected cluster.

### Services, handlers and realtime (tasks 4 and 5)

Code: `internal/server/contextref.go` (the boundary), `internal/server/realtime.go`
(views, watches, load plans), `internal/services/contextrefs.go`,
`internal/portforward/manager.go`, `Manager.NameOf` and
`Manager.DisplayName` (`internal/cluster/manager.go`). Tests:
`internal/server/context_ids_test.go` (two files that both define `prod`,
each on its own synthetic API server: every RPC family by id reaches its
own, by name is `CodeNotFound`), `internal/services/contextrefs_test.go`,
`internal/portforward/manager_test.go` (`TestSavedForwards_StoredByContextID`,
`TestPublish_TopicsUnderID`), `internal/cluster/context_id_test.go`
(`TestContextID_NamesInMessages`).

**The boundary.** Every context reference a client sends is checked before
a service sees it:

- Unary RPCs: `contextInterceptor`, a Connect server interceptor that
  `Server.connectServer` installs, resolves the top-level string field
  `context` of every unary request that has one (found from the method's
  descriptor, so a new RPC is covered without a handler change) with
  `AppService.ContextID` (`Manager.Resolve`: the id of a loaded or
  connected context; a context name is none since the cleanup). A
  reference no loaded or connected context has is `CodeNotFound`, message
  `context "x" is not loaded`, for every such RPC (GetStatus, Disconnect, IsActive, ListForwards
  and the other reads included; before, some answered defaults).
  `TestContextRefs_EveryContextRPCRefusesAnUnknownReference` calls each one.
- State RPCs (`stateProcedures`): `SetLastActiveContext`,
  `SwitchNamespace`, `GetActiveNamespace`, the per-cluster config RPCs
  (`GetResolvedPrefs`, `GetClusterPrefs`, `SetClusterPrefs`,
  `UpdateClusterSettings`, `DeleteClusterPrefs`, `SetClusterSavedFilters`),
  `SetPrometheusEndpoint` and the saved port-forward RPCs (`ListForwards`,
  `ListSavedPortForwards`, `SavePortForward`, `RemoveSavedPortForward`,
  `SetPortForwardEnabled`, `ConnectSavedForward`) use
  `AppService.StateContextID`: a loaded context's id, else a remembered id
  (`Manager.Remembers`) or a held name as it is, else `CodeNotFound`. The
  services then key the state by `stateKey`/`writeKey`, which turn an id
  into its held name while the name is held: a held name's state stays in
  effect when the frontend addresses its context by id
  (`TestContextRefs_HeldNameByID`: read-only guard, prefs, a write lands in
  the held entry). `writeKey`'s own refusal stays behind the boundary as a
  second check.
- An empty `context` passes as it is (none, or all: `ListManaged("")`,
  `ListActive("")`, `SetLastActiveContext("")`).
- Other paths: the volume browser's `Spawn` and `Replace` (the context is
  in the JSON request), `POST /bulk/{op}` (404 for an unknown context),
  `GET /download/logs` and `POST /save/logs` (404), each through
  `contextIDs`. Exec and log WebSockets carry a session or stream id
  created by `OpenExecSession`/`StartLogStream`, which the interceptor
  covers; pop-out windows carry no context. `SetStartupBehavior` has no
  `context` field and keeps storing free text.
- Realtime: views, object watches and plugin object streams carry the id
  the frontend sends; the wrappers that resolved names there
  (`contextViews`, `contextObjects`, `Realtime.ContextViews`) are gone.
  Stores, Sources and view keys are per id: two `prod` contexts get their
  own Stores, and a view by name reaches neither: its context is unknown,
  and the view says `UNSUPPORTED` (`TestContextRefs_RealtimeStoresPerID`).
  The plugin service checks a UI plugin stream's context itself.

**Services.** They receive ids from the boundary, and the Manager methods
they call take ids. Changed for ids:

- Hooks (`OnConnect`, `OnDisconnect`, `OnRecovery`, `OnInfoChange`) pass the
  id: the port-forward manager, the Helm client cache (`Evict`), and the
  realtime engine get ids. `ClusterService.Connect` hands the volume browser
  and Helm the id it got, and `AppService.reconnectLast` the id (a held
  name's context through `ContextOfStateKey`); `forgetContexts` disconnects
  by id.
- `GetClusterInfo` finds its context with `LookupContext`.
- Plugin cluster events (`cluster:connected`, `cluster:disconnected`,
  `cluster:activated`, `cluster:deactivated`, `namespace:changed`) carry
  `{"context": id, "contextName": name}` (plus `namespace`), built by
  `ClusterService.eventPayload` (the id, and `Manager.NameOf`).
- Per-context topics the services publish go out under the id only
  (`AppService.emitContext`): `drain:{ctx}:updated`, `drain:{ctx}:{node}`,
  `metrics:{ctx}:capabilities` (`RedetectSources`; `Activate` already
  published it through `emitTopic`) and `volumebrowser:orphans:{ctx}`; the
  port-forward manager's `portforward:{ctx}:{id}` and
  `portforward:{ctx}:updated` too.
- Payloads that name a context carry the id now: `ForwardSpec.contextName`,
  the volume browser's `ManagedPodDTO.contextName` and
  `OrphanPodDTO.contextName`, drain sessions. The frontend uses none of them
  to find a context (it keys by the name it sent).
- Messages a user reads name the context by its display name
  (`Manager.DisplayName`, the `KubeContext.displayName`: the name, plus the
  file label while another listed context has the name), never its id:
  `not connected to "prod · work.yaml"` (Manager `GetConnection`,
  `Activate`, `ListNamespaces`), the dial errors and "kept changing while
  connecting", `GetClusterHealth`, the metrics "not available" errors,
  Helm's RBAC denial, the exec read-only refusal. A context with a
  unique name reads `"prod"` as before. Plugin payloads keep the
  kubeconfig name (`Manager.NameOf`). Tests:
  `TestContextID_NamesInMessages`,
  `TestErrors_NameTheContextByItsDisplayName`,
  `TestContextRefs_StreamsAndHelmByIDNotName`.

**Read-only on the server.** Every change the app makes to a cluster on
request is refused on the server while the cluster is read-only (its own
setting, else the global one, read through `Manager.StateKey` so that a held
name's flag counts), whatever the UI shows or hides. One check,
`AppService.CheckWritable(id, action)` over `AppService.ReadOnly(id)`, which
the bulk actions, the plugin host, exec and the volume browser read too.
The refusal is `CodePermissionDenied` with `<action> refused: cluster
"<display name>" is read-only` (`services.ReadOnlyError`); the frontend
shows that text in its toasts, the YAML editor's save toast and the
terminal.

- Every RPC is classified in `internal/server/readonly.go`:
  `clusterWrites` (procedure to action) or `readOnlySafe`.
  `contextInterceptor` refuses a write whose `context` names a read-only
  cluster, after resolving it and before the handler runs. An RPC in
  neither table counts as a write, and
  `TestReadOnly_EveryProcedureIsClassified` fails until it is classified
  (it also fails for a write without a `context` field that is not in
  `writesCheckedByService`).
- Refused: resource create, update, YAML save (`UpdateResourceRaw`),
  delete and force delete, scale, restart, PVC expansion, rollout pause,
  resume and rollback, job deletes, cron job trigger, suspend and resume,
  apply manifest (labels and annotations are saved through
  `UpdateResource`); namespace create and delete; drain, cordon and
  uncordon; exec; Helm rollback, uninstall, test, release-secret delete and
  test-pod cleanup (klados has no Helm install or upgrade); volume browser
  start and replace (their context is in JSON: the service checks it) and
  orphan cleanup; `POST /bulk/{op}` (403, naming the cluster like every
  other refusal). A volume browser's
  orphan auto-cleanup lists the orphans instead on a read-only cluster.
- Allowed on purpose: port-forwards (a tunnel to a pod, no object changes;
  `docs/HEALTH_READONLY_SPEC.md` exempts them, and a read-only cluster's
  dashboards stay reachable), plugin commands (the host refuses each of
  their writes), stopping klados's own volume browser pod, cancelling a
  drain, klados's own settings and state, every read.
- Turning read-only on stops work in progress (review R2). "On" means the
  effective setting, whatever turned it on: the cluster settings, the
  header's lock, or a kubeconfig reload that made a held read-only state
  apply to the context. Each long operation reads `AppService.ReadOnly`
  again as it goes, so nothing has to be told:
  - Shells (the terminal, UI plugins' `ctx.exec.open`, Wasm plugins'
    `exec.open`): `exec.Manager`'s guard (`AppService.execGuard`) is asked
    when the websocket attaches, before every input frame reaches the shell,
    and every 500 ms while it runs. A refusal ends the session (it is
    removed, so it cannot be attached again) and closes the websocket with
    code 1008 and the reason `shell closed: cluster "<name>" is read-only`,
    which the terminal shows on the session's status line. Input typed after
    the setting turned on never reaches the shell.
  - Bulk actions: the setting is read again before every item; the items
    not started get `error` with the refusal, those already sent report
    how they ended, and the next chunk is refused whole (403).
  - Drains: kubectl sends every pod's eviction at once, each in its own
    goroutine, so a stop cannot hold back evictions already sent; it
    prevents those not sent yet and every retry of one a disruption budget
    refused. Checked as each eviction (and each retry) is about to be sent,
    and every 500 ms; the drain stops there; the node stays cordoned. The
    report (review N5) says what became of each pod: `Evicted and gone`
    (kubectl saw it go, it is not there any more, or another pod has its
    name), `Eviction accepted, still terminating` (the API server accepted
    its eviction, recorded by the drain's client, or the pod is marked for
    deletion), `Not evicted` (never sent before the stop, or refused). On a
    real node with ordinary grace periods nearly every pod is in the second
    list. A drain on a cluster without the eviction API deletes pods
    directly, all at once: the pods' state sorts them the same way. Bulk
    actions were checked for the same mistake and have none: an item is
    reported as the API server answered it (a delete accepted is `ok`, the
    object may still be terminating, as for any delete), and only items
    never sent carry the refusal.
  - Plugin commands and event or watch handlers in flight: every host call
    that writes is checked when it is made, so the next write is refused.
  - Not stopped, on purpose: Helm rollback, uninstall and test (one Helm
    action each; stopping one between its steps would leave the release
    half-changed, and each was allowed when it started), rollout restart,
    pause, resume and rollback and every other single request (nothing is
    left to stop), klados's volume browser pod (klados's own; its shell
    ends like any other, the pod stays until closed), saved and running
    port-forwards (exempt, above).
  Tests: `internal/exec/guard_test.go`, `TestBulk_ReadOnlyTurnedOnMidRunStopsBeforeTheNextItem`,
  `TestDrainService_ReadOnlyStopsBeforeTheNextEviction`,
  `TestDrainService_StopReportTellsTerminatingFromNotEvicted`,
  `TestExecGuard_FollowsTheEffectiveSetting`, and the terminal's
  `TerminalSessions.svelte.test.ts`. The fake cluster has no exec, so no
  browser check covers the shell.
- Tests: `TestReadOnly_EveryProcedureIsClassified`,
  `TestReadOnly_EveryClusterWriteIsRefused` (each write by the read-only
  twin's id, the writable twin's not refused, the global setting),
  `TestReadOnly_VolumeBrowserSpawnIsRefused`,
  `TestReadOnly_HeldNameRefusesWritesByID`,
  `TestVolumeBrowserService_ReadOnlyCluster`, and the browser check "a
  write refused on the server for a read-only cluster shows its message".

**Port-forwards (task 5).** Keyed by id: hooks, the boundary and the
supervisors all pass ids, and `ForwardSpec.ContextName` is the id. Saved
forwards stay under `StateKey(id)` (`configKey`), which is the name while it
is held; a stored key maps back to its context with `ContextOfStateKey`
(`contextID`, replacing `contextName`), so `StopForward` finds a held name's forward under
its id. Saved forwards restore on the context whose id they are stored under
and on no other of the same name (`TestContextRefs_PortForwardsByID`).

**Load plans (task 5).** Plans are looked up by the id. `loading` no longer
puts each override under the transitional key (item 11, removed); it maps a
held name's override to the id the name resolves to (`ContextOfStateKey`),
so `Manager.OnLoad` still refreshes the plans. Drain changes
(`DrainService.OnChange`) reproject nodes by id, and the derived (discovery)
descriptors update once per change, on the id's announcement.

### Frontend (task 6)

Code: `frontend/src/lib/stores/context-refs.ts` (pure: reference matching,
state keys, route rewriting, labels), `frontend/src/lib/stores/cluster.svelte.ts`,
`frontend/src/lib/components/ContextGate.svelte`. Tests:
`frontend/src/lib/__tests__/context-refs.test.ts`, `ContextGate.svelte.test.ts`,
`cluster.svelte.test.ts`, `session.svelte.test.ts`,
`routes/settings/__tests__/GeneralSettings.svelte.test.ts` and
`ClusterSettings.svelte.test.ts`.

- **Keys.** Every value the frontend holds for a context is its id:
  `clusterStore.activeContext`, `connectionStatus`, `namespaces`,
  `selectedNamespaces`, `permissions`, the port-forward store, bottom panel
  and pop-out tabs, session tabs, view and object queries, bulk bodies,
  every RPC `context` argument, and every topic it subscribes to
  (`status:<id>:connection`, `metadata:<id>:cluster`,
  `cluster:<id>:permissions`, `discovery:<id>:resources`,
  `portforward:<id>:…`, `drain:<id>:…`, `volumebrowser:orphans:<id>`).
  `KubeContext` in `frontend/src/api/…/cluster/models.js` carries `id`,
  `displayName` and `sourceLabel`.
- **Names for people.** `clusterStore.label(id)` is the context's
  `displayName` (`prod · work.yaml` on a collision, else the name), or
  "Unlisted cluster" for an id the list does not have: the header, the
  cluster list and its settings list, the command palette, the cluster and
  cluster-settings pages, saved-filter settings, the event stream, the
  detail page's breadcrumb, delete and bulk-delete confirmations (the bulk
  dialog's title), the mutating dialogs, bottom-panel tabs and pop-outs, the
  port-forward toast and dialog, and the orphan toast use it. An id appears
  only in URLs (and in `data-context-id`, `data-active-context`,
  `data-dialog-context`, `data-panel-context`, `data-breadcrumb-context`
  attributes for tests).
- **Routes.** `/c/<id>/…` and `/settings/clusters/<id>` (`paths.ts` is
  unchanged: it takes whatever it is given, now the id). `ContextGate`
  wraps the router and decides before any page mounts, once the first
  `ListContexts` answered (`clusterStore.contextsLoaded`): a listed id
  renders the page; a reference that is no listed id but the name of exactly
  one listed context `replace`s the URL with the id (history keeps no name
  URL); a name several contexts have shows "Several clusters are called
  …" with one button per context (display name and file) and never picks
  one; anything else shows "This cluster is not listed" and a button to the
  cluster list. An id wins over a context whose name looks like it. If the
  first `ListContexts` fails the gate says so with a Retry
  (`clusterStore.contextsError`). The context pages remount when their
  context changes (`routes/ContextKeyed.svelte`).
- **A context that leaves the list** (its file changed or went away; the
  list reloads on `kubeconfigs:updated`): the gate replaces its open page by
  the not-listed state at once, `loadContexts` sets `activeContext` to null
  (its `Deactivate` answers `CodeNotFound`, logged) and drops its status.
  The app then makes no other context active by itself, not a connected
  same-named twin, not on a connection event: only a context the user opens
  does (`autoRestore`, which otherwise lets the startup reconnect pick the
  connected context). Calls already in flight answer `CodeNotFound`; their
  callers catch it. Overlapping switches leave only the last context
  activated (`activeGen`); answers read for one context (saved namespace,
  sidebar discovery, drain badge, resolved prefs) never land on another.
- **Mutating flows are pinned.** Apply Manifest, Create Resource, the
  volume browser and the port-forward dialog take their context when they
  open (`applyManifestStore.openDialog({context})`,
  `createResourceStore.openDialog({context})`), name it in their title, and
  refuse to submit once it is no longer listed ("This cluster is no longer
  listed"). Cluster saved filters save for the context they were loaded
  for. Bulk actions, drawers, detail toolbars and the YAML editor take the
  route's or the panel's context. Bottom-panel tabs and pop-outs (logs,
  shells, YAML) carry their own context, show its label in the tooltip and
  pop-out title (and in the tab when more than one cluster is connected or
  the name is shared), and once their context is not listed say so and do
  not stream, open a shell or save. The pop-out names its cluster in its own
  window title too (the `window.open` fallback loads `index.html`, whose
  title replaced the opener's). The app-wide Apply Manifest and Create
  Resource dialogs are rendered by `GlobalDialogs.svelte` from their stores'
  pinned context (`GlobalDialogs.svelte.test.ts`).
- **Pop-outs keep out of the session.** A pop-out window
  (`?panel=`) calls `clusterStore.enterPopout()`: it lists contexts for its
  labels but never views, activates or records one as last active, and it
  neither restores nor saves the UI session; so popping out a tab never
  makes the first connected twin the one the next start reconnects.
- **Read-only before prefs.** `preferencesStore` drops a `GetResolvedPrefs`
  answer that a newer load superseded and records `forContext`;
  `canMutate()` is false while the viewed context's own prefs have not
  arrived, so the previous context's read-only flag never applies to it. A
  failed load is retried (1 s, doubling to 30 s, dropped once another load
  starts) and keeps writes off meanwhile; the header says "Settings not
  loaded: changes are off" with the reason (`preferencesStore.loadError`).
- **Settled marker.** `clusterStore.settled` counts finished
  `loadContexts` calls (their tail included) and `clusterStore.loading` the
  running ones; the layout shows them as `data-contexts-settled` and
  `data-contexts-loading`, which the browser checks wait on before asserting
  that nothing switched clusters by itself.
- **Held names.** `clusterStore.heldNames` is `GetConfig().heldContextNames`,
  read with the list. `stateKey(id)` is the key a context's entry has in
  `GetConfig` and `GetSession`: the name while it is held and the context is
  the first listed one of that name (the context the backend applies held
  state to), else the id. `contextOfStateKey(key)` is the reverse. Nothing
  in the frontend reads per-context maps of the snapshots today except
  through these (the settings pages read prefs by RPC, which the backend
  maps the same way); the model check reads the snapshots exactly so
  (`clientKey` in `internal/services/contextstate_model_test.go`).
- **Stored references.** At startup the session's tabs go through
  `migrateRef`: an id stays, a held name becomes the first listed context of
  the name, a name one listed context has becomes its id, anything else
  stays as it is (the tab bar of `@klados/ui` does not show these tabs
  today). The startup cluster is a picker of the listed contexts
  (`GeneralSettings.svelte`) that stores ids; a stored held name or unique
  name shows as its context, a name several listed contexts have as
  "Several clusters are called “…”: pick one", anything else as "A cluster
  that is not listed now".
- **Plugins.** `HostServices.contextId` (was `clusterName`) is the id
  (`slots.svelte.ts`, `ResourceDetail.svelte`); `ctx.cluster` is the listed
  context with that id (`{id, name, displayName}`), all `""` while it is not listed;
  `ObjectRef.context` and plugin object streams carry the id.
- **Kubeconfig issues.** File and context errors and the hold notes show as
  before; the backend no longer sends `shadowed` (every context is listed,
  none hidden), and `KubeconfigIssues` has no such field.
- **`CodeNotFound`.** Every caller of an RPC that takes a context handles a
  rejection: user actions toast, background loads and polls log and fall
  back to an empty state (the header's drain badge, the drain tab, the
  port-forward store, saved filters, settings pages). `serverMessage`
  (`frontend/src/lib/utils/errors.ts`) turns the boundary's `context "<id>"
  is not loaded` into "This cluster is no longer in your kubeconfig files",
  so no toast shows an id. Other backend messages name a context by its
  display name (`Manager.DisplayName`), so two contexts of one name read
  apart there too.
- **Settings pages** remount per context (`{#key}` in `SettingsPage.svelte`):
  moving from one context's settings to another's used to keep the first's
  loaded fields on screen.

### Fake cluster and browser checks (task 8)

- `synthetic.ParseSpec` takes `twin_kubeconfig=true`: `cmd/fakecluster.go`
  then also writes `<dir>/work.yaml`, which defines the fake context again
  and `FAKE-second-cluster` (`synthetic.TwinContext`), both on a second
  fake API server of `Config.Twin()` (one pod more), and lists it after
  `<dir>/kubeconfig` in `KUBECONFIG`; the log line gives `twin_api`. klados
  lists two contexts called `FAKE-synthetic-cluster` (`· kubeconfig`,
  `· work.yaml`) that serve different clusters, and one unique name. Tests: `TestParseSpecTwinKubeconfig`,
  `TestFakeClusterTwinKubeconfig`.
- `e2e/browser.mjs` asks every server it starts for its contexts
  (`ListContexts` over Connect's JSON protocol); `server.ctx` is the fake
  context's id while one context has the name. Pages open a context by
  clicking its `data-context-id` row and every route uses the id
  (`openList`, the settings route); no check addresses a context by name
  except the ones that test name URLs.
- The `identity` group (`--group identity`, against `twin_kubeconfig=true`,
  12 checks): two same-named contexts listed with different ids and labels;
  the command palette connects the twin picked by display name and not the
  other; each twin opens from the cluster list on its own URL and lists its
  own cluster (60 against 61 pods); the twin-only pod opens in that twin's
  drawer and detail page (breadcrumb by display name) and is missing under
  the other; a bulk delete from one twin's list removes the pod on that
  cluster only; a bottom-panel YAML tab names its twin and shows that
  cluster's object; no id on the list, drawer, detail, events and settings
  pages; a favourite namespace and read-only set on one land under its id
  in `config.json` and show on neither the other's settings page (asserted
  once `data-settings-loaded`) nor under the name; `/c/FAKE-second-cluster/…`
  and `/settings/clusters/FAKE-second-cluster` redirect to the id;
  `/c/FAKE-synthetic-cluster/…` offers both and opens nothing until one is
  picked; an Apply Manifest dialog open on a twin that leaves the files
  refuses, the app switches to no other cluster and the twin's YAML tab says
  it is gone; rewriting `work.yaml` without `FAKE-second-cluster` while its
  list is open shows "This cluster is not listed".
- The deferred sort check ("a sort by Status during the full sweep …")
  raced the full sweep and failed by timing. Its server now adds
  `hold_full=pods` (`Config.HoldFull`): full lists and watches of pods wait
  until `POST /klados-fake/release-full` (`Cluster.ReleaseFull`), or until
  their client goes away, while metadata and single-object requests are
  answered at once. The check sorts, scrolls and hovers while the sweep is
  held, then releases it and asserts as before. Test:
  `internal/realtime/synthetic/holdfull_test.go`. The other metadata-first
  checks still run on `PLAN_SPEC` timing.
- The `e2e:browser` and `e2e:migration` tasks create their work directory
  under `$TMPDIR` (default `/tmp`). Chromium's singleton socket must fit in
  108 bytes, so `$TMPDIR` must be a short path.
- **Client-side storage.** The frontend keeps nothing per context in
  `localStorage`, `sessionStorage` or IndexedDB (searched: none is used);
  all per-context state is in `config.json` and `session.json`, which task 3
  migrated. Nothing to migrate.

### Transitional name-based entry points

Task 9 (the cleanup, 2026-12-15) went through this list; each item is
removed or kept, with the reason. All in `internal/cluster` unless noted.

1. **Removed.** The name branch of `Manager.resolveLocked`, and
   `resolveLocked` with it: every `contextRef` method takes an id, and
   `Resolve` says whether a string is a loaded or connected context's id.
   So `contextInterceptor`, `contextIDs` and the bulk, download and volume
   browser routes refuse a name as `CodeNotFound` with no change of their
   own; the realtime wrappers that resolved views, watches and plugin
   streams (`contextViews`, `contextObjects`, `Realtime.ContextViews`,
   `pluginStreams.contextID`) are gone, and the plugin host's
   `hostContext`. `stateProcedures` and `StateContextID` stay for
   remembered ids and held names.
2. Done in task 4: public hooks pass the id (`idHook`); the hooks' second
   argument (the key) is gone.
3. **Removed.** `contextKeyLocked`, `Connection.key`, the second publish of
   `emitTopic`, `Manager.TopicKeys` (the services' `emitContext` publishes
   under the id), `Manager.ContextKey` and the port-forward manager's
   `topicKeys`, and the second `RealtimeInfo.OnChange` notification (and
   the server's filter that dropped it).
4. **Removed.** The reload check that disconnected a connection whose name
   moved to another context, and the key check in `Connect`'s
   `dialedCurrentLocked`.
5. **Removed.** `Manager.NameKeyedContexts` and the
   `ClusterService.listedContexts` wrapper (`ListContexts` lists).
6. **Removed.** `KubeconfigIssues.Shadowed`, `ShadowedContext`, the "name
   also used by an earlier file" log, and their frontend use
   (`KubeconfigIssues.shadowed` in `cluster.svelte.ts`, the facade's
   default). File errors, context errors and the hold notes stay.
7. Done in task 3: `Manager.Activate` reads `config.Metrics[id]`.
8. Done in task 3: `ClusterService.RemoveKubeconfigPath` forgets the state of
   every context from the path, by id.
9. **Kept, reduced to the held branch.** `Manager.StateKey(id)` is the id,
   or the name while that name is held and the id is its first context;
   any other reference comes back as it is (a held name passes as itself).
   `AppService.stateKey` and `writeKey` stay over it, since held names
   exist as long as a user's listed file fails, possibly forever: they are
   the one place state stays keyed by name. `Manager.ContextOfStateKey` is
   new, the reverse (an id, or a held name's first context), for the three
   readers that used `Resolve` on a stored key: saved port-forwards, the
   loading overrides, and the startup reconnect of a held name's last
   context. `SetHeldNames`, `WriteState`, `ChangeHeldState`, release,
   reconciliation and the frontend's `stateKey`/`contextOfStateKey` are
   unchanged.
10. Done in task 5. `configKey` (`StateKey`) stays for held names.
11. Done in task 5.
12. **Kept** for its release (decision 5): the plugin host's name input.
    `Resolve` no longer takes names, so the host looks a name up itself
    (`plugin.Contexts.ByName`; `Ambiguous` is gone), unambiguous names
    only, with the deprecation warning. Remove `ByName` and the name branch
    of `hostAPI.pluginContext` once that release has passed. **Removed:**
    the name input of `plugin.NormalizeEventPayload`; it fills
    `contextName` from the id.

Also kept, not transitional: `ResolveName` and `Blockers` (the migration
of v0 files, held names, legacy attachment), and the frontend's redirect
of an old `/c/<name>/…` URL while one listed context has the name
(`ContextGate`, decision 6) and `migrateRef`'s name branch (a stored tab or
startup cluster of a held name).

### Starting points

**Task 3, config and session migration.** Done; see "Config and session
(task 3)".

**Tasks 4 and 5, services, handlers and realtime.** Done; see "Services,
handlers and realtime (tasks 4 and 5)".

**Task 6, frontend.** Done; see "Frontend (task 6)".

**Task 7, plugins.** Done; see "Plugins (task 7)". Task 6 finished its
frontend part: `HostServices.contextId`, `ctx.cluster` by id,
`ObjectRef.context` the id. The app's own exec service
(`ExecService.OpenExecSession`, used by the terminal and by a UI plugin's
`ctx.exec.open`) refuses a shell on a read-only cluster on the server since
the cleanup: the setting is read as the bulk and plugin checks read it
(`ResolveForCluster(stateKey(id))`, so a held name's flag counts), and the
refusal is `CodePermissionDenied`, `opening a shell refused: cluster
"<display name>" is read-only` (`services.ReadOnlyError`; since the last
follow-up every cluster write is refused the same way, see "Read-only on the
server"). The terminal
shows that text (`serverMessage`); a UI plugin's `ctx.exec.open` rejects
with it. Tests: `TestContextRefs_ExecRefusedOnAReadOnlyCluster`,
`TestContextRefs_HeldNameByID`, `TerminalPanel.svelte.test.ts`.

**Task 8, fake cluster and browser checks.** Done; see "Fake cluster and
browser checks (task 8)".

**Task 9, cleanup.** Done; see "Transitional name-based entry points"
(each item removed or kept, with the reason). Tests that existed only for
removed behaviour went with it: `TestContextID_NameMovesToAnotherContextDisconnects`
(replaced by `TestContextID_LoadOrderChangeKeepsConnections`), the
shadowed cases of `kubeconfig_sources_test.go`, `TestContextID_TopicKeysAndNames`
and `TestPublish_TopicsUnderIDAndKey` (now id-only topics), the frontend's
"no context as hidden" checks; the name halves of the server's
`TestContextRefs_*`, the plugin tests and the services tests now assert
that a name is refused.

## Decisions for the owner

1. Identity: a stable opaque id per (source, context), with the context name for display only? **Recommended: yes (option A).**
2. When a kubeconfig file moves or is renamed, should its contexts keep their ids (and settings) by matching name, server and user against contexts whose source is gone? **Recommended: yes.**
3. How should two contexts with the same name be told apart in the UI? **Recommended: append the file name only when names collide (`prod · work.yaml`).**
4. State stored under a name that is not loaded at upgrade time: keep it and attach it when exactly one context of that name appears? **Recommended: yes; never attach on ambiguity.**
5. Plugin API: accept context names next to ids for one release? **Recommended: yes, with a deprecation warning.**
6. URLs: `/c/<id>/…` only, with old name URLs redirected while the name is unique? **Recommended: yes.**
7. Split kubeconfigs work when the reference is unambiguous (built: a cluster or user missing from the context's file comes from the only other file that defines it; ambiguity is an error). Keep it that way in the id design, with the id taken from the context's own file only? **Recommended: yes.**
