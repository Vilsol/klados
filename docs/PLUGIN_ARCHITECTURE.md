# Klados — Plugin Architecture

> Specification of the Klados plugin system as built. Plugin enrichers, list columns and watches on the realtime list engine follow docs/REALTIME_REDESIGN.md, sections 6.5 and 6.6.

---

## Overview

Klados plugins extend the application with custom resource views, enrichers, sidebar entries, commands, and detail panels. A plugin is a **JSON Schema-validated manifest** and any of these:

- **UI templates** (`extensions.ui`): YAML that klados reads, evaluates and draws itself, in the web app and in the native client. Most plugins need nothing else: [PLUGIN_UI.md](PLUGIN_UI.md) is the specification, [plugin-ui](plugin-ui/README.md) the guide and reference for authors, and section 12 there shows 38 real screens written so.
- **A Wasm module** (`extensions.enrichers.wasm`): enrichers, data functions and commands, which templates use where an expression is not enough.
- **Svelte UI bundles**: the way before templates, which goes away two releases after `ui/1.0` ([PLUGIN_UI.md](PLUGIN_UI.md), 9.4).

The design prioritizes:
- **Language agnosticism** — any language that compiles to WASI preview 1 can produce a plugin Wasm module (Go is the first-class target)
- **Isolation of untrusted code** — the Wasm half runs with deadlines, memory limits and a breaker, off the list path, and only has the host methods its manifest declares; a template is data, whose queries and writes the host makes and checks against the manifest ([PLUGIN_UI.md](PLUGIN_UI.md), 7); a Svelte bundle runs in the app's origin and is not isolated (see Component Mounting)
- **Hot reload** — file system changes trigger full plugin lifecycle teardown and re-initialization, enabling rapid plugin development
- **One packaging pipeline** — the same OCI artifact structure works for registry distribution, local sideloading (`.oci.tar.gz`), and development (directory)

---

## Manifest

Every plugin has a `manifest.json` at its root. The manifest is validated against a versioned JSON Schema (`manifest.v1.json`).

```jsonc
{
  "schemaVersion": 1,
  "name": "cert-manager",
  "version": "1.0.0",
  "displayName": "Cert-Manager",
  "description": "Certificate lifecycle management for Kubernetes",
  "minHostVersion": "2.3.0",

  "permissions": {
    "resources": [
      {
        "group": "cert-manager.io",
        "version": "v1",
        "resource": "certificates",
        "verbs": ["list", "get", "watch", "patch"]
      },
      {
        "group": "cert-manager.io",
        "version": "v1",
        "resource": "issuers",
        "verbs": ["list", "get", "watch"]
      }
    ],
    "logs": false,
    "exec": false,
    "storage": true,
    "events": true,
    "metrics": false,
    "backgroundWrites": false,
    "wasi": {
      "clock": true,
      "filesystem": false,
      "network": false,
      "env": false
    }
  },

  "extensions": {
    "descriptors": [
      "descriptors/certificate.yaml",
      "descriptors/issuer.yaml"
    ],
    "enrichers": {
      "wasm": "plugin.wasm",
      "gvrs": [
        "cert-manager.io.v1.certificates",
        "cert-manager.io.v1.issuers"
      ]
    },
    "sidebar": [
      {
        "category": "Security",
        "label": "Certificates",
        "gvr": "cert-manager.io.v1.certificates",
        "icon": "shield-check"
      }
    ],
    "ui": ["ui/"],
    "data": [{ "name": "x509", "dependsOn": "object" }]
  }
}
```

### Versioning

- **`schemaVersion`** — governs the shape of the manifest itself (fields, extension point types, permission model). Bumped when incompatible manifest changes are introduced. The host rejects manifests with an unsupported schema version and notifies the user.
- **`minHostVersion`** — semver. The host checks its own version against this field on load. If the host is older, the plugin is not loaded and the user is notified.
- **Plugin SDK versioning** — the SDK follows semver independently. Plugins are NOT required to match exact SDK versions — the host API schema version is the contract. Plugins built against an older compatible SDK version continue to work.

---

## Packaging & Distribution

All three distribution paths decompose to the same **directory format** at runtime:

```
plugins/
└── cert-manager/
    ├── manifest.json
    ├── plugin.wasm
    ├── descriptors/
    │   ├── certificate.yaml
    │   └── issuer.yaml
    └── ui/
        ├── certificate.yaml
        └── issuer.yaml
```

The plugin loader only ever reads directories. Install commands extract into this format.

### Directory (Development)

A folder that you put there by hand is off until you agree to it on the plugins page (see "Consent"); switch "I develop this plugin" on there, and klados asks nothing when its files change. Then edit files directly in `$XDG_DATA_HOME/klados/plugins/{name}/` (usually `~/.local/share/klados/plugins/{name}/`). Hot reload watches for changes and triggers the full plugin lifecycle (disable → shutdown → replace → init → enable).

### OCI Tar (Sideloading)

A `.oci.tar.gz` file (default, gzip-compressed) or `.oci.tar` (uncompressed) containing an OCI Image Layout:

```
cert-manager-1.0.0.oci.tar.gz
└── OCI Image Layout
    ├── oci-layout                  {"imageLayoutVersion": "1.0.0"}
    ├── index.json                  manifest digest pointer
    └── blobs/sha256/
        ├── <manifest>              references layers below
        ├── <config>                plugin manifest.json
        ├── <layer-wasm>            plugin.wasm
        └── <layer-ui>              ui/, assets/ and strings/ as tar
```

On import, the host detects compression by checking gzip magic bytes (`1f 8b`) and handles both formats transparently.

### OCI Registry (Production)

Same artifact structure, pushed to any OCI-compliant registry (GHCR, Docker Hub, ECR, self-hosted) via ORAS.

**Media types (versioned):**

| Layer | Media Type |
|---|---|
| Config | `application/vnd.klados.plugin.manifest.v1+json` |
| Wasm binary | `application/vnd.klados.plugin.wasm.v1` |
| UI bundle | `application/vnd.klados.plugin.ui.v1+tar+gzip` |
| Descriptors | `application/vnd.klados.plugin.descriptors.v1+tar+gzip` |

Media type versions are independent from manifest schema versions. Media type versions change when the packaging structure changes; manifest schema versions change when manifest content changes.

### CLI Commands

For authors, all without a cluster and apart from klados' settings ([plugin-ui](plugin-ui/README.md)):

```
klados plugin init ./my-plugin                           → a plugin that works, with test cases; --wasm adds a module in Go
klados plugin check ./my-plugin                          → all that klados would say of it; --watch, --json, --strict
klados plugin preview ./my-plugin --serve                → its templates in the browser, in every state
klados plugin test ./my-plugin                           → the cases in testdata/; --update writes what is expected
```

An archive has `manifest.json`, the module, `ui/`, `assets/`, `strings/` and `descriptors/`, and nothing else of the folder.

```
klados plugin pack ./cert-manager/                      → cert-manager-1.0.0.oci.tar.gz
klados plugin pack --no-compress ./cert-manager/         → cert-manager-1.0.0.oci.tar

klados plugin install ./cert-manager-1.0.0.oci.tar.gz   → extracts to plugins/cert-manager/
klados plugin install ./cert-manager-1.0.0.oci.tar       → also works
klados plugin install oci://ghcr.io/foo/cert-manager:v1  → pulls + extracts
klados plugin install <any of these> --allow core.v1.pods:list,storage
                                                         → in a script: agrees to these permissions, which must be all it asks for

klados plugin push ./cert-manager-1.0.0.oci.tar.gz oci://ghcr.io/foo/cert-manager:v1
```

---

## Consent

A plugin is code of a stranger. klados runs none before the user agreed to what it may do, and says that in its own words, on the plugins page, in `klados plugin install`, and in `klados serve` alike (`internal/services/plugin_consent.go`).

**Installing.** What was fetched is staged in a folder beside the installed plugins (`plugins/.install-*`), where nothing is loaded from. klados reads its manifest and templates there, runs none of its code, and then:

| The plugin | klados |
|---|---|
| is not installed yet | asks |
| replaces an older version and asks for nothing that the user has not agreed to | installs it without a question, and says so |
| asks for a permission more; is older, or klados cannot tell; comes from another registry repository, or from a file while the installed one came from a registry (or the other way round); calls itself something else (`displayName`); has other JavaScript than the user trusted | asks, says which of these it is, and marks what is new |

The question says what the plugin may read and change, by kind, the most dangerous first (`plugin.Grants`; docs/PLUGIN_UI.md, 7.4), and what of it nothing in the plugin uses. So that nothing drowns in it, a manifest may ask for at most 200 kinds, and a version that is more than letters, digits and `.+~_-` stands in quotes. A no throws the staged files away: the installed version, its storage and its consent stay as they were. A yes installs the files that were looked at, whatever became of where they came from. When what the question compared changed meanwhile (another upgrade, the manifest or the JavaScript on disk), nothing is installed and klados asks again. A plugin whose files do not load is not installed.

**What is kept.** `plugins.json`, beside `config.json`, has which plugins are disabled, and for each plugin its folder, name, version, source, the permissions, the digest of the manifest and of the JavaScript that were agreed to (`plugin.Consent`). Nothing that a plugin reaches writes it: not its archive, its storage, its `/data` or its templates. JavaScript that the user trusts with the whole of klados can answer a question for the user, and the text of that switch says so. Uninstalling a plugin removes its consent. A file that is corrupt is moved aside, and agrees to nothing.

**At each load** the manifest on disk is held to the consent. A plugin that nobody agreed to, or whose manifest asks for more by now, is listed as "Off until you agree" (status `asks`), and nothing but its manifest is read. So is a folder with the name of an agreed plugin in its manifest and another folder name; it takes neither the name nor the storage. Other changes of the files on disk are not asked about: whoever can write there can replace klados itself. The digest that is kept is not a signature: klados does not know who made a plugin.

**Plugins from before klados asked.** When there is no `plugins.json`, the plugins in the folder count as agreed to as they are, with their JavaScript and with background writes, and are listed as "Not confirmed" until the user looks and agrees. A container whose configuration does not survive a restart is in that state each time; keep `$XDG_CONFIG_HOME`, or install with `--allow` when the image is built.

**Development.** "I develop this plugin" on its card runs it whatever its files come to ask for, JavaScript included if that was trusted. It is off by default, is for one plugin, and ends with the next install over it. Switched off again, the plugin asks if it wants more by then than was agreed to.

**JavaScript components** run in klados' own window with every RPC of klados, whatever the permissions say. They are off for a new plugin: its component slots are not registered and `/plugins/<name>/…` serves nothing, until the user trusts them, for the `.js` and `.mjs` files as they are then. While they run, the plugin's card says "This plugin's UI runs with full access to klados". Turning them off loads the window anew, as what ran in it would go on.

**Writes in the background.** A plugin changes a cluster only while a user waits for what they clicked: a palette command, or the first call of a template's command. In a lifecycle event, a watch handler (also of a watch that a command started), `plugin_init` and the later steps of an operation it needs `permissions.backgroundWrites` besides the verb or `exec`. Without it: `k8s.patch refused: no user asked for it, and the plugin may not change clusters by itself (permission backgroundWrites)`, a line in the log, and a warning on the plugin's card. It needs `minHostVersion` 2.3.0; an older klados refuses a manifest that has the field.

### Several klados, one plugins folder

The desktop app, the native client, `klados serve` and `klados plugin` of one user share the plugins folder, `plugins.json`, the plugins' data directories and the compilation cache. The rule is the same for all of them:

- **One klados at a time owns a plugin** (`plugin.Owner`): the first that loads it, until it ends. That is a lock on `$XDG_DATA_HOME/klados/plugin-owners/<name>.lock`, which the system lets go of with the process, however that ends. Only a plugin with `storage`, `wasi.filesystem` or `backgroundWrites` has an owner; anything else can run twice.
- **Another klados runs the plugin, too, and changes nothing that both would.** `storage.get` has what the owner stored, also what it stores later (settings that were changed there take effect here); `storage.set` and `storage.delete` fail, and so does saving settings, with "another klados on this computer has this plugin open"; `/data` is read-only; a write that no user asked for is refused, as the owner's instance does it. The plugin's card says so. Within 2 seconds of the owner's end the plugin is loaded anew as the owner.
- **What a user says of a plugin holds in all of them**: the consent, and whether it is disabled, are in `plugins.json` (`plugin.Consents`), which is read each time and changed under a lock. Each klados watches that file and the plugins folder, so a plugin that one installs, upgrades, disables, enables or uninstalls changes in the others within a second. What the owner has not saved yet when another klados upgrades the plugin is kept. When another one uninstalled it, nothing is written any more: a plugin of the same name that came meanwhile starts empty.
- **The compilation cache** loses only what no klados started with for a day.

The disabled plugins were in `config.json` once; the first start takes them over. A klados from before this rule takes no lock: beside one, the last to save a plugin's storage wins.

### Decided for the owner

Each is the safe default where the specification left it open.

| Decision | To reverse it |
|---|---|
| An upgrade from another source, under another display name, or to an older version asks, even if it asks for nothing new | remove the reasons in `PluginService.question` |
| Trust in JavaScript is for the files as they are, so an upgrade with other JavaScript asks, with the switch off; an edit on disk turns it off, but for a plugin under development | `settleComponents`, and the `had.Components` reason in `question` |
| Consent holds the permissions, not the content: other code with the same permissions runs without a question | compare `Consent.Manifest`, or a digest of all files, in `Consent.Covers` |
| Without `plugins.json` every plugin in the folder counts as agreed to | drop the call of `Consents.Adopt` in `adoptConsents` |
| Background writes that a plugin from before has stay until its next upgrade, whose manifest must ask for them | carry `KeyBackgroundWrites` over in `PluginService.agreed` |
| Development is a switch of one plugin, and not of klados | `Consent.Development` |
| `klados plugin install --allow` must name all that the plugin asks for, not only what is new | `agree` in `cmd/plugin_install.go` |
| Every plugin whose descriptor has columns gets the mark, also for a kind of its own | `extended` in `registry/index.ts` and `ColumnsOfPlugin.svelte` |

### The native client

`klados-native --plugins` loads the plugins of the same folder, beside a desktop app that has them open, too (see "Several klados, one plugins folder"); without the flag it loads none, and its plugins page says so. How to make it the default is in the package comment of `internal/ui/boot`.

**The page** (palette: "Manage plugins"; `internal/ui/plugins/page.go`, `internal/native/app/plugins.go`) has what that of the web has: status, "Not confirmed", errors, warnings, what each may do, installing from a file or a registry with a login, upgrade, reload, disable, uninstall, development, and the operations. `PluginQuestion` is drawn as it comes: klados' words first, the plugin's own in a box that says so, the keyboard on Cancel. A yes is not taken for the first half second, nor from a key that is held down, here as for the question of an action (on the web only the latter has this). JavaScript components never run here: the client offers no trust in them, a yes leaves the trust that the user gave in the desktop app, and the card says how many parts are missing.

**The slots** (`internal/native/app/slots.go`):

| Slot | Where it is |
|---|---|
| `detailTab` | The tab bar, by `order` among the kind's own (100, 200, …); one with a `when` or a `${}` in its label comes and goes |
| `overviewField` | Under "From plugins", below klados' own overview |
| `listColumn` | A column of the list, under the id `<plugin>/<id>`, with its order, width, sort, filter (`column:`) and click |
| `contextMenu` | Last in the row menu, by `group`; `actions` are lines of their own, as the toolkit's menus have no sub-menu that can be read |
| `objectAction` | The toolbar, after klados' own actions that destroy nothing |
| `command` | The palette; with `target: picker` it asks for the object next |
| `sidebarEntry`, `page` | Groups below klados' own; a page takes the place of the list and is in the history |
| `headerWidget`, `statusBar` | On one line of 24 px, at most 224 wide, as far as there is room |
| `listBanner` | Above the list, at most 112 px high, until the user puts it away |
| `overviewCard` | The overview of a cluster |
| `settings` | The plugin's page in the settings |
| `createForm` | The dialog that creates an object |

The declarative `sidebar` and `commands` of a manifest are there, too; whatever is a `component` without a template of its id is not.

Each entry has klados' mark, a plug, and "From the plugin `<name>`" for a screen reader. A list whose columns a plugin's descriptor chose says so, with "Show klados' own" (until the client ends, as it does not write `config.json`). What nobody looks at is hidden from the panel manager and asks for nothing. What a plugin adds goes at once when it is disabled, uninstalled or broken, and stays open while it is loaded anew. A panic in drawing a template is logged and stays in its place.

A button, menu entry or palette row whose action has `mutates` and no `confirm` says what it changes at once (`panelview.ChangesAtOnce`, `changesAtOnce` in `actions/state.ts`), and the conformance files compare it.

---

## Wasm Runtime (Backend)

### Host Environment

Plugins run in **wazero** (pure Go, no CGO) with WASI preview 1 support. Each plugin instance gets its own wazero runtime and module, and **one executor goroutine** that makes every call into it (`internal/plugin/wasm_runtime.go`). Nothing else ever calls the guest, so guest calls never overlap. Plugins run untrusted third-party code; the limits below are what keeps one plugin from stalling or crashing anything but its own cells.

| Limit | Default | What happens when it is hit |
|---|---|---|
| Per-call deadline (enrich, event) | 250 ms | The guest is stopped (`WithCloseOnContextDone`) and the plugin is degraded |
| Per-call deadline (command, action) | 10 s | Same |
| Per-call deadline (data function) | 250 ms, or its `timeout`, at most 2 s | Same |
| `_initialize` + `plugin_init` deadline | 5 s | The load fails; startup never waits longer |
| Guest memory | 128 MiB (2048 pages) | `memory.grow` fails, the guest traps, the plugin is degraded |
| A function of the module | 256 KiB of code; its bytes times its locals (and what its widest type has) 50 million | The plugin does not load: compiling takes time and memory in the square of both, and cannot be stopped |
| Result size (enrich, data function, action) | 256 KiB; an action's `data` 64 KiB | The call fails (a soft failure) |
| Host call request / response | 1 MiB / 16 MiB | The call returns an error to the guest |
| Background queue | 262,144 keys | Latest wins per key; on overflow everything is requeued once the queue has drained below half |
| Log line | 4 KiB | Truncated |

The deadlines, guest memory, result and response sizes and the queue are `plugin.Limits` fields.

**Breaker.** A timeout, a trap or a guest exit degrades the plugin at once: the guest's state can no longer be trusted, and after a timeout the module is closed. Five soft failures (oversized or malformed results) within a minute degrade it too. A degraded plugin is never called again: its queue is dropped, its cells become unavailable, the plugin management page shows it as errored with the reason, and `plugin:error` is emitted once. There is no automatic retry; reloading the plugin (or editing its files, which hot-reloads it) starts a fresh instance.

### WASI Capabilities

Default posture: **deny all**. The plugin manifest explicitly requests WASI capabilities under `permissions.wasi`:

| Capability | Default | Notes |
|---|---|---|
| `clock` | Denied | Not wired: wazero's default clocks apply either way |
| `filesystem` | Denied | Mounts a private data directory, `$XDG_DATA_HOME/klados/plugin-data/{name}/`, read-write at `/data`. It is outside the plugins directory, so it holds neither the plugin's code nor its manifest and is not hot-reload watched. The guest cannot create symlinks or hard links there, and a path through an existing symlink is refused, so nothing outside the directory is reachable. The plugin's code, manifest and `storage.json` are never mounted. The directory survives upgrades and is removed on uninstall |
| `network` | Denied | Not wired: there are no sockets either way. Kubernetes access goes through the host API |
| `env` | Denied | Sets `KLADOS_PLUGIN=<name>`; no host environment is passed |

**Stdout/stderr** are captured and routed to the host's slox logger with `plugin=<name>`, one entry per line.

### Calling Convention

The boundary is a few exports and three imports; every payload is one JSON document. The schemas are in `schemas/host_api.v1.json`.

**Host functions (module `klados_host`, imported by the plugin):**

```
host_call(method_ptr, method_len, req_ptr, req_len) -> resp_len   // i32
host_read_response(buf_ptr, buf_len)                              // copies the pending response
host_log(level, msg_ptr, msg_len)                                 // 0 debug, 1 info, 2 warn, 3 error
```

What a guest logs, with `host_log` or on stdout and stderr, is written in one line without control characters, at most 1,000 lines in 10 s.

**Plugin functions (exported by the plugin):**

```
plugin_abi_version() -> i32            // required: the ABI the module was built for (2)
plugin_alloc(size) -> ptr               // required
plugin_free(ptr, size)                  // required
plugin_init() -> i32                    // optional, 0 = success
plugin_destroy()                        // optional
plugin_enrich(req_ptr, req_len) -> u64  // optional: packed (ptr << 32 | len), 0 = no output
plugin_on_event(ptr, len)               // optional
plugin_command(ptr, len)                // optional: a command of the palette
plugin_data(ptr, len) -> u64            // optional: a data function, packed as plugin_enrich
plugin_action(ptr, len) -> u64          // optional: a command of a template's action, packed
```

`plugin_data` and `plugin_action` came with host 2.1.0 and are an addition to ABI 2: a module without them loads and runs as before. A plugin that needs them, or `ui.invalidate` or `k8s.patch`, says `"minHostVersion": "2.1.0"`: an older klados then refuses it with "requires host >= 2.1.0". Built with the current SDK and without that line it loads there too, and only what needs them does not work. Host 2.2.0 added operations in the same way: the status `running` of `plugin_action`.

ABI version: the host checks `plugin_abi_version` before anything else (`internal/plugin/version.go`, `ABIVersion`). A module without the export was built for ABI 1, the one before this; a module reporting another version was built for another klados. Either way the load fails before any guest code runs, the plugin is shown as errored with "built for an older plugin ABI (version N), which this klados cannot run, so the plugin is switched off. Rebuild it with the current klados plugin SDK (ABI 2) and reinstall it, or install a release of it built for ABI 2; then reload it here" (or "newer than this klados supports ... Update klados"), and it contributes nothing: no descriptors, columns, tabs or enrichers. Every incompatible ABI change bumps `ABIVersion` and the SDK's constant together.

Memory ownership: for every export call the host allocates the input with `plugin_alloc`, writes it, calls the export, and frees the input with `plugin_free` afterwards. A result returned by `plugin_enrich` is a buffer the plugin allocated; the host copies it out and frees it with `plugin_free`. An allocator that never frees (the old SDK's bump allocator) runs out of memory after a few megabytes of traffic.

| Export | Input JSON |
|---|---|
| `plugin_enrich` | `{"context": "<context id>", "gvr": "core.v1.pods", "object": {...}}`, the stripped object (no `managedFields`, no last-applied annotation, no Secret values) |
| `plugin_on_event` | `{"event": "<name>", "payload": <json>}` |
| `plugin_command` | `{"id": "<command id>", "context": "<context id>", "contextName": "<kubeconfig context name>"}` |
| `plugin_data` | `{"fn", "context", "contextName", "target": {"gvr", "namespace", "name", "uid", "resourceVersion"} or null, "args": {...}, "settings": {...}}` → `{"data": <any>}` or `{"error": "…"}` (docs/PLUGIN_UI.md, 6.1) |
| `plugin_action` | `{"id", "invocationId", "context", "contextName", "target" or null, "args": {...}, "input": {...}, "settings": {...}, "operation"?: {"id", "step", "cancel"}}` → `{"status": "ok", "error", "sent" or "running", "message", "fieldErrors", "data", "refresh", "operation"?: {"id", "message", "fraction", "next"}}` (docs/PLUGIN_UI.md, 6.2; `operation` 6.3) |

Modules must be **WASI reactors**: `_initialize` is called once, `main` never. Build standard Go plugins with `GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared`. A TinyGo command module (exporting `_start`) is run once with `proc_exit(0)` ignored.

### Host API Methods

Dispatched via `host_call` with a method name string. The method table is **built from the manifest**: a method whose permission is not declared does not exist for that module, and calling it returns `{"error": "method not available: <method>"}`. Methods that exist check the verb and GVR on each call.

| Method | Request | Exists when |
|---|---|---|
| `k8s.list` | `{context?, gvr, namespace?}` → `{items}` | some resource permission has `list` |
| `k8s.get` | `{context?, gvr, namespace, name}` → `{object}` | some resource permission has `get` |
| `k8s.create` / `k8s.update` | `{context?, gvr, namespace, object}` → `{object}`, or `{ok}` for an update when the plugin may not `get` the kind; see "What a plugin may change" | `create` / `update` |
| `k8s.delete` | `{context?, gvr, namespace, name}`; see "What a plugin may change" | `delete` |
| `k8s.patch` | `{context?, gvr, namespace, name, type?: "merge" or "json", subresource?: "status" or "scale", body}` → `{object}`, or `{ok}` when the plugin may not `get` the kind; see "What a plugin may change" | `patch` |
| `ui.invalidate` | `{fn?, args?}`: results of the plugin's data functions are out of date; refused within a data function | always |
| `k8s.watch` | `{context?, gvr, namespace?}` → `{watchId}` | `watch` |
| `k8s.unwatch` | `{watchId}` | `watch` |
| `register_template` | `{gvr, name, description, content}` | `create` (checked against the template's GVR); 100 for one load |
| `storage.get` / `storage.set` / `storage.delete` / `storage.list` | `{key, value?}` | `permissions.storage` |
| `settings.get` / `settings.set` | `{value?}`; a data function cannot change the settings, also not as the storage key `settings` | `permissions.storage` |
| `logs.stream` | `{context?, pod, namespace, container, follow, previous, tailLines}` → `{streamId}`, 16 in 10 s | `permissions.logs` |
| `exec.open` | `{context?, pod, namespace, container, command}` → `{sessionId}`; refused on a read-only cluster | `permissions.exec` |
| `event.subscribe` | `{event}` | `permissions.events`; only the lifecycle events below |

**Cluster context.** A cluster is addressed by its **context id** (docs/KUBECONFIG_IDENTITY.md): an opaque string such as `k3f2a91c04e`, stable per kubeconfig file and context, which tells apart two contexts with the same name in different files. Every `context` the host hands a plugin is an id (`plugin_enrich`, `plugin_command`, the lifecycle events), with the kubeconfig name next to it as `contextName` where a plugin may want to show it. `k8s.*`, `logs.stream` and `exec.open` act on the context in the request, else the one of the object being enriched, the command being run, the lifecycle event being handled (its payload's `context`, only when that is the id of a loaded context) or the watch whose `k8s.watch` event is being handled (the event names it as `context`); a call outside those that names no context (in `plugin_init`, say) fails with `no cluster context`: the host never guesses a cluster. While a command runs, its writes (`k8s.create`, `k8s.update`, `k8s.delete`, `exec.open`) go only to its own cluster: one that names another cluster is refused (`... refused: a command run on cluster "a" (k...) changes only that cluster, not "b" (k...)`); reads may name any cluster. A `k8s.watch` handler writes only to the cluster it watches (`... refused: a handler of a watch on cluster "b" (k...) changes only that cluster, not "a" (k...)`), and the handler of a watch that a command started on another cluster than its own writes nowhere (`... refused: a handler of a watch on cluster "b" (k...) that a command run on cluster "a" (k...) started changes no cluster`; a watch started in such a handler inherits that command). A data function, and a watch that it starts, writes nowhere (`... refused: a data function only reads`). So a command the user ran on one cluster never changes another, neither while it runs nor later through the watches it started. The handlers are bound rather than the watches confined, so a command can still read and watch any cluster, and a watch, which outlives its command, keeps its command's bound. A command that a template offers with `mutates: false` writes to no cluster at all, and neither do the watches it starts (`... refused: the command was declared to change nothing (mutates: false)`). Not bound: `plugin_init` and lifecycle event handlers (and the watches they start, beyond the watched cluster), which write where they name; the read-only guard applies to every call. A plugin is untrusted code: these bounds keep a command from changing a cluster the user did not run it on, not a plugin from writing to a cluster it names outside a command. A command runs on the cluster its caller names: the app passes the cluster on screen when the command palette opened (the route's cluster; the palette offers no plugin command on a page that shows none, such as settings or the cluster list) (`InvokeCommand` carries the context id, and a command without one is refused, Connect code `invalid_argument`); the palette names that cluster on the command's row and refuses the command once that cluster is no longer listed. Commands take no object: the manifest's `commands` have no object reference, so a command acts on its cluster only. Installed plugins need no rebuild: the `plugin_command` payload (`id`, `context`, `contextName`) is unchanged; only which cluster `context` names is.

- **Names, for one release.** A request may still pass a context name instead of an id, as before ids. It is accepted only when exactly one loaded context has that name, and each use is logged at WARN as `plugin passed a cluster context name` with `plugin`, `contextName` and `contextId`, at most once per plugin and name every 10 minutes. A later release accepts ids only.
- **Errors the plugin sees.** A reference no loaded or connected context has is `unknown cluster context "<ref>"`; a name that several kubeconfig files define is `cluster context name "<name>" is ambiguous: several kubeconfig files define it; pass the context id`. Nothing is called in either case.

**Settings.** `extensions.settings.schema` says what settings there are, and klados makes a form of it. A template of the slot `settings` takes that form's place (docs/PLUGIN_UI.md, 4.19); what it saves is checked against the same schema and kept in the same place. A setting that the template takes as `sensitive` is given to the plugin's program (`settings.get`, `plugin_data`, `plugin_action`) and to nothing else: no template, window or log has it.

**Read-only clusters.** On a cluster in read-only mode (the global setting, or the cluster's own, which wins; while the context's name is held, also the parked entry's: `AppService.ReadOnly`, docs/KUBECONFIG_IDENTITY.md "Parked state and held names"), the host refuses every call that can change the cluster or a pod: `k8s.create`, `k8s.update`, `k8s.patch`, `k8s.delete` and `exec.open`, with `<method> refused: cluster "<name>" (<id>) is read-only`. The check is made on each call, against the cluster that call acts on. Reads (`k8s.list`, `k8s.get`, `k8s.watch`, `logs.stream`), storage, settings and `register_template` (a template in the app, not a cluster write) are not affected. **Commands run on a read-only cluster** like on any other: a command that only reads works, and one that writes gets the error above on each write, so a command needs no declaration to be safe, and a Wasm plugin cannot change a read-only cluster whatever it does. The host API offers no port-forwarding. Frontend plugin UIs run in the app's origin and are not confined by this (see "Plugin Context (Frontend)"), but every app RPC that changes a cluster is refused on the server for a read-only cluster (docs/KUBECONFIG_IDENTITY.md, "Read-only on the server"): a UI plugin's `ctx.exec.open` and any write it makes through the app's services reject with `<action> refused: cluster "<name>" is read-only` (Connect code `permission_denied`), for example `opening a shell refused: …`.

**What a plugin may change.** The four methods that write have the limits of a template's actions (docs/PLUGIN_UI.md, 4.10.6 and 6.2):

- Of the metadata only labels and annotations, not kubectl's last-applied annotation, and no status but by a `k8s.patch` of `subresource: "status"`. An update is compared with the object on the cluster, so an object that was read with `k8s.get`, changed and sent back is fine; one that lacks the finalizers or owners that the object has is refused, for it would remove them. A create with finalizers, owners, `generateName`, a UID or a version is refused.
- `k8s.update`, `k8s.patch` and `k8s.delete` read the object just before, so the user's account needs `get` on it, and change only that object, not another of its name. An update of an old `resourceVersion` is refused, and one without is held to the version that was read.
- **Enrichers and data functions change nothing**, on any cluster, and neither do the watches that they start: `k8s.delete refused: an enricher only reads`. klados logs `plugin enricher tried to change a cluster` with the plugin and the method, at most every 10 minutes for each. Write from a command, or, with `permissions.backgroundWrites`, from a lifecycle event or a watch that was started in `plugin_init`.
- Without `permissions.backgroundWrites` a plugin changes something only in the command that the user ran (see "Consent").
- A command that a template runs writes nothing after its answer: `k8s.patch refused: the command was answered already`.

A log stream or shell that nobody attaches to is closed after a minute.

**No re-entry.** Host functions run on the plugin's executor while the guest call is in progress, so they never wait for the executor and never run an enricher: `k8s.get` and `k8s.list` read without enriching. A plugin calling `k8s.get` on a kind it enriches gets the plain object back instead of deadlocking the host.

**Wasm `k8s.watch`** subscribes to the realtime engine's shared Store for `(context, gvr, namespace)` and delivers through `plugin_on_event` with the event name `k8s.watch` and the payload `{watchId, context, type, uid, namespace, name, object}` (`context` is the watched cluster's id, which the callback's calls without a context act on, and the only cluster it writes to: see "Cluster context"): `SNAPSHOT_BEGIN`, one `ADDED` per existing object, `SNAPSHOT_END`, then `ADDED`, `MODIFIED` and `DELETED`. Whatever changes after the snapshot was taken comes after `SNAPSHOT_END`, also while the snapshot still waits for the plugin. Those changes are latest-wins per object on the plugin's queue; after an overflow the host sends a fresh snapshot. At most 16 watches per plugin; they end when the plugin unloads.

**`partial` events** (load plans, docs/REALTIME_REDESIGN.md section 22.8). A Store that loads a kind metadata first, or holds some of its objects as metadata only (Helm release Secrets, always), delivers those objects with `partial: true` on the event envelope (`WatchEvent.Partial` in the Go SDK, `partial?: boolean` in `sdk/js`). The object then has only `apiVersion`, `kind`, `metadata` and the top-level fields its step's field selector fixes (a Helm release Secret's `type`); everything else is unknown, not empty. When the full object arrives it is an ordinary `MODIFIED` without `partial`. A plugin that needs whole objects ignores partial events. Plugins still receive every object of the kind, Helm release Secrets included (as partial events).

**A Store restart deletes live objects.** A few rare events restart a warm Store: a change of its descriptor's `loadPlan` steps (a plugin reload that changes them), a step the API server refuses with 400, an unparsable resourceVersion in a Store with several steps (docs/REALTIME_REDESIGN.md section 22.12, decision 19). A restart delivers `DELETED` for every object of the Store, also those that still exist, then lists again and delivers them as `ADDED`. A watch must not treat such a `DELETED` as proof that the object is gone from the cluster; acting on deletes (cleaning up state kept per object) is safe, because the `ADDED` follows.

### Enrichers

A plugin enricher computes a **small value per object**, which the host stores as `plugins.<pluginKey>` next to the object, where `pluginKey` is the plugin name in camelCase (`cert-manager` → `certManager`). It never modifies the object, and plugins never see each other's output. Columns read it as `plugins.certManager.expiresIn`.

A plugin receives objects only for the GVRs in `extensions.enrichers.gvrs` it holds the **`get` permission** for; the others are refused at load and shown as a warning on the plugin.

**Where they run** (docs/REALTIME_REDESIGN.md, section 6.5). Plugin enrichers run only in the realtime projection (`internal/plugin/enrichment.go`), never on the ingest path and never for the unary RPCs. A Record is committed with its built-in cells; each change queues the object's key on the plugin's executor (latest wins: an object that changes ten times while queued is enriched once). The executor reads the stored bytes when it picks the key up, calls `plugin_enrich`, keeps the output by context id, GVR and UID (see "Retained output" below), and announces it through `Projector.OnReproject`: at once when it is the first after a quiet period or someone looks at the object, otherwise in batches of 50 ms, so a backfill reprojects in batches. The Stores of that context then recompute those Records, with the outputs bound to the CEL variable `plugins`. Until a plugin has run for an object its cells are `PENDING`; while it is degraded they are `UNAVAILABLE`; when it failed for that object they are `ERROR`. A changed object keeps its previous output until the new one replaces it (a list sees two updates, the object and then its output, usually within a millisecond, so one Session tick carries both). A slow or crashing plugin delays only its own cells.

Two contexts may reach one cluster (two kubeconfig files defining `prod`), so the same UID in two contexts has two outputs, each computed with its own context id; neither is ever shown for the other.

Measured with the SDK-built test guest (standard Go reactor, wazero's compiler, 12-core machine): about 0.2 ms per call for a tiny object and **1.1 to 1.2 ms per call for a 5 KB pod**, almost all of it the guest's own JSON decoding; a backfill of **100,000 pods takes about 107 s** for one plugin, while the built-in cells are visible after 0.4 s. Keep enricher output small and the work per object cheap.

**Where the output is visible.** Plugin output appears only as cells: list columns and overview fields whose expressions read `plugins.<pluginKey>`, computed by the Projector. No object handed to a plugin or to the UI carries a `plugins` field:

| Object | Contents |
|---|---|
| `resource` given to plugin detail tabs and overview-field components, the drawer, the detail page | the object from the realtime Session, no `plugins` field |
| `ctx.k8s.list` / `ctx.k8s.get` results (unary `ListResources`/`GetResource`) | the object with the built-in enrichers' computed fields, no `plugins` field |
| Wasm `k8s.list` / `k8s.get` results | the raw API object (no enrichers run; see "No re-entry") |
| `ctx.k8s.watch` events | the stored object, no `plugins` field (see `ctx.k8s.watch` below) |

A detail tab or overview-field component therefore cannot read its plugin's output for the object it shows: the plugin context has no call that returns cells. A template can (`plugins.<pluginKey>` in docs/PLUGIN_UI.md, 3.3), as those of `examples/plugin-node-annotator` do. Without one, declare an overview field in the plugin's descriptor (`expr: plugins.<pluginKey>.<field>`); a component that needs the value itself recomputes it from the object.

On the server, `Enrichment.Output` reads one object's output directly, for the template panels of docs/PLUGIN_UI.md (14.2.4), which carry it to the clients. See "Reading one object's output" below.

**One key, one plugin.** `<pluginKey>` drops the hyphens of the name, so `cert-manager` and `cert--manager`, or `flux-2` and `flux2`, would share one. `Registry.Register` refuses a plugin whose key a registered plugin already has, disabled ones included; it stays listed with the reason. Outputs are kept and read by plugin name.

#### Retained output

The enrichment keeps the **last output of each object per plugin** (`internal/plugin/output_cache.go`), by (context id, GVR, UID), not by resourceVersion:

- **While a Store follows the object** (an attached Store holds it), the entry is *live*. A change of the object leaves the entry in place until the new output replaces it in one update; the entry is then *stale* (computed for an older resourceVersion) and its re-enrichment is queued.
- **When the last Store holding the object is released**, the entry is *retained*: a reopened list, drawer or tab shows it at once, and an object whose resourceVersion has not changed is not enriched again (a plugin's output is a function of the object, as it already was for an attached Store). Objects that changed while nobody followed them are re-enriched when a Store holds them again; until then a list shows their plugin cells `PENDING`, not the old value: it may be arbitrarily old, and a list cell cannot say so. The direct read offers it, marked stale.
- **Dropped** when the object is deleted (the last Store holding it reports the delete; a Store restart's spurious deletes cost a re-enrichment, as before), when the plugin is unloaded, reloaded, upgraded or its permissions change (`SetPlugin` and `RemovePlugin` start from an empty cache), and, for retained entries, when the cluster disconnects (`ForgetContext`). An object deleted while the plugin is being called for it gets no entry. Live entries survive a disconnect with their Stores' Records and are dropped, not retained, when those Stores are released, until the cluster connects again (`RememberContext`); reconnecting re-enriches what changed. Both are called from `cluster.Manager`'s connect and disconnect hooks by the connection there is then (`rememberConnected`), because the hooks of two changes at once run in either order.
- **Secrets are never retained**: when the last Store holding a Secret is released, its outputs go. A plugin's output can hold anything the plugin read.
- **Bounds.** Value bytes (the estimated heap of the decoded outputs, live and retained) per plugin (128 MiB) and in total (384 MiB); retained entries per plugin (100,000) and in total (250,000). Retained entries are evicted oldest released first; live entries never are. An output that does not fit even after evicting every retained entry is refused: the object's cells show `ERROR` ("does not fit in its memory budget"), logged once per plugin. Live entries are bounded by the Stores: one per Record with object bytes. A rows-only Store (the 1,000,000-object case) keeps no bytes, so its objects are not enriched and no entry is kept for them; before, each got a failure entry.
- **Cost.** An entry costs 208 bytes of its own (the entry and its map slot; the UID and resourceVersion strings are the Store Record's) plus its value. The value is charged by its shape (`valueCost`: map slots, keys, boxed strings and numbers), which `TestEntryCostMatchesTheHeap` checks against the heap, 20,000 entries per shape:

  | Output | JSON | Heap per entry | Charged |
  |---|---|---|---|
  | node-annotator's 3 fields | 74 B | 603 B | 688 B |
  | 4 short strings | 87 B | 667 B | 736 B |
  | a status with conditions, lists and nested maps | 539 B | 3,491 B | 3,768 B |
  | one 4 KiB string | 4,127 B | 4,667 B | 4,736 B |

  A JSON-length estimate cannot be right for both small structured outputs (6.5 times their JSON) and string-heavy ones (1.1 times), so the shape is walked once per output, on the executor. The defaults hold a typical output for 280,000 objects per plugin; 100,000 retained typical entries cost about 60 MiB.

#### Reading one object's output

`Enrichment.Output(OutputRef{Context, GVR, UID, Plugin})`, with the plugin's name, returns the output and its state without requiring a column or projecting anything (`TestOutputReadAddsNoColumnRequirement`: the Projector's counters do not move; a `cel:plugins.<key>` cell on an object watch costs a pass over the kind):

| State | When | Value |
|---|---|---|
| `fresh` | computed for the resourceVersion an attached Store holds | the output |
| `stale` | computed for an older resourceVersion (the new one is queued), or kept while no Store followed the object | the last output; `StaleSince` says since when. PLUGIN_UI.md 3.10: a panel marks it once 2 s old |
| `pending` | an attached Store holds the object, the plugin enriches the kind, no output yet | none |
| `error` | the enricher failed for this resourceVersion, the output did not fit in the budget, or the Store keeps no bytes of the object (rows-only) (`Reason`) | none |
| `unavailable` | the plugin is not loaded, lacks `get` on the kind, does not enrich it, or is degraded | none |
| `absent` | nothing known: no Store holds the object and nothing is kept (never seen, deleted, evicted, forgotten at disconnect) | none |

`WatchOutput(ref, fn)` calls `fn` whenever the result may have changed (a change of the object turns it stale, a new output makes it fresh: two notifications per change, never a pending or absent one between them), and focuses the object while it is watched.

**Focus.** `Enrichment.Focus(ObjectID)` puts an object ahead of every plugin's queue while held (`WasmRuntime.EnqueueFirst`: after the call in progress and queued lifecycle events), now if its output is not current and at each later change, and announces its outputs without the 50 ms batching. The engine's object watches focus their object (`Enrichment.WrapObjects`), so a drawer or detail page opened on a kind with a long queue waits for at most the call in progress (`TestWatchedObjectIsEnrichedFirst`); `WatchOutput` focuses too, which is what a panel calls.

### Descriptor Registration

A descriptor is a YAML file named in `extensions.descriptors`: what the list and the page of a kind have besides templates.

```yaml
group: argoproj.io               # "" for the core group
version: v1alpha1
resource: applications
kind: Application
columns:                         # instead of those that the CRD or klados has
  - {name: Revision, expr: status.sync.revision, renderType: text, hidden: true}
  - {name: Age, expr: metadata.creationTimestamp, renderType: age, width: 80}
overviewFields:
  - {label: Namespace, expr: metadata.namespace, renderType: text}
detailPanels: [overview, events] # these first; the rest of klados' own follows
actions:
  - {name: restart, label: Restart}
without: [conditions]            # what of klados' own the page is not to have
```

- **When a plugin needs one.** The list of a custom resource has the printer columns of its CRD, and `listColumn` templates come after them. A descriptor with `columns` puts an end to the former; Name, Namespace and Controlled By stay. A plugin whose templates add nothing that the CRD has does without.
- **The page** keeps what klados has for the kind, and a descriptor adds to it. It names only what it wants there besides, or in another order.
  - *A kind that klados knows from the cluster alone*, that of the plugin's CRD: the tabs that `detailPanels` names stand first, in that order, and then the rest of klados' own (`overview`, `yaml`, `events`, `conditions`, `metadata`, `related`, `drift`, and `status` with a status subresource). `actions` are added to klados' own (`edit-yaml`, `delete`, and `scale` with a scale subresource). An overview field with the label of one of klados' (`Namespace`, `Age`) takes its place; the others stand after them.
  - `without` names tabs and actions of klados that the page is not to have, because the plugin has something better. The YAML stays, as it shows what an object really is, and so does `delete`. What a plugin names in `detailPanels` or `actions`, this one or another, stays as well.
  - *A kind that klados has a descriptor of itself*, as Pods: tabs, actions and overview fields are added after klados' own, and `without` is passed over: what everybody finds there is not a plugin's to take away.
- **Several kinds** that take the same are one file, with `kinds: [source.toolkit.fluxcd.io.v1.gitrepositories, source.toolkit.fluxcd.io.v1.ocirepositories]` in the place of `group`, `version`, `resource` and `kind`: at most 16, and klados finds their names on the cluster. An older klados passes over what it does not know in a descriptor, so the manifest has to ask for one that does: `"minHostVersion": "2.4.0"`.
- **`expr`** is CEL over the object with the [functions](plugin-ui/functions.md) of templates. What reads a field that is not there is an empty cell; of an object without a `status` that is every expression over it, whatever its `orValue` says, unlike in a template. A `listColumn` template has tooltips, tones and links, too. Also: `sortExpr`, `inputs`, `align`, `id` (default: the name), `clusterScoped: true` for the kind.
- **`renderType`** is `text`, `badge`, `age`, `progress`, `containers` or `controlledBy`.
- `klados plugin check` says what does not compile, which fields it does not know, which tabs klados does not have, and what of `without` has no effect.

When a plugin has a descriptor for a GVR, its columns **replace** the built-in columns of that GVR, but for Name and Namespace, which are always klados' own and stand first, and its overview fields are **added** after the built-in ones, with klados' mark (on the server, which computes them, and in the frontend, which lists them). A list with the columns of a plugin says so with klados' mark, and "Show klados' own" there leaves them out for that kind (`kladosColumns` in `config.json`; Settings, Columns brings them back). The list of plugins says of each what it leaves out of klados' own on the pages of kinds that klados knows from the cluster alone (`without`, and columns in the place of klados' own; `PluginInfo.leavesOut`).

`actions` may name `delete`, `restart` and `scale`. These are klados' own: they have its labels and questions, and the plugin needs no permission for them. Any other is left out with a warning on the plugin's page.

All that a plugin has computed for each object of a kind (columns with their `sortExpr` and `inputs`, overview fields, `disabledWhen`) is at most 200 expressions; one with more does not load.

**`loadPlan`** (docs/REALTIME_REDESIGN.md section 22.3). A descriptor for a GVR that has no built-in descriptor (the plugin's own CRDs) may declare how the list loads it: steps that partition the kind by a field selector, each loaded in full or as metadata only, and an opt-out of the metadata-first setting. For a built-in GVR the plugin's `loadPlan` is ignored, so a plugin cannot make pods load as metadata.

```yaml
loadPlan:
  metadataFirst: never              # optional: never load this kind metadata first
  steps:
    - fieldSelector: spec.tier!=archive,spec.tier!=cold
    - fieldSelector: spec.tier=archive
      fidelity: metadata            # "full" (default) or "metadata"
      cells: {Size: 0}              # metadata steps only: constant cells by column id
    - fieldSelector: spec.tier=cold
      fidelity: metadata
```

Rules (checked when the kind is first planned; an invalid plan is replaced by one full step and logged once): terms are `field=value` or `field!=value` only; a plan with several steps splits on exactly one field, one step per `field=value` plus exactly one step excluding all of those values with `!=`, so every object matches exactly one step; a single step has no selector; at most 8 steps; constant cells only on metadata steps, at most 16, scalar values (a whole number becomes an integer cell). The field must be selectable on the API server (a CRD's `selectableFields`): a step the server refuses with 400 makes that Store fall back to one full step until it stops. On a metadata row, a column is computed when its expression reads only `metadata`, `apiVersion`, `kind` or a field the step's selector fixes; other columns show as not loaded, plugin columns included (plugin enrichers are not called for metadata objects). A plan is data only and runs no plugin code.

### Plugin List Columns

A `listColumn` template (docs/PLUGIN_UI.md, 4.17) is the way to write one: it needs no component, and stands after the columns that the kind has. `extensions.listColumns` entries, which have one, are ordinary columns of the realtime Projector's column set, evaluated on the server by cel-go with the same cost limit as every other expression, sorted by the server, and rendered by the plugin's component:

```jsonc
{
  "id": "taints",                                   // column id: "<plugin name>/<id>"
  "label": "Taints",
  "gvr": "core.v1.nodes",
  "component": "ui/NodeTaintCell.js",
  "expr": "plugins.nodeAnnotator.taintCount",        // default: plugins.<pluginKey>
  "sortExpr": "plugins.nodeAnnotator.taintCount",    // default: expr
  "inputs": { "readiness": "plugins.nodeAnnotator.readinessSummary" },
  "needsObject": false,
  "width": 90
}
```

The component receives `{value, inputs, ref, ctx}`: `value` is `expr`'s result, `inputs` the declared inputs by name, `ref` is `{context, gvr, namespace, name, uid}`, `ctx` the plugin context. A column that truly needs the whole object declares `needsObject: true`; the frontend then fetches full objects for visible rows only and passes them as `object`. Each plugin cell renders inside a `<svelte:boundary>`, so a component that throws breaks only its own cell.

---

## Frontend Plugin System

This is about plugins with Svelte components (`detailTabs`, `overviewFields` and the other lists of `extensions`). Templates have none of it: the panel manager (`internal/plugin/ui/panel`) evaluates them in the klados process, and one model goes to every window and to both frontends ([PLUGIN_UI.md](PLUGIN_UI.md), 3.5 to 3.8).

### Dependency Sharing

Plugin UI bundles are pre-built Svelte ES modules. To avoid version conflicts and bundle bloat, plugins mark shared dependencies as **external** in their Vite config:

```javascript
// Plugin's vite.config.js
export default {
  build: {
    rollupOptions: {
      external: ['svelte', 'svelte/internal', 'svelte/internal/client'],
    }
  }
}
```

The host's import map provides `svelte` and its internals at runtime, in the version of `pnpm-lock.yaml`, now 5.55. Build with that one: what a newer Svelte compiles calls functions that the host does not have (`only_child`, from 5.57). Nothing else is shared: `@klados/plugin-ui` (`sdk/js-ui`) is not provided by the host, so a plugin that imports it fails to load. Plugins style themselves with the host's Tailwind tokens (`bg`, `fg`, `muted`, `border`, `accent`, `surface`, `destructive`), which are in scope because plugin components render in the host document.

### Component Mounting

Plugin UI components are loaded with a dynamic `import()` of `/plugins/<name>/<component>` and rendered as Svelte 5 components in their slot. **They run in the application's own origin**: the plugin context below is an API, not a security boundary, and a plugin UI module can reach everything the app can (audit C1). So they run only for a plugin that the user trusts with the whole of klados (see "Consent"), and go away two releases after `ui/1.0`; the Wasm half is the part that is isolated.

### Plugin Context (Frontend)

Plugin UI components receive a **`PluginContext`** as the `ctx` prop. It is constructed from the manifest; a member whose permission is not declared is absent (`frontend/src/lib/plugins/context.ts`, types in `@klados/plugin-sdk`).

```typescript
interface PluginContext {
    // id: the context id (empty while the context is not listed);
    // name: the kubeconfig context name, for display only
    cluster: { id: string; name: string; version: string };
    namespace: string;

    // permissions.resources declared; each call also checks the verb on the GVR
    k8s?: {
        list(gvr: string, ns?: string): Promise<KubernetesObject[]>;
        get(gvr: string, ns: string, name: string): Promise<KubernetesObject>;
        // SNAPSHOT_BEGIN, ADDED per existing object, SNAPSHOT_END, then
        // changes over the realtime Session, stripped objects, failing above
        // 2,000 objects (use a list column instead); see below
        watch(gvr: string, ns: string, cb: (ev: WatchEvent) => void, onError?: (err: Error) => void): () => void;
    };
    logs?: {     // permissions.logs
        stream(pod: string, ns: string, container: string, opts?: LogOpts): Promise<string>; // stream id
        stop(streamId: string): Promise<void>;
    };
    exec?: {     // permissions.exec
        // session id; shell is a program, or "auto" for the first of zsh, bash, ash and sh that is there
        open(pod: string, ns: string, container: string, shell?: string): Promise<string>;
        close(sessionId: string): Promise<void>;
    };
    storage?: {  // permissions.storage
        get(key: string): Promise<string>;
        set(key: string, value: string): Promise<void>;
        delete(key: string): Promise<void>;
    };
    events?: {   // permissions.events
        subscribe(event: string, cb: (payload: unknown) => void): () => void;
    };
}
```

#### `ctx.k8s.watch`

The watch is an object stream on the window's realtime Session (`WatchObjects`, `Welcome.features` "object_stream"; `realtimeObjectStream` in `frontend/src/lib/plugins/object-stream.ts`, served by `internal/plugin/objectstream.go`). A watch started before the Session's first Welcome waits for it.

- **Events.** `SNAPSHOT_BEGIN`, one `ADDED` per existing object, `SNAPSHOT_END`, then `ADDED`, `MODIFIED` and `DELETED`. A `DELETED` object is `{metadata: {uid, name, namespace}}` only.
- **Stripped objects.** The objects are the engine's stored objects: Secret `data`/`stringData` and ConfigMap `binaryData` values are `""`, and `metadata.managedFields` and the `kubectl.kubernetes.io/last-applied-configuration` annotation are absent. Read a real value with `ctx.k8s.get`. Plugin output (`plugins.<key>`) is never in them.
- **`partial: true`** marks a metadata-only object (Helm release Secrets always, other kinds while their load plan's metadata step runs), with the meaning of the Wasm `partial` flag above. The whole object follows as an ordinary `MODIFIED`.
- **Limits, enforced by the server.** A stream may hold at most 2,000 objects (`plugin.ObjectStreamLimit`); past that, the server ends it and `onError` gets `Error("too many objects for an object stream: more than 2000 objects; use a view")`. A window holds at most 16 object streams (`MaxObjectStreams`, shared by every UI plugin in the window); a 17th gets `onError` with "at most 16 object streams per window" and the others continue. The server also checks the plugin's `watch` permission on the GVR (`onError` gets `plugin "<name>" may not watch <gvr>`), next to the frontend check that throws at the call. An ended stream delivers nothing more; start a new watch to retry.
- **Reconnects.** When the Session reconnects, the stream is reopened and the plugin gets a new `SNAPSHOT_BEGIN` … `SNAPSHOT_END` with the current objects. Treat every `SNAPSHOT_BEGIN` as "drop what you hold": changes made during the outage, deletions included, are only in the new snapshot.
- **Unsubscribe** (the returned function) closes the stream on the server. A callback that throws is logged and does not end the stream or affect other watches.

There is no fallback: if the Session does not offer "object_stream" (an older server), or fails or closes before it is live, the watch reaches the plugin as an `onError`.

**Breaking change for UI plugins** (DEFAULT_ENGINE_PLAN.md, decision 5). Before the realtime engine, the callback got each raw watch event from the moment of the call, with no snapshot and no cap. A plugin written for that behaviour must:

1. Expect `SNAPSHOT_BEGIN`/`SNAPSHOT_END` and the existing objects as `ADDED` instead of events from now, and rebuild its state on every `SNAPSHOT_BEGIN`.
2. Not read Secret or binary ConfigMap values, `managedFields`, last-applied or `plugins.<key>` from watch objects; fetch the object with `ctx.k8s.get` when it needs them.
3. Skip or handle `partial: true` events.
4. Pass `onError`, and use a list column instead of a watch for kinds that can exceed 2,000 objects.

### UI Slots

These are the slots of components. A plugin's UI templates (`extensions.ui`, docs/PLUGIN_UI.md) are data that klados draws itself; they go into all the slots below and, as templates only, into the detail page's toolbar (`objectAction`), pages of the plugin's own (`page`), cards on the cluster overview (`overviewCard`) and notices above a list (`listBanner`). A template takes the place of the component with the same slot, id and kind, which is then never loaded; if the template does not load, the component stays. What klados shows for a plugin outside its own pages carries a mark with the plugin's name, which the plugin cannot change (docs/PLUGIN_UI.md, 4.18).

| Slot | Location | Props |
|---|---|---|
| **Sidebar entry** | Sidebar resource tree | (declarative) |
| **Detail tab** | Resource detail tab bar | `resource, ctx` |
| **Overview field** | Resource detail overview panel | `resource, ctx` |
| **Command action** | Command palette | `ctx` |
| **Status bar widget** | Bottom status bar | `ctx` |
| **Header widget** | Header bar | `ctx` |
| **Resource list column** | Resource lists | `value, inputs, ref, ctx` (and `object` with `needsObject`); see Plugin List Columns |
| **Context menu item** | Resource list row menu | `ref, ctx, resource, onclose` |

---

## Lifecycle

### Plugin Load Sequence

```
1. Scan $XDG_DATA_HOME/klados/plugins for manifest.json files
2. Validate the manifest against manifest.v1.json; check minHostVersion
3. List a plugin that the user disabled, or that asks for more than the user
   agreed to, and stop there: none of its other files is read, no template is
   compiled and no guest code runs
4. Load and validate descriptors, list column expressions and UI templates
5. Register sidebar entries, tabs, commands, columns and the other slots
6. If extensions.enrichers is declared: compile and instantiate the Wasm module
   a. Configure WASI from permissions.wasi
   b. Register the host API methods the permissions grant
   c. Call _initialize and plugin_init under the init deadline
   d. Start the executor
7. Register the enricher for each listed GVR the plugin may get
8. Invalidate the realtime column sets of the plugin's GVRs; notify the frontend
```

When klados starts, the plugins load side by side, and the start waits at most 5 s for them. They are registered one after the other, in the order of their directories, those that ask last, and their Wasm modules (step 6) start beside each other, so one that compiles slowly or hangs in `plugin_init` holds up no other. A plugin whose files take more than 2 s (step 4) is listed as "still loading" and is registered when it is done. One that was disabled, reloaded or uninstalled while it loaded or started stays that way: what its load comes to is dropped, and the module's initialisation is stopped. Every plugin that becomes active, or fails, after the start is announced (`plugins:loaded`). Quitting waits for none of this, nor for a reload, install or enable in progress: those end with "klados is quitting".

### Compilation Cache

Compiled modules are kept in `$XDG_CACHE_HOME/klados/wasm/host-<HostVersion>-abi<ABIVersion>/<sha256 of the module>/`, so a plugin compiles once per build of it instead of on every start (measured with the 3.2 MB test guest: about 0.6 s per plugin cold, under 20 ms warm). wazero adds its own version, OS and architecture below that and keys entries by the module bytes and the CPU's features, so a changed module, host or wazero never reads a stale entry. After startup, entries no loaded plugin used and other host generations are removed. A cache directory that cannot be created or written leaves compilation in memory (logged at WARN); an entry wazero cannot read or write is deleted and the module compiled in memory. Each runtime has its own cache, closed with it, so a reloaded or removed plugin's compiled code is released.

### Plugin Unload Sequence

```
1. Stop enriching
2. Stop the executor (waiting at most for the call in progress), end watches,
   call plugin_destroy under the init deadline, close the module
3. Flush storage, unregister templates and slots
4. Invalidate the realtime column sets of the plugin's GVRs
```

Quitting the app does not wait on guests: storage is flushed, every call in progress is stopped at once, `plugin_destroy` of all plugins runs in parallel under one 2 s deadline, and storage is flushed again for what it wrote.

### Hot Reload

File system changes in a plugin's directory trigger a debounced (200ms) reload. Reloading is always the full unload then load above, never a partial swap; lifecycle operations of all plugins are serialised. A manual reload from the plugin management page does the same. A disabled plugin is neither watched nor reloaded; enabling it loads it.

### Lifecycle Events

| Export | When called |
|---|---|
| `plugin_init()` | After `_initialize`, before any other call |
| `plugin_destroy()` | During unload |

Plugins with `permissions.events: true` receive these events through `plugin_on_event` (and frontend plugins through `ctx.events.subscribe`). Subscribing to any other name is refused.

| Event | Payload |
|---|---|
| `cluster:connected` | `{ context, contextName }` |
| `cluster:disconnected` | `{ context, contextName }` |
| `cluster:activated` | `{ context, contextName }` |
| `cluster:deactivated` | `{ context, contextName }` |
| `namespace:changed` | `{ context, contextName, namespace }` |

`context` is the context id, `contextName` the kubeconfig name (`ClusterEvent` in both SDKs). The host fills `contextName` from the id (`plugin.NormalizeEventPayload`). A context that is no longer loaded when the event is sent (a `cluster:disconnected` for a kubeconfig file that was just removed) keeps its id, which then also fills a missing `contextName`. Events are queued on the plugin's executor (at most 256; the oldest is dropped).

### Migrating a plugin to context ids

Context ids need no rebuild: the boundary is still ABI 2, and a module built before them keeps loading. What changed is the value of `context`:

1. Treat `context` (enrich requests, commands, events, `ObjectRef.context` once the app keys by id) as an opaque id. Pass it back unchanged in `context` (Go: `sdk.Ref{Context: req.Context}`) and it addresses exactly that cluster.
2. Show `contextName` (commands, events) or `ctx.cluster.name` to users, never the id; key anything you store per cluster by the id, since two clusters can share a name.
3. Replace any context name your plugin passes on its own (hard-coded, from settings) by an id. Names work for one more release when unambiguous, with a warning in the log.
4. Expect writes to fail on read-only clusters and report the error; do not retry them.

---

## Error Handling

### Load Errors

A plugin that cannot load stays in the plugin list as errored with one message saying why, contributes nothing, and is logged once at ERROR as `plugin failed to load` with `plugin`, `dir` and `error`. That covers a `manifest.json` that does not parse or fails the schema (the message names each failing field, for example `at /extensions/listColumns/0: missing property 'gvr'`), a refused descriptor or list column, a missing or unreadable Wasm module, a module built for another ABI, and `_initialize` or `plugin_init` failing. When the manifest gives no usable name, the entry is named after the directory. Its directory stays watched, so fixing it reloads it.

### Wasm Errors

A trap, a timeout or a guest exit degrades the plugin (see Breaker): it is marked errored with the reason in the plugin management UI, `plugin:error` is emitted once (a toast), the reason is logged with `plugin=<name>`, and the plugin is never called again until it is reloaded. Its list cells show as unavailable; nothing else is affected.

### Frontend Errors

A template that fails shows it in its own place: a value, a block, a tab. The plugin's settings page lists what was wrong when it was loaded, and the expressions that failed while they were shown, with a count.

Plugin components render inside `<svelte:boundary>`: a component that throws shows a small error marker in its own cell and leaves the row and the list intact. A component that fails to load shows the same marker and a message; the rest of the plugin goes on, and it is tried again when the plugin is loaded anew.

### Permission Violations

Calls to methods that do not exist, or with a verb or GVR the manifest does not grant, return an error to the plugin and are logged at WARN. The plugin is not degraded for them.

---

## Conflict Resolution

### Enricher Output

Each plugin writes only `plugins.<its key>`, so plugins cannot overwrite each other or the object.

### Sidebar Conflicts

If two plugins register sidebar entries with the same label, both are shown. Entries of the same category stand in one group, below klados' own groups, also when it is called as one of those.

---

## Plugin Storage

All plugin storage is Go-managed, persisted to disk following XDG conventions. No browser localStorage is used.

**Backend (Wasm):** `host_call("storage.get", ...)` / `host_call("storage.set", ...)` — routed to a file-backed key-value store at `$XDG_DATA_HOME/klados/plugins/{name}/storage.json`. It holds 16 MiB, keys included; past that a `set` that makes it larger fails.

**Frontend (UI):** `ctx.storage.get(key)` / `ctx.storage.set(key, value)` — RPCs to the same Go-managed store.

Both paths access the same underlying store, ensuring consistency between Wasm and UI reads/writes for the same plugin.

---

## Plugin UI for Users

The plugin management UI displays:

- Installed plugins with name, version, status (active, off until you agree, disabled, errored), and "Not confirmed" for one from before klados asked; an errored plugin shows its error, which says what to do, and a notice at the top counts the plugins that are switched off
- **Permission summary** — what each plugin may do, in klados' words, the most dangerous first, with the fields that its panels patch and what it asks for and never uses (docs/PLUGIN_UI.md, 7.4)
- The questions of "Consent", the trust in its JavaScript, and the switch for its development
- Enable/disable toggle
- Manual reload button (for errored plugins)
- Uninstall action

---

## Schema & Codegen

| Schema file | Purpose |
|---|---|
| `schemas/manifest.v1.json` | Plugin manifest; validated on load (a copy is embedded as `internal/plugin/schema/manifest.v1.json`) |
| `schemas/ui.v1.json` | UI templates; the loader reads the vocabulary, its versions and its texts from it, and the reference is generated from it |
| `schemas/ui-model.v1.json` | What a template evaluates to, which both renderers draw |
| `schemas/host_api.v1.json` | Host API and export payloads (documentation; not validated at runtime) |
| `schemas/plugin_context.v1.json` | Frontend PluginContext |

`mise run generate:plugin-types` generates `internal/plugin/types/manifest.go`, `internal/plugin/ui/{types,model}/` (go-jsonschema), `frontend/src/lib/plugins/types/{manifest,context}.d.ts` and `frontend/src/lib/plugins/ui/{template,model}.d.ts` (json-schema-to-typescript); `mise run docs:plugin-ui` writes `docs/plugin-ui/`. The function signatures of `context.d.ts`, which JSON Schema cannot express, are the `tsType` keywords of `plugin_context.v1.json`. `mise run ci:plugin-types` (in ci) fails when a generated file differs from its schema.

---

## Plugin SDKs

| Purpose | Package |
|---|---|
| Go guest SDK | `sdk/go` (module `github.com/Vilsol/klados-plugin-sdk`; use a `replace` directive until it is published). Its package `uitest` runs a plugin's cases from Go tests |
| TypeScript types and Vite helper | `sdk/js` (`@klados/plugin-sdk`): `PluginContext`, `ListColumnProps`, `ContextMenuItemProps`, `DetailTabProps`, `createPluginViteConfig` |

The Go SDK:

```go
func init() {
    sdk.RegisterEnricher("core.v1.nodes", func(req sdk.EnrichRequest) (any, error) {
        return map[string]any{"taintCount": countTaints(req.Object)}, nil // stored as plugins.<pluginKey>
    })
    sdk.OnCommand("my-command", func(req sdk.CommandRequest) { /* req.Context is the cluster */ })
    // For templates: data.<source> of {fn: podCount}, and {command: restart, mutates: true}.
    sdk.RegisterData("podCount", func(req sdk.DataRequest) (any, error) {
        pods, err := sdk.K8s.List("core.v1.pods", "")
        return map[string]any{"total": len(pods)}, err
    })
    sdk.OnAction("restart", func(req sdk.ActionRequest) (sdk.ActionResult, error) {
        t := req.Target
        _, err := sdk.K8s.Patch(t.GVR, t.Namespace, t.Name, sdk.Patch{Body: map[string]any{"spec": map[string]any{"restartAt": req.Args["at"]}}})
        return sdk.ActionResult{Refresh: []string{"podCount"}}, err
    })
    // What takes longer than one call goes on step by step, with progress and Cancel (docs/PLUGIN_UI.md, 6.3).
    sdk.OnOperation("restart-all", func(req sdk.ActionRequest) (sdk.StepFunc, error) {
        names, err := deployments()
        return func(s sdk.Step) (sdk.Outcome, error) {
            if s.Cancelled || len(names) == 0 {
                return sdk.Done(sdk.ActionResult{}), nil
            }
            err := restart(names[0])
            names = names[1:]
            return sdk.GoOn(sdk.Progress{Next: 2 * time.Second}), err
        }, err
    })
    sdk.OnEvent("cluster:connected", func(payload []byte) {})
    stop, err := sdk.K8s.Watch("core.v1.pods", "", func(ev sdk.WatchEvent) {})
}
```

### Plugin Compilation

| Toolchain | Build | Notes |
|---|---|---|
| Go std | `GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared` | First-class; about 3 MB. The SDK yields to the Go scheduler before each export returns so the collector can finish between calls |
| TinyGo | `tinygo build -target=wasip1 -buildmode=c-shared` | Not checked in CI, whose Go is 1.26: TinyGo 0.40 needs Go ≤ 1.25. With 1.25.7 and TinyGo 0.40.1 the test guest's commands, data functions and operations work (tried by hand) |
| Any WASI compiler | reactor exporting the functions above | Rust, C, AssemblyScript, ... |

---

## Directory Structure

```
internal/plugin/
├── loader.go           # Scan plugin dirs, validate manifest, load descriptors
├── check.go            # What klados would say of a plugin before it runs (klados plugin check)
├── author/             # Test cases, preview, init and the reference of templates
├── ui/                 # Templates: loader, evaluator, permissions, model; builtin/ are klados' own
│   └── panel/          # Open panels: what they read, when they are evaluated
├── registry.go         # Loaded plugins and their extension points
├── columns.go          # List columns as Projector columns; MergeDescriptor
├── wasm_runtime.go     # Module lifecycle, the executor, limits and breaker
├── host_api.go         # klados_host imports; method table built from permissions
├── datafn.go           # Data functions of templates: results, invalidation, bounds
├── action.go           # Actions of templates (plugin_action) and what they write
├── watch.go            # Wasm k8s.watch over Store.Subscribe
├── enrichment.go       # Enrichers: Store attachments, outputs, Projector wrapper
├── objectstream.go     # Capped object stream for frontend ctx.k8s.watch
├── operation.go        # Commands that go on: steps, limits, cancel
├── storage.go          # File-backed per-plugin key-value store
├── watcher.go          # fsnotify hot reload
├── testdata/guest/     # SDK-built hostile and well-behaved test guests
└── types/              # Generated from schemas/manifest.v1.json
internal/native/widgets/tmpl/   # The native client's renderer of the model
testdata/ui-conformance/        # Templates and models that both renderers must draw alike
frontend/src/lib/plugins/
├── loader.ts           # Dynamic import() of plugin UI bundles
├── slots.svelte.ts     # Slot registry
├── panels/             # What draws templates in the app's slots, a chunk of its own
├── ui/                 # The renderer of a template's model
├── context.ts          # PluginContext from the manifest
└── types/              # Generated from the schemas
examples/
├── plugin-node-annotator/  # Enricher, descriptor, list column, tabs, commands, metrics
├── plugin-cert-manager/    # Descriptors and a detail tab with an action, no program
├── plugin-argocd/          # A page, tabs, columns, a banner, actions and their cases, no program
├── plugin-flux/            # The same for six kinds with one file for each thing, no program
└── hello-plugin/           # A detail tab with a live table, no program
```

---

## Migrating a Plugin to ABI 2

A plugin built before ABI 2 fails at load with "built for an older plugin ABI (version 1), which this klados cannot run, so the plugin is switched off. Rebuild it with the current klados plugin SDK (ABI 2) and reinstall it, ..." and contributes nothing until it is rebuilt. The plugin page lists it as errored with that message, under a notice that it is switched off. Plugins without Wasm (descriptors and UI only) are not affected by the ABI. To migrate:

1. **Enricher**: `sdk.RegisterEnricher(gvr, func(req sdk.EnrichRequest) (any, error))` returns only the plugin's own values (for example `{"taintCount": 2}`), not the modified object. Commands take `func(sdk.CommandRequest)`. Build with `GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared` and point `extensions.enrichers.wasm` at that file.
   An enricher only reads (see "What a plugin may change"); what it wrote before belongs in a command, or, with `permissions.backgroundWrites`, in a lifecycle event or a watch.
2. **Permissions**: every GVR in `extensions.enrichers.gvrs` needs `get` in `permissions.resources`, or the enricher never receives that kind.
3. **Expressions**: every descriptor column, overview field or list column that read a merged field reads it under the plugin's key: `status.readinessSummary` becomes `plugins.nodeAnnotator.readinessSummary` (the key is the plugin name in camelCase).
4. **List columns**: declare `expr` (and `inputs` for anything else the component needs); the component takes `{value, inputs, ref, ctx}` instead of `resource`. Use `needsObject` only if it really needs the whole object.
5. **UI reading enriched objects** (detail tabs, overview fields, `ctx.k8s.list` results): the merged field is gone. Show the value through a list column or overview field expression (`plugins.<key>.<field>`) instead. No object handed to a plugin carries `plugins.<key>` (see "Where the output is visible" under Enrichers), and `KubernetesObject` in `@klados/plugin-sdk` (`sdk/js`) no longer has a `plugins` field: code reading `object.plugins` now gets `unknown` from the index signature.

`examples/plugin-node-annotator` was migrated this way.

Rebuilding and reinstalling the examples from the repository root (Go 1.26 and Node from `mise.toml`; TinyGo is not needed). Archive installs replace `$XDG_DATA_HOME/klados/plugins/<manifest name>` wholesale, keeping its `storage.json`; run them with the app closed. The first install of each asks (a script adds `--allow`):

```bash
mise install
(cd frontend && pnpm install --frozen-lockfile && pnpm build)
mise exec -- go build -tags headless -o bin/klados .
(cd examples/plugin-node-annotator && mise trust && mise run build)
for p in plugin-node-annotator hello-plugin plugin-cert-manager plugin-argocd plugin-flux; do bin/klados plugin pack examples/$p; done
bin/klados plugin install examples/plugin-node-annotator/node-annotator-0.1.0.oci.tar.gz
bin/klados plugin install examples/hello-plugin/hello-plugin-0.2.0.oci.tar.gz
bin/klados plugin install examples/plugin-cert-manager/cert-manager-1.1.0.oci.tar.gz
bin/klados plugin install examples/plugin-argocd/argocd-0.1.0.oci.tar.gz
```

An old copy in a directory not named after its manifest (`plugins/plugin-cert-manager` for `cert-manager`) is replaced where it is; of two copies the second does not load, so remove one.

## Example Plugin

`examples/plugin-node-annotator` is the template for plugin authors: an enricher writing `plugins.nodeAnnotator.{taintCount, readinessSummary}`, a descriptor reading it in a column and an overview field, templates for every slot, among them a page with its sidebar entry, two commands and a button that patches the node, storage and an event handler. `mise run build:go` builds it, `mise run test` builds it and runs its cases in `testdata/` (`uitest`), `cmd`'s `TestExamples` does so for every example in CI, and `internal/plugin`'s `TestExampleNodeAnnotator` loads it through the real loader, registry, runtime and Projector.

---

## Wiring the Realtime Engine

The plugin service owns the plugin side; whoever builds the realtime engine connects it:

```go
enr := pluginSvc.Enrichment()
proj := projection.New(ctx, projection.Options{
    Descriptor: func(gvr string) *resource.Descriptor {
        builtin, _ := descReg.Get(gvr)
        return pluginSvc.MergeDescriptor(gvr, builtin)
    },
    Enrichers: enricherReg,
})
wrapped := enr.WrapProjector(proj)
stores := enr.WrapStores(store.New(ctx, store.Config{Projector: wrapped, ...}))
// Views and Objects get stores and wrapped, never the unwrapped ones;
// object watches focus their object.
objects := enr.WrapObjects(store.NewObjects(stores, wrapped))
pluginSvc.SetRealtime(stores, proj.Invalidate)
rememberConnected(clusterMgr, enr) // ForgetContext, RememberContext
```

`engine.Config` takes the three wrappers (`WrapProjector`, `WrapStores`, `WrapObjects`); `internal/server/realtime.go` passes them and the disconnect hook.
