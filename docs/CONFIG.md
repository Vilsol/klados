# config.json

The settings of klados. The app writes this file, and everything that people change often is on its settings
page or where it is used. Some things can only be set here.

```json
{
  "schemaVersion": 1,
  "theme": "dark",
  "readOnly": true,
  "kubeconfigPaths": ["/home/me/work/kubeconfig.yaml"],
  "savedFilters": {
    "core.v1.pods": [{"name": "failed", "search": "column:status=CrashLoopBackOff"}]
  },
  "clusters": {
    "k3f2a91c04e": {
      "readOnly": false,
      "favoriteNamespaces": ["shop", "monitoring"]
    }
  }
}
```

| System | File |
|---|---|
| Linux | `$XDG_CONFIG_HOME/klados/config.json`, that is `~/.config/klados/config.json` |
| macOS | `~/Library/Application Support/klados/config.json` |
| Windows | `%LOCALAPPDATA%\klados\config.json` |
| The Docker image | `/data/config/klados/config.json` |

**Quit klados before you edit it.** The desktop app and `klados serve` read the file once, when they start, and
write the whole of it with every change of a setting: what you wrote meanwhile is not read, and lost at the next
change. Of several klados that run at once, one writes it, the one that was started first; the others say "Settings not
saved" in their header, follow what it saves, and the next takes over when it ends. The native client only reads it; what
is changed there stays in its own `session-native.json`.

A key that is missing has its default. What klados does with a file that is not as it should be:

| The file | klados |
|---|---|
| is no JSON, or has a value of another type | renames it to `config.json.corrupt-<time>` and starts with the defaults |
| has keys that klados does not know | keeps them |
| is from a newer klados (`schemaVersion`) | uses what it understands and saves nothing, so changes last until you quit |
| is from a klados before context ids | copies it to `config.json.bak` before it writes it for the first time |

## Names in the keys

`<id>` is the id of a context of your kubeconfigs: `k` and ten more characters, or `in-cluster` for the cluster
that klados itself runs in. Two kubeconfigs may both have a context `prod`, so the name alone does not say which.
`knownContexts` in the same file has the id of each context with its file and its name. An entry under a name is
not used: klados puts it aside and lists it with the kubeconfig problems, on the page of the clusters.

`<kind>` is a kind of object as `group.version.resource`, with `core` for the group that has no name:
`core.v1.pods`, `apps.v1.deployments`, `networking.k8s.io.v1.ingresses`.

`[]` is each entry of a list.

## The app

| Key | Type | Default | What it does | In the app |
|---|---|---|---|---|
| `theme` | string | `system` | `system`, `light` or `dark` | Settings, General |
| `fontSize` | number | `16` | Size of the text in pixels | Settings, General |
| `accentColor` | string | none | Colour of what is chosen, such as `#2563eb` | Settings, Appearance |
| `compactRows` | boolean | `false` | Lower rows in the lists | Settings, Appearance |
| `containerStateColors.creating` | string | `#f59e0b` | Colour of a container that is being created | Settings, Appearance |
| `containerStateColors.starting` | string | `#9575cd` | Colour of a container that runs and is not ready | Settings, Appearance |
| `containerStateColors.healthy` | string | `#22c55e` | Colour of a container that is ready | Settings, Appearance |
| `startupBehavior` | string | `last` | `last` connects to the cluster that was on screen when klados ended, `chooser` to none, `specific` to `startupCluster` | Settings, General |
| `startupCluster` | string | none | The `<id>` for `specific` | Settings, General |
| `keybindings` | object | empty | Keys of your own by the id of a command: `{"command-palette": "Control+Shift+p"}` | Settings, Keybindings |
| `terminalWebGL` | boolean | `false` | Shells are drawn by the graphics card (web app) | Settings, General |
| `native.sizes` | object | empty | Sizes of the components of the native client, in pixels, by their ids: `{"button.pad-x": 14}`. An id or a size that it does not know is passed over ([more](NATIVE_SIZES.md)) | Settings, Components (native client) |

## Clusters

| Key | Type | Default | What it does | In the app |
|---|---|---|---|---|
| `kubeconfigPaths` | list | empty | Kubeconfig files besides those of `$KUBECONFIG` or `~/.kube/config` | Clusters, Import Kubeconfig |
| `readOnly` | boolean | `false` | klados refuses to change any cluster, but for those with a setting of their own | The lock in the header |
| `insecureSkipTLSVerify` | boolean | `false` | What it was once, for every cluster. At the next start klados gives it to each cluster that there is then, and takes it out of here | Nowhere |
| `clusters.<id>.readOnly` | boolean | as `readOnly` | The same for this cluster | Settings, Clusters |
| `clusters.<id>.insecureSkipTLSVerify` | boolean | `false` | klados does not check the certificate of this cluster's API server. Whoever is on the way can then read and change everything, your credentials too. If a certificate is refused, the cure is its CA in the kubeconfig (`certificate-authority`). `insecure-skip-tls-verify` in the kubeconfig does the same | Settings, Clusters |
| `clusters.<id>.displayName` | string | none | What klados calls this cluster, instead of the name of its context | Settings, Clusters |
| `clusters.<id>.accentColor` | string | as `accentColor` | The same for this cluster | Settings, Clusters |
| `clusters.<id>.compactRows` | boolean | as `compactRows` | The same for this cluster | Settings, Clusters |
| `clusters.<id>.favoriteNamespaces` | list | empty | Namespaces that the menu of namespaces offers first | Settings, Clusters |
| `clusters.<id>.metrics` | object | none | `{"prometheusUrl": "https://prometheus.example"}`, if klados does not find Prometheus in the cluster | Settings, Clusters |
| `clusters.<id>.columnPrefs` | object | empty | As `columnPrefs`, and before it for the same kind | |
| `clusters.<id>.savedFilters` | object | empty | As `savedFilters`, and beside them | Settings, Filters |
| `clusters.<id>.volumeBrowser` | object | none | As `volumeBrowser`; what is not in here is as there | Settings, Clusters |
| `clusters.<id>.realtime.loading` | object | none | As `realtime.loading`; what is not in here is as there | Settings, Clusters |
| `metrics.<id>.prometheusUrl` | string | none | An older place of `clusters.<id>.metrics`, which wins | |
| `portForwards.<id>[].id` | string | | A name for klados, different for each | |
| `portForwards.<id>[].namespace` | string | | Where the target is | Port Forwards |
| `portForwards.<id>[].resource` | string | | The target as text, for the list | Port Forwards |
| `portForwards.<id>[].targetKind` | string | | `Pod`, `Service`, `Deployment`, … | Port Forwards |
| `portForwards.<id>[].targetName` | string | | Its name | Port Forwards |
| `portForwards.<id>[].targetGVR` | string | none | Its `<kind>` | |
| `portForwards.<id>[].localPort` | number | | The port on this computer, 0 for any | Port Forwards |
| `portForwards.<id>[].address` | string | loopback | The address of this computer to listen on. Any but a loopback one opens the forward to others | Port Forwards |
| `portForwards.<id>[].remotePort` | number | | The port of the target | Port Forwards |
| `portForwards.<id>[].enabled` | boolean | `false` | It runs while the cluster is connected | Port Forwards |

## Lists and memory

| Key | Type | Default | What it does | In the app |
|---|---|---|---|---|
| `columnPrefs.<kind>.columns.<column>.width` | number | of the column | Width in pixels. A column that is not in `columns` is hidden | The list itself; Settings, Columns resets |
| `columnPrefs.<kind>.order` | list | of the kind | The columns from left to right | The list itself |
| `columnPrefs.<kind>.pinned` | list | empty | Columns that stay when the list is scrolled sideways | The list itself |
| `columnPrefs.<kind>.sort.column` | string | none | Sorted by this column | The list itself |
| `columnPrefs.<kind>.sort.direction` | string | | `asc` or `desc` | The list itself |
| `columnPrefs.<kind>.knownColumns` | list | | The columns there were when this was saved, so that a new one appears | |
| `savedFilters.<kind>[].name` | string | | Its name in the menu | The bookmark in a list; Settings, Filters |
| `savedFilters.<kind>[].search` | string | none | A [search](SEARCH.md) | The same |
| `savedFilters.<kind>[].labels` | object | none | Labels with their values | The same |
| `savedFilters.<kind>[].annotations` | object | none | Annotations with their values | The same |
| `kladosColumns` | list | empty | Kinds whose list shows the columns of klados and not those of a plugin | The menu of columns; Settings, Columns |
| `realtime.loading.metadataFirst` | boolean | `false` | Lists load names, labels and ages before the rest of each object, so rows come sooner on large clusters | Settings, General |
| `realtime.loading.fullSweep` | string | `always` | When the rest is loaded: `always` at once, `onDemand` if something needs it, `auto` by the number of objects | Settings, General |
| `realtime.cacheBudgetBytes` | number | `1073741824` | How much memory the lists that klados keeps may take, estimated. Below 0 is without a limit | Nowhere |
| `realtime.graceSeconds` | number | `120` | How long klados keeps a list that nobody looks at. From the next start | Nowhere |
| `realtime.watchList` | boolean | `false` | Lists arrive as a stream (`sendInitialEvents`) and not in pages. From the next start | Nowhere |
| `realtime.userColumns.<kind>[].name` | string | | A column of your own, after the others in the list of the kind: `"core.v1.pods": [{"name": "Team", "expr": "metadata.labels.team"}]`. It is sorted, searched and hidden like any other | Nowhere |
| `realtime.userColumns.<kind>[].expr` | string | | Its value, in CEL: `metadata.name` | Nowhere |
| `realtime.userColumns.<kind>[].id` | string | the name | | Nowhere |
| `realtime.userColumns.<kind>[].renderType` | string | | How it is drawn: `badge` in the colours of a status, `age` for a time; else as text | Nowhere |
| `realtime.userColumns.<kind>[].width` | number | | | Nowhere |
| `realtime.userColumns.<kind>[].align` | string | | | Nowhere |
| `realtime.userColumns.<kind>[].hidden` | boolean | `false` | | Nowhere |
| `realtime.userColumns.<kind>[].sortExpr` | string | none | What it is sorted by, in CEL | Nowhere |
| `realtime.userColumns.<kind>[].inputs` | object | none | More values for its `renderType`, in CEL | Nowhere |

## Volume browser

The pod that klados starts to show the files of a volume claim. All of it is under Settings, General, and for one
cluster under Settings, Clusters.

| Key | Type | Default | What it does |
|---|---|---|---|
| `volumeBrowser.image` | string | `alpine:3.25` | Its image, which needs a shell |
| `volumeBrowser.mountPath` | string | `/mnt/volume` | Where the volume is mounted |
| `volumeBrowser.readOnly` | boolean | `false` | Mounts it read-only |
| `volumeBrowser.promptBeforeSpawn` | boolean | `false` | Asks before the pod is made |
| `volumeBrowser.activeDeadlineSeconds` | number | `3600` | The pod ends by itself after this time |
| `volumeBrowser.orphanCleanupOnStartup` | string | `prompt` | Pods left by an earlier run: `prompt` asks, `auto` deletes them, `ignore` leaves them. Those that another klados may still use are not deleted without asking |
| `volumeBrowser.resources.requests` | object | none | `{"cpu": "10m", "memory": "32Mi"}` |
| `volumeBrowser.resources.limits` | object | none | `{"cpu": "100m", "memory": "128Mi"}` |
| `volumeBrowser.nodeSelector` | object | none | Labels of the nodes that it may run on |
| `volumeBrowser.tolerations` | list | none | As in a pod: `[{"key": "dedicated", "operator": "Exists"}]` |

## Plugins

| Key | Type | Default | What it does | In the app |
|---|---|---|---|---|
| `insecureRegistries` | list | empty | Registries, as `host:port`, that plugins are fetched from without TLS | Plugins, when one is installed |
| `disabledPlugins` | list | empty | Of an older klados. `plugins.json` beside this file has it now, with what you allowed each plugin | |

## What klados keeps for itself

Leave these as they are. They say which context is which, and what became of settings that an older klados kept
under a name ([KUBECONFIG_IDENTITY.md](KUBECONFIG_IDENTITY.md)).

| Key | Type |
|---|---|
| `schemaVersion` | number |
| `knownContexts` | list |
| `heldContextNames` | list |
| `heldContexts` | object |
| `parkedOutcomes` | object |
| `tlsNotice` | object |
| `filterCopiesDropped` | boolean |
| `legacyContexts` | object |

Which clusters are connected, the namespaces chosen and the window are not in this file but in `session.json`
([Files that klados keeps](ARCHITECTURE.md#files-that-klados-keeps)).
