# Native UI spikes

> **A spike of December 2026, kept as a record**; `mise run spike:check` still builds all of it but Gio and Qt. The native client is in `internal/native` and `internal/ui` ([CLAUDE.md](../../CLAUDE.md), "Native client"), and work goes on there.

Two small native Go UIs over klados' own realtime engine, used **in
process** (no HTTP, no WebSocket, no JSON). Each window shows the pod list of
the built-in fake cluster (100,000 pods, 1,000 changes a second by default).
The research behind the choice of toolkits is in `docs/NATIVE_UI_SPIKE.md`.

| Directory | Toolkit | Kind | cgo |
|---|---|---|---|
| `gio/` | [Gio](https://gioui.org) v0.10.3 | Immediate mode, low level: the table is ours, drawn with Gio's GPU path renderer (text too) | yes |
| `gogui/` | [go-gui](https://github.com/go-gui-org/go-gui) v0.101.0 | A view function rebuilt every frame over a widget library (`VirtualList`, `Input`) | no (purego) |
| `qt/` | Qt 6.10 Widgets through [miqt](https://github.com/mappu/miqt) v0.15.0 | A mature retained toolkit: `QTableView` over a `QAbstractTableModel` that asks the View for rows while it paints, a read-only `QPlainTextEdit` with a 40-line YAML `QSyntaxHighlighter` for the object pane. Not drawn by Go: Qt paints with its raster engine (glyph cache, damage regions) and presents through `wl_shm` | yes (C++) |
| `wailsgpu/` | FluidUI, the GPU toolkit in [Wails](https://github.com/wailsapp/wails) v3.2.0 | A retained tree whose values are bound; the list is its `VirtualList` with a painter of ours. In a GTK 4 window on Linux. Compared with go-gui in `docs/NATIVE_UI_WAILS_GPU.md` (24 December 2026); no YAML pane | no (purego) |
| `core/` | none | What both share: boots klados (`server.Bootstrap`) against the synthetic cluster, wraps a `realtime.View` as a table model, an object pane over `realtime.Objects`, keyboard selection, a frame meter | no |

Each directory is a nested Go module (`github.com/Vilsol/klados/spikes/nativeui/<name>`,
`replace github.com/Vilsol/klados => ../../..`). Go's `internal` rule is by
import path, so they import `internal/realtime`, `internal/server` and the
rest directly. The main `go.mod`, the gate (`mise run ci`) and the shipped
binary do not see them.

The YAML editor on go-gui is `editor/`: a core module with no toolkit
dependency, a go-gui widget module, and a demo wired to klados in process
(`mise run spike:editor`). It has its own README (`editor/README.md`) with
run commands, the scripted test, measured numbers, the go-gui surface and
the known limits.

The terminal and log view on go-gui are `terminal/`: a core module (VT
emulator, scrollback with reflow, selection, search, damage; the
million-line log view), a go-gui widget module, a comparison module that
runs the conformance corpus against charm.land/cvt and go-term, and a demo
wired to klados' exec and log paths in process (`mise run spike:terminal`).
`core/podstreams` adds pod exec and logs to the fake cluster for it. Its
README (`terminal/README.md`) has the run commands, the `TERMTEST` lines,
the numbers and the limits.

The app shell on go-gui is `shell/`: a client core module with no toolkit
(state, router, commands; the Go side of the Svelte stores), the go-gui
shell module, and a demo that hosts the list, the YAML editor, the
terminal, the log view and a plugin template tab inside one window over
klados in process (`mise run spike:shell`). Its README
(`shell/README.md`) has the run commands, the keys, the `SHELLTEST`
scenarios and the go-gui patch it adds.

## Run on NixOS

From the repository root, after `buf generate` (the tasks run it):

```sh
mise run spike:gio      # Gio; builds bin/klados-spike-gio
mise run spike:gogui    # go-gui; builds bin/klados-spike-gogui
mise run spike:qt       # Qt 6; builds bin/klados-spike-qt (first build: minutes)
mise run spike:wailsgpu # FluidUI; builds bin/klados-spike-wailsgpu
```

Both open one window from your session (Wayland when `WAYLAND_DISPLAY` is
set). A different cluster size:

```sh
SPIKE_FAKE_CLUSTER=pods=1000000,churn=5000 mise run spike:gio
```

The tasks wrap the binaries in a shell of `spikes/nativeui/flake.nix`
(nixpkgs pinned to the revision the root `flake.lock` uses). By hand:

```sh
# Gio: cgo; the shell provides the headers and pkg-config files, and
# LD_LIBRARY_PATH for what Gio dlopens (libGLESv2 from libglvnd, libvulkan).
cd spikes/nativeui/gio
nix develop "path:$PWD/..#gio" -c go build -o ../../../bin/klados-spike-gio .
nix develop "path:$PWD/..#gio" -c ../../../bin/klados-spike-gio

# go-gui: no cgo. build.sh copies the pinned go-gui module to bin/gogui-src,
# applies patches/ (one fix, see below) and builds against the copy. At run
# time it dlopens libwayland-client, libwayland-egl, libEGL (glvnd),
# libxkbcommon, libdecor and libgbm by soname, which a plain binary on NixOS
# does not find.
cd spikes/nativeui/gogui
./build.sh
nix develop "path:$PWD/..#gogui" -c ../../../bin/klados-spike-gogui
```

Without the flake, the go-gui binary needs at least:

```sh
LD_LIBRARY_PATH=$(nix build --no-link --print-out-paths nixpkgs#wayland nixpkgs#libxkbcommon \
  nixpkgs#libglvnd nixpkgs#libdecor nixpkgs#libgbm | sed 's|$|/lib|' | paste -sd:):/run/opengl-driver/lib \
  XDG_DATA_DIRS=$(nix build --no-link --print-out-paths nixpkgs#dejavu_fonts)/share:$XDG_DATA_DIRS \
  bin/klados-spike-gogui
```

The driver libraries (libEGL_nvidia, libnvidia-egl-wayland, the Vulkan ICD)
come from `/run/opengl-driver`, which glvnd and the Vulkan loader search on
NixOS. go-gui finds fonts by scanning `$XDG_DATA_DIRS/*/fonts`,
`~/.local/share/fonts` and `/usr/share/fonts` (no fontconfig); the shell adds
DejaVu so it always has some. Without any it draws no text at all.

Config, state and the kubeconfig go to a fresh temporary directory, as with
`klados --fake-cluster`; your kubeconfigs and `~/.config/klados` are never
read.

## What to look at

- **Readout, top right**, three lines, the same in every spike. Every
  figure is per **presented** frame, counted where the toolkit presents:
  Gio when `FrameEvent.Frame` returns, go-gui when its backend has drawn
  and swapped (`gogui/patches/0002`), Qt when it has painted and flushed a
  window for an `UpdateRequest`.
  1. `build`: CPU time of the frame's own code (Gio: the spike's layout;
     go-gui: view, layout and render-list build; Qt: the table's paint),
     average, 95th percentile and worst over the last second; `submit`: the
     rest of the frame until it is presented (Gio: `FrameEvent.Frame`;
     go-gui: GL draw and buffer swap; Qt: other widgets and the flush), which
     includes any wait for the display; heap allocated per frame.
  2. `frame interval`: time between successive presented frames, average,
     95th percentile, worst; frames in the last second; dropped frames
     (intervals longer than one refresh, at `SPIKE_REFRESH_HZ`, default 60).
     This is presentation pacing only while frames are drawn back to back:
     in stress mode, during the scroll test, or while scrolling. When idle,
     the toolkits draw only on change and the interval is the gap between
     changes.
  3. Window size in pixels (Gio) or logical pixels (go-gui), scale (Gio),
     Wayland or X11, the GPU API and driver the process actually loaded
     (from `/proc/self/maps`: `EGL/GL`, `Vulkan`, `CPU`; `nvidia` or
     `mesa`), what the Gio binary was built for, `View.Window` calls per
     second, and the redraw mode.
- **Stress mode**, `SPIKE_STRESS=1`: redraw every frame whatever changed, to
  read pacing while idle and while scrolling.
- **Scroll test**, `SPIKE_SCROLLTEST=40` (rows per frame): once the list is
  live, scroll from the top to the end and back, one step per frame, then
  print one `SCROLLTEST …` line to the terminal with build, submit,
  interval (average, p95, worst), dropped frames, allocations per frame and
  View.Window calls per second. Both spikes run the same test.
- **Profiles**: `SPIKE_CPUPROFILE=cpu.out SPIKE_MEMPROFILE=mem.out
  SPIKE_PROFILE_SECONDS=30` write pprof profiles of the first 30 seconds.
- **Scroll through all 100k rows**: wheel, scrollbar drag, PageUp/PageDown,
  Home/End.
- **Live updates**: Restarts, Status and Ready change in place as the fake
  cluster churns.
- **Sort**: click a column header (ascending, descending, back to default).
  The View sorts on the engine side, as the real list does.
- **Filter**: Ctrl+F, type; the View's name filter (case-insensitive
  substring). Enter returns to the table.
- **YAML**: click a row or move with the arrows; the pane follows the object
  live through `realtime.Objects`. Escape closes it.
- **Status bar**: the View's state (`syncing` with progress, then `live`),
  row count, sort, selection.

## Qt

`mise run spike:qt` builds inside the `qt` shell of the spikes flake: Qt
6.10 (`qt6.qtbase`, `qt6.qtwayland`). miqt is cgo over C++: the first
build compiles the bindings for QtCore, QtGui and QtWidgets (about four
minutes on six cores, then cached by
Go's build cache), every build needs a C++ compiler and the Qt
development files, and cross-compiling needs a Qt for the target (miqt
documents MSYS2 and Docker setups for Windows, Homebrew for macOS). Qt is
LGPL: link it dynamically, as here, or meet its relinking terms. At run
time the binary finds Qt's libraries through its RUNPATH but its platform
plugins only through `QT_PLUGIN_PATH`, which the shell sets.

What differs from the other two: the table is Qt's own widget (no table
code in the spike beyond the model's `data()`), the YAML pane is a real
Qt text widget (selection, copy, keyboard navigation, Qt's own
context menu) with a small highlighter. QScintilla was the plan: miqt
v0.15.0 has bindings for it, but they were generated against QScintilla
2.13 and fail to compile against the 2.14.1 in nixpkgs (`bytesAsText`
changed its signature), and QScintilla for Qt 6 ships no pkg-config file
either; a real editor would mean pinning 2.13 or patching the binding, focus and keyboard follow Qt (Tab moves between the filter and
the table), the window size is Qt's business (it follows every configure,
the first one included), and the readout's third line says `widgets:
raster`: Qt Widgets paint on the CPU with a glyph cache and repaint only
damaged regions, presenting through `wl_shm` on Wayland unless
`QT_WIDGETS_RHI=1` asks for GPU composition. PageUp and PageDown move by a
screenful, as in Gio. Frames are counted per `UpdateRequest`, the event
in which Qt paints and flushes a window once per frame callback; build is
the table's paint, submit the rest of that event (other widgets, the
flush). The readout updates twice a second (a label changed every frame
would itself request the next frame).

If the window dies on start or on the first frame, look for a Wayland
protocol error in the terminal (`Error 71`, `wp_linux_drm_syncobj`) and
run it again with `__NV_DISABLE_EXPLICIT_SYNC=1`; the task prints this hint
when the spike exits with an error. Default Qt Widgets do not present
through EGL, so this is unlikely unless `QT_WIDGETS_RHI=1` is set.
`QT_QPA_PLATFORM=xcb` runs it through XWayland.

## Environment variables

| Variable | Toolkit | Effect |
|---|---|---|
| `GOGUI_WAYLAND=0` / `SPIKE_GIO_TAGS=nowayland` (build) | go-gui / Gio | X11 (XWayland) instead of Wayland. Gio has no runtime switch, and libwayland tries `wayland-0` even with `WAYLAND_DISPLAY` unset |
| `SPIKE_GIO_TAGS=noopengl` (build) | Gio | Gio has no runtime switch; on Wayland it tries EGL/GLES first and Vulkan second. Building with `noopengl` leaves Vulkan only (`nowayland`, `nox11`, `novulkan` exist too). On X11 Gio never uses Vulkan |
| `GOGUI_WAYLAND=0` / `1` | go-gui | Force X11 / force Wayland |
| `GOGUI_RENDERER=gl` / `soft` | go-gui | Force OpenGL / the CPU renderer. Unset, go-gui probes and picks the CPU renderer when EGL reports llvmpipe |
| `__NV_DISABLE_EXPLICIT_SYNC=1` | both | NVIDIA: turn explicit sync off for this process, if a Wayland protocol error 71 appears (see `docs/audit/ui-perf-investigation.md`) |
| `SPIKE_STRESS=1` | all | Redraw every frame |
| `SPIKE_SCROLLTEST=40` | all | Scripted scroll test, summary on stderr |
| `SPIKE_REFRESH_HZ=60` | all | Refresh rate for counting dropped frames |
| `SPIKE_CPUPROFILE`, `SPIKE_MEMPROFILE`, `SPIKE_PROFILE_SECONDS` | both | pprof profiles |
| `QT_QPA_PLATFORM=wayland` / `xcb` | Qt | Force Wayland / X11 (XWayland) |
| `QT_WIDGETS_RHI=1`, `QT_WIDGETS_RHI_BACKEND=opengl` / `vulkan` | Qt | Composite the widgets on the GPU instead of presenting the raster backing store through `wl_shm` (painting stays CPU) |
| `KLADOS_LOG_LEVEL=warn` | all | Quieter engine logs |

## go-gui patch

`gogui/patches/0001-wayland-initial-configure-size.patch` fixes a go-gui
v0.101.0 bug (also on its main branch, 0cb3312, 14 Dec 2026): when the
compositor configures the window at another size than requested before the
window is ready, as a tiling compositor always does, go-gui sizes its EGL
surface from the configure but never tells its layout, and later configures
of the same size return early; the UI stays at `WindowCfg` size in a corner
of a larger, grey surface. The patch emits the resize once the window is
ready. `verify/weston.sh` with `WESTON_W=2400 WESTON_H=1400` shows it
(`screenshots/gogui-before-2400-wayland.png`, `gogui-after-2400-wayland.png`).

`gogui/patches/0002-present-hook.patch` adds `gui.OnPresented`, which
go-gui's Wayland and X11 loops call after drawing and presenting a frame.
The spike counts frames there: go-gui runs the view function twice for some
presented frames, so counting view calls (as the first version did) showed
120 "frames" a second at 60 Hz, a `submit` of 0, and a scroll test that
moved twice as far per frame as the other spikes.

## Known rough edges

- **No anchoring.** The window is fetched by offset, not anchored on a row
  as the real list does, so rows shift by one when the churn inserts above
  them, and the selected row can drift off screen after End.
- **Gio's PageUp/PageDown** move by a screenful; **go-gui's** by 10 rows (its
  `VirtualList` has a fixed page) because the spike lets the list's own
  keyboard handling drive the selection.
- **YAML pane** replaces its text when the object changes, which resets
  the selection and scroll in it (Gio's editor; go-gui's read-only input).
- **go-gui on Wayland** loads libdecor for window decorations; with its GTK
  plugin that pulls GTK 3 into the process for the title bar (cairo, not GL).
  Under Weston this logged a harmless `Gdk-CRITICAL`.
- **Gio's text** is Go fonts only (embedded `gofont`); no system fonts or
  fallback.
- **Containers** is drawn as one square per container, without state colors.
- Columns have the descriptor's fixed widths; no resize, reorder or pinning.

## Verification without a display

`verify/` holds the scripts used to check the spikes without touching a
real display, compositor or session bus. Run them inside
`nix develop "path:$PWD#verify"` from this directory; each starts its own
server, runs the spike under `env -i` with a throwaway HOME/XDG tree and
Mesa's llvmpipe/lavapipe forced, and kills what it started.

- `verify/xvfb.sh <binary> <name> <libpath> <header-y> <row-y>`: Xvfb plus
  xdotool: wheel scroll, click, arrows, End, Home, header sort, Ctrl+F filter,
  Escape; screenshots `<name>-1-…png` to `<name>-8-…png`.
- `verify/weston.sh <binary> <name> <libpath>`: headless Weston (pixman,
  kiosk shell, so the window is configured to the output size before its
  first frame, as a tiling compositor does), the spike as a native Wayland
  client, one screenshot `<name>-wayland.png`. `WESTON_W`, `WESTON_H` and
  `WESTON_SCALE` set the output.
- `verify/scrolltest.sh <binary> <name> <libpath> [rows-per-frame]`: the
  scroll test under Xvfb with CPU and allocation profiles into
  `bin/profiles/`; prints the `SCROLLTEST` line.
- `verify/wasmsize.sh`: builds `gio/wasmsize` and `gogui/wasmsize` (the
  spikes' widgets over synthetic rows, with klados' realtime types and
  protobuf messages) for `GOOS=js GOARCH=wasm` and prints raw, gzip and
  brotli sizes (`nix shell nixpkgs#brotli` for the last).
- `verify/editor-xvfb.sh <editor-demo-binary> <name>`: the editor demo under
  Xvfb with xdotool: open a Deployment, edit (typing, auto-indent, undo,
  selection), search, save, a conflict provoked at the source, Refresh into
  the diff, Apply, then schema completion, diagnostics and hover on a Pod;
  screenshots `editor-1-…png` to `editor-14-…png`.
- `verify/editor-bigfile.sh <editor-demo-binary> [MB]`: the editor's scripted
  scroll and typing test on a generated 20 MB file under Xvfb, with profiles;
  prints the `EDITOR` and `EDITORTEST` lines and saves `editor-big-20mb.png`.
- `verify/terminal-xvfb.sh <terminal-demo-binary> <name>`: the terminal demo
  under Xvfb with xdotool (`mise run spike:terminal:verify`): colours and
  Unicode, vim, htop, less, scrollback, selection and paste, search,
  resize, then the logs tab (follow, filter, search, wrap); screenshots
  `terminal-1-…png` to `terminal-14-…png`.
- `verify/terminal-termtest.sh <terminal-demo-binary> [WxH]`: the terminal's
  scripted `TERMTEST` measurements under Xvfb; prints the `TERMTEST` lines.
- `verify/shell-xvfb.sh <shell-demo-binary> <name> [steps] [demo args]`:
  the shell demo under Xvfb with xdotool; the default steps
  (`verify/shell-steps.sh`, `mise run spike:shell:verify`) walk through
  palette, list, detail with the editor and the plugin tab, terminal and
  logs in the panel, tab switching, splitters, settings, themes, help,
  dialogs, namespaces, tooltip, toast, focus, pop-out, resize; screenshots
  `shell-01-…png` to `shell-28-…png`. With `SPIKE_ENV=SHELLTEST=1` and
  `verify/shell-test-steps.sh` it prints the `SHELLTEST` lines.
- `verify/shell-a11y.sh <a11yprobe> <shell-demo-binary>`: the shell under
  Xvfb against a private D-Bus with a stand-in AT-SPI registry, or the real
  at-spi2-registryd (`REGISTRYD=`); reports in `screenshots/shell-a11y-*.txt`.
- `verify/offscreen.sh <gio-binary> <gogui-binary>`: each spike's
  `--screenshot` mode with no display at all (Gio's `gpu/headless` on
  llvmpipe, go-gui's CPU renderer).

The screenshots in `screenshots/` prove the drawing and the behaviour, not
performance: every frame there was rasterized on the CPU, so the frame times
they show mean nothing for a GPU. `gio-churn-*` shows two frames two seconds
apart over a small, fast-churning cluster (`pods=400,churn=400`).
