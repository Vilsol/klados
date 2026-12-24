# The app shell on go-gui

> **A spike of December 2026, kept as a record**; `mise run spike:check` still builds it. The shell of the product is `internal/ui/shell` and `internal/native/app`.

The ordinary application around the four hard widgets: header, sidebar,
tabs, routed pages, bottom panel, status bar, command palette, toasts,
dialogs, settings, shortcuts, themes, pop-out windows and file dialogs,
over klados in process, with the list, the YAML editor, the terminal, the
log view and a plugin template tab composed inside it. The write-up, the
feature table against today's app and the verdict are in
`docs/NATIVE_UI_SPIKE.md`, section "The app shell on go-gui".

## Layout

| Module | What | Depends on |
|---|---|---|
| `shell` | The client core, no toolkit and no klados: route parsing and history, contexts by id with connection state, per-context namespace selection, tabs persisted to session.json, bottom panel, sidebar tree from descriptors and discovery, toasts, confirmations, settings fields bound to config.json, theme tokens, the command registry (chords, overrides, conflicts, fuzzy palette). `Backend` is all it knows of klados; `Post` and `Changed` are all it knows of a toolkit | testza (tests) |
| `shell/gogui` | The shell drawn with go-gui: `Shell`, `Pages` (the application's pages, one instance per tab, kept while the tab lives), the key bridge, overlays, the settings page | `shell`, go-gui |
| `shell/demo` | `kbackend` (the Backend over klados' services through `spikes/nativeui/core`), `portal` (the XDG desktop portal client, copied from what is `internal/desktop/portal/portal_linux.go` now), the pages hosting the other spikes' widgets, pop-outs, `SHELLTEST`, `cmd/a11yprobe` | klados, core, editor, terminal, pluginui, go-gui |
| `shell/patches` | go-gui patches the shell adds to the list spike's two (`../gogui/patches`); `demo/build.sh` applies both sets | |

## Run

From the repository root:

```sh
mise run spike:shell              # the demo against the fake cluster (100,000 pods)
SHELLTEST=1 mise run spike:shell  # the scripted measurements, then exit
mise run spike:shell:test         # core, go-gui test window, klados backend, portal
mise run spike:shell:verify       # the Xvfb walk-through, screenshots/shell-*.png
SHELLTEST=1 mise run spike:shell:verify   # the measurements under Xvfb
mise run spike:shell:a11y         # what a screen reader sees (stand-in registry)
REGISTRYD=1 mise run spike:shell:a11y     # ... with the real at-spi2-registryd
```

Demo flags (`SPIKE_SHELL_ARGS`): `--open /c/@/core.v1.pods` opens a route
(`@` is the fake context's id), `--state-dir DIR` keeps config.json and
session.json across runs (otherwise every run starts from an empty
temporary tree), `--shell zsh`, `--baseline` (no window: the engine and
the 100k View alone, for the memory baseline), `--screenshot F`.

The fake cluster's kubeconfigs are three files: the fake context, a second
file defining the same context name again plus a twin (so two contexts
show as `name · file`), and `offline-cluster`, whose server refuses
connections. Nothing reads your kubeconfigs or `~/.config/klados`.

## Keys

Ctrl+K palette (from anywhere, also inside the editor and the terminal),
`?` help, `/` or Ctrl+F the list filter, Ctrl+B sidebar, Ctrl+J bottom
panel, Ctrl+T new tab, Ctrl+W close tab, Ctrl+PageDown / Ctrl+PageUp next /
previous tab, Alt+Left / Alt+Right back / forward, Ctrl+, settings,
Ctrl+Shift+T theme (system, light, dark), Ctrl+O open a manifest, Ctrl+Shift+S
save the shown YAML, Ctrl+Q quit, Escape closes the palette or help, or
goes from a detail page back to its list. Tab and Shift+Tab move focus;
inside a dialog they stay in it. In the palette, Up/Down or Tab move,
Enter runs. Lists: arrows, Enter opens, a second click opens, right click
for the row menu (Open, Open in New Tab, Logs, Shell, Copy Name, Delete…).
Palette entries `Demo: …` open the typed confirmation, a modal form, the
text samples and an error toast. Overrides from config.json's
`keybindings` apply (`Control+Shift+B`).

## What it shows

- Header: cluster switcher (go-gui `Select`), connection dot, namespace
  multi-select ("All Namespaces" when none), read-only badge, palette,
  theme and settings buttons with tooltips.
- Sidebar: Sidebar.svelte's groups with descriptor and discovery data
  (entries the cluster does not serve are disabled), the descriptors'
  synthetic groups (Helm), Custom Resources by API group, collapsible
  groups, a context menu per entry; resizable (180–480 px) on go-gui's
  `Splitter`, collapsible.
- Tabs: one page instance per tab (a list keeps its scroll and View, the
  editor its text and cursor, the plugin tab its sub-tab), back and
  forward per tab, context menu, middle click closes, tooltips with the
  route.
- Bottom panel on a vertical `Splitter`: the terminal and the log view
  as panel tabs, pop-out into a second OS window (`gui.App.OpenWindow`)
  and back.
- Palette: fuzzy match with highlighted runes, categories, keyboard only,
  over a dimming scrim.
- Dialogs: go-gui's `Dialog` (it traps focus and routes keys to itself)
  under the shell's scrim (go-gui draws no backdrop); typed confirmation
  disables the action until the name is typed.
- Settings: segmented control, slider, select, switch, radio group, text
  input, numeric input, each bound to config.json, invalid values shown
  inline.
- Themes: the app's tokens (packages/ui theme.css) made into a go-gui
  theme, switched live.
- Files: Ctrl+O and Ctrl+Shift+S through the XDG portal on a goroutine,
  go-gui's own dialog (zenity, kdialog, its in-window browser) as the
  fallback.
- Window size and, on X11, position restored from session.json.

## Measurements

`SHELLTEST=1` prints, after the start figures, one line per scenario,
each changing the shell on every presented frame: `idle-redraw`, `tabs`
(four tabs: the 100k list, a pod's YAML, a Deployment's plugin tab,
settings), `routes`, `palette` (open and close with a query), `dialog`
(open and close the typed confirmation), `splitters`, `resize`
(`SetWindowSize`, which a tiling compositor may ignore), `heavy` (the list
drawn and scrolling, the shell below it flooded by a loop of `echo`, the
logs popped out into a second window and following, the editor and the
plugin tab alive in other tabs). Frames are counted where go-gui presents
the main window (`gogui/patches/0002`); `SHELLTEST_FRAMES=2` doubles the
counts; `SPIKE_REFRESH_HZ` sets the refresh rate for dropped frames.

## go-gui patches

- `../gogui/patches/0001`, `0002`: the list spike's (Wayland initial
  configure size; the present hook the meters use).
- `patches/0001-atspi-embed-signature.patch`: go-gui's AT-SPI bridge sends
  `Socket.Embed` its plug as `av`; at-spi2-registryd answers "Invalid
  arguments" and the bridge closes, so on Linux no screen reader sees a
  go-gui window at all. Sent as the `(so)` struct the spec says, the
  window is embedded (`screenshots/shell-a11y-registryd*.txt`).

## Known limits

- The detail page's YAML is read-only (the editor spike already does
  edit, save and conflicts); there is no events or port-forward page.
- go-gui's context menu wraps each row (a `ContextMenu` per visible row)
  and cannot be opened from code, so there is no menu key.
- The terminal and the editor keep the dark palette in the light theme
  except the detail page's editor; the terminal spike's colours are fixed.
- Window position is not restored on Wayland (no protocol for it) and the
  window opens at the saved size, which a tiling compositor overrides.
