# Klados — Architecture

> The Pod is a Lie

How klados is built: Go services behind one local server, a Svelte 5 web UI in a Wails 3 window, the same UI served by `klados serve`, and a native client on go-gui (preview). This page is the overview; the parts have documents of their own, which it links to.

---

## Technology Decisions

| Concern | Choice | Rationale |
|---|---|---|
| Desktop window | Wails 3 | Lightweight, uses the OS webview. Only the window, its dialogs and pop-out windows: the API does not go through Wails |
| Backend language | Go | Native client-go access, strong k8s ecosystem |
| API transport | ConnectRPC (`proto/klados/v1/`) on `net/http` | One server for the desktop app and `klados serve` |
| Lists and watches | One bidirectional RPC per window, over a WebSocket | [REALTIME_REDESIGN.md](REALTIME_REDESIGN.md) |
| Terminal and log bytes | Plain WebSockets | Full duplex, which browser fetch cannot do |
| Frontend framework | Svelte 5 (runes) | Fast, minimal runtime, reactive |
| Terminal emulator | xterm.js | Industry standard, proven in VS Code |
| Code/YAML editor | CodeMirror 6 | No web workers (WebKitGTK safe), modular, immutable state, per-instance schema isolation |
| Descriptor expressions | CEL (Common Expression Language) | Same language used in k8s itself; evaluated only in Go (cel-go), so the frontend holds no expression logic |
| K8s client approach | Dynamic client (unstructured) | One codepath for core resources and CRDs, extensible via descriptor registry |
| Plugin runtime | Wasm (wazero) | Cross-platform, sandboxed, no CGO, any source language |
| Plugin UI | YAML templates that klados evaluates and draws | [PLUGIN_UI.md](PLUGIN_UI.md); Svelte bundles are the way before them and go away |
| Native client | go-gui, in a Go module of its own | [NATIVE_PORT_PLAN.md](NATIVE_PORT_PLAN.md), [NATIVE_PARITY.md](NATIVE_PARITY.md) |

---

## Dependencies

### Go Backend

| Purpose | Library |
|---|---|
| Desktop window | `github.com/wailsapp/wails/v3` |
| RPC | `connectrpc.com/connect/v2`, `github.com/sudorandom/connect-bidi-web` |
| WebSockets | `github.com/gorilla/websocket` (logs, exec), `github.com/coder/websocket` (Session) |
| K8s client | `k8s.io/client-go`, `k8s.io/kubectl`, `k8s.io/metrics` |
| Helm | `helm.sh/helm/v4` |
| CEL expressions | `github.com/google/cel-go` |
| Command line | `github.com/spf13/cobra` |
| Logging | `log/slog` + `github.com/lmittmann/tint` (colored output) + `github.com/Vilsol/slox` (context-propagated logging) |
| XDG paths | `github.com/adrg/xdg` |
| Wasm runtime | `github.com/tetratelabs/wazero` |
| Plugin manifests, hot reload, registries | `github.com/santhosh-tekuri/jsonschema/v6`, `github.com/fsnotify/fsnotify`, `oras.land/oras-go/v2` |
| Testing | `github.com/MarvinJWendt/testza`, `internal/cluster/clustertest`, `internal/fakecluster` |

### Frontend

| Purpose | Library |
|---|---|
| UI framework | Svelte 5 (runes) |
| Build tool | Vite |
| Router | `svelte-spa-router` |
| CSS | Tailwind CSS v4 |
| Component primitives | Bits UI, wrapped in `packages/ui` (`@klados/ui`; stories in `apps/docs`) |
| Icons | `lucide-svelte` |
| Terminal emulator | `@xterm/xterm` and its addons fit, search, web-links, clipboard, webgl |
| Code/YAML editor | CodeMirror 6; what it knows of a text comes from the server (`/ws/yaml`) |
| Virtual scrolling | `@tanstack/svelte-virtual` |
| Charts | `uplot` |
| Testing | Vitest + `@testing-library/svelte` |

---

## Backend Architecture (Go)

`internal/server.Bootstrap` wires the services; `cmd/desktop.go` and `cmd/serve.go` both use it.

### Cluster Manager (`internal/cluster`)

Loads kubeconfigs, gives every context an id ([KUBECONFIG_IDENTITY.md](KUBECONFIG_IDENTITY.md)) and holds one `Connection` per connected context: REST config, clientset, dynamic and discovery client. Clusters are connected side by side, each with its own state, watches and namespace selection.

- A `monitor` per connection probes `/version` and is the only thing that says whether the cluster is there (`connecting`, `connected`, `error`, and a problem with its cause).
- Every call passes the connection's gate, which decides what happens to it while the cluster is down, and refuses writes that did not name themselves or that go to a read-only cluster.
- Discovery runs when a cluster is connected, after an outage and when a CRD changes.
- Kubeconfig files are watched. They come from `$KUBECONFIG` or `~/.kube/config`, files added in the settings and files imported into `$XDG_CONFIG_HOME/klados/kubeconfigs`. In a pod the service account is a context, too.

### Resource Engine (`internal/resource`)

Get, list, create, update, patch, apply, scale and delete for any GVR on the dynamic client. What is specific to a type is in its descriptor and enricher, not here.

### Realtime List Engine (`internal/realtime`)

Serves every list, the detail views and plugin watches (spec: [REALTIME_REDESIGN.md](REALTIME_REDESIGN.md); contracts in `internal/realtime/api.go`).

- **Sources and Stores** — one shared Store per kind and scope, fed by list-and-watch Sources; a kind loads by its load plan (steps in full or as metadata only)
- **Projector** — runs the built-in enrichers, then evaluates every column, overview field and action condition with cel-go, so each Record holds its cells; plugin enricher output reaches the cells as `plugins.<pluginKey>`
- **Views** — sort, filter and facets over a Store's Records, computed on the server
- **Session** — one per window, the `RealtimeService.Session` Connect bidi RPC carried over a WebSocket (`internal/realtime/transport`); it opens views, object watches (detail pages), template panels and plugin object streams
- Stores and Views outlive their last subscriber by a grace period, for back-navigation

### Long-lived Operations

- **`internal/exec`** — shells in containers. Each session has an id, its bytes go over `/ws/exec/{id}`, and the frontend can hold the output back.
- **`internal/logs`** — the log of one container as a stream, from a line on or with a bounded buffer that slows the reader down; older lines and downloads as well.
- **`internal/ui/podlogs`** — the logs of a panel, in the web app and in the native client: of a pod, or of all pods that a workload, the jobs of a CronJob or a selector have. It finds the pods, reads their containers, and after an outage, a restart or another pod of the same name goes on behind the last line. Pods that come or go and restarts are notes in the log.
- **`internal/server/podlogs.go`** — that for the web app, one WebSocket (`/ws/podlogs`) per panel, which carries lines with where they are from, and what there is to say about them. The browser alone keeps the lines (`lib/logs/pod-logs.svelte.ts`), and gets the next message when it has taken the last one, so a slow one leaves lines in the cluster. A new connection says what the browser has, so it goes on without a gap after the browser's machine slept. `/ws/logs/{id}` is the raw stream that plugins open with `ctx.logs`.
- **`internal/ui/manifest`** — applying a text with objects, in the web app and in the native client: checks, the trial by dry runs, what becomes of fields that others manage, and the sending in an order that works, each object once.
- **`internal/server/manifest.go`** — that for the web app, one WebSocket (`/ws/manifest`) for each check of a text and the sending after it. The text stays in the browser (`lib/manifest/draft.svelte.ts`), and nothing is sent that it did not show: after the user said what becomes of the fields of others, the button that sends is off until the answer to that is there. When the connection ends, what is on its way is the last that is sent.
- **`internal/server/text.go`** — the help with writing YAML in the web app (the YAML tab, Apply, Create, code inputs of plugins), one WebSocket (`/ws/yaml`) for each editor, begun by its first question (`lib/yaml/ask.ts`, `help.ts`): what is wrong with the text, after each pause in the typing; what can stand at the caret; what a field is. The answers are those of the native client's editor (`internal/ui/editor/schema`), and `testdata/yaml-completion` holds both to the same. The text comes whole with each question, the server has the last one until the connection ends, and it is never logged. `klados plugin preview` answers the same questions at `/api/help`, for schemas that a plugin has in its template.
- **`internal/ui/events`** — the page of the events of a cluster, in the web app and in the native client: a filter, groups, counts and the timeline over all events there are, over one View that is sorted.
- **`internal/server/events.go`** — that for the web app, one WebSocket (`/ws/events`) per page. The browser (`lib/event/event-stream.svelte.ts`) has the rows in view, which it keeps and scrolls as those of any list (`ViewStore`), the timeline and the counts, and is sent what is not as it was. A page that is hidden or gone holds no View.
- **`internal/portforward`** — saved forwards are the wanted state, which one supervisor each keeps up ([port-forwarding.md](port-forwarding.md)).
- **`internal/volumebrowser`** — helper pods that mount a volume claim.
- **`internal/helm`**, **`internal/metrics`** — Helm releases from their Secrets; Prometheus and metrics-server.

### Services and Server

`internal/services` is the API without a transport: `AppService`, `ClusterService`, `ConfigService`, `ResourceService`, `SchemaService`, `LogService`, `ExecService`, `PortForwardService`, `VolumeBrowserService`, `DrainService`, `MetricsService`, `PluginService`, `HelmService`. A method that changes a cluster checks read-only by itself.

`internal/server` puts them on one HTTP server:

- ConnectRPC handlers for each service, and for events, windows and the realtime Session
- `/ws/exec/{id}`, `/ws/podlogs`, `/ws/manifest`, `/ws/yaml`, `/ws/events`, `/ws/logs/{id}`, downloads (`/download/…`, `/save/…`), bulk operations (`/bulk/{op}`), JavaScript of trusted plugins (`/plugins/{name}/…`), `/healthz`
- the built SPA, or the Vite dev server when `FRONTEND_DEVSERVER_URL` is set
- `Hub`, which coalesces events and sends all topics of a window on one stream

| | Desktop app | `klados serve` |
|---|---|---|
| Address | `127.0.0.1`, a random port | `--addr`, default `127.0.0.1:8080` |
| Who may call | requests to that loopback address with the token of this launch | whoever reaches it: klados has no login of its own, put one in front. On loopback, and anywhere with `--allowed-host`, only requests for an address, `localhost`, or the host of an `--allowed-host` or `--allowed-origin` |
| Port-forwards | yes | no: they would listen on the server |
| File dialogs, OS windows | native (`server.Desktop`) | file inputs, `window.open` |

Closing the main window ends the desktop app. It asks first while something is at work that would be left half done: a rollback or an uninstall of Helm, which has 10 seconds to finish then (`services.LeftHalfDone`, the words of the native client too). A dialog of the system asks, as the page may hang; on Linux it is the one question for text that is not saved, too, which the page asks about otherwise. On macOS and Windows klados does not ask about text. A signal, as at the end of the session, asks nothing.

### Linux webview renderer

On Linux the desktop window is a WebKitGTK 4.1 (GTK3) webview. Before the first webview is created, `cmd/webkit_renderer.go` sets WebKit's renderer through environment variables, and WebKit's own processes inherit them. Why the app chooses instead of inheriting: NixOS sessions, and Wails on NVIDIA when the variable is unset, export `WEBKIT_DISABLE_DMABUF_RENDERER=1`. Since WebKitGTK 2.44 that disables accelerated compositing, so every frame is painted on the CPU.

| `KLADOS_WEBKIT_RENDERER` | Environment set | Meaning |
|---|---|---|
| `dmabuf` | `WEBKIT_DISABLE_DMABUF_RENDERER=0` | GPU compositing, zero-copy DMA-BUF. WebKit's default. |
| `dmabuf-nosync` | as `dmabuf`, plus `__NV_DISABLE_EXPLICIT_SYNC=1` | For NVIDIA on Wayland, where plain DMA-BUF dies with Gdk "Error 71" (NVIDIA's explicit sync rejects GTK3's GL commits). |
| `shm` | `=0` plus `WEBKIT_DMABUF_RENDERER_FORCE_SHM=1` | GPU compositing, with each frame read back into shared memory. Costs a full-frame copy at large window sizes. |
| `cpu` | `WEBKIT_DISABLE_DMABUF_RENDERER=1` | No compositing. |
| `inherit` | the three variables as the process was started with them | Undoes Wails' NVIDIA default and keeps what the session exported. |
| unset or `auto` | | Chosen automatically: |

Automatic choice:

- NVIDIA on Wayland: `dmabuf-nosync`, then `shm`, then `cpu`.
- NVIDIA elsewhere: `shm`, then `cpu`.
- Everything else: `dmabuf`, then `shm`, then `cpu`.

**Crash fallback.** Each automatic launch writes its mode as a probe to `$XDG_STATE_HOME/klados/webkit-renderer.json`; writes are atomic. The probe is cleared when the main window has loaded and stayed up for 5 s, or when the app exits normally.

- A probe still set at the next start means that launch died, typically Gdk's `Error 71`, which exits at once. That mode is recorded as failed and the next one is used.
- Failures are kept only for the WebKitGTK and NVIDIA driver versions they happened with. An update of either retries from the top.
- A confirmed first choice clears them.
- A corrupt or unreadable file is ignored: the launch uses the default and keeps no record.
- Delete the file to retry from the top.
- An explicit `KLADOS_WEBKIT_RENDERER` neither reads nor writes it.
- The choice, the reason, the versions and the override are logged at info level at startup ("webview renderer").
- `klados serve` never runs any of this.

**Children.** The original values of these variables come from `/proc/self/environ`, the environment as exec'd, before Wails or Klados changed anything.

- WebKit's processes inherit Klados's values, as they must.
- Links opened through `AppService.OpenURL`: Klados runs `xdg-open` itself (instead of Wails' `pkg/browser`) with the originals restored, so a browser it starts does not inherit `__NV_DISABLE_EXPLICIT_SYNC` or the `WEBKIT_*` values. This covers the port-forward open links, the containers panel and the ingress panel.
- kubeconfig exec credential plugins (client-go) still inherit them. They are command-line tools; only a browser they start (OIDC logins) would run without NVIDIA explicit sync.
- The file-dialog portal is a D-Bus call to a running service, and the GTK fallback dialog is in-process; neither starts a child.

---

## Frontend Architecture (Svelte 5)

### Routing

Hash routes of `svelte-spa-router` (`frontend/src/routes/routes.ts`); `:ctx` is a context id:

- `/`, `/clusters` — the list of clusters
- `/c/:ctx` — cluster overview
- `/c/:ctx/:gvr` — resource list (e.g. `/c/k3f2a91c04e/apps.v1.deployments`)
- `/c/:ctx/:gvr/:ns/:name` — resource detail; `:ns` is `_` for a cluster-scoped kind. Its tab is in the address (`?tab=events`), in place of the one before: back leads to the page before, and an object of the same kind opened from there opens at the same tab
- `/c/:ctx/events`, `/c/:ctx/port-forwards`, `/c/:ctx/p/:plugin/:page` — the page of events, port-forwards, a page of a plugin
- `/plugins`, `/settings/…`

### State Management

Class-based stores with runes, exported as singletons (`lib/stores/`): `clusterStore` (contexts, connection state, the active one, namespaces), `preferencesStore` (settings resolved for the active cluster), `sessionStore`, `bottomPanelStore`, `notificationStore` and others.

**Realtime stores** (`lib/realtime/`) — a view store holds the visible window of a server-side View (rows with their server-computed cells), an object store a single watched object for the detail views, a panel store a template panel. They subscribe over the window's realtime Session on mount and release on unmount.

### Descriptor Registry

The central abstraction for type-specific rendering. A registry mapping GVRs to descriptor definitions (`internal/resource/builtin.go`, sent to the frontend).

Descriptors use **CEL (Common Expression Language)** for data extraction. Expressions are evaluated only in Go, by the realtime Projector with `cel-go`; the frontend receives the resulting cells and evaluates no CEL.

The rendering pipeline has three stages:

1. **Go enricher** — injects precomputed fields into the unstructured object (e.g., `status.readyDisplay`, `status.restartCount`)
2. **CEL expression** — extracts a display value from the enriched object
3. **Frontend renderer** — decides how to present the value (plain text, badge, progress bar, colored cell)

A plugin's descriptor is the same in YAML:

```yaml
group: apps
version: v1
resource: deployments
kind: Deployment
columns:
  - name: Name
    expr: metadata.name
    renderType: text
  - name: Ready
    expr: status.readyDisplay
    renderType: badge
  - name: Age
    expr: metadata.creationTimestamp
    renderType: age
actions:
  - name: scale
  - name: restart
```

CEL handles: field access, string formatting, conditionals, list operations.
CEL does NOT handle: cross-resource joins, async data, API calls, rendering — those are the enricher and renderer's jobs.

A kind without a descriptor gets one from discovery, with the printer columns of its CRD, or else Name, Namespace and Age. Users choose, order, resize and pin columns.

### Component Structure

```
App
├── Header (cluster, connection, namespaces)
├── ConnectionProblemBar (what is wrong with the cluster on screen, for as long as it is)
├── Sidebar (kinds by group, CRDs, plugins, port-forwards)
├── the page
│   ├── ViewListPage → ViewList → ViewTable, with the detail drawer
│   ├── ViewEventStreamPage
│   ├── LiveResourceDetailPage → LiveResourceDetail → ResourceDetail
│   │   ├── templates of klados' own (Overview and others, see BUILTIN_PANELS.md)
│   │   ├── LiveYamlEditor, LiveEventsPanel, LiveRelatedPanel, DriftPanel, MetricsTab
│   │   └── LogsPanel, AggregateLogsPanel (both over PodLogsView), TerminalPanel
│   └── ClusterList, ClusterOverview, PortForwardPage, PluginPage, SettingsPage, ...
├── BottomPanel (logs, terminals and YAML that stay while you navigate, or in windows of their own)
└── CommandPalette (Ctrl+K), dialogs, notifications
```

### Terminal (xterm.js)

- The server is asked to hold output back while more than 512 KiB are unparsed
- A `ResizeObserver` fits the terminal and sends the new size
- Scrollback is 10,000 lines
- A session that ended says so; a new one is opened by hand

### YAML Editor (CodeMirror 6)

- No web worker dependency — works cleanly in the webview
- Validation and completion against the cluster's own schema of the kind
- Diff view via `@codemirror/merge`
- A save that lost to a newer version (409) says which fields changed, and Refresh takes the user's text over to that version and shows the difference; nothing is forced or merged silently

`SchemaService` reads schemas from the cluster's `/openapi/v3`, never from a bundle, and keeps them in `$XDG_CACHE_HOME/klados/schemas/` by server address, server version and GVR.

### Keyboard Shortcuts

`shortcutStore` (`lib/stores/shortcuts.svelte.ts`) is the registry; Settings, Keybindings changes the keys. A shortcut names the focus modes it works in: `normal`, or `editor` inside of an element with `data-focus-mode` (YAML, logs). What xterm.js handles itself does not reach the registry. `App.svelte` registers its shortcuts before it asks for anything, so that they work as soon as there is a page.

---

## Events

Small UI events, never list data, go through `server.Hub` and reach the frontend as `Events.On(topic)`. `{id}` is a context id:

```
status:{id}:connection, status:{id}:problem     connection state, and what is wrong (null for nothing)
metadata:{id}:cluster                           version and provider
discovery:{id}:resources                        kinds that the cluster serves
cluster:{id}:health, cluster:{id}:permissions
metrics:{id}:capabilities
portforward:{id}:{forwardID}, portforward:{id}:updated
config:updated, kubeconfigs:updated, plugins:loaded, ...
```

---

## Plugins

Plugins add columns, tabs, pages, actions, commands and more. A plugin is a manifest checked against a JSON Schema, with UI templates in YAML, a Wasm module or both. Nothing of it runs before the user agreed to its permissions.

- [plugin-ui/README.md](plugin-ui/README.md) — how to write one
- [PLUGIN_ARCHITECTURE.md](PLUGIN_ARCHITECTURE.md) — manifest, packaging, consent, the Wasm host API, lifecycle
- [PLUGIN_UI.md](PLUGIN_UI.md) — the templates
- [BUILTIN_PANELS.md](BUILTIN_PANELS.md) — klados' own detail panels, which are templates too

---

## Files that klados keeps

| Where | What |
|---|---|
| `$XDG_CONFIG_HOME/klados/config.json` | Settings: theme, columns, saved filters, port-forwards, keybindings, per-cluster settings |
| `$XDG_CONFIG_HOME/klados/plugins.json` | Consent to plugins, and which are disabled |
| `$XDG_CONFIG_HOME/klados/kubeconfigs/` | klados' copies of imported kubeconfigs, deleted when the user forgets them; those of the native client are in `kubeconfigs-native/` |
| `$XDG_STATE_HOME/klados/session.json` | Connected clusters, the last one, namespace per cluster, sidebar, window size and place |
| `$XDG_STATE_HOME/klados/session-native.json` | The same and the settings of the native client, which does not write `config.json` |
| `$XDG_STATE_HOME/klados/klados.log`, `klados.old.log` | The log of the desktop app (`internal/logging/file.go`): what stderr has, without what is private, and what Go said when the run before crashed. 5 MB each. In a crash Go writes into `klados.crash.log`, as nothing can be left out then; the next start takes that into the log and empties it. The next process at the same time writes `klados-2.log`, the native client `klados-native.log`; the `.lock` beside each says that it is taken |
| `config.json.lock`, `session.json.lock`, beside them | Held by the klados that has the two files, see below |
| `$XDG_STATE_HOME/klados/webkit-renderer.json` | See "Linux webview renderer" |
| `$XDG_STATE_HOME/klados/volume-browsers/`, `$XDG_DATA_HOME/klados/plugin-owners/` | Locks, by which several klados on one computer know of each other |
| `$XDG_DATA_HOME/klados/plugins/`, `plugin-data/` | Installed plugins with their storage, and their `/data` |
| `$XDG_CACHE_HOME/klados/schemas/`, `wasm/` | Schemas of clusters, compiled plugins |

At the start klados shows the list of clusters and connects the one that was active last.

**Several klados at once** (two windows, `klados serve` or `task dev` beside the app) are fine, but each saves the whole of `config.json` and `session.json`, so only one of them may (`internal/services/state.go`):

- The first has both files, by a lock that the system lets go of with the process, also after a crash. It is `flock`, which NFS and Windows have too; between two machines with one network home it works if that has locks. Where no lock can be, klados logs a warning, and takes in before each save what another one may have saved.
- It has a mark in the lock files, and looks for it before each save. If it is gone, somebody removed a lock file, or a network home let go of the lock and another klados took it. Then the first one takes in what was saved meanwhile, of two changes of one value its own, and locks the files again, or is the second klados from then on if another one has them.
- Any other is a **second klados**: it works as usual, but what is changed in it stays in its memory. The header says "Settings not saved", with the reason (`GetCapabilities.second`, topic `app:second`), and the log says it too.
- It looks at `config.json` every two seconds and takes in what the first one saved. A value that was changed in the second stays, until the first changes the same one (`statefile.Rules.Merge`): read-only, set in the second, does not go off because the first saved a column width. What protects a cluster (read-only, asking before a volume browser starts) is on if either switched it on.
- The saved port-forwards are off in it, as the first one has their local ports. The user can start one.
- When the first one ends, however, the second gets the lock and **takes over**: it reads both files again and saves from then on. What it has of its own then is only what was changed in it, never what it read at its start; the clusters that it has connected get their saved port-forwards, as at a connect. Of `session.json` the window that goes on wins where both changed something. The two files are written one after the other: a crash between them can leave settings kept under a context name decided in one and not in the other, and klados asks again.
- `plugins.json` has a lock of its own for each change, and plugins an owner each ([PLUGIN_ARCHITECTURE.md](PLUGIN_ARCHITECTURE.md)). The native client never writes these two files, so it neither takes the lock nor minds it.
- A klados from before this rule knows no lock: beside one, the last to save wins.

---

## Directory Structure

```
main.go, cmd/            The binary: desktop app, serve, plugin commands
proto/klados/v1/         The API; `buf generate` writes gen/ and frontend/src/gen/
internal/                Go packages (see above and CLAUDE.md)
  ui/, native/           The native client: what does not draw, and what does
frontend/src/            The web UI: routes/, lib/, api/ (facades over the generated clients), preview/
packages/                ui (@klados/ui)
apps/docs/               Storybook of packages/ui
sdk/                     Plugin SDKs: go, js (types, Vite helper), js-ui
schemas/                 JSON Schemas of plugins; types are generated from them
examples/                Three plugins
testdata/ui-conformance/ Templates and models that both renderers must draw alike
e2e/                     Browser and migration checks
deploy/kubernetes/       Manifests for `klados serve`
spikes/                  Experiments that led to the native client and the templates
```

---

## Testing

- **Go** — unit tests beside the code, on a fake dynamic client, `clustertest` (a real HTTP API server in process) or `internal/fakecluster`. The realtime engine has conformance suites in `internal/realtime/realtimetest`. A test behind the build tag `integration` needs a cluster.
- **Frontend** — Vitest and `@testing-library/svelte`, with the event and API modules mocked.
- **End to end** — `mise run e2e:browser`, `e2e:preview`, `e2e:migration`: the built binary over `--fake-cluster`, headless Chromium.
- **Native client** — headless, by role and name in the accessibility tree (`mise run native:check`).

`mise run ci` is the CI gate, `mise run gate` all of it.
