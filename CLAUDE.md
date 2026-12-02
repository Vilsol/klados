# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Module

`github.com/Vilsol/klados` — Go 1.26. Transport is ConnectRPC (connect-go v2, `connectrpc.com/connect/v2`) + a server-streamed event hub (see `proto/klados/v1/`, `internal/server/`); Wails v3 remains only as the desktop window shell.

## Monorepo

pnpm workspace (`pnpm-workspace.yaml`): `frontend/`, `packages/*`, `apps/*`. Use `pnpm install` (not npm).

Tool versions managed by `mise.toml` (wails3, go-jsonschema, node 25, tinygo, pnpm).

## Build

```bash
# Dev mode (hot reload, starts Vite + Go watcher)
task dev

# Frontend only
cd frontend && pnpm install && pnpm build

# Desktop binary (requires CGO for Wails/GTK on Linux). Run it from
# `nix develop` (or the Nix package): an unwrapped binary lacks GTK's
# GSettings schemas, and the app then disables GTK file dialogs.
go build .

# Headless server binary (no CGO/Wails — what the Docker image builds)
go build -tags headless .

# Run the self-hosted web server (serves the embedded SPA + ConnectRPC API)
./klados serve --addr :8080

# Container image + Kubernetes manifests
docker build -t klados .        # see deploy/kubernetes/klados.yaml

# Generate ConnectRPC code (required after clone and after editing
# proto/klados/v1/*.proto; outputs gen/ and frontend/src/gen/, both gitignored):
buf generate

# Regenerate plugin types from JSON Schemas:
mise run generate:plugin-types

# Type-check frontend:
cd frontend && pnpm check
```

## Test

```bash
# The CI gate (.github/workflows/ci.yml) — codegen, go vet (both tags),
# go test -race, pnpm check/test/build. Each CI step is one ci:* mise task.
# Needs `mise install` once, plus GTK/WebKit dev headers for the desktop tag.
mise run ci
# ...and report every failure rather than stopping at the first:
mise run --continue-on-error ci

# Go — packages that don't need CGO (fast)
go test ./internal/config/ ./internal/session/ ./internal/cluster/ ./internal/server/ ./internal/watcher/ -v

# Go — all packages
go test ./internal/... -v

# Single Go test
go test ./internal/cluster/ -run TestLoadKubeconfigs -v

# Integration tests (requires a live cluster)
go test ./internal/... -v -tags integration

# Frontend
cd frontend && pnpm test

# Single frontend test file
cd frontend && npx vitest run src/lib/__tests__/Header.svelte.test.ts
```

## Architecture

### Data flow

```
Kubernetes API → cluster.Manager (dynamic client)
                      ↓
              resource.ResourceEngine  →  List/Get/Delete via dynamic.Interface
              resource.EnricherRegistry →  per-GVR Enricher injects computed fields
                      ↓
              watcher.WatchManager    →  emits watch:{ctx}:{gvr}:{ns} into server.Hub
                      ↓
              server.Hub              →  coalesces bursts (~75ms), fans out to
                                          Connect server-streams (EventService.Subscribe)
              services.*              →  RPC layer, adapted by internal/server handlers
                                          (ConnectRPC over HTTP/2 h2c)
                      ↓
              frontend ResourceStore  →  subscribes via the @wailsio/runtime shim
                                          (Vite alias → src/lib/transport/), owns items[]
                      ↓
              ResourceList.svelte     →  TanStack Virtual, CEL column rendering
```

That flow is the **old list engine**. The **new list engine** (`internal/realtime` behind a realtime Session over WebSocket, `ViewListPage` and the `lib/realtime/` stores) is the default in both the desktop app and `klados serve`. The old one stays as a fallback for the owner's trial, behind the config field `experimental.newListEngine` (Settings → General → New list engine): absent or `true` means new, `false` means old; turning it back on removes the field. The frontend mirrors it in localStorage (`klados:experiments:newListEngine`, `"0"`/`"1"`, missing means on) so the first paint and pop-outs know it before `GetConfig` answers; `GetConfig` always sends the resolved boolean. The list roots carry `data-list-engine="realtime"` or `"classic"` for tests and browser checks. Stage D of `docs/DEFAULT_ENGINE_PLAN.md` deletes the old engine and the setting.

Both deployment shapes run this same stack: `klados serve` binds it publicly
(Kubernetes/remote, port-forwarding disabled via GetCapabilities), the desktop
shell (`cmd/desktop.go`, default build) runs it on loopback and points a Wails
webview at it. Logs/exec ride plain WebSockets (`/ws/logs/{id}`,
`/ws/exec/{id}`) because exec needs full duplex, which browser fetch cannot do.

Desktop-only native features (file dialogs, pop-out OS windows) are provided
by a `server.Desktop` interface the Wails shell implements; server mode passes
nil and the handlers return `CodeUnimplemented`, which the frontend catches to
fall back to web equivalents (file inputs, `window.open`). `GetCapabilities`
(`capabilitiesStore`) lets the UI hide features up front. On Linux the shell's
file dialogs (`cmd/filedialogs.go`) try the XDG desktop portal first, then GTK
only if its file-chooser schema resolves (GTK aborts the process otherwise),
then the downloads folder (save) or `ErrNoFileDialog` (open). Tests never reach
the real session bus or display: `testenv` points both elsewhere, and D-Bus
tests use a private bus that cannot activate services. `task dev` still hot-
reloads: `wails3 dev` exports `FRONTEND_DEVSERVER_URL`, and the server reverse-
proxies non-API requests (including Vite's HMR websocket) to it, keeping the
API same-origin.

### Go backend (`internal/`)

| Package | Responsibility |
|---|---|
| `logging/` | `Setup()` returns `context.Context` with tint-backed slog logger via slox. Use `slox.Info(ctx, ...)` everywhere — never pass `*slog.Logger` directly. |
| `config/` | JSON config at `$XDG_CONFIG_HOME/klados/config.json` |
| `session/` | State at `$XDG_STATE_HOME/klados/session.json`, debounced 500ms save |
| `cluster/` | `Manager`: kubeconfig loading, connect/disconnect, health monitor (15s), `DiscoverResources()` emits `discovery:{ctx}:resources` on connect |
| `resource/` | `Registry` (CEL-validated descriptors), `ResourceEngine` (List/Get/Delete), `EnricherRegistry` + per-resource enrichers that inject display fields into unstructured objects |
| `watcher/` | `WatchManager`: start/stop per `(ctx, gvr, namespace)` key; 30s grace period before actually stopping; emits `watch:{ctx}:{gvr}:{ns}` events with `{type, object}` payload (managedFields stripped) |
| `server/` | The transport: `Hub` (coalescing event bus), ConnectRPC handlers adapting `services/`, WebSocket routes for logs/exec, plugin static serving, SPA serving, `Bootstrap()` service wiring shared by `serve` and desktop |
| `logs/` | `LogStreamer`: per-container log streaming over WebSocket (log bytes in binary frames, JSON control in text frames), 1024-item buffered channel for backpressure; `OpenLogs` backs downloads (`GET /download/logs`, desktop `POST /save/logs` via a native save dialog) |
| `exec/` | `ExecManager`: interactive shell sessions via WebSocket, resize via text JSON frames |
| `portforward/` | `Manager`: port-forward lifecycle, emits `portforward:{ctx}:{id}` (per-forward) and `portforward:{ctx}:updated` (aggregate) events |
| `metrics/` | Metrics collection and aggregation |
| `services/` | Transport-agnostic service layer (`Startup(ctx)`/`Shutdown()` lifecycle, injected `emit`/`on`) — `AppService` owns `cluster.Manager`; `ResourceService` owns `ResourceEngine` and `WatchManager` |
| `plugin/` | Plugin system: wazero Wasm runtime, manifest validation, permission enforcement, enricher adapter, hot reload via fsnotify. See [PLUGIN_ARCHITECTURE.md](PLUGIN_ARCHITECTURE.md) for full spec. |

### GVR format

Dot-separated: `apps.v1.deployments`, `core.v1.pods`, `networking.k8s.io.v1.ingresses`. The `core` prefix replaces empty group. `ParseGVR()` splits from the right (handles groups with dots).

### Three-stage rendering pipeline

1. **Go enricher** — injects computed fields into `unstructured.Unstructured` (e.g. `status.readyDisplay`, `status.restartCount`)
2. **CEL extraction** — column `expr` strings evaluated at render time via `cel-js` `evalExpr(expr, obj)`
3. **Frontend renderer** — `renderType`: `text` | `badge` | `age` | `progress`

Adding a new resource type requires: a `Descriptor` in `internal/resource/builtin.go` (optional enricher), and the descriptor is automatically serialized to the frontend via `GetDescriptors()`. Unknown GVRs get a fallback descriptor (Name, Namespace, Age).

### Events

Frontend code still imports `Events` from `@wailsio/runtime`, but a Vite alias resolves that to `src/lib/transport/wails-runtime.ts`, which backs `Events.On(topic)` with one Connect server-stream per subscription (auto-reconnect with backoff) and `Events.Emit` with `EventService.Publish`. Callbacks receive `{ name, data }` — always unwrap with `wailsEvent.data`. `Events.On()` returns an unsubscribe function.

### Bindings facade

`frontend/bindings/.../services/*.js` keep their original module paths and export names but are hand-written facades over the generated connect-web clients (`frontend/src/gen/`, from `buf generate`). Structured results ride as `bytes *_json` proto fields decoded with `fromJsonBytes` — byte-identical to the old Wails JSON shapes. After changing a proto, run `buf generate`; after changing a service signature, update the proto + handler + facade.

### Connect handlers

`internal/server/*_handler.go` implement the generated `kladosv1connect.*ServiceHandler` interfaces on plain messages (`func(ctx, *kladosv1.XRequest) (*kladosv1.XResponse, error)`). `Server.connectServer()` registers them all on one `*connect.Server`, which `connecthttp.Mount` puts on the mux behind the middleware. Only a `*connect.Error` the handler creates sends its message to the client; any other error arrives as a bare code, so wrap service errors as `connect.NewError(code, err.Error()).WithCause(err)` (the frontend shows that text in toasts). Handler tests drive `connectServer()` through `connectinprocess` and over HTTP; see `internal/server/connect_test.go`.

### Load plans (realtime engine)

On the new list engine, `internal/realtime` loads each kind by a **load plan** (`docs/REALTIME_REDESIGN.md` section 22; the package comment of `internal/realtime/api.go` is the spec): steps that partition the kind by field selector, each a list-and-watch in full or as metadata only (`Accept: …;as=PartialObjectMetadataList`), all inside one Store, plus an optional metadata-only first sweep that retires once the steps have loaded. `engine.Plans` builds them from the descriptor's `loadPlan` (built-in Secrets: Helm release Secrets as metadata only, Keys a constant 1; Events opt out of metadata first) and the `realtime.loading` settings (`metadataFirst`, off by default; `fullSweep` `always` (default) / `onDemand` / `auto`), global with a per-cluster override in `ClusterPrefs.realtime.loading`. Metadata Records show detail cells as `PENDING`; on demand the full sweep starts on "Load details", a sort or CEL filter on a detail column, or an export, never on opening the drawer (that fetches the one object). A change of a warm Store's steps restarts it, which publishes deletes for live objects to every listener. End-to-end tests over the fake cluster's HTTP API: `internal/realtime/engine/loadplans_*_test.go`.

### Frontend (`frontend/src/`)

| Path | Responsibility |
|---|---|
| `lib/stores/cluster.svelte.ts` | `clusterStore` singleton: contexts, `activeContext`, `selectedNamespaces[]` (empty = all namespaces), namespace list |
| `lib/stores/resource.svelte.ts` | `ResourceStore` (created per page): owns watch lifecycle, holds `items[]` |
| `lib/stores/session.svelte.ts` | Sidebar collapsed state, tab list |
| `lib/stores/notification.svelte.ts` | Toast queue (5s auto-dismiss) |
| `lib/registry/index.ts` | `DescriptorRegistry`: loads from Go via `GetDescriptors()`, provides `get(gvr)` with fallback; `evalExpr()` for CEL |
| `lib/registry/loaded.svelte.ts` | Reactive signal (`registryLoaded()`) — gate descriptor lookups behind this |
| `routes/routes.ts` | `/ → ClusterList`, `/c/:ctx → ClusterOverview`, `/c/:ctx/:gvr → ResourceListPage`, `/c/:ctx/:gvr/:ns/:name → ResourceDetailPage` |

### Namespace selection

`clusterStore.selectedNamespaces: string[]` — empty means all namespaces. `ResourceListPage` passes `watchNamespace = selectedNamespaces.length === 1 ? selectedNamespaces[0] : ''` to the watch (empty = all). Multi-select filters client-side in `ResourceList`.

## VCS

This repo uses plain git. At the end of every unit of work (bugfix, feature, small change, etc.), create a logical git commit. Never leave work uncommitted.

## Conventions

- **Svelte 5 runes** (`$state`, `$derived`, `$effect`, `$props`) — class-based stores exported as singletons. Never use `.svelte.ts` extension for non-reactive files (the Vite Svelte plugin treats any `.svelte.*` import as a component).
- **Tailwind v4** custom tokens: `bg`, `fg`, `muted`, `border`, `accent`, `surface`, `surface-hover`, `destructive`. Dark mode via `.dark` on `<html>`.
- **Logging**: `slox.Info/Warn/Error(ctx, msg, key, val...)` — context carries the logger. Structs store `ctx context.Context` (not `*slog.Logger`).
- **Tests**: `testza` for Go assertions, `vitest` + `@testing-library/svelte` for frontend. Frontend tests mock `@wailsio/runtime` (in `setup.ts`) and must also mock any binding they import transitively.
- **Wails bindings**: TypeScript files at `frontend/bindings/...` — import with `.js` extension (ESM pattern). Regenerate after any Go service change.
