# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Module

`github.com/Vilsol/klados` — Go 1.26. Transport is ConnectRPC (connect-go v2, `connectrpc.com/connect/v2`) + a server-streamed event hub (see `proto/klados/v1/`, `internal/server/`); Wails v3 remains only as the desktop window shell.

## Monorepo

pnpm workspace (`pnpm-workspace.yaml`): `frontend/`, `packages/*`, `apps/*`. Use `pnpm install` (not npm).

Tool versions managed by `mise.toml` (Go, node 25, pnpm, buf and the protoc plugins, wails3, tinygo).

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

# Run the self-hosted web server (serves the embedded SPA + ConnectRPC API) on
# 127.0.0.1:8080; it has no login, so --addr :8080 opens it to the network
./klados serve

# Container image + Kubernetes manifests
docker build -t klados .        # see deploy/kubernetes/klados.yaml

# Generate ConnectRPC code (required after clone and after editing
# proto/klados/v1/*.proto; outputs gen/ and frontend/src/gen/, both gitignored):
buf generate

# Native client preview, read-only without --allow-writes (see "Native client"); binary in bin/klados-native:
mise run native:run
mise run native:run -- --fake-cluster pods=1000,churn=10
mise run native:run -- --plugins      # with the installed plugins
# ...as a Nix package with its libraries (`mise run native:startup` times it):
nix run .#native
# ...as an AppImage, a deb and an rpm in bin/packages:
mise run native:packages

# Regenerate plugin types from JSON Schemas (required after editing schemas/;
# no output is hand-edited, function signatures are `tsType` in the schema):
mise run generate:plugin-types

# The web app's types of the JSON in klados' RPCs, from the Go types (required
# after changing one, or a handler of internal/server; see "Bindings facade"):
mise run generate:web-types

# Rewrite docs/plugin-ui (reference and gallery of templates) after editing
# schemas/ui.v1.json, the function tables of docs/PLUGIN_UI.md 5.3 or the
# conformance suite; internal/plugin/author/reference's test compares them.
mise run docs:plugin-ui

# The licences of what others made of each product, into the binary, the
# packages and the settings of both frontends. Fails for a dependency whose
# licence does not go with Apache-2.0 (build/notices/licence.go); part of ci:
mise run ci:notices

# Type-check frontend:
cd frontend && pnpm check
# ...and with the type errors it misses in .ts files (1 min; ci runs both):
cd frontend && pnpm check:types
```

## Test

```bash
# The CI gate (.github/workflows/ci.yml, which a release waits for) — codegen,
# go vet (both tags), golangci-lint and gofmt, known vulnerabilities, go test
# -race, generated plugin types against their schemas, pnpm check/test/build.
# Each CI step is one ci:* mise task.
# Needs `mise install` once, plus GTK/WebKit dev headers for the desktop tag.
mise run ci
# ...and report every failure rather than stopping at the first:
mise run --continue-on-error ci

# Mistakes in the Go code of both modules. A finding that is none gets a rule with
# its reason in .golangci.yml, no nolint comment. `main`: only what differs from it.
mise run ci:lint
mise run ci:lint main
# Known vulnerabilities in what klados calls, and in the npm packages of the web app,
# whose names and versions the npm registry gets for that; those that may wait, and until
# when, are in build/vuln/allowed.txt. Needs a network: without one it says so and passes.
mise run ci:vuln

# The Go tests of ci and native:check run through internal/testenv/gotest.sh: it
# ends with a verdict of every part (ok, FAILED, MISSING), output in bin/test-logs.

# The merge gate: ci, spike:check, native:check, native:budget, e2e:migration,
# e2e:browser and e2e:preview
# one after another, reporting every failure. Run it before merging to main.
mise run gate
# Its parts that ci leaves out (each also runs alone):
mise run spike:check     # builds the go-gui spikes, tests spike:core and
                         # spike:pluginui: they import internal/
mise run native:check    # builds, vets and tests the native client, headless
mise run native:budget   # its times, allocations and memory against
                         # internal/native/budget/limits.txt
mise run native:bench    # the native list at 4K over 100,000 pods, headless
mise run e2e:migration   # old config and session files, built binary
mise run e2e:browser     # headless Chromium, fake cluster
mise run e2e:preview     # klados plugin preview --serve, headless Chromium
# Not in the gate: klados against a real kube-apiserver and etcd on loopback
# (internal/cluster/realapi; Linux, the binaries come from nixpkgs). Run it after
# changes of discovery, Sources, writes, or the synthetic API server:
mise run test:realapi            # ...or with -run TestApply
# Not in the gate either: the desktop app in its own web view, WebKitGTK, on a
# virtual display (e2e/webview.mjs), as e2e:browser sees Chromium only. Run it after
# changes of keys, the clipboard, the windows, or an update of Wails or WebKitGTK:
mise run e2e:webview             # ...or with -- --rounds 40, the long run (memory)

# Go — packages that don't need CGO (fast)
go test ./internal/config/ ./internal/session/ ./internal/cluster/ ./internal/server/ ./internal/realtime/... -v

# Go — all packages
go test ./internal/... -v

# Single Go test
go test ./internal/cluster/ -run TestLoadKubeconfigs -v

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
              realtime Sources         →  list-and-watch per kind and load-plan step
                      ↓
              realtime Stores          →  one per (ctx, gvr, namespace), shared by
                                          every view and client that it covers
                      ↓
              realtime Projector       →  enrichers, then cel-go computes every
                                          column, overview and action cell at ingest
                      ↓
              realtime Views           →  scope, CEL filter, sort, facets, windows
                      ↓
              realtime Session         →  Connect bidi RPC over a WebSocket
                                          (internal/realtime/transport)
                      ↓
              frontend lib/realtime/   →  view, object and topic stores;
                                          ViewListPage, LiveResourceDetail
```

Lists, the drawer, detail pages and plugin `ctx.k8s.watch` all ride the Session; the browser evaluates no CEL. Unary RPCs (`services.*` adapted by `internal/server` handlers, ConnectRPC over HTTP/2 h2c) do reads for editors, mutations and the rest. The list root carries `data-list-engine="realtime"`, the readiness hook of the browser checks.

Both deployment shapes run this same stack: `klados serve` binds it publicly
(Kubernetes/remote, port-forwarding disabled via GetCapabilities), the desktop
shell (`cmd/desktop.go`, default build) runs it on loopback and points a Wails
webview at it. Logs, exec, Apply, the help of the YAML editors and the events page ride plain
WebSockets (`/ws/podlogs`, `/ws/exec/{id}`, `/ws/manifest`, `/ws/yaml`, `/ws/events`) because exec needs full duplex, which browser fetch cannot do.

Desktop-only native features (file dialogs, pop-out OS windows) are provided
by a `server.Desktop` interface the Wails shell implements; server mode passes
nil and the handlers return `CodeUnimplemented`, which the frontend catches to
fall back to web equivalents (file inputs, `window.open`). `GetCapabilities`
(`capabilitiesStore`) lets the UI hide features up front. On Linux the shell's
file dialogs (`cmd/filedialogs.go`) try the XDG desktop portal first
(`internal/desktop/portal`, which the native client uses too), then GTK
only if its file-chooser schema resolves (GTK aborts the process otherwise),
then the downloads folder (save) or `ErrNoFileDialog` (open). What Wails leaves
undone for a page on WebKitGTK is in `cmd/webview_linux.go` (`followPage`: a page
whose process died is loaded again, closing a window asks first when something in
its page is unsaved), and what WebKitGTK does otherwise with keys in
`frontend/src/lib/utils/webkit-keys.ts`. Closing the main window ends klados with
its pop-outs, which live from it; its place is kept by `cmd/window_place.go`.
Tests never reach
the real session bus or display: `testenv` points both elsewhere, and D-Bus
tests use a private bus that cannot activate services. `task dev` still hot-
reloads: `wails3 dev` exports `FRONTEND_DEVSERVER_URL`, and the server reverse-
proxies non-API requests (including Vite's HMR websocket) to it, keeping the
API same-origin.

### Go backend (`internal/`)

| Package | Responsibility |
|---|---|
| `logging/` | `Setup()` returns `context.Context` with tint-backed slog logger via slox. Use `slox.Info(ctx, ...)` everywhere — never pass `*slog.Logger` directly. `ToFile()` adds the log file of the desktop app and the native client, which users attach to bug reports: log no credential, no value of a Secret, no kubeconfig content, at no level (`private` in `file.go` catches only what libraries quote). |
| `config/` | JSON config at `$XDG_CONFIG_HOME/klados/config.json`; per-context entries keyed by context id (see "Context ids"). One klados at a time writes it and `session.json` (a lock, `services.LoadState`); a second one follows it, keeps its changes in memory and takes over when the first ends |
| `session/` | State at `$XDG_STATE_HOME/klados/session.json`, debounced 500ms save |
| `cluster/` | `Manager`: kubeconfig loading, context ids, connect/disconnect, one monitored state per connection (see "Connection state"); discovery emits `discovery:{ctx}:resources` on activation, recovery and CRD changes (`{ctx}` is the context id) |
| `resource/` | `Registry` (CEL-validated descriptors), `ResourceEngine` (List/Get/Delete), `EnricherRegistry` + per-resource enrichers that inject display fields into unstructured objects |
| `realtime/` | The list engine: `source/`, `store/`, `projection/` (Projector, cel-go), `view/`, `session/`, `transport/`, `engine/` (wiring, load plans), `objectjson/` (reads and writes objects); `api.go` is the contract. A Record's object is packed: ask `rec.Object.JSON()` once. What lists are sorted by and objects do not say (the use of CPU and memory) is `Outside`, section 23 of the redesign |
| `server/` | The transport: `Hub` (coalescing event bus), ConnectRPC handlers adapting `services/`, WebSocket routes for logs/exec, plugin static serving, SPA serving, `Bootstrap()` service wiring shared by `serve` and desktop |
| `logs/` | `LogStreamer`: the log of a container as a stream with backpressure; `Follow` and `ReadPage` are what `ui/podlogs` reads for both frontends (the web app through `server/podlogs.go`, one WebSocket `/ws/podlogs` per panel); `StartStream` and `/ws/logs/{id}` are the raw stream of the plugins' `ctx.logs`; `OpenLogs` backs downloads (`GET /download/logs`, desktop `POST /save/logs` via a native save dialog) |
| `exec/` | `ExecManager`: interactive shell sessions via WebSocket, resize via text JSON frames; `Open` gives the same `Shell` in process. `Auto` is the best shell that the container has (`auto.go`) |
| `podstream/` | How shells and port-forwards reach a pod: over SPDY, and over a WebSocket where that is refused (`docs/port-forwarding.md`, "SPDY and WebSockets"). Test a change with `clustertest.Without(clustertest.SPDY, …)` and with the other one |
| `portforward/` | `Manager`: port-forward lifecycle (klados connects every cluster with an enabled forward when it starts, `docs/port-forwarding.md`), emits `portforward:{ctx}:{id}` (per-forward) and `portforward:{ctx}:updated` (aggregate) events |
| `metrics/` | Metrics collection and aggregation |
| `services/` | Transport-agnostic service layer (`Startup(ctx)`/`Shutdown()` lifecycle, injected `emit`/`on`) — `AppService` owns `cluster.Manager`; `ResourceService` owns `ResourceEngine` |
| `fakecluster/` | `--fake-cluster`: points the process at a synthetic API server alone, for `serve`, the desktop app and the native client |
| `ui/`, `native/` | The native client, see "Native client" |
| `volumebrowser/` | Helper pods that mount a volume claim. Each klados holds a lock file while it lives (`sessions.go`), by which another one tells pods in use from leftovers; what has no file is only deleted when the user says so |
| `plugin/` | Plugin system: wazero Wasm runtime, manifest validation, permission enforcement, Wasm enrichers in the realtime projection, hot reload via fsnotify. `author/` is behind `klados plugin check/preview/test/init`; the page of the preview is `frontend/src/preview`. Nothing of a plugin runs before the user agreed to its permissions (`consent.go`, `services/plugin_consent.go`; kept in `plugins.json` beside `config.json`): a test that puts a plugin into the plugins folder does so before the first start of its sandbox. See [docs/PLUGIN_ARCHITECTURE.md](docs/PLUGIN_ARCHITECTURE.md) for full spec. |

### GVR format

Dot-separated: `apps.v1.deployments`, `core.v1.pods`, `networking.k8s.io.v1.ingresses`. The `core` prefix replaces empty group. `ParseGVR()` splits from the right (handles groups with dots).

### Three-stage rendering pipeline

1. **Go enricher** — injects computed fields into `unstructured.Unstructured` (e.g. `status.readyDisplay`, `status.restartCount`)
2. **CEL extraction** — the Projector evaluates column `expr` strings with cel-go once per object change, on the server
3. **Frontend renderer** — renders each cell by `renderType` (`text`, `badge`, `age`, `progress`, ...)

A detail tab of `detailPanels` is a Svelte panel (`panelComponents` in `ResourceDetail.svelte`) or, for the simple ones, a template of klados' own in `internal/plugin/ui/builtin`, which the web app and the native client share; `docs/BUILTIN_PANELS.md` says how to write one. The Overview tab, the overview of a cluster and the banner above the tabs are templates, too.

Adding a new resource type requires: a `Descriptor` in `internal/resource/builtin.go` (optional enricher), and the descriptor is automatically serialized to the frontend via `GetDescriptors()`. A kind known from discovery alone gets one with its CRD's printer columns (`internal/resource/discovery_descriptor.go`), any other a fallback (Name, Namespace, Age). A plugin's descriptor adds to those (`resource.WithPlugins`, and the same in `lib/registry/index.ts`; `internal/resource/testdata/plugin_descriptors.json` keeps the two alike).

### Events

Frontend code still imports `Events` from `@wailsio/runtime`, but a Vite alias resolves that to `src/lib/transport/wails-runtime.ts`, which backs every `Events.On(topic)` of a window with one Connect server-stream of all topics (auto-reconnect with backoff; the local topic `events:open` says when it listens, first and again: what was said before is lost, so read the state then) and `Events.Emit` with `EventService.Publish`. Callbacks receive `{ name, data }` — always unwrap with `wailsEvent.data`. `Events.On()` returns an unsubscribe function. On the server these topics go through `server.Hub` (coalesces bursts, ~75ms); they are small UI events (`status:`, `cluster:`, `discovery:`, `portforward:`, `config:updated`, ...), never list data.

### Context ids

Every kubeconfig context has an opaque id (`k` + 10 hex digits of sha256(file, name), `cluster.ContextID`; spec and decisions in `docs/KUBECONFIG_IDENTITY.md`), and the kubeconfig name is for display only: two files may both define `prod` (shown as `prod · work.yaml`, `KubeContext.displayName`). Every context reference is an id: RPC `context` fields, Manager methods, routes (`/c/<id>/…`), topics (`status:<id>:connection`, `portforward:<id>:…`, …), realtime views, `config.json` and `session.json` keys. A context name is no reference (`CodeNotFound`), and nothing is keyed by name at runtime. State a file keeps under a name (from before ids, or an older build's write) is **parked** in `legacyContexts` and applies to no context, causing no connection, forward, tab, startup cluster or setting (`internal/services/parked.go`). The one exception only protects: while a name is **held** (a listed kubeconfig that did not load comes before the name's first context; `heldContextNames`), every loaded context of that name is read-only when its own settings or the parked ones say so (`AppService.ReadOnly`, `config.Config.HeldReadOnly`). When a name is parked as held, the context its state belongs to is recorded if known (`heldContexts`: its context in the first listed file known to define it, plus the failed files before it the id memory never knew, the doubt). Parked state leaves the park only by a conservative merge (the context's own values win, forwards join disabled): by itself only into that recorded context, once it is loaded and every doubtful file loaded without the name (never into whichever context has the name now; the user is told); by Apply to…/Discard in the kubeconfig problems panel, which first say what they will do; by decision 4 for legacy state; or it is discarded when the user removes the recorded context's file with nothing in doubt. A merge or discard is decided in one `config.json` write (`parkedOutcomes`), so a crash never splits it. Exceptions: plugins may pass an unambiguous name for one release, with a warning; an old `/c/<name>/…` URL redirects while one listed context has the name. User-facing errors name a context by its display name (`Manager.DisplayName`).

### Connection state

`Manager.Connect` gives a context a connection and returns without waiting for the cluster; it fails only for a kubeconfig entry that cannot be used. From then until Disconnect the connection's `monitor` (`internal/cluster/monitor.go`) probes `/version` and is the only thing that changes its state, on screen or not: `connecting`, `connected` or `error`, plus a `Problem` with the cause (`status:<id>:connection`, `status:<id>:problem`, `KubeContext.problem`). Any HTTP answer means connected; 401, 403 and server errors are a `Problem` of a connected cluster. A cluster that was fine is down only after two unanswered questions, the second on a TCP connection of its own, with nothing heard by any call; if only the second is answered, the old TCP connections were dead and calls move to the new one (`pool.go`). Anything a call hears makes the cluster reachable again at once. A recovery runs `OnRecovery` (Sources relist, forwards redial) and discovery, and waits for an answered question: traffic may be on connections older than the outage. Exec credential plugins are kept away from periodic probes, which go without credentials there.

Whoever goes to a place in a cluster that is not connected gets it connected (`ClusterService.Visit`): by a link, Back, a reload, a tab of the bottom panel or a pop-out, in the web app through `ClusterPlace.svelte` and `clusterStore.visit`, in the native client through `Shell.Visit`. The page waits with "Connecting to X…" and Cancel, and one that was shown stays, whatever becomes of the connection. `Visit` leaves alone what the user disconnected by hand (`KubeContext.ByHand`, for every window of this klados, until they connect it or klados ends) and what has a connection or could not get one, because a credential plugin may ask for a login each time: only Retry (`Connect`) tries again. So nothing else may call it, no list, preload or hover. The start is no visit: it connects what was connected when klados ended, the startup cluster, and those of saved port-forwards (`AppService.connectClusters`), so a place that was left disconnected comes back so.

Whether klados checks an API server's certificate is a setting of each context (`clusters.<id>.insecureSkipTLSVerify`; a kubeconfig's `insecure-skip-tls-verify` holds beside it). The `Manager` knows it from `AppService.FollowTLSVerify`, which makes the connections anew that it changes and ends what ran over them: call it after whatever may change the setting. `KubeContext.unverified` says who exempts a context, and a refused certificate is a `Problem` of the kind `certificate`. The fake cluster has one that nobody vouches for with `tls=true`.

Every call passes the connection's gate (`link.go`), which sits in `conn.Config` as its rate limiter and transport wrapper, so build clients from `conn.Config` and add no checks to services. While the cluster is down, what a call does depends on its context (`serve.go`):

- unmarked: it waits for the cluster, at most 5 minutes. The default, because it may be a step of something longer in a library that knows nothing of the gate (Helm, kubectl).
- `cluster.FailFast(ctx)`: refused at once with a `*cluster.UnavailableError`. For polls, pages and whatever is asked again.
- `cluster.ThroughOutages(ctx)`: one operation of several calls. Refused at once until it has begun, then it waits.
- `cluster.Writing(ctx, allowed)`, together with any: these calls may write. **The gate refuses the write of a context that does not say so** (`WriteRefusedError`), on every cluster, so a write that forgot to name itself fails where it is tried first. `allowed` is asked again right before each write goes out. Service methods get this from `AppService.Serve`; who else may call it is listed at the top of `internal/services/readonly.go`.
- `cluster.ReadsOnly(ctx)`, together with any: a write is refused, whatever the cluster allows and named or not.
- `cluster.DryRuns(ctx)`, together with any: a request with `dryRun=All` is no write, so it passes everywhere, on read-only clusters too. Any other write is refused as before.

What the user may do on a cluster (RBAC) is `Manager.May`: yes, no, or not known, from reviews that are asked for when somebody opens something, and kept for a minute (`rights.go`; `docs/HEALTH_READONLY_SPEC.md`, "What the user may do"). Both frontends have it through `AppService.Refusal`, which knows the requests behind each action: a new action, or one that sends another request, is a line in `needs` (`internal/services/rights.go`). It only turns buttons off: never refuse a call by it, and never treat "not known" as a no. The reviews are POSTs that the gate takes for reads, and nothing else is (`isReview`).

A read whose connection broke, in the middle of its answer too (up to 4 MiB, streams excepted: `link.whole`), is sent again after the monitor's next verdict. A write is never sent twice; one that never got a connection (`wireTrace`: `GotConn` was not called) was not sent, and is treated like a read. Libraries that take no context get the marks through `Manager.ResolvedClient(ctx, …)`.

What a user asks for of a cluster comes in through `AppService.Serve` (`services.Ask` with a result; `internal/services/serve.go`), whichever frontend asks: it resolves the context reference, refuses a write on a read-only cluster (`cluster.Request.Write` names the write; without it the gate lets no write out), and runs the request with `Manager.Serve`: refused before it starts while the cluster is down, answered as soon as the cluster goes down under it. That cancels a read and abandons a write that sent nothing; a write that was sent runs on, and the answer says that it may take effect. **A service method that changes a cluster calls it by itself** (`ResourceService.write` and the like), so no frontend can skip the read-only check, and frontends name no writes (`TestServiceMethods_EveryOneIsClassified` fails for a new service method until it is classified as write, exempt, read or local). For reads, `clusterInterceptor` (`internal/server`) does this for every RPC with a `context` field, because a browser has six connections and hung RPCs would stall every cluster's pages; an RPC that klados answers without the cluster belongs in its `localProcedures` (`TestAvailability_RPCsThatNeedNoClusterAreLocal`). An in-process frontend calls `Serve` itself for its reads. Service methods must use the context they are given for their calls (`ResourceService.For(ctx)`), or the marks are lost (`TestWrites_EveryCallCarriesTheRequestsContext`).

To test an outage use `clustertest.Serve` with `Manager.QuickMonitorForTest`; test timing on `testing/synctest` (`monitor_test.go`).

### Bindings facade

`frontend/src/api/.../services/*.ts` (imported as `$api/....js`, which resolves to them) keep the module paths and export names of the old Wails bindings but are hand-written facades over the generated connect-web clients (`frontend/src/gen/`, from `buf generate`). Structured results ride as `bytes *_json` proto fields. What is in each is known from the Go code: `mise run generate:web-types` reads the handlers of `internal/server` and writes `frontend/src/api/rpc.ts` (the type in every such field, by RPC) and the types themselves, `api/.../<package>/models.ts`, so that `fromJsonBytes(r.resultJson)` has the type that the handler wrote, and a wrong field or argument fails `pnpm check:types`. Run it after changing a Go type that an RPC carries or a handler (`TestWebTypes` fails until then); a handler names the type by `jsonResponse(v)`, `json.Unmarshal(req.GetXJson(), &v)` or `res.XJson, err = json.Marshal(v)`, and a field that it cannot follow is `unknown`. Write no second copy of these types in the web app, and cast no answer: a list, map or pointer that Go may leave nil is `| null`, and has to be handled. After changing a proto, run `buf generate`; after changing a service signature, update the proto + handler + facade. An RPC that the page does not call fails `rpcs.test.ts`.

### Connect handlers

`internal/server/*_handler.go` implement the generated `kladosv1connect.*ServiceHandler` interfaces on plain messages (`func(ctx, *kladosv1.XRequest) (*kladosv1.XResponse, error)`). `Server.connectServer()` registers them all on one `*connect.Server`, which `connecthttp.Mount` puts on the mux behind the middleware. Only a `*connect.Error` the handler creates sends its message to the client; any other error arrives as a bare code, so wrap service errors as `connect.NewError(code, err.Error()).WithCause(err)` (the frontend shows that text in toasts). Handler tests drive `connectServer()` through `connectinprocess` and over HTTP; see `internal/server/connect_test.go`. Every RPC must be classified in `internal/server/readonly.go` as a cluster write (the interceptor leaves it to its service method, which refuses it on a read-only cluster, `PermissionDenied`) or read-only safe (served as a read, under which the gate refuses writes); `TestReadOnly_EveryProcedureIsClassified` fails for a new RPC until it is. Turning read-only on also stops work in progress: the gate asks again before each write of an operation, except between the steps of a Helm action; shells have `exec.Manager`'s guard and drains ask per eviction; see "Turning read-only on stops work in progress" in `docs/KUBECONFIG_IDENTITY.md`.

### Load plans (realtime engine)

`internal/realtime` loads each kind by a **load plan** (`docs/REALTIME_REDESIGN.md` section 22; the package comment of `internal/realtime/api.go` is the spec): steps that partition the kind by field selector, each a list-and-watch in full or as metadata only (`Accept: …;as=PartialObjectMetadataList`), all inside one Store, plus an optional metadata-only first sweep that retires once the steps have loaded. `engine.Plans` builds them from the descriptor's `loadPlan` (built-in Secrets: Helm release Secrets as metadata only, Keys a constant 1; Events opt out of metadata first) and the `realtime.loading` settings (`metadataFirst`, off by default; `fullSweep` `always` (default) / `onDemand` / `auto`), global with a per-cluster override in `ClusterPrefs.realtime.loading`. Metadata Records show detail cells as `PENDING`; on demand the full sweep starts on "Load details", a sort or CEL filter on a detail column, or an export, never on opening the drawer (that fetches the one object). A change of a warm Store's steps restarts it, which publishes deletes for live objects to every listener. End-to-end tests over the fake cluster's HTTP API: `internal/realtime/engine/loadplans_*_test.go`.

### Native client

A preview of a native desktop UI on go-gui (`docs/NATIVE_PORT_PLAN.md`, stage 2; what it has of the web app, feature by feature: `docs/NATIVE_PARITY.md`), read-only unless started with `--allow-writes`, which runs beside the desktop app. `internal/ui` is everything that does not draw (its package comment says what belongs where) and may not depend on a toolkit (`TestToolkitFree`); it is part of the main module and of `ci`. `internal/native` draws with go-gui and has the binary. It is a **Go module of its own**, so the main `go.mod` has no toolkit in it; after a change of the main `go.mod` run `(cd internal/native && go mod tidy)` (`native:check` says so). go-gui and go-glyph are klados' forks (`github.com/Vilsol/go-gui` and `go-glyph`, branch `klados`), which `replace` lines in its `go.mod` name by their tags; how to change them, and how to take a new release: plan 5.2.

`internal/ui/boot` starts the services in process and is what keeps the client harmless beside the running app; its package comment lists everything the two share. Every cluster is read-only unless `boot.Options.AllowWrites` (`--allow-writes`) is set, and then those that the settings say: `server.Capabilities.ReadOnly` → `AppService.ForceReadOnly`, which makes `AppService.ReadOnly` always true and has the gate of every connection refuse all but reads and dry runs (`cluster.Manager.RefuseWrites`). `config.json` is followed (`config.Layered.Follow`; `config:followed` says when it changed) and never written (`config.LoadDetached`: changes stay in memory), and its state is `session-native.json`. What the user changes of the settings is in there too, as an overlay over `config.json`, value by value and by its path in it (`config.Overlay`, `Backend.SaveSetting`): never add a session field for a setting. What protects (read-only, TLS verification) can only be made stricter by it. Its port-forwards and the kubeconfigs added in it are its own: those of `config.json` are shown and never started, and its forwards run only from when the user starts them, with `--allow-writes`. Plugins load with `--plugins` only.

Screens and state reach klados only through `internal/ui/backend` (its package comment has the rules; `backend/inproc` is the adapter): call it on the UI goroutine, callbacks run there too, and what a call starts ends with its `ctx`, after which no late result arrives. Reads go through `inproc`'s `read`, under `cluster.ReadsOnly`: the connection's gate refuses a write there on every cluster. A write calls the service method, which checks and names itself, under the ctx of the window and not of a screen (`Backend.Change`, `shell.Change`). `internal/ui/state` is what screens share: take one `Store.Snapshot()` per frame, and make a screen's ctx from its `Scope`, which ends when the active context changes. The sidebar's groups are copied from `Sidebar.svelte` (`TestSidebar_IsTheWebApps`): change both. Test against clusters with `internal/ui/uitest`.

The resource list is `internal/ui/list` (rows, columns, scroll position, selection, all by object and not by row number; sorting and filtering stay the View's) drawn by `internal/native/widgets/list` on canvases, with an empty shape behind each row that carries its ID, role and label for tests and screen readers. It draws only when something on screen changed or an age turned. A template's table over a view is the same list (`List.Rows`, in `widgets/tmpl/viewtable.go`).

The page of the events is the list of `core.v1.events` with an `events.Stream` (`internal/ui/events`) under it, which filters, groups and counts all of them off the UI goroutine and holds no View while the page is hidden; `internal/native/app/events.go` and `widgets/timeline` draw it (plan 7.9.1).

The YAML of an object is `internal/ui/yamlview` (reading, and in `edit.go` editing: which version an edit is made from, saving, what changed meanwhile) over `internal/ui/editor` (the text) and `internal/ui/yamledit` (parse, check, format, merge, compare), drawn by `internal/native/widgets/yamlview`. What somebody typed, there or into a form of a template, is never thrown away without asking: whatever closes the object goes through `shell.Options.Stay` (`internal/native/app/unsaved.go`), and a tab of the bottom panel says what it would lose (`bottomTab.loses`). The texts hold the values of Secrets: never log them.

Charts are `internal/ui/chart` (gaps, scales, thinning, the time range and cursor that a page shares: `Span`) drawn by `internal/native/widgets/chart`; `internal/ui/usage` is what an object uses, read only while its Metrics tab or a `chart` block is on the screen.

Applying a manifest and creating an object is `internal/ui/manifest` (the text, its checks, the trial by dry runs, what becomes of fields that others manage, the sending, each object once) drawn by `internal/native/app/draft.go` and `draftothers.go`, and by the web app's dialogs that apply and create (`ManifestDialog.svelte`), which have it over a WebSocket (`internal/server/manifest.go`, `frontend/src/lib/manifest/draft.svelte.ts`): rules and words go into the package, and into neither frontend. Its text is not logged and not kept. What it says of a Secret, the answers of the API server included, is without the values until the user asks for those of that one (`secret.go`, `yamledit.Hide`).

Logs are `internal/ui/podlogs` (which containers are read, of one pod or of all that a workload or a selector finds, and going on behind the last line after whatever ended it; the web app's panels are the same `View`, whose lines go to the browser as its `Options.Log`) over `internal/ui/logview` (lines by time with where they are from, formats, search, selection), drawn by the widgets of the same names. The log of a page that is not on screen is not read (`Rest`); one in the bottom panel or a window of its own is. A tab of the bottom panel can be in a window of its own (`internal/native/app/windows.go`): all windows are drawn on one goroutine, so whatever invalidates the main window for something that several may show calls `App.redraw`.

The window is `internal/ui/shell` (places with back and forward, the lists that stay open, the open object, sidebar rows, pickers, what to say about a connection; no toolkit) drawn by `internal/native/app`. The settings are a list, `prefs.All` (`internal/ui/prefs`): a new one is a line there, for whoever reads it from the config. A size is one of the table in `look/sizes.go`, or `look.Px(px)` where it is there once, so that it grows with the text and the user can change it (`docs/NATIVE_SIZES.md`; `TestTextSize_EverythingStaysInItsPlace`). A small dialog with fields is a `sheet` (`app/sheet.go`). `commandList` in its `shortcuts.go` is the registry of shortcuts, from which the help, the palette and the hints come: a new key goes there and into `helpGroups` (`help.go`, the order of the help), or into that alone if a widget has it for itself, and an `id` stays, as config.json keeps the user's keys under it. Rules there: an ID that code addresses has a ":" (go-gui scopes the others by what they lie in); the keyboard is always somewhere, `homeID` says where on each screen, so a new screen or overlay adds a case; colours, themes, scroll bar and buttons come from `internal/native/look`, whose test checks contrast, and text sizes from its `Size`, so that they follow the user's. All text is in the fonts of `internal/native/fonts`, which are embedded; the system's are for characters that those lack, and a character of the client's own must be in them. The last cluster, how each cluster was left (`openTabs`: list, filter, scroll place, object and tab), the sidebar, colours and text size and the window's size are in `session-native.json`.

Shells in containers are `internal/ui/podshell`, one set for the window, drawn by `internal/native/widgets/podshell` over the terminal core `internal/ui/term`. While a shell has the keyboard no key is klados' own (`App.shellHasKeys`), but for Ctrl+Shift+M. What a program writes is hostile input: it changes nothing outside its terminal, and whatever it can make klados keep has a bound.

The page of an object is `internal/ui/detail` (tabs, states, overview, what host blocks read) drawn by `internal/native/app/detail.go` and `panel.go`: tabs are the kind's `detailPanels` in the web app's order, each opened when it is first shown and at rest while hidden. klados' own templates (`docs/BUILTIN_PANELS.md`) become tabs by themselves; a tab that the window draws is a line in `detail/tabs.go` and one in `openTab`.

Logs and shells can stay in the bottom panel (`internal/ui/bottom`, `app/bottom.go`): a tab there belongs to the window, so give what it shows the ctx of the window and an `end`; a shell is on its pod's page or there, never in both. The volume browser is a tab of it (`internal/ui/volume`).

Plugins: `internal/ui/plugins` is what is known of them and what their page does, `internal/native/app/slots.go` where their templates show (plan 7.10.3 says how to add a slot), `pluginsettings.go` their settings, which are in what the plugin stored and not in the overlay. Several klados may run one plugin from one folder, for every frontend: the first owns it by a lock (`plugin.Owner`) and has its storage, `/data` and background writes, the others read; what the user says of a plugin (consent, disabled) is in `plugins.json`, which each klados follows (`PluginService.sync`).

What a screen reader gets is go-gui's accessibility tree over AT-SPI, which klados' fork makes readable (`docs/NATIVE_PORT_PLAN.md`, 6.6): a widget that draws a text on a canvas gives it as `A11YText` (`spoken.go` in `widgets/editor`, `logview`, `term`), a list that keeps the keyboard itself says the row as `A11YActive`, and what a user would only see is said with `Window.Announce`. `internal/native/readertest` reads a window over a private bus in tests; `mise run native:atspi` does it with at-spi2-core's own library.

Tests render headless in go-gui's test window (`gui.NewTestWindow`). A check of the whole client is a user's steps, by role and name in the accessibility tree (`internal/native/app/user_test.go`; plan 8.4). What each screen has in that tree is in `app/testdata/a11y`: after a change that is meant, `-run TestAccessibility -update`, and read the diff. Never open the client's window on the session's display from a test or an agent.

### Frontend (`frontend/src/`)

| Path | Responsibility |
|---|---|
| `lib/stores/cluster.svelte.ts` | `clusterStore` singleton: contexts, `activeContext` (an id; `label(id)` for display), `selectedNamespaces[]` (empty = all namespaces), namespace list, `kubeconfigIssues` (file errors and parked state) |
| `lib/stores/session.svelte.ts` | What `session.json` has of the window: the sidebar, the text size of shells and logs |
| `lib/stores/notification.svelte.ts` | Toast queue (5s auto-dismiss) |
| `lib/registry/index.ts` | `DescriptorRegistry`: loads from Go via `GetDescriptors()`, provides `get(gvr)` with fallback |
| `lib/registry/loaded.svelte.ts` | Reactive signal (`registryLoaded()`) — gate descriptor lookups behind this |
| `lib/realtime/` | Session client, view/object/topic stores, `ViewListPage`, `ViewEventStreamPage`, `LiveResourceDetailPage` and the drawer |
| `routes/routes.ts` | `/ → ClusterList`, `/c/:ctx → ClusterOverview`, `/c/:ctx/:gvr → ViewListPage`, `/c/:ctx/:gvr/:ns/:name → LiveResourceDetailPage`, `/c/:ctx/events → ViewEventStreamPage`, `/c/:ctx/port-forwards → PortForwardPage`, `/c/:ctx/p/:plugin/:page → PluginPage`; `:ctx` is the context id (`ContextGate`) |

### Namespace selection

`clusterStore.selectedNamespaces: string[]` — empty means all namespaces. `ViewList` sends them as the view's `namespaces` (none for cluster-scoped kinds); the server's View filters, whatever the number selected.

## VCS

This repo uses plain git. At the end of every unit of work (bugfix, feature, small change, etc.), create a logical git commit. Never leave work uncommitted.

## Conventions

- **Svelte 5 runes** (`$state`, `$derived`, `$effect`, `$props`) — class-based stores exported as singletons. Never use `.svelte.ts` extension for non-reactive files (the Vite Svelte plugin treats any `.svelte.*` import as a component). A `$derived` ends with the component or effect in which it was made and keeps its old value then: what outlives that, such as a state that a panel keeps for its blocks, is made with `apart` (`$lib/utils/apart.svelte`).
- **Tailwind v4** custom tokens: `bg`, `fg`, `muted`, `border`, `accent`, `surface`, `surface-hover`, `destructive`. Dark mode via `.dark` on `<html>`.
- **What fails costs its part**, which stands in a `Part` (`$lib/components/Part.svelte`) with the name that the user reads: so does each new page, tab and dialog, and what is `mount`ed beside the page (`Alone.svelte`). That catches drawing and effects only: a message of a socket is handled within `keeping`, and what nobody catches ends at `uncaught` (both `$lib/caught.ts`). An editor hands what was typed to `trackUnsavedEdits`, and takes it back with `takeTyped`; a form says it with `endedWith` when it goes. Log an error with `log` of `caught.ts`, never its message, which may quote a Secret. In a test a `Part` hides nothing, unless `failsOnPurpose` is there.
- **Requests of one click have no order**, and an answer can come after a newer one or after an event. What reads the same state again uses `Order` (`$lib/utils/order`); what depends on a connection is made right when that comes, not only asked for once. A test holds the answers back by hand (`cluster.svelte.test.ts`, `overtaken_test.go`).
- **Waiting in Go tests**: `testenv.Eventually`, whose 30 s do not count a machine that stands still.
- **Panics** (`internal/caught`): a goroutine that works on what comes from a cluster, a plugin, a file or the user begins with `caught.Panic`, `Do` or `Loop`, whose failure is said where its result is shown, and locks what a panic could leave locked with a `defer`; what would go on with a broken index or wrong data ends klados instead (the committer of a Store, the connection monitor). In the native client a new page, tab or overlay is a `part` of its window (`internal/native/app/safety.go`), which is what a panic costs. Under `go test` nothing is caught, unless the test says `caught.Expect(t)`.
- **Logging**: `slox.Info/Warn/Error(ctx, msg, key, val...)` — context carries the logger. Structs store `ctx context.Context` (not `*slog.Logger`).
- **Tests**: `testza` for Go assertions, `vitest` + `@testing-library/svelte` for frontend. Frontend tests mock `@wailsio/runtime` (in `setup.ts`) and must also mock any binding they import transitively.
- **Bindings facades**: TypeScript at `frontend/src/api/...` — import with `.js` extension (ESM pattern). Update the facade with the proto and handler after any service change.
