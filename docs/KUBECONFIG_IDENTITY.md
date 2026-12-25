# Kubeconfig context identity

Status: **approved by the owner on 2026-12-14, "all as recommended"** (decisions 1 to 7 at the end, option A). Held names were redesigned on 2026-12-20 after seven reviews: state kept under a name is parked and applies to no context ("Parked state and held names"). Tasks 1 to 3 are built (2026-12-15), and the findings of their independent review of the same day (B1, M1 to M12, doc mismatches D1 and D2) are fixed; tasks 4, 5 and 7 are built (2026-12-15, "Services, handlers and realtime (tasks 4 and 5)", "Plugins (task 7)"); tasks 6 and 8 are built (2026-12-15, "Frontend (task 6)", "Fake cluster and browser checks (task 8)"); task 9, the cleanup, is built (2026-12-15, "Transitional name-based entry points"), with the last review's leftovers (D1, G1, the stray-hold log line, the model's oracle, display names in errors, read-only exec on the server). **All tasks are built**; "Contract as built" below describes the code. One review fix narrows an approved decision and is marked **owner may reverse** ("Legacy attachment"). Stage D of `docs/DEFAULT_ENGINE_PLAN.md` has landed.

## Where things stood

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

## What was keyed by context name

| Area | Keys | Files |
|---|---|---|
| Cluster manager | **by id since task 1**; names resolve nowhere since task 9: connections, discovery, permissions, health | `internal/cluster/manager.go`, `health.go`, `permissions.go`, `realtime.go` |
| Config (`config.json`) | **by id since task 3** (state kept under a name is parked, see "Parked state and held names"): `clusters.<ctx>` (prefs, metrics, column prefs, saved filters, realtime loading), `metrics.<ctx>`, `portForwards.<ctx>`, `startupCluster` | `internal/config/config.go`, `resolve.go`, `migrate.go` |
| Session (`session.json`) | **by id since task 3**, as config: `connectedClusters[]`, `lastActiveContext`, `activeNamespaces.<ctx>`, `openTabs[].clusterContext` | `internal/session/session.go`, `migrate.go` |
| Event topics | **published under the id since tasks 1, 4 and 5**, and only under the id since task 9: `status:{ctx}:connection`, `discovery:{ctx}:…`, `metadata:{ctx}:cluster`, `cluster:{ctx}:permissions`, `portforward:{ctx}:…`, `drain:{ctx}:…`, `metrics:{ctx}:capabilities`, `volumebrowser:orphans:{ctx}` | `internal/cluster`, `internal/services`, `internal/portforward`, frontend stores |
| RPCs | **checked at the handler boundary since task 4**; a name is `CodeNotFound` since task 9: every request with a `context` field (cluster, resource, logs, exec, helm, metrics, port-forward, volume browser, drain, schema, realtime) | `proto/klados/v1/*.proto`, `internal/server/contextref.go`, `internal/server/*_handler.go` |
| Realtime engine | **by id since task 5**: `realtime.SourceKey.Context`, view keys | `internal/realtime/…`, `internal/server/realtime.go`, `internal/cluster/realtime.go` |
| Routes | **by id since task 6**: `/c/<id>/…`, `/settings/clusters/<id>`; an old name URL redirects while one listed context has the name | `frontend/src/lib/components/ContextGate.svelte`, `frontend/src/lib/stores/context-refs.ts` |
| Frontend state | **by id since task 6**: `clusterStore` maps, tabs, panels, command palette, topics, plugin hosts | `frontend/src/lib/stores/*`, `frontend/src/lib/realtime/*`, `frontend/src/lib/plugins/*` |
| Plugins | **by id since task 7** (an unambiguous name accepted for one release, with a warning): host API `context` argument and scope, cluster event payloads `{"context": id, "contextName": …}`, watches | `internal/plugin/host_api.go`, `contexts.go`, `watch.go`, `internal/services/plugin.go`, SDK types |
| Helm | `--kube-context` plus the context's source file | `internal/services/helm.go` (`getterFor`) |
| Fake cluster | context name written into its kubeconfig; **the browser checks look the id up since task 8** | `internal/realtime/synthetic/kubeconfig.go`, `internal/fakecluster`, `e2e/` |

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
| 8 | **Done.** Fake cluster and e2e helpers look contexts up by name, then use the id | `internal/realtime/synthetic/`, `internal/fakecluster`, `e2e/` | 2 |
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
- With the last path goes the file, if it is klados' own copy, which has the
  credentials (`internal/services/kubeconfig_copies.go`): a regular file in
  klados' folder with the name that an import gives, never a link and never a
  file of the user. It is deleted last, once the list without it is saved, and
  only if no other list has it: a second klados and the native client read
  `config.json` for that, the desktop app and `klados serve`
  `session-native.json`, and a list that cannot be read counts as one that has
  it. A copy that cannot be deleted is told with its path, and the contexts are
  forgotten all the same. `PreviewKubeconfigRemoval` has the words of the
  question in both clients. klados' backups (`*.bak`, `*.corrupt-…`) are of
  `config.json` and the sessions, which hold paths and no kubeconfig.
- Copies that no list has (`KubeconfigIssues.Left`: before this, Forget kept
  them) are shown in the panel of the kubeconfig problems, each with a button
  that deletes it. None goes by itself: it may be the only copy.
- Orphans stay remembered until they are re-homed or their file comes back,
  with one exception that keeps the memory from growing with every
  fake-cluster run and temporary kubeconfig: an orphan nobody claims is
  forgotten when nothing is stored under its id and the id is the one its own
  (source, name) derives (if that file comes back, it derives the same id;
  nothing is lost). Orphans with stored state, and re-homed or lengthened
  ones, never expire. While a name is held, every remembered context of that
  name counts as having stored state (`StoredIDs`), so that a missing file's
  context of the name stays remembered and removing that file ends the hold
  ("Parked state and held names").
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
func (m *Manager) FirstKnownDefiner(name string) (string, bool)   // the first listed file known to define name
func SameSource(path, canonical string) bool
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
keep working). Names are looked up only by the migration, parked state
(held names, legacy attachment) and the plugin host's deprecated name input, with
`ResolveName` (a name means the first context of that name in load order,
exactly the context it meant before ids) or by listing. `Connection`
carries `ID` and `Name`.

```go
func (m *Manager) Resolve(ref string) (ContextID, bool)            // is ref the id of a loaded or connected context
func (m *Manager) ResolveName(name string) (ContextID, NameMatch)  // NameUnique, NameAmbiguous (first in load order), NameUnknown
func (m *Manager) LookupContext(id ContextID) (KubeContext, bool)
func (m *Manager) ListContexts() []KubeContext                     // every context, load order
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
name is **held**: its state is parked, applies to no context, and guards
every context of the name while it says read-only (see "Parked state and
held names"). A failed file after the first definer cannot have owned the
name, so it never holds it. `NameUnknown` parks the state as legacy state;
on later loads it merges only when `ResolveName` says `NameUnique`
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
| `displayName` | what the settings call it (`clusters.<id>.displayName`), else `name`, or `name · sourceLabel` when another loaded context has the same name (decision 3); see "Names of the settings" |
| `sourceLabel` | only on collision: the shortest trailing part of `sourcePath` that differs from the other files defining the name (`work.yaml`, `x/config`) |
| `sourcePath` | the context's file, as listed (not canonical) |
| `isDefault`, `cluster`, `user`, `namespace`, `status`, `serverVersion`, `provider`, `clusterSourcePath`, `userSourcePath` | as before |

**Names of the settings** (2026-12-24; `Manager.nameContextsLocked`). A name that the
user gives a cluster is used wherever a `displayName` is: both frontends, errors,
templates and plugins. It never tells one context from another by itself: where it could
mean two (another context has it as its name, or was given it too), it is followed by the
context's own name (`Production · arn:aws:eks:…`), and a context whose own name was given
to another one by its file (`prod · work.yaml`). It is no reference and is not looked
up; `name` and `Manager.NameOf` stay the kubeconfig's, which lists and the palette show
beside it and find it by. `Manager.RefreshNames` follows every save of `config.json`
and emits `kubeconfigs:updated` when a name changed.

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
by name.

**Reloads and connections.** A load takes every connection it drops out of
the Manager in the same critical section that puts the new contexts in
place, and only then runs their disconnect hooks: no lookup in between
reaches a connection whose id is gone or whose context, cluster or user now
comes from another file. `Connect` checks after dialling, under the lock,
that the context still has the definition it dialled with; a reload in
between makes it dial again (up to three times, then an error). The watcher
puts off a load that would drop a connection for up to two seconds, because
the file may be read in the middle of a rewrite (`Manager.awaitRewrite`). A
connection a load dropped is made again by the load that finds its context
usable and defined by the same files as before, whatever its credentials are
now, unless the user disconnected it or removed the file meanwhile
(`Manager.interrupted`). The startup
reconnect (`AppService.connectAtStart`) retries by the stored id; a name
connects nothing.

### Config and session (task 3)

Code: `internal/config/migrate.go`, `internal/session/migrate.go`,
`internal/statefile/` (ordered JSON objects, `KeepUnknown`, `Backup`),
`internal/services/parked.go` (migration wiring and parked state). Tests: `internal/config/migrate_test.go` and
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
`knownContexts` (the id memory, JSON as above). State kept under a name is
parked in `legacyContexts`, by that name, each value as it was stored, and
`config.json` lists the held names among them, for both files, in
`heldContextNames`; a session merged while klados ran keeps the parked tabs
it took for the next start in `pendingTabs`:

```json
"legacyContexts": {"old-name": {"cluster": {...}, "metrics": {...}, "portForwards": [...], "startupCluster": true}}   // config.json
"legacyContexts": {"old-name": {"connected": true, "lastActive": true, "activeNamespace": "ns", "openTabs": [{...}]}}  // session.json
"heldContextNames": ["prod"]                                                                                           // config.json
```

**When.** `AppService.Startup`: `SetContextMemory(configMemory)`, the first
`LoadKubeconfigs`, then `migrateContextState`, then `Manager.OnLoad` registers
the settling of parked state for later loads; the startup reconnect reads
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
  first definer); a blocked name is held and parked (below) and a warning
  names it. `NameUnknown` is parked as legacy state. The in-cluster context resolves only
  where it is available; elsewhere its state is legacy.
- When the id already has an entry in the same map (the downgrade case), that
  entry stays and the name's becomes legacy: nothing is overwritten.
- An open tab of a legacy name leaves `openTabs` for
  `legacyContexts.<name>.openTabs`; `activeTab` follows the tab it pointed at,
  or keeps its place (clamped) when that tab left. Tabs without a context stay.
- The keys move in the JSON itself (`statefile.Object`, members keep their
  order), so the migration never drops a member the structs do not know.

**Parked state and held names** (`internal/services/parked.go`,
`internal/config/parked.go`, `internal/session/parked.go`). State a file
keeps under a context name, not an id, is **parked**: it is kept in
`legacyContexts` under the name, applies to no context and causes no
action. That is state of a name no loaded context had at the migration,
state of a **held** name, and state an older build or a copy of an older
file left under a name in a migrated file (a stray, below). Every lookup of
a context's state is by its id; nothing reads a parked entry for a context,
with one exception that only protects (the guard, below).

A **failed source** (`cluster.FailedSource`) is a listed kubeconfig (an
added path, an import, a `$KUBECONFIG` entry, a broken `~/.kube/config`)
that is missing, cannot be read, or loads **empty** (no contexts, clusters
or users) in the middle of a rewrite: while contexts of it are remembered
(the id memory keeps them as `emptied`), or right after a load found it
missing or broken. A missing `~/.kube/config` while `$KUBECONFIG` is unset
is not one, and neither is a file that is simply empty (a touched
`~/.kube/config`). `Manager.Blockers(name)` lists the failed sources before
the name's first loaded definer in load order (every failed source for a
name no file defines). A name whose old state the migration finds with a
blocker is **held**: the blocker may define the name and be the context the
state belonged to, so which context it belongs to is in doubt.
`config.json` lists the held names, for both files, in `heldContextNames`,
and records for each, when it is parked, what its state belongs to
(`heldContexts`, `config.HeldContext`, `Manager.HoldRecord`): the **recorded
context**, its context in the first listed file known to define the name
(a file that loaded by what it defines, a file that failed by the id
memory), if there is one; and the **doubt**, the failed files before it the
memory knew nothing of, any of which may define the name. A failed file
the memory knows without the name did not define it. Re-homing keeps the
recorded id (a moved file keeps its contexts' ids); a reorder changes
nothing about it.

- **Parked, never in effect.** While a name is held (and for any parked
  name), its state starts no port-forward, causes no connection or
  reconnect, chooses no startup cluster, restores no tab, and sets no
  favourite, namespace, Prometheus URL or loading override on any context.
  `GetConfig` and `GetSession` do not carry it (`legacyContexts` and
  `heldContextNames` stay in the backend). Writes for a context always go
  to its own id entry; a name is no reference (`CodeNotFound`).
- **The guard.** While a held name's parked settings resolve to read-only
  (their own flag, else the global setting, as the build before ids
  resolved them: `config.Config.HeldReadOnly`), every loaded context of
  that name is read-only, whichever file it comes from:
  `AppService.ReadOnly(id) = own(id) || HeldReadOnly(name(id))`, where own
  is the context's entry with the global setting as default. Every guard
  reads it (every service method that writes, bulk, plugins,
  exec, the volume browser), and `GetResolvedPrefs` returns it with
  `heldReadOnly` saying when the held entry is the reason, which the
  cluster settings page shows (below). A same-named cluster is
  over-protected for the duration of a hold, which can always wait: the
  guard holds as long as the entry is parked. Nothing else changes a guard:
  a reload makes a context writable only when its name's hold ended, and
  then only the contexts the state did not merge into (the merge keeps the
  more protective read-only); the notice of the end names them.
- **A hold ends in three ways**, and parked state leaves the park only by
  these or by decision 4 (below):
  1. *By itself, into the recorded context only*: after any load, each
     doubtful file that loaded leaves the doubt; one that defines the name
     makes the state **contested**. Once the recorded context is loaded and
     nothing is in doubt or contested, the state merges into it, and the
     user is told: an `app:notice` the main window shows as a toast with a
     link to the kubeconfig problems, and the summary in the issues report
     (`merged`) for the rest of the run. Never into whichever context has
     the name now: while the recorded context does not load, a doubtful
     file never loads (it was removed from the list, or never comes back),
     the state is contested, or no context was recorded, it stays parked
     and held, guarding, until the user decides.
  2. *By the user*: the kubeconfig problems panel lists each parked name
     with what is kept (kinds and counts, never values), why, and the
     context it was recorded for; **Apply to…** (a loaded context of that
     name, the recorded one preselected; `ClusterService.ApplyParkedState`)
     and **Discard** (`DiscardParkedState`) first show what they will do
     (`PreviewParkedState`, `services.MergeSummary`: which context gets
     which kinds of settings, which parked values its own drop, what does
     not carry over, and which clusters stop being read-only) and run on
     confirmation. This is the way out of every hold that does not end by
     itself.
  3. *By removing the recorded context's file*: `RemoveKubeconfigPath` of
     the file the recorded context comes from (`Manager.SourceOf`, by the
     id memory when it is not loaded) discards the held name's parked
     state when nothing is in doubt or contested, as the old build deleted
     a removed file's settings. When something is, the state may be
     another file's: the recorded context is forgotten and the state stays
     parked for the user (review M2). Removing any other file changes
     nothing about whose the state is. While a name is held the memory
     keeps every remembered context of it (`configMemory.StoredIDs`), a
     missing file's included, for this.
- **The native client** never writes `config.json`: it does a merge or a
  discard that the user chose there in memory, keeps the choice in
  `session-native.json` (`parkedChoices`), and does it again at each start
  while the file keeps the same, which it says beside the problems with the
  kubeconfigs, as the same may be new there (`AppService.repeatChoices`;
  `NATIVE_PORT_PLAN.md` 7.10.2 has the decision).
- **A second klados** (`docs/ARCHITECTURE.md`, "Files that klados keeps")
  settles, merges and discards in memory only, by the same rules as the one
  that has the files. When it takes over, its changes go into what that one
  left, and it settles again (`AppService.rereadState`).
- **The conservative merge** (`config.Config.MergeParked`,
  `session.Session.MergeParked`), the same for every merge (the end of a
  hold, Apply, decision 4): the context's own values win field by field, at
  any depth of objects; the parked entry fills only what the context has
  not set; read-only is the more protective of the two (parked explicitly
  on, or parked unset under a global read-only setting while the context
  says off, sets it on); saved port-forwards join disabled (one with an id
  the context already has is left out); a namespace joins where the
  context has none; the startup cluster, connection and last active context
  do not carry over; open tabs reopen on the context, at once at a start,
  else at the next start (`pendingTabs`, since a running frontend saves its
  own tabs over the file). A parked value the context has its own value of
  is dropped: the entry is merged into exactly one context, and `.bak`
  keeps the file as it was before the migration.
- **Strays.** On every load, before anything else, state a migrated file
  keeps under a key that is no context id (loaded, remembered, of an id's
  form, or in-cluster) is parked (`config.Config.Park`,
  `session.Session.Park`; the held names' open tabs too): an interrupted
  first start, an older build's write after a downgrade, a `config.json`
  restored from `.bak` or an older copy. A name a file is known to define
  is held, with its record taken then (a name already held keeps its
  record; one held by an earlier build without a record gets one); any
  other stays legacy. Parked twice, the newer value wins and the earlier
  fills what it lacks (read-only: the more protective; forwards: both).
  The usual rules then merge it, or not, in the same load.
  Beside a `config.json` of a newer version nothing is parked.
- **Order of writes and crashes.** A merge or a discard (the end of a
  hold, Apply, Discard, decision 4) is decided in one write of
  `config.json`: its part merged or deleted, the name no longer held, and
  the outcome recorded (`parkedOutcomes`: into an id, or discarded). Then
  `session.json` does its part and the outcome is cleared. The next
  settling finishes any recorded outcome (`finishOutcomes`), so a crash at
  any write leaves either the whole entry parked and held, or the decision
  carried out into the context chosen, never split (review M3,
  `TestCrash_ApplyAndDiscardNeverSplit`). A `config.json` that cannot be
  written changes nothing, in memory either. The migration writes `config.json` (with `heldContextNames`)
  first; `session.json` migrates in the same start, parking its part. One
  lock (`AppService.parkMu`) serialises settling, Apply and Discard
  (`TestDiscardParked_TakesTheParkLock`); state
  writes by id need no lock with them, since nothing is ever keyed by a
  name a write could race.
- **Limits.** A file the old build loaded but that is **not listed at all**
  in this launch (`$KUBECONFIG` set in a shell, klados started from the
  desktop launcher), or a first file that is empty at the very first start,
  cannot be detected at the first start: its names migrate to the first
  context that loads. `config.json.bak` and `session.json.bak` hold the
  state as it was.
- **What was tried.** Until this rule, a held name kept its state in effect
  "as before ids": it was placed on a context (the name's first, later the
  context of its first known file: `Manager.Pin`), read and written through
  a name-keyed branch of every lookup (`Manager.StateKey`,
  `ContextOfStateKey`, `writeKey`), serialised by `WriteState` and
  `ChangeHeldState`, and a reload that left a connected context less
  protected disconnected it. Seven reviews in a row found another way for
  that placement to act on, or unprotect, the wrong cluster (forwards
  started against a same-named cluster after a file failed, moved or was
  removed; a guard lowered by a reset or a reload). Parking makes the
  promise simple enough to check directly.
- **Checked by a model**: `internal/services/contextstate_model_test.go`
  drives the real services through seeded random sequences (files failing,
  returning, moving with the old path still listed or not, reordered,
  emptied, gaining and losing names, two and three files defining a name,
  paths added and removed in the app, restarts, restarts with one state
  file's writes of the step lost, the id memory lost or put back from an
  older copy, an older build's name-keyed writes, user edits by id, the
  global switch, Apply and Discard) and asserts after every step: no
  connection, last active context, startup cluster or enabled forward
  comes from parked state (P1); every loaded context's guard is its own
  setting or a held entry of its name, a reload makes no context writable
  unless its name's hold ended, and `GetResolvedPrefs` and the issues panel
  agree (P2); every parked value is parked under its name, merged into
  exactly one context of that name by the conservative rule, or gone by a
  discard, a removal of the recorded context's file with nothing in doubt,
  or the context's own value, and moves only when the rule allows (P3);
  by itself a held name's state reaches only the one context the model
  derives from the scenario (the first file defining the name when it was
  parked, the failed files before it in doubt, kept through moves and
  reorders, forgotten when its file is removed in doubt), and the issues
  report must name that same context; every context's own
  state is what the user wrote by id and what merged into it (P4); nothing
  is stored under a name outside the park (P5). Its reference is its own:
  it knows each file's content and whether it is missing, broken or empty,
  and from that alone (load order, a name's first file, the failed files
  before it) what the rule allows; where only an emptied file is in doubt,
  or a context's file is unknown after the id memory changed, both of
  which depend on the id memory, it accepts either answer and goes on from
  what the product recorded. It generates an older build's write by name
  only where the record it gets is determined. Every value it writes is
  unique, so it finds where each went. 300 sequences in every test run,
  `-model.runs=N` and `-model.from=N` for more; 10000 pass. On the earlier
  rule (merge into the name's first context once nothing blocks it) it
  fails seed 465 (a reorder during a hold), and with the earlier removal
  rule seed 2. It does not
  generate `~/.kube/config` and the in-cluster context, imports, symlinks
  and a file listed twice, an unwritable or newer `config.json`, or
  `config.json` put back from `.bak` (`TestF2_ConfigRestoredOrOlder`).
  Tests by name: `internal/services/parked_test.go`,
  `parked_probes_test.go` (the reviewers' probes F1, N1 to N3, F2, R1, S1,
  B1, and M1 and M2 of the redesign's review, under this rule),
  `contextstate_crash_test.go` (a crash before each write of the first
  start and of the end of a hold), `contextkeys_test.go`.

**Legacy attachment** (decision 4): a parked name that is not held merges,
by the conservative rule above, only while `ResolveName` says
`NameUnique` and no failed source comes before that context (it may define
the name too, and may be its owner); never on ambiguity. It is listed in
the issues panel meanwhile, with Apply to… and Discard, so legacy state of
a name two files define no longer sits unseen. Tabs reopen only at a start.
A pass that merges nothing writes nothing. **Owner may reverse** that
nothing merged starts anything: local to `config.mergeMember` and
`session.Session.MergeParked`. Re-homing (decision 2) is unchanged and does
carry all of a context's state, see the risk under "Re-homing".

**Holds in the issues report.** `ListKubeconfigIssues` returns
`{"errors": [...], "parked": [...], "merged": [...]}`. Each parked entry
(`services.ParkedContext`) has the name, whether it is held and whether it
makes every context of the name read-only, the recorded context (`target`,
and whether it is loaded), the files in doubt and the contested ones, the
reason ("A kubeconfig file listed before the first one defining "prod" did
not load (…)", "…, listed before the context these settings were kept for,
define "prod" too", "They belong to a "prod" context whose file does not
load now", "No loaded kubeconfig file defines …", "2 loaded kubeconfig
files define …"), what is kept (`config.ParkedSettings`: the cluster
settings' names, a Prometheus URL, the count of forwards, the startup
cluster; `session.ParkedState`: a namespace, the count of tabs, a
connection) and the loaded contexts of the name to apply it to. `merged`
lists the summaries of entries merged by themselves in this run. The
failed source's own error says what it holds back ("It may define prod:
settings kept for them from before context ids apply to no context until
it loads, or until you apply or discard them (see below). Removing it from
the list leaves them for you to apply or discard"). A missing `$KUBECONFIG`
entry (which kubectl ignores) or an empty file is listed only while it
holds a name back ("file not found", "the file is empty"). The cluster
list's issues badge counts the errors and the parked entries.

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
  not saved. Nothing is parked beside it: state under a name in a
  current `session.json` cannot be held (the list is in the newer file), so
  it is left as it is (applying to no context), and no load logs that it
  parks it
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
user's newest edits, is parked under the name and merges conservatively
(decision 4): it fills only what the id's entry has not set, and a value
the id has its own of is dropped (`.bak.2` keeps it). Changes made in the
old build for a context the id had no entry for (a context first configured
there) move to the id as usual. `internal/services/contextkeys_test.go`
(`TestMigrateContextState_DowngradeThenUpgrade`) pins this.

**Other stored state.** Searched for anything else that embeds a context
name: `internal/config` and `internal/session` are the only state the backend
keeps per context. The OpenAPI schema cache is keyed by server URL,
`webkit-renderer.json` and plugin installs hold no context, and plugin storage
(`plugin-data/`, `plugins/<name>/`) is the plugin's own (task 7 documents that
plugins get ids). The frontend's localStorage is task 6.

**The seam between references and stored keys.** Until task 6 the frontend
sent and expected context names; since task 6 it sends ids, and the files
key per-context state by the same ids, so there is no translation: every
service method that takes a context reads and writes its state under that
id. Writes (`AppService.writeState`) take a loaded context's id or a
remembered id (`Manager.Remembers`: state the frontend read from
`GetConfig` for a context not loaded right now); any other reference, such
as a context name, is a `services.UnknownContextError` and nothing is
stored. Used by `ConfigService` `UpdateClusterSettings`,
`SetClusterSavedFilters`, `ClusterService.SwitchNamespace`
and `AppService.SetLastActiveContext` (a non-empty context). The handlers
answer it with `CodeNotFound` (`internal/server/resource_handler.go`,
`emptyResponse`), the message `context "x" is not loaded`.
`SetStartupBehavior` is the exception (review N4): it stores its value as
given, never refused. `GetConfig` and `GetSession` go out as stored, by id,
without parked state. The port-forward manager stores saved forwards under
the id, and `internal/server/realtime.go` gives the load plans each
per-cluster loading override under its id; a forward or override parked
under a name is no context's.

Where the frontend can meet `CodeNotFound`: when it writes for
a context that is not loaded at that moment, i.e. during a kubeconfig
rewrite, after the context's file went away, or from a stale tab or settings
page; since task 4 also when any other call names such a context (see
"Services, handlers and realtime"). `UpdateClusterSettings` (cluster settings page: toast and rollback),
`SwitchNamespace` (logged) and `SetLastActiveContext` (logged) catch it;
`SetClusterSavedFilters` now does too (`SavedFilterDropdown.svelte`: a toast,
the save form stays open; `settings/FilterSettings.svelte`: a toast and the
stored filters shown again), the one frontend change of the review fixes.
`SetStartupBehavior` no longer refuses (above). A list holds no colliding keys. No proto changed. The web app never showed
its tabs and has none since 2026-12-24: `openTabs` of a `session.json` that an
older build wrote stay in it as they are, and those of `session-native.json`
are the native client's.

**TLS verification.** `insecureSkipTLSVerify` was one switch for every cluster
and is a setting of each context (`clusters.<id>.insecureSkipTLSVerify`), off by
default. `Config.SplitSkipTLSVerify` takes the switch out of the file at the
first start that finds it (no new `schemaVersion`: the switch itself is the
mark), in one write that gives it to the contexts it applies to now
(`Manager.VerifiedContexts`): the loaded ones, but those that their kubeconfig
exempts and those without TLS, and those remembered of a listed kubeconfig that
did not load (so while the switch is on, every remembered context counts as having
stored state). Whatever comes later is checked, and in doubt so is what a
kubeconfig defines that did not load and that the memory knows nothing of. The
user is told until they say that they read it (`tlsNotice`). An older klados
that reads the file afterwards finds no switch and checks every cluster; if it
or the user writes the switch again, the next start does the same again, and a
context with a value of its own keeps that, `false` too. A merge of parked state
never brings it to a context. The connections follow the setting at once
(`AppService.FollowTLSVerify`, to be called by whatever may change it).
A second klados, which does not have the files, does the same in memory and
follows what the first one saves; of two changes the check wins, and the word of
the first one on which contexts keep the switch (`config.keepProtection`).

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
  (the context's own setting, or a held entry of its name that says
  read-only). The host refuses `k8s.create`, `k8s.update`, `k8s.patch`,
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

- Unary RPCs: `clusterInterceptor`, a Connect server interceptor that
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
  (`GetResolvedPrefs`, `GetClusterPrefs`, `UpdateClusterSettings`,
  `SetClusterSavedFilters`) and the saved port-forward RPCs (`ListForwards`,
  `ListSavedPortForwards`, `RemoveSavedPortForward`,
  `SetPortForwardEnabled`, `ConnectSavedForward`) use
  `AppService.StateContextID`: a loaded context's id, else a remembered id
  (`Manager.Remembers`), else `CodeNotFound`; a name is no reference. The
  services read and write the state under that id; a held name's guard
  still applies to its contexts (`TestContextRefs_HeldNameByID`: read-only
  guard, prefs, a write lands under the id, Apply over the API).
  `writeState`'s own refusal stays behind the boundary as a second check.
- An empty `context` passes as it is (none, or all:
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
  and Helm the id it got, and `AppService.connectAtStart` the id;
  `forgetContexts` disconnects by id.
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
  to find a context (it keys by the id it sent).
- Messages a user reads name the context by its display name
  (`Manager.DisplayName`, the `KubeContext.displayName`: what the settings
  call it, or the name, plus the file label while another listed context has
  the name), never its id:
  `not connected to "prod · work.yaml"` (Manager `GetConnection`,
  `Activate`, `ListNamespaces`), the dial errors and "kept changing while
  connecting", the metrics "not available" errors,
  Helm's RBAC denial, the exec read-only refusal. A context with a
  unique name reads `"prod"` as before. Plugin payloads keep the
  kubeconfig name (`Manager.NameOf`). Tests:
  `TestContextID_NamesInMessages`,
  `TestErrors_NameTheContextByItsDisplayName`,
  `TestContextRefs_StreamsAndHelmByIDNotName`.

**Read-only on the server.** Every change the app makes to a cluster on
request is refused on the server while the cluster is read-only (its own
setting, else the global one, or a held entry of its name that says
read-only), whatever the UI shows or hides. One check,
`AppService.CheckWritable(id, action)` over `AppService.ReadOnly(id)`, which
the plugin host reads too. It sits in the services (stage 2 of
`docs/NATIVE_PORT_PLAN.md`): each method that writes runs through
`AppService.Serve` by itself and names what it does, so that a frontend in
the same process cannot skip it. The rule and what is exempt from it are at
the top of `internal/services/readonly.go`.
The refusal is `CodePermissionDenied` with `<action> refused: cluster
"<display name>" is read-only` (`services.ReadOnlyError`); the frontend
shows that text in its toasts, the YAML editor's save toast and the
terminal.

- A write that nobody named goes to no cluster: the gate of the connection
  refuses it (`cluster.WriteRefusedError`), read-only or not.
- Every exported service method is a write, exempt, a read or local in
  `internal/server/service_writes_test.go`;
  `TestServiceMethods_EveryOneIsClassified` fails for a new one until it is.
- Every RPC is classified in `internal/server/readonly.go`:
  `clusterWrites` or `readOnlySafe`.
  `clusterInterceptor` leaves a write to its service and serves every other
  RPC with a `context` as a read, whose writes the gate refuses. An RPC in
  neither table is served as a read, and
  `TestReadOnly_EveryProcedureIsClassified` fails until it is classified.
- Refused: resource create, update, YAML save (`UpdateResourceRaw`),
  delete and force delete, scale, restart, PVC expansion, rollout pause,
  resume and rollback, job deletes, cron job trigger, suspend and resume,
  apply manifest (labels and annotations are saved through
  `UpdateResourceRaw`); namespace create and delete; drain, cordon and
  uncordon; exec; Helm rollback, uninstall, test, release-secret delete and
  test-pod cleanup (klados has no Helm install or upgrade); volume browser
  start and replace and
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
  header's lock, or a kubeconfig reload, an older build's write or a
  migration that made a held name's read-only setting guard the context. Nothing
  has to be told: the gate asks `AppService.ReadOnly` again before every
  write that a service or a plugin sends, also after the write waited for
  its cluster. So these stop:
  - Every operation of several requests, before its next write: a manifest of
    several objects (the ones left are listed with the refusal), a clean-up
    of orphaned volume browser pods or Helm test pods.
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
    and every 500 ms; the drain stops there; the node stays cordoned. Its
    result (`DrainReadOnly`, `internal/services/drain.go`) lists the pods
    left (review N5): `Evicted, still terminating` (the API server accepted
    the eviction, or the pod is marked for deletion) or `Not evicted` (never
    sent before the stop, or refused, with the refusal); a pod is gone when
    kubectl saw it go, it is not there any more, or another pod has its name.
    On a real node with ordinary grace periods nearly every pod is still
    terminating. A drain on a cluster without the eviction API deletes pods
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
    pause, resume and rollback and every other single request once it is
    sent (nothing is left to stop), klados's volume browser pod (klados's own; its shell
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
  `TestReadOnly_EveryServiceWriteIsRefusedOnBothPaths` (in process and by
  RPC, against an API that must see no write),
  `TestReadOnly_TurnedOnMidwayStopsTheOperation`,
  `TestReadOnly_VolumeBrowserSpawnIsRefused`,
  `TestReadOnly_HeldNameRefusesWritesByID`,
  `TestVolumeBrowserService_ReadOnlyCluster`, and the browser check "a
  write refused on the server for a read-only cluster shows its message".

**Port-forwards (task 5).** Keyed by id: hooks, the boundary and the
supervisors all pass ids, and `ForwardSpec.ContextName` is the id. Saved
forwards are stored under the id, and restore on the context whose id they
are stored under and on no other of the same name
(`TestContextRefs_PortForwardsByID`); a forward parked under a name is no
context's (`TestSavedForwards_StoredByContextID`).

**Load plans (task 5).** Plans are looked up by the id, and each
per-cluster loading override is the one stored under the id; one parked
under a name is no context's (`TestRealtimePlansIgnoreParkedOverride`). Drain changes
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
  and pop-out tabs, view and object queries, bulk bodies,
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
- **Parked state.** The kubeconfig problems panel (`KubeconfigIssues.svelte`,
  on the cluster list; `clusterStore.issuesOpen`) lists the parked names of
  `ListKubeconfigIssues().parked` with what is kept, why, whether they make
  every context of the name read-only, and Apply to… (a select of the
  loaded contexts of the name) and Discard (a second click confirms). The
  cluster settings page reads `GetResolvedPrefs().heldReadOnly`: when a
  held entry makes the cluster read-only it says so, links to the panel and
  disables its own read-only switches, which would do nothing until then.
  `clusterStore.heldReadOnly(id)` gives the parked entry that does. The
  frontend reads no other per-context state by name.
- **Stored references.** At startup the session's tabs go through
  `migrateRef`: an id stays, a name one listed context has becomes its id
  (the backend parks a held name's tabs, so none reach it), anything else
  stays as it is (the tab bar of `@klados/ui` does not show these tabs
  today). The startup cluster is a picker of the listed contexts
  (`GeneralSettings.svelte`) that stores ids; a stored unique name shows as
  its context, a name several listed contexts have as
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

- `synthetic.ParseSpec` takes `twin_kubeconfig=true`: `internal/fakecluster`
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
- The `e2e:browser` task creates its work directory in `/tmp` whatever
  `$TMPDIR` says: Chromium's singleton socket must fit in 108 bytes.
  `e2e:migration` starts no browser and uses `$TMPDIR` (default `/tmp`).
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
   So `clusterInterceptor`, `contextIDs` and the bulk, download and volume
   browser routes refuse a name as `CodeNotFound` with no change of their
   own; the realtime wrappers that resolved views, watches and plugin
   streams (`contextViews`, `contextObjects`, `Realtime.ContextViews`,
   `pluginStreams.contextID`) are gone, and the plugin host's
   `hostContext`. `stateProcedures` and `StateContextID` stay for
   remembered ids.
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
9. **Removed.** `Manager.StateKey`, `ContextOfStateKey`, `SetHeldNames`,
   `Pin`, `WriteState`, `ChangeHeldState`, `OnStateWrite`, the services'
   `stateKey`, `writeKey`, `inState`, placement and release, and the
   frontend's `stateKey`/`contextOfStateKey`: state is parked, never in
   effect by name ("Parked state and held names").
10. Done in task 5. `configKey` is gone: saved forwards are stored by id.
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
startup cluster of a name one listed context has).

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
(`AppService.ReadOnly`, so a held name's flag counts), and the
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

### The native client

It runs beside the desktop app and never writes `config.json`
(`docs/NATIVE_PORT_PLAN.md` 7.10.2). So:

- What it keeps of a context (settings, port-forwards, favourites, tabs) is under the
  context's id in `session-native.json`, never under a name.
- The kubeconfigs added in it are listed there too, and copies go to
  `kubeconfigs-native`, not `kubeconfigs`: an import that takes the place of an older
  one, or a removal, never touches a file that the desktop app lists. The same
  kubeconfig imported in both gives twins.
- A migration or a merge of parked state that it does by itself, as every klados does at
  the start, holds in its memory only. Its list of clusters shows what is parked and why,
  with the merges of this run. Apply to… and Discard hold for this client alone: the
  choice is kept in its session (`session.ParkedChoice`) and done again at each start.
- Removing a kubeconfig forgets what is set for its contexts, in its own files, and
  deletes its own copy once `session-native.json` is saved without it
  (`AppService.KeepKubeconfigs`).

## Decisions for the owner

1. Identity: a stable opaque id per (source, context), with the context name for display only? **Recommended: yes (option A).**
2. When a kubeconfig file moves or is renamed, should its contexts keep their ids (and settings) by matching name, server and user against contexts whose source is gone? **Recommended: yes.**
3. How should two contexts with the same name be told apart in the UI? **Recommended: append the file name only when names collide (`prod · work.yaml`).**
4. State stored under a name that is not loaded at upgrade time: keep it and attach it when exactly one context of that name appears? **Recommended: yes; never attach on ambiguity.**
5. Plugin API: accept context names next to ids for one release? **Recommended: yes, with a deprecation warning.**
6. URLs: `/c/<id>/…` only, with old name URLs redirected while the name is unique? **Recommended: yes.**
7. Split kubeconfigs work when the reference is unambiguous (built: a cluster or user missing from the context's file comes from the only other file that defines it; ambiguity is an error). Keep it that way in the id design, with the id taken from the context's own file only? **Recommended: yes.**
