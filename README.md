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
