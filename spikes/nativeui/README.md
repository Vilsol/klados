# Native UI spikes

Two small native Go UIs over klados' own realtime engine, used **in
process** (no HTTP, no WebSocket, no JSON). Each window shows the pod list of
the built-in fake cluster (100,000 pods, 1,000 changes a second by default).
The research behind the choice of toolkits is in `docs/NATIVE_UI_SPIKE.md`.

| Directory | Toolkit | Kind | cgo |
|---|---|---|---|
| `gio/` | [Gio](https://gioui.org) v0.10.3 | Immediate mode, low level: the table is ours, drawn with Gio's GPU path renderer (text too) | yes |
| `gogui/` | [go-gui](https://github.com/go-gui-org/go-gui) v0.101.0 | A view function rebuilt every frame over a widget library (`VirtualList`, `Input`) | no (purego) |
| `core/` | none | What both share: boots klados (`server.Bootstrap`) against the synthetic cluster, wraps a `realtime.View` as a table model, an object pane over `realtime.Objects`, keyboard selection, a frame meter | no |

Each directory is a nested Go module (`github.com/Vilsol/klados/spikes/nativeui/<name>`,
`replace github.com/Vilsol/klados => ../../..`). Go's `internal` rule is by
import path, so they import `internal/realtime`, `internal/server` and the
rest directly. The main `go.mod`, the gate (`mise run ci`) and the shipped
binary do not see them.

## Run on NixOS

From the repository root, after `buf generate` (the tasks run it):

```sh
mise run spike:gio      # Gio; builds bin/klados-spike-gio
mise run spike:gogui    # go-gui; builds bin/klados-spike-gogui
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

# go-gui: CGO_ENABLED=0 builds anywhere; at run time it dlopens
# libwayland-client, libwayland-egl, libEGL (glvnd), libxkbcommon, libdecor
# and libgbm by soname, which a plain binary on NixOS does not find.
cd spikes/nativeui/gogui
CGO_ENABLED=0 go build -o ../../../bin/klados-spike-gogui .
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

- **Frame readout, top right.** `frame` is the mean and worst CPU time of
  building a frame over the last second, `fps` the frames drawn in that
  second. Scroll fast (wheel, or drag the scrollbar) to read fps under load;
  it drops to the churn's redraw rate when idle, since both toolkits draw on
  demand. The two meters do not measure the same thing: Gio's covers layout
  plus `FrameEvent.Frame` (GPU command submission); go-gui's covers view,
  layout and render-list build (`WindowCfg.Timings`), not the GL submit.
  Neither includes compositor latency. To compare with the webview, use the
  same window size and cluster (`klados --fake-cluster pods=100000,churn=1000`
  and the frame meter there).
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

## Environment variables

| Variable | Toolkit | Effect |
|---|---|---|
| `WAYLAND_DISPLAY` unset | both | X11 (XWayland) instead of Wayland |
| `SPIKE_GIO_TAGS=noopengl` (build) | Gio | Gio has no runtime switch; on Wayland it tries EGL/GLES first and Vulkan second. Building with `noopengl` leaves Vulkan only (`nowayland`, `nox11`, `novulkan` exist too). On X11 Gio never uses Vulkan |
| `GOGUI_WAYLAND=0` / `1` | go-gui | Force X11 / force Wayland |
| `GOGUI_RENDERER=gl` / `soft` | go-gui | Force OpenGL / the CPU renderer. Unset, go-gui probes and picks the CPU renderer when EGL reports llvmpipe |
| `__NV_DISABLE_EXPLICIT_SYNC=1` | both | NVIDIA: turn explicit sync off for this process, if a Wayland protocol error 71 appears (see `docs/audit/ui-perf-investigation.md`) |
| `KLADOS_LOG_LEVEL=warn` | both | Quieter engine logs |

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
- `verify/weston.sh <binary> <name> <libpath>`: headless Weston (pixman), the
  spike as a native Wayland client, one screenshot `<name>-wayland.png`.
- `verify/offscreen.sh <gio-binary> <gogui-binary>`: each spike's
  `--screenshot` mode with no display at all (Gio's `gpu/headless` on
  llvmpipe, go-gui's CPU renderer).

The screenshots in `screenshots/` prove the drawing and the behaviour, not
performance: every frame there was rasterized on the CPU, so the frame times
they show mean nothing for a GPU. `gio-churn-*` shows two frames two seconds
apart over a small, fast-churning cluster (`pods=400,churn=400`).
