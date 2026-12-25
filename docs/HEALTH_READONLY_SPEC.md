# Cluster Health Dashboard & Read-only Mode

> **Status: a design of April 2026, built, kept as a record.** What is otherwise today:
>
> - There is no page `/c/:ctx/health` and no `HealthSummaryWidget`: health is on the overview of a cluster, the template `internal/plugin/ui/builtin/cluster.yaml`.
> - Read-only can be set for one cluster, too, and its own setting wins. The server enforces it (`docs/KUBECONFIG_IDENTITY.md`, "Read-only on the server"), not the buttons alone.
> - Plugin commands run on a read-only cluster, and each of their writes is refused.
> - There is no WatchManager any more.
> - What the cluster lets the user do (RBAC) no longer makes klados read-only: it turns single actions off. The next section is what is built; what this design said of permissions is gone from the rest.

## What the user may do

`cluster.Manager.May` (`internal/cluster/rights.go`) is the one place that says whether the user may do a verb on a kind, or a subresource of it, in a namespace, to an object: **yes, no, or not known**. `services.AppService.Refusal` (`internal/services/rights.go`) is over it, for both frontends: it knows which requests klados makes for each action, and gives the reason in plain words ("The cluster does not let you delete pods in namespace team-a"), or nothing. An action on many objects is off when it is refused for all of them; the question before it says which of them will be refused (`RefusalOfSome`), as far as they are in no more than 10 namespaces. A tab with a shell or a log that the user has no right to says so in the same words.

**It is help, and no protection.** The API server judges every call by itself. So only a proven "no" turns an action off. What is not known leaves it on: an API server that refuses reviews, an outage, an answer that takes longer than 3 s, "anywhere" where some namespace may allow it, more than 10 namespaces at once, a right to some objects by name when no name is known.

**Which requests.**

- The rules of a namespace (`SelfSubjectRulesReview`): one request answers every action that is allowed there, on every object. For a kind without namespaces the rules of `kube-system` do, which klados reads for the lists anyway; a Role there that names such a kind can make a wrong "yes", never a wrong "no".
- A missing rule proves nothing: an API server may not be able to name all of them (`incomplete`: it also asks a webhook, as EKS, GKE and AKS do), and says nothing of what an authorizer without rules allows (`system:masters`). Then the action is asked about (`SelfSubjectAccessReview`): once for all objects of the kind in the namespace, and, if the rules were incomplete, after a "no" for the one object, as a rule may name it.
- Nothing is asked before somebody opens an object, a menu or a dialog, or picks rows; only "Create" above a list asks for the namespaces that are selected, if they are few. Nothing is asked for each row. With 1,000 namespaces, only the ones worked in are asked about.
- An answer is good for a minute, and at most 256 are kept for each connection. They go when the connection is made anew (other credentials, another kubeconfig), when the cluster is back after an outage or a refused login, and when the API server refuses a write, a shell, a port-forward or a log with 403 (at most every 10 s, however many are refused). The topic `cluster:<id>:permissions` tells the frontends to ask again. The web app also does by itself after a minute while something on screen is off.

**The gate.** A review is a POST. The gate of the connection (`link.go`, `isReview`) lets exactly `POST <server>/apis/authorization.k8s.io/v1/selfsubjectaccessreviews` and `…/selfsubjectrulesreviews` pass as reads, on read-only clusters too, and nothing that only looks like them (another method or path, the same path behind a proxied service): `TestGate_OnlyReviewsPassAsReads`.

**Where it shows.** Where read-only says so, after read-only: the toolbar of an object, the bar and the menu of a list, the dialog that deletes, editing the YAML, "Create" above a list, shells (native), and the templates (`patch`, `delete`, a dialog whose form submits a patch, editable YAML, a terminal, and the commands of klados' own). A button stays the same button in the same place when the answer comes; the row menu of the native client stays as it was when it was opened, and says why when the line is chosen. An action on many objects is off only if the user may do it to none of them.

**What scaling needs** is what is sent. The kinds of `apps` can be scaled by a patch of `<kind>/scale` or of the object, and roles name the one or the other, so either right will do (`AppService.scalesBy`): the button of the web app takes the subresource unless only the object may be patched, and `Bulk` (the native client, and a selection in the web app) the object, which it can name by its UID, unless only the subresource may be. Any other kind is scaled by its subresource.

**What is left to the cluster.** A drain is off without the right to patch nodes and that to evict pods everywhere (a node that is cordoned already is not patched); whether each pod may be evicted is said by the drain. The status of a kind without a status subresource is a field of the object, so the right to patch that will do. A Helm rollback, uninstall or test is off without the right to the Secrets (a test: to create pods or jobs) that it needs in the release's namespace; the rights to what the release consists of are not looked at. Apply has its answer for each object from the dry run. Commands and `apply` of plugins stay on: nobody knows beforehand what they send.

A list that the user may not read says so by itself (`docs/REALTIME_REDESIGN.md`, "RBAC fallback").

## Context

Two related features: a cluster-level health dashboard showing infrastructure signals that aren't tied to any specific resource, and a read-only mode that can be toggled globally. Both inform the same underlying question — "what can this user do in this cluster?" — so they share data flow and UI conventions.

## Decisions

**Health polling as a separate ticker, not WatchManager**
Most health signals (`/healthz`, `/readyz`, componentstatuses, node count) are either HTTP endpoints or non-watchable resources. The WatchManager's watch-event model doesn't apply. A dedicated goroutine with a 10s ticker per connected context is simpler and correct. On disconnect, the ticker goroutine is cancelled via the existing connection context.

**Cluster health emitted as Wails events**
Rather than a pull RPC, the backend emits `cluster:{ctx}:health` every 10 seconds (and immediately on connect). The frontend subscribes and updates a reactive store. This keeps the health page live without the frontend managing its own polling timer.

**Read-only is a global config flag, not per-cluster**
It's a deliberate user choice ("I'm browsing production clusters, lock me out of writes"). Stored in `config.json`, loaded on startup, toggled from the header. It applies to the entire app regardless of which cluster is active.

**API group unavailability → whole sidebar section grayed out**
If a GVR's API group is not in `DiscoveredResources`, the sidebar entry is rendered but non-interactive with a tooltip: "API group `autoscaling/v2` not available on this cluster." The list page itself shouldn't be navigable — querying an unavailable API would return 404. This signal already exists in `DiscoverResources()` output; it just needs to be surfaced in the sidebar and descriptor registry.

**componentstatuses kept as best-effort**
Known deprecated since 1.19, absent on some distros. If the API returns 404 or non-2xx, the component is shown as "Unavailable (not exposed by this cluster)" rather than "Unhealthy." No error toast.

**Port-forwarding is exempt from read-only mode**
It's a local tunnel, not a mutating API call. Blocking it in read-only would be surprising and unhelpful.

## Rejected Alternatives

**Per-cluster read-only setting**
Would require UI to configure per-cluster and complicate the config schema. The global flag covers the primary use case (cautious browsing of production) without that complexity.

**Health dashboard as part of ClusterOverview**
The signal count is large enough to warrant its own page. ClusterOverview can show a summary badge/widget that links to it.

## Library Selections

| Library | Purpose | Why chosen | Alternatives considered |
|---------|---------|------------|------------------------|
| `k8s.io/client-go/kubernetes` (already present) | componentstatuses, node list | Already in go.mod; typed client for core APIs | dynamic client (would need manual unstructured parsing) |
| `net/http` via REST client | `/healthz`, `/readyz`, `/livez` | Already accessible via `client.Discovery().RESTClient()` | Separate HTTP client (unnecessary) |

## Priorities & Tradeoffs

Optimizing for **correctness over comprehensiveness** — only emit health signals we can reliably interpret. A false "healthy" is better than a false "unhealthy" (hence the componentstatuses fallback). Deprioritizing cert expiry detection (requires cluster-admin access to `secrets` in `kube-system`, too privileged to assume).

## Potential Gotchas

- `/healthz` etc. must be called via `client.Discovery().RESTClient().Get().AbsPath("/healthz").DoRaw(ctx)` — not via the typed or dynamic client. The response is plain text `ok`, not JSON.
- Node list to count Ready/NotReady nodes requires a `LIST nodes` permission. If the user lacks it, the node gauge should show "Insufficient permissions" rather than failing silently or crashing.
- The 10s ticker goroutine must be started after the metrics-server / API server is confirmed reachable, or the first N ticks will all fail and produce noisy logs. Gate start behind the existing `DiscoverResources` completion.
- `componentstatuses` returns an item per component; the `conditions` field holds status. The `type: Healthy` condition with `status: "True"` is the healthy signal. Some clusters return zero items (not 404) — treat empty list as "not exposed."
- Read-only mode must propagate to plugin command dispatch. `WasmRuntime.CallCommand` should check the flag before invoking; the error message should be "App is in read-only mode."
- API group graying in the sidebar: `DiscoverResources` runs async after connect. There's a brief window where sidebar entries appear before the discovery completes. Show a loading state rather than briefly showing all entries as available.

## Implementation Details

### New types — `internal/cluster/health.go`

```go
type HealthStatus int

const (
    HealthOK HealthStatus = iota
    HealthDegraded
    HealthUnknown // e.g. componentstatuses not exposed
)

type APIServerHealth struct {
    Livez   HealthStatus
    Readyz  HealthStatus
    Healthz HealthStatus
}

type ComponentHealth struct {
    Name    string
    Status  HealthStatus
    Message string
}

type NodeSummary struct {
    Total              int
    Ready              int
    NotReady           int
    SchedulingDisabled int
    PermissionDenied   bool // LIST nodes was denied
}

type ClusterHealth struct {
    APIServer  APIServerHealth
    Components []ComponentHealth // empty = not exposed by cluster
    Nodes      NodeSummary
    CheckedAt  time.Time
}

func CheckHealth(ctx context.Context, conn *Connection) ClusterHealth
```

### Changes to `internal/cluster/manager.go`

```go
// Added to Connection:
type Connection struct {
    // ... existing fields ...
    healthStop  context.CancelFunc
}

// Manager gains:
func (m *Manager) startHealthPoller(ctx context.Context, connCtx string, conn *Connection)
// - ticker every 10s
// - calls CheckHealth, emits "cluster:{connCtx}:health" via wailsruntime.EventsEmit
// - stopped via conn.healthStop on disconnect
```

### Config change — `internal/config/config.go`

```go
type Config struct {
    // ... existing fields ...
    ReadOnly bool `json:"readOnly,omitempty"`
}
```

### New Wails service methods — `services/AppService`

```go
func (s *AppService) SetReadOnly(ctx context.Context, enabled bool) error
func (s *AppService) GetClusterHealth(ctx context.Context, connCtx string) (cluster.ClusterHealth, error)
// GetClusterHealth is for initial load; subsequent updates arrive via event
```

### Frontend data flow

```
cluster connect
  → startHealthPoller()         → emits cluster:{ctx}:health every 10s
  → DiscoverResources()         → emits discovery:{ctx}:resources (existing)

clusterStore.svelte.ts additions:
  isReadOnly: boolean                          // from config (loaded on init)

computed (per active context):
  canMutate = !isReadOnly
```

### New route

```
/c/:ctx/health  →  ClusterHealthPage.svelte
```

`ClusterOverview` (`/c/:ctx`) gets a `HealthSummaryWidget` that shows a single OK/degraded badge linking to the full page.

### Sidebar grayed-out logic

```typescript
// In sidebar entry rendering:
const available = descriptorRegistry.isGVRAvailable(gvr) // checks discoveredResources
const disabled = !available

// Rendered as:
<SidebarItem
  disabled={disabled}
  tooltip={disabled ? `API group not available on this cluster` : undefined}
/>
```

`DescriptorRegistry` gains `isGVRAvailable(gvr: string): boolean` backed by the set populated from `discovery:{ctx}:resources`.

### Read-only action gate

Single utility used everywhere a mutating action is rendered:

```typescript
// lib/stores/cluster.svelte.ts
canMutate(): boolean  // !isReadOnly

// Usage in any action button:
<Button disabled={!clusterStore.canMutate()} title={!clusterStore.canMutate() ? "Read-only mode" : undefined}>
  Delete
</Button>
```

## Definition of Done

- Health page at `/c/:ctx/health` shows API server (livez/readyz/healthz), component statuses, and node gauge; auto-refreshes every 10s
- componentstatuses showing 404/empty renders "not exposed by this cluster" — no error state
- Header toggle persists to `config.json`; survives app restart
- `canMutate()` gates all delete/scale/edit/apply actions across the UI
- Plugin `CallCommand` checks `isReadOnly` and returns an error without invoking Wasm
- Sidebar entries for unavailable API groups are grayed out with tooltip; clicking them does nothing
- Node gauge shows "Insufficient permissions" when LIST nodes is denied rather than showing zeros
- Port-forward is unaffected by read-only mode
