# Commands, flags and environment variables

    KLADOS_LOG_LEVEL=debug klados

starts the desktop app and prints what it does. `klados <command> --help` says the same as this page about a
command.

| Command | |
|---|---|
| `klados` | The desktop app |
| `klados serve` | The same app for a browser: [SERVE.md](SERVE.md) |
| `klados plugin …` | Installs plugins, and helps to write them |
| `klados-native` | The native client, a preview with a binary of its own: [NATIVE_PARITY.md](NATIVE_PARITY.md) |

A server build (`-tags headless`, the Docker image) has no desktop app.

## Every command

| Flag | |
|---|---|
| `--fake-cluster` | Shows a cluster that klados makes up, such as `pods=1000,churn=10`, and no other. Settings and state go to a temporary folder, so this is a safe way to look around. `objects=<file or folder>` adds the objects there, of any kind, to look at a plugin with. `klados serve --help` has all of it |
| `--fake-cluster-state` | Keeps them in this folder instead. `klados plugin install` with it installs for that klados, and not for yours |

## klados serve

| Flag | Default | |
|---|---|---|
| `--addr` | `127.0.0.1:8080` | Where it listens. klados has no login: read [SERVE.md](SERVE.md) before you open it to others |
| `--allowed-origin` | none | An address that browsers open klados at, if it is not that of `--addr`: `https://klados.example.com`. Several with commas |
| `--allowed-host` | none | A host name that klados answers to: `klados.example.com`, or `localhost` for that one alone. Several with commas. With it any other name is refused, except those of `--allowed-origin`, `localhost` and IP addresses. With `--addr` on this computer alone it is so without the flag, too |
| `--tls-cert`, `--tls-key` | none | Files with a certificate and its key, for HTTPS. Both or none |
| `--no-assets` | `false` | The API without the web page |

## klados plugin

| Command | | Flags |
|---|---|---|
| `install` | Installs a plugin from a file, a folder or a registry (`oci://…`), after it asked what the plugin may do | `--allow`, `--username`, `--password`, `--token`, `--insecure` |
| `init` | Writes a new plugin | `--name`, `--display-name`, `--ui`, `--wasm`, `--sdk` |
| `check` | Says what is wrong with a plugin | `--watch`, `--strict`, `--json` |
| `preview` | Shows its templates without a cluster | `--serve`, `--template`, `--for`, `--tab`, `--dialog`, `--object`, `--data`, `--settings`, `--read-only`, `--state`, `--no-wasm`, `--logs`, `--json` |
| `test` | Runs its test cases | `--run`, `--update`, `--logs`, `--json` |
| `pack` | Packs a folder into a file | `--no-compress` |
| `push` | Puts that file into a registry | `--username`, `--password`, `--token`, `--insecure` |

The guide for writing one is [plugin-ui](plugin-ui/README.md).

## klados-native

| Flag | |
|---|---|
| `--allow-writes` | Lets you change clusters that are not read-only in the settings. Without it the client changes nothing |
| `--plugins` | Loads the installed plugins |
| `--fake-cluster`, `--fake-cluster-state` | As above |

## Environment variables

| Variable | |
|---|---|
| `KUBECONFIG` | Your kubeconfig files, with a `:` between them, on Windows a `;`. Without it `~/.kube/config` |
| `KLADOS_LOG_LEVEL` | `debug`, `info` (the default), `warn` or `error`: what is written to standard error, and by the desktop app and the native client to their log file, too |
| `KLADOS_WEBKIT_RENDERER` | Linux, desktop app: how the window is drawn, if it stays empty, flickers or closes. `cpu` is the slowest and the safest. The others are in [ARCHITECTURE.md](ARCHITECTURE.md#linux-webview-renderer) |
| `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_DATA_HOME`, `XDG_CACHE_HOME` | Where klados keeps [its files](INSTALL.md#what-klados-writes), on every system |
| `HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY` | The way to your clusters, as for kubectl. A `proxy-url` in the kubeconfig comes first |
| `DOCKER_CONFIG` | The folder whose `config.json` has the logins for the registries of plugins. Without it `~/.docker` |
| `LC_ALL`, `LC_MESSAGES`, `LANG` | Native client: the language of numbers and of the texts of plugins. klados itself is in English |

klados looks at these, too, which the system sets: `WAYLAND_DISPLAY` and `GDK_BACKEND`, to choose the renderer;
`KUBERNETES_SERVICE_HOST`, to know that it runs in a pod; `USER`, for the label of the pods of the volume browser.

## For work on klados

| Variable | |
|---|---|
| `KLADOS_DISABLE_AUTH_TOKEN` | `1` lets every program on the computer use the API of the desktop app. Only for tests |
| `KLADOS_DEADLOCK_DETECT` | `1` reports locks that wait for each other, and makes klados slower |
| `KLADOS_FRAME_METER` | `1` shows frame times over the desktop window |
| `KLADOS_START_URL` | The desktop window opens this and not klados: `webkit://gpu` says how WebKit draws |
| `KLADOS_WEBVIEW_GPU_POLICY` | `always`, `ondemand` or `never`: the setting of WebKit of that name |
| `WEBKIT_DISABLE_DMABUF_RENDERER`, `WEBKIT_DMABUF_RENDERER_FORCE_SHM`, `__NV_DISABLE_EXPLICIT_SYNC` | klados sets these by `KLADOS_WEBKIT_RENDERER`; `inherit` there keeps yours |
| `WEBKIT_DISABLE_COMPOSITING_MODE`, `WEBKIT_SKIA_ENABLE_CPU_RENDERING` | Of WebKit. klados writes them into its log |
| `FRONTEND_DEVSERVER_URL` | `task dev` sets it: the page comes from there |
| `VITE_KLADOS_SERVER` | When the web page is built: the address of its server, if that is another one |
| `KLADOS`, `KLADOS_UPDATE` | Tests of plugins with the Go SDK: the klados to use, and whether to write what is expected |
