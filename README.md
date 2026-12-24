# Klados

A Kubernetes desktop app. The same UI can be served to a browser with `klados serve`.

[Install it](docs/INSTALL.md) on Linux, macOS or Windows, or [run it for a browser](docs/SERVE.md).

## Features

* Multi-cluster management with automatic or manual kubeconfig definition.
* Supports any GVR and CRD with viewing, editing and management.
* Live log tailing with infinite scrollback on-demand with common log format highlighting.
* An xterm based terminal that can be executed into any container.
* YAML editor with schema validation, diff-viewing and indent guides.
* Window split-out for logs, terminal or editor.
* Smart search based on name, labels, annotations and the values of any column. Search saving.
* Plugin support via OCI for GVR visualization, feature extension, permissions, etc. ([write one](docs/plugin-ui/README.md))
* Prometheus and metrics-server graph visualizations.
* Port-forwarding with resilient auto-reconnection.
* Templated resource creation.
* Command palette with shortcuts.
* Many QoL knick-knacks to ease the tool use.
* Theming for dark and light mode (for all you eye-burners out there).
* Cluster-wide and per-resource event streams.
* Read-only mode for safe browsing
* Bulk operations on listed resources.

All of them, and what is planned, are in [FEATURES.md](FEATURES.md).

## When something goes wrong

The desktop app writes a log, `klados.log`. Settings, General, Log File shows where it is and opens its folder:

| | |
|---|---|
| Linux | `$XDG_STATE_HOME/klados/`, which is `~/.local/state/klados/` unless you changed it |
| macOS | `~/Library/Application Support/klados/` |
| Windows | `%LOCALAPPDATA%\klados\` |

It has what klados did and what failed. Why it crashed is in there once klados was started again, and until then, with nothing left out, in `klados.crash.log` beside it. `klados.old.log` beside it is what came before; together they stay under about 10 MB. A second klados that runs at the same time writes `klados-2.log`, and the native client `klados-native.log`. For more detail start klados from a terminal with `KLADOS_LOG_LEVEL=debug`. `klados serve` writes no file: its log is on stderr.

Attach `klados.log` when you report a problem, and read it first. klados leaves out credentials and the values of Secrets, but the log names your clusters and their addresses, namespaces, objects and files, and it has whatever your plugins log.

## Documents

| | |
|---|---|
| [docs/INSTALL.md](docs/INSTALL.md) | Installing, the first start, updating, removing, building |
| [docs/SERVE.md](docs/SERVE.md) | `klados serve` in a browser, behind a proxy, in Docker and Kubernetes: read it before others reach it |
| [docs/SEARCH.md](docs/SEARCH.md) | Searching a list |
| [docs/CONFIG.md](docs/CONFIG.md) | Every key of `config.json` |
| [docs/COMMAND_LINE.md](docs/COMMAND_LINE.md) | Commands, flags and environment variables |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | How klados is built, where it keeps what |
| [docs/plugin-ui](docs/plugin-ui/README.md) | Writing a plugin: guide and reference |
| [docs/PLUGIN_ARCHITECTURE.md](docs/PLUGIN_ARCHITECTURE.md), [docs/PLUGIN_UI.md](docs/PLUGIN_UI.md) | Plugins: manifest, permissions, packages, Wasm; templates |
| [docs/REALTIME_REDESIGN.md](docs/REALTIME_REDESIGN.md) | The list engine |
| [docs/KUBECONFIG_IDENTITY.md](docs/KUBECONFIG_IDENTITY.md) | Which context is which, and where its settings go |
| [docs/NATIVE_PARITY.md](docs/NATIVE_PARITY.md) | The native client (preview): what it has and what it lacks |
| [docs/port-forwarding.md](docs/port-forwarding.md), [docs/saved-filters.md](docs/saved-filters.md), [docs/BUILTIN_PANELS.md](docs/BUILTIN_PANELS.md) | Single parts |
| [CLAUDE.md](CLAUDE.md) | Building, testing and conventions |
| [docs/RELEASING.md](docs/RELEASING.md) | Making a release |

The other files in `docs/`, `spikes/` and `docs/superpowers/` are plans and records of decisions, true for their date.
