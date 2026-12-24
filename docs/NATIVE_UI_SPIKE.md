# Native GPU UI for klados: research and spike

> **Status: the research of December 2026, kept as a record.** The owner went on with go-gui. The client that came of it: [NATIVE_PORT_PLAN.md](NATIVE_PORT_PLAN.md), and what it has: [NATIVE_PARITY.md](NATIVE_PARITY.md).

Checked 14 December 2026. Spikes: `spikes/nativeui/` (README there for how to
run them). Owner's input: the report "Discord Phoenix and Go" (12 December
2026, transcribed in `docs/audit/native-ui-owner-report.md`, not tracked).

## Verdict

Updated after the owner's second round and a third spike (sections "The
owner's runs" and "Second round and the third spike"). A native UI works for
the part of klados that matters most: all three spikes drive the real
realtime engine in process and show 100,000 live pods with server-side sort
and filter, keyboard navigation and a live YAML pane. On the owner's RTX
2080 Ti at 4K under Hyprland, **go-gui** runs at a steady 60 fps and now
follows the compositor's size (a go-gui bug, patched); **Gio** presents
every other refresh on EGL (30 fps) and stutters on long scrolls, which is
its GPU-path text and its presentation on this stack, not the spike's
work; the third spike, **Qt 6 Widgets through miqt**, is built and verified
under virtual displays and waits for the owner's run.

The criteria that turned out to matter are text caching and steady
presentation on NVIDIA Wayland, not "drawn on the GPU by Go". go-gui meets
them and is the most pleasant to write, but it is nine months old with one
main author and breaks its API about every third release. Qt meets them by
a different route (CPU raster with a glyph cache, damaged regions only,
`wl_shm` presentation, no EGL by default) and brings, finished, most of
what klados would otherwise write: the table with resizable columns, text
input and selection with fontconfig fallback and IME, shortcuts, splitters,
accessibility, portal dialogs, Windows and macOS. **If Qt is smooth on the
owner's machine, it is the least painful toolkit to live with for years**
(section "Working with each toolkit"); its costs are cgo over C++,
four-minute clean builds, Go bindings that can drift from the C++ libraries
(it happened with QScintilla), LGPL, and no browser build, so `klados
serve` keeps the Svelte frontend or goes. If Qt is not smooth, go-gui is
the choice, with a fork ready as insurance. Gio is the fallback for neither.
What no toolkit gives is a CodeMirror-level YAML editor and an xterm-level
terminal; those stay months of work on any of them.

## The owner's report, claim by claim

V = verified in source or by building and running it here; C = the project's
own claim, not verified.

| Report says | Finding | |
|---|---|---|
| go-gui v0.101.0 (1 Dec 2026), no cgo, Metal on macOS, OpenGL elsewhere | Confirmed. On Linux: desktop GL 3.3 through EGL on X11 and Wayland (`gui/backend/gl/egl_linux.go`); paths tessellated on the CPU and drawn as GPU triangles; glyphs shaped by go-glyph (go-text/typesetting) and rasterized on the CPU into an atlas. Also a CPU renderer, picked automatically when EGL reports llvmpipe (`GOGUI_RENDERER`). Native Wayland client by default, X11 in pure Go (jezek/xgb). Dlopens libwayland-client, libwayland-egl, libEGL, libxkbcommon, libdecor, libgbm. Built here with `CGO_ENABLED=0`. | V |
| go-gui has AT-SPI, UIA, NSAccessibility backends | In source (`gui/backend/atspi`, `uia_windows.go`, `a11y_darwin.go`); never tested with Orca here or, as far as we can find, anywhere. | V (exists), untested |
| go-gui: about 15 outside dependents | 11 importing modules on pkg.go.dev; 7 are go-gui-org's own; the other 4 come from 2 authors. | V |
| go-gui: one author with 1,741 commits | About 1,755 under two identities; 784 commits in the last 90 days, 522 of them with a Claude co-author trailer; repo started 1 Mar 2026. | V |
| go-gui: web content only in a separate window | go-webview is a separate module; not checked. Also missed: file dialogs shell out to zenity/kdialog (no XDG portal); fonts are found by scanning `XDG_DATA_DIRS`, no fontconfig, so with no fonts there it draws no text at all (seen here; the spike shell adds DejaVu). Its data grid takes a paged data source (`DataGridDataSource.FetchData` by page), not a windowed one; the spike uses `VirtualList`. | V |
| unison: "CPU rasterizer, OpenGL only to present" (marked as inference) | **Wrong.** unison draws through richardwilkes/canvas v0.3.2, a pure-Go port of Skia with a GL GPU renderer that is the default; GPU text uses a glyph atlas. The CPU path is only a fallback. No cgo (purego: libX11, libGL). | V |
| unison: no cgo, AT-SPI/UIA/Cocoa, ships in GCS | Confirmed (GCS uses v0.127.0). Missed: it is **X11/GLX only, so XWayland on Wayland**; it needs **Go 1.27.5** (klados pins 1.26.11); 72 of its last 74 commits are one author; no code editor, terminal or IME preedit on Linux. | V |
| BellUI v1.16.0, WebGPU via wgpu-native, a11y for all three, 29 stars | Stale: v1.17.0 (13 Dec). WebGPU via a cgo-linked static wgpu-native on Vulkan, but shapes and text are still rasterized on the CPU as in Fyne and drawn as textured quads. Accessibility bridges exist but are **off by default** (`-tags accessibility`). Created 26 Jul 2026; 2,633 commits in 90 days from what looks like one person. | V |
| gogpu/ui v0.1.55, pure Go WebGPU, a11y only a tree | Stale: v0.1.56 (14 Dec). a11y tree only, platform adapters "Phase 4". Linux IME "to follow". Native Wayland. | V |
| Fyne v2.8.4: OpenGL; first-pass a11y off by default, none on Linux | Confirmed. Also: Wayland is chosen at runtime since 2.8.0; shapes and text rasterized on the CPU; v2.8.5-rc1 out. | V |
| Gio v0.10.3: GPU-drawn, native Wayland, IME on X11 and Wayland, semantics only on Android | Confirmed, with corrections: on Wayland Gio uses **EGL/GLES first** and Vulkan only as fallback; on X11 Vulkan is disabled outright (`vulkanBuggy`, NVIDIA, gioui.org/issue/347). X11 IME goes through ibus. Missed: no drag and drop from other apps on Linux, no webview on Linux, no terminal widget. | V |
| Cogent Core v0.5.0, WebGPU, binding stale since June 2026 | Stale: v0.5.63 (12 Dec, 64 tags in 7 weeks). It already uses oliverbestmann/webgpu v1.38.0, so not stale. Widgets are rasterized on the CPU (rasterx) and only composited with WebGPU. Needs Go 1.27; about 99% of recent commits from one author. It does have a code editor and, since 2026, a terminal widget. | V |
| "Gio has its own GPU renderer" as the drawing layer | Yes, and it is the only one of these that rasterizes text on the GPU (glyph outlines through its stencil-and-cover path renderer). | V |
| Text: go-text/typesetting v0.3.5, bidi bugs open (#316) | Confirmed; #316 still open on 1 Dec 2026. | V |
| No Go AccessKit binding; Chromium without cgo is Linux only | Confirmed: no AccessKit binding exists; purego-cef v0.15.0 is Linux only, pre-1.0, one author. richardwilkes/cef is archived (2021), not a live option. | V |

Two points the report could not know: the owner's NVIDIA driver is now
620.85.02 (`/run/opengl-driver/lib/libEGL_nvidia.so.620.85.02`), with both
egl-wayland 1.1.24 and egl-wayland2 1.0.2 installed; and the earlier
"Error 71" was GTK 3 committing a buffer without an acquire point on a
surface egl-wayland had put on explicit sync, a mix that a toolkit drawing
only through EGL on its own surface does not have (see Risks).

## Candidates the report missed or only named

| Candidate | Version (date) | Licence | One line |
|---|---|---|---|
| gio-x (component.Table, outlay.Grid, explorer, richtext) | v0.10.3 (28 Sep 2026) | Unlicense/MIT | The virtualised grid and the portal file dialog Gio itself lacks. |
| gvcode (Gio code editor) | v0.8.2 (16 Oct 2026) | MIT | Piece table, highlighting by scopes, completion popup, diff gutter, IME; one maintainer, no tokenizer of its own (pair with chroma). The best start for a YAML editor on Gio. |
| cimgui-go / giu (Dear ImGui) | v1.6.1 (7 Oct 2026) / v0.15.0 | MIT | Million-row tables are trivial and ImGuiColorTextEdit is bundled, but cgo with prebuilt GLFW/SDL, no Wayland multi-viewport, Wayland scale reported as 1.0, no IME preedit, no a11y. Ruled out. |
| Ebitengine, guigui, ebitenui | v2.10.7 / v0.1.0 / v0.7.3 | Apache-2.0 / Apache-2.0 / MIT | No Wayland backend at all (XWayland only), one window per process, no a11y. Ruled out. |
| go-webgpu/webgpu, gogpu/wgpu, gogpu/gg | v0.6.0 / v0.35.7 / v0.52.9 | MIT | Renderers, not toolkits; a klados on them would write the toolkit too. |
| Skia / Vello for Go | goskia v0.1.1 (GPL-3.0), dominikh/jello (idle since May 2025) | | Nothing usable; unison's canvas is the only live Skia-like engine in Go. |
| GTK 4 via gotk4 (+ GtkSourceView 5, VTE) | gotk4 v0.4.1 (Aug 2026) | MPL-2.0 (pkg) | The honest baseline: GtkColumnView, GtkSourceView, IME, portals and AT-SPI for free; GSK renders with Vulkan by default since 4.16. Costs: cgo, slow builds, tiny VTE binding (1 star), and it is the GTK/NVIDIA/Wayland stack that already bit klados once (GTK 4 is a different renderer from the GTK 3 path that failed, but unproven here). |
| Qt via miqt | v0.15.0 (Oct 2026) | MIT bindings, Qt LGPL | QTableView and QScintilla are excellent; cgo plus the Qt C++ toolchain; no terminal widget bound. |
| Viva | v0.7.0 (11 Dec 2026) | Apache-2.0 | New (October 2026): purego, Vulkan with CPU fallback, AT-SPI, code editor, diff, table, tree; but X11 only by default (Wayland through XWayland or an opt-in GTK 3 shell), two months old, one main author. Watch. |
| Terminal cores | charmbracelet/x/vt v0.1.2 (Dec 2026, MIT) | | Active, damage tracking, scrollback: the core for a native terminal on any toolkit. vt10x and darktile are abandoned. |

## Fit against what klados needs

Ratings: ✓ there, ◐ partly or with work, ✗ missing. Needs: (a) virtual
table 100k–1M live rows, sticky header, pinned/resizable/reorderable columns,
smooth 4K scroll; (b) text: fallback, monospace, selection/copy, IME; (c) YAML
editor with highlighting, diff, completion; (d) terminal and fast log viewer;
(e) Wayland-native, HiDPI, multi-monitor, clipboard, DnD, portal file
dialogs, multiple windows; (f) plugin UI; (g) accessibility; (h) Windows and
macOS; (i) NixOS build, cgo-free; (j) maturity and bus factor.

| | a | b | c | d | e | f | g | h | i | j |
|---|---|---|---|---|---|---|---|---|---|---|
| **Gio** | ◐ build it (spike: done minimally); gio-x Grid helps | ◐ GPU text, IME on both; no system font fallback by default | ◐ gvcode + chroma; completion/diff logic ours | ✗ terminal: write on x/vt; log view: write | ◐ native Wayland, multi-window, clipboard, portal dialogs (gio-x); no external DnD on Linux | ◐ declarative only, or Wasm-drawn ops | ✗ Android only | ✓ | ◐ cgo, flake shell given | ✓ since 2019, 4+ active maintainers, Unlicense/MIT |
| **go-gui** | ◐ VirtualList (spike); data grid is paged | ◐ CPU atlas text, IME via text-input-v3/ibus, no fontconfig | ◐ go-edit (C, unverified) | ◐ go-term (C, unverified) | ◐ native Wayland, multi-window; zenity/kdialog dialogs; DnD not checked | ◐ declarative only | ◐ AT-SPI/UIA/NSA in source, untested | ✓ (Metal on macOS) | ✓ no cgo; needs LD_LIBRARY_PATH on NixOS | ✗ 9 months, one main author, ~2/3 of recent commits AI co-authored |
| unison | ✓ table (GCS) | ◐ no IME preedit on Linux | ✗ | ✗ | ✗ XWayland only | ✗ | ◐ in source | ✓ | ◐ no cgo but Go 1.27.5 | ◐ proven app, bus factor 1 |
| Fyne / BellUI | ◐ Table | ◐ CPU text | ◐ BellUI x/editor | ◐ fyne terminal | ◐ | ✗ (BellUI: CEF Linux, CPU copies) | ✗ / ◐ behind tag | ✓ | ✗ cgo | Fyne ✓ / BellUI ✗ |
| Cogent Core | ◐ reflection Table | ◐ | ✓ textcore with diff, completion | ✓ terminal | ◐ GLFW, Wayland DnD partial | ✗ | ✗ | ✓ | ✗ cgo, Go 1.27 | ✗ bus factor 1 |
| gogpu/ui | ◐ DataTable | ✗ no Linux IME | ✗ | ✗ | ◐ native Wayland | ✗ | ✗ | ◐ | ✓ | ✗ |
| cimgui-go | ✓ | ✗ | ◐ | ✗ | ✗ | ✗ | ✗ | ✓ | ✗ | ◐ |
| **Qt 6 (miqt)**, spiked third | ✓ QTableView over a pull model (spike); interactive column resize built in; pinned columns via a second view | ✓ raster text with glyph cache, fontconfig fallback, IME, selection, clipboard, context menu | ◐ QScintilla has a binding but it did not compile against nixpkgs' 2.14; QPlainTextEdit + QSyntaxHighlighter works; diff/completion ours | ◐ no Go binding for qtermwidget; log view = QPlainTextEdit or a model view | ✓ native Wayland and X11, HiDPI, DnD, multi-window; portal dialogs through Qt's xdg-desktop-portal theme plugin | ◐ declarative only; QtWebEngine is bound (Chromium per surface) | ✓ AT-SPI | ✓ best of all here | ✗ cgo C++, Qt toolchain, 5-minute first build | ✓ Qt; bindings ◐ (two maintainers, hobby-scale users) |
| GTK 4 (gotk4) | ✓ ColumnView | ✓ | ✓ GtkSourceView 5 | ◐ VTE binding tiny | ✓ | ◐ embed WebKitGTK 6 per surface | ✓ | ◐ | ✗ cgo | ✓ GTK; bindings ◐ |

Plugins (f), what each makes possible:

- **Declarative UI description** (the plugin returns a tree of known
  widgets from its Wasm half, the host renders it): possible on every
  toolkit; the most natural on go-gui (its views are already plain trees of
  `Cfg` structs) and Gio (a small interpreter over layout/material). Loses
  arbitrary drawing; keeps the Wasm sandbox, which today's JS UIs bypass
  (they run in the app's origin, `docs/PLUGIN_ARCHITECTURE.md`).
- **Embedded webview only for plugin surfaces**: Gio has no Linux webview
  (gio-plugins covers Windows, macOS, mobile, Wasm); go-gui's go-webview
  opens a separate window (the report's claim; not checked); on Linux this means WebKitGTK or CEF again, with
  the very stack this move wants to leave.
- **Wasm-drawn UI** (the plugin emits draw ops into a host canvas): feasible
  on Gio, whose op lists are data; a large API to design and secure.

## Why these two toolkits, candidly

What was compared: every Go toolkit or binding that draws its own UI and is
alive in 2026 (table above), against klados' needs (a) to (j), with the
owner's machine as the deciding stage: NVIDIA, Hyprland, Wayland.

The criteria that decided it, in order:

1. **Wayland-native presentation.** The webview's trouble is presentation on
   this exact stack, so a toolkit that only runs through XWayland repeats
   the gamble one layer down. This removed unison, Ebitengine, guigui and
   Viva (X11 by default).
2. **GPU rendering of the whole frame**, not CPU rasterizing uploaded as
   textures. This removed Fyne, BellUI and Cogent Core (all rasterize shapes
   and text on the CPU) and, as "drawn by Go", the GTK 4 and Qt bindings.
3. **Usable text on Linux today**: IME, HiDPI, selection. This removed
   cimgui-go/giu (no IME preedit, Wayland scale stuck at 1, no Wayland
   multi-viewport) and gogpu/ui (Linux IME "to follow").
4. **A chance of lasting ten years**: maintainers, age, users.

Gio first, because it was the only candidate to pass all four: native
Wayland, everything (text included) rasterized on the GPU, IME on Wayland
and X11, seven years old, four or more active maintainers. go-gui second,
because it passed 1 to 3, it was the owner's report's pick and so had to be
tested on klados rather than argued about, and it differs from Gio in kind
(a widget library with a layout engine, focus model and accessibility tree
over a triangle renderer with a glyph atlas, no cgo), which is what makes a
comparison teach something. What was known about go-gui before the spike
counted against it on criterion 4 and still does: four dependent modules
outside its own organisation, from two authors; one main author with about
1,755 commits in nine months, two thirds of the recent ones co-authored by
an AI; no fontconfig (it scans font directories, and draws no text at all
without them); a paged data grid; and, found by the owner's run, a Wayland
sizing bug in a path every tiling-compositor user hits on the first frame.

Each serious alternative not spiked, and the one reason it lost:

| Candidate | Lost on |
|---|---|
| unison | X11/GLX only: XWayland on the owner's session (also Go 1.27.5) |
| gogpu/ui | No Linux IME, no accessibility adapters, no text editor |
| Cogent Core | Rasterizes widgets on the CPU (WebGPU only composites); Go 1.27; bus factor 1 |
| BellUI | CPU-rasterized like Fyne; five months old, one author; a11y behind a tag |
| Fyne | CPU-rasterized text and shapes; no Linux accessibility |
| cimgui-go / giu | No IME preedit, Wayland scale 1.0, no Wayland multi-window; ImGui text |
| GTK 4 (gotk4) | Not drawn by Go; cgo; GTK is the stack that already failed here once (GTK 3); weak on Windows and macOS (runner-up for the third spike) |
| Qt (miqt) | Not drawn by Go (the question first asked); spiked third once the owner's numbers changed the question |

**Would I choose differently now?** Yes, in the ranking, not in the pair.
The owner's numbers turned criterion 2 around: "GPU-rasterized text" is
exactly what makes Gio slow on klados' workload (screens of text that
change every frame), and a glyph atlas is the right design for it; go-gui
showed that on real hardware. So go-gui now ranks first on fit and Gio
second on project health, the reverse of the first report. A third spike
would be worth it only to answer a question these two cannot: **GTK 4 via
gotk4** (GtkColumnView, GtkSourceView) as the honest baseline. It would tell
whether GTK 4's Vulkan renderer is smooth on this NVIDIA/Hyprland stack and
what accessibility, IME, portals and a real code editor are worth against
"drawn by Go". Cost: one to two days, cgo builds in the flake shell, the same
`core/` adapter. I would not spike unison, Cogent Core or Fyne: each fails a
criterion this machine makes decisive. (Later: the third spike went to Qt
rather than GTK 4, once the owner's numbers showed which criteria decide;
see "Second round and the third spike".)

## What the spikes do and what was verified

Both spikes (`spikes/nativeui/{gio,gogui}`, shared `core/`) boot klados with
`server.Bootstrap` against the synthetic cluster (the same path as
`klados serve --fake-cluster`; `cmd/fakecluster.go`'s 40 lines of glue are
repeated in `core/engine.go` because `startFakeCluster` is unexported and
package `cmd` links Wails), connect and activate the fake context, and open a
`realtime.View` for `core.v1.pods`. Each frame asks the View for the visible
window; sort and filter go to the View (`ToggleSort`, a `FilterName` term);
the status bar shows the View's state and progress; selecting a row opens a
`realtime.Objects` watch and shows the object's YAML. No change was needed in
the application.

Verified here, all under software rendering (Mesa llvmpipe/lavapipe), never
on the owner's display or session bus:

- `core` tests with `-race`: the View reaches LIVE with every pod, windows,
  churn reaches the subscriber, sort ascending/descending, filter, object
  YAML (`mise run spike:core:test`).
- Under Xvfb with xdotool (`verify/xvfb.sh`), both spikes: wheel scroll,
  click selection with YAML, arrows, End and Home, header sort both ways,
  Ctrl+F filter (3,691 matches for "77"), Escape; screenshots in
  `spikes/nativeui/screenshots/`. go-gui was forced onto its GL renderer
  (`GOGUI_RENDERER=gl`).
- Live updates: two frames 2 s apart on a small, fast-churning cluster
  differ in Restarts, Status and Ready cells (`gio-churn-*`).
- As native Wayland clients of a headless Weston (`verify/weston.sh`): both
  start and draw (`*-wayland.png`).
- With no display at all (`verify/offscreen.sh`): Gio's `gpu/headless` and
  go-gui's CPU renderer (`*-offscreen*.png`).

Only the owner can judge: frame times and smoothness on the RTX 2080 Ti at
4K (software frame times here are meaningless), whether either survives
explicit sync on NVIDIA under Hyprland, text quality at scale 1 on 4K, input
latency, and IME.

## The owner's runs

On the owner's machine (Hyprland, a 4K monitor at scale 1, window tiled to
fill it, NVIDIA 620.85.02), with the default commands:

- **go-gui**: "smooth 60 FPS at ~1.5 ms average", but drawn in a 1600x900
  box in the corner of a grey window.
- **Gio**: "seemingly locked 30 FPS, at ~17 ms average". With
  `SPIKE_GIO_TAGS=noopengl` (Vulkan): "better, but scrolling huge distances
  still is smoother on gogui and feels basically instant, whereas gio is
  stuttery."

Those two numbers did not measure the same thing. The first readout timed,
in Gio, from the frame event to the return of `FrameEvent.Frame`: layout
plus GPU submission plus `eglSwapBuffers`; in go-gui, its own view, layout
and render-list build only, without the GL submit. The readout is now the
same in both and says which is which (below).

### go-gui: the UI did not follow the window size

A go-gui bug, not the spike's (the spike's root fills the window). go-gui
v0.101.0, unchanged on its main branch (0cb3312, 14 Dec 2026), waits for the
first `xdg_toplevel.configure` before creating its EGL surface and sizes the
surface from it, but `wlWindow.resize` only records a size while the window
is not ready and emits no `EventResized`; `gui.Window` keeps `WindowCfg`'s
size; and every later configure of the same size returns early
(`gui/backend/gl/wayland_linux.go`, `resize` and `newWaylandBackend`). A
tiling compositor configures the tile size before the first frame, so the
layout stays at 1600x1000 inside a full-screen surface cleared grey. A
floating window that is resized later works. X11 is not affected
(ConfigureNotify arrives after the window is up).

Reproduced under a headless Weston whose kiosk shell configures every
toplevel to the output size before its first frame
(`screenshots/gogui-before-2400-wayland.png`, 2400x1400 output, UI in the
corner) and fixed by a six-line patch that emits the resize once the window
is ready (`spikes/nativeui/gogui/patches/`, applied by `gogui/build.sh` to a
copy of the module; `screenshots/gogui-after-2400-wayland.png`). Scale 2:
under a Weston output at scale 2 both
draw at double density and fill the window (Gio reports 3200x1920 px at
scale 2, go-gui 1600x1000 logical px; `screenshots/*-scale2-wayland.png`).
go-gui uses `wp_fractional_scale_v1` with a viewport when the compositor
offers both (Hyprland does), Gio integer buffer scale; a fractional scale
such as 1.5 was not tested.

### Gio: 30 fps on EGL

What Gio does on Wayland (`app/os_wayland.go`, `app/egl_wayland.go`,
v0.10.3): it sets `eglSwapInterval(0)` and paces itself by `wl_surface.frame`
callbacks alone, keeping one outstanding; while it animates (the spike's
View notifications invalidate it continuously under churn), the next frame
starts when the previous frame's callback arrives. There is no
`glFinish`. So 30 fps with a frame handler of about 17 ms means each frame
takes longer than one refresh from callback to commit, misses the
compositor's deadline, is shown a refresh later, and its callback comes a
refresh after that: two refreshes per frame. Nothing in the spike's loop
blocks or waits (it invalidates from engine callbacks, never from a timer,
and reads the View synchronously in a few microseconds).

Where the 17 ms goes could not be measured here (no NVIDIA GPU under a
virtual display). Under software rendering the spike's own build (layout
and text shaping of every visible cell) averages 2.8 ms at 1600x1000; the
rest of Gio's frame is `gpu.Frame`, dominated by stenciling path coverage
(`renderer.stencilClips` → `glDrawElements`) for text drawn as paths. On the
owner's machine the candidates are that GPU work at 4K, a blocking
`eglSwapBuffers` in NVIDIA's EGL Wayland platform (this machine loads
egl-wayland2 1.0.2, `09_nvidia_wayland2.json`, ahead of egl-wayland 1.1.24),
or the compositor's frame callback timing on NVIDIA, which other clients
have hit as 1/2 or 1/3 rate
(https://forums.developer.nvidia.com/t/vulkan-wayland-vkqueuepresentkhr-waits-for-gpu-to-finish/302203).
No Gio issue about it was found (searched the web; Gio's sr.ht tracker and
list refused automated fetches). Vulkan being better points at the EGL
path. The experiments below separate these.

### Gio: stutter on long scrolls

A scripted scroll (`SPIKE_SCROLLTEST=200`, top to end and back, 1,001
frames, identical in both spikes, under Xvfb with software rendering, CPU
and allocation profiles):

| | Gio | go-gui |
|---|---|---|
| Spike build per frame (avg / p95 / max) | 2.76 / 3.89 / 8.17 ms | 1.31 / 1.92 / 4.65 ms |
| Heap allocated per frame, whole process | 5.4 MB | 2.0 MB |
| View.Window calls per frame | about 1 | about 1 |

The windowing is now the same code in both (`core.Rows`: one View.Window
per frame for the visible rows plus 16 each side, a second call only when
the toolkit moves the scroll position during layout), and go-gui builds one
row of overscan like Gio's `layout.List` (its default was half a viewport).
What remains is the toolkits' text: in Gio's profile the extra allocations
are glyph outline extraction (`go-text/typesetting/font.(*Face).
getPointsForGlyphRec`, `buildSegments`, about 3 GB over the run) and op
encoding (`ops.WriteMulti`), and the frame time is path stenciling; go-gui's
glyphs come from an atlas filled once per glyph. A long scroll shows new
strings every frame, which is Gio's worst case and go-gui's best. Software
rendering inflates the GPU half; the CPU and allocation difference stands.
One spike fault was found and fixed on the way: the new readout read
`/proc/self/maps` every frame (now every two seconds).

### The readout now

Three lines, the same in both spikes: `build` (the spike's frame code:
average, p95, worst), `submit` (Gio: `FrameEvent.Frame`; go-gui: GL draw
and swap since `patches/0002`; it read 0 before), heap allocated per frame; `frame interval` (time between frame ends:
average, p95, worst, frames per second, dropped frames against
`SPIKE_REFRESH_HZ`, default 60); window size in pixels, scale, Wayland or
X11, the GPU API and driver the process actually loaded (from
`/proc/self/maps`), the Gio build (EGL-first or Vulkan-only), View.Window
calls per second, and the redraw mode. `SPIKE_STRESS=1` redraws every frame;
`SPIKE_SCROLLTEST=40` runs the scripted scroll and prints one `SCROLLTEST`
line with the same figures for the whole run.

### Experiments for the owner (Gio), in order

Each from the repository root; read the readout after a few seconds idle,
then while dragging the scrollbar. I could not run any of these.

1. `SPIKE_STRESS=1 mise run spike:gio`: baseline. If `build` is a few ms,
   `submit` about 16 ms and the interval about 33 ms, the time is in
   presentation, not in the spike or Gio's layout. If `build` is large, it is
   text shaping and layout at 4K (go-gui's build for comparison).
2. `SPIKE_STRESS=1 __NV_DISABLE_EXPLICIT_SYNC=1 mise run spike:gio`: if the
   interval drops to about 16.7 ms, NVIDIA explicit sync on this compositor
   is the cause.
3. `SPIKE_STRESS=1 __EGL_EXTERNAL_PLATFORM_CONFIG_FILENAMES=/run/opengl-driver/share/egl/egl_external_platform.d/10_nvidia_wayland.json mise run spike:gio`:
   forces the older egl-wayland 1.1.24 instead of egl-wayland2; a change
   means the EGL Wayland platform.
4. `SPIKE_STRESS=1 __GL_SYNC_TO_VBLANK=0 mise run spike:gio`: Gio already
   asks for swap interval 0; a change means the driver did not honour it.
   (`vblank_mode=0` is Mesa's and does nothing on NVIDIA.)
5. `SPIKE_STRESS=1 SPIKE_GIO_TAGS=noopengl mise run spike:gio`: Vulkan;
   compare `submit` and the interval with step 1.
6. `SPIKE_STRESS=1 SPIKE_GIO_TAGS=nowayland mise run spike:gio`: Gio through
   XWayland (EGL with vsync on, no frame callbacks; Gio has no runtime
   switch, and an empty `WAYLAND_DISPLAY` still tries `wayland-0`). 60 fps here and 30 on Wayland
   means Gio's Wayland pacing on this stack.
7. `SPIKE_SCROLLTEST=40 mise run spike:gio` and `SPIKE_SCROLLTEST=40 mise run
   spike:gogui`: the same scripted long scroll in both; compare the two
   `SCROLLTEST` lines in the terminal (build p95, interval p95, dropped).

## Second round and the third spike

### The owner's numbers, all spikes

4K monitor at scale 1, Wayland (Hyprland), NVIDIA 620.85.02; default
builds (Gio on EGL). Idle is the readout with the list live and churning;
the scroll test is `SPIKE_SCROLLTEST=40`.

| | go-gui | Gio (EGL) | Qt 6 |
|---|---|---|---|
| Owner's words | "still super smooth, and now resizes to screen" | "better, but still not as smooth as gogui" | not yet run |
| Idle: build avg | 1.91 ms (p95 2.47) | 1.37 ms | |
| Idle: submit avg | 0.00 (not measured then, see below) | 13.48 ms (max 15.87) | |
| Idle: frame interval / fps | 16.72 ms / 60 | 30.82 ms / 33 | |
| Idle: dropped per second | 1 | 28 | |
| Idle: allocated per frame | 3.0 MB | 3.8 MB | |
| Scroll test: build avg / p95 | 1.91 / 2.45 ms | 2.89 / 3.46 ms | |
| Scroll test: interval avg / p95 / max | 8.33 / 14.96 / 19.45 ms (view calls, not presents, see below) | 30.58 / 33.58 / 49.90 ms | |
| Scroll test: dropped | 0 (meaningless, see below) | 4,173 of 4,999 | |
| Scroll test: View.Window per second | 120 | 35 | |

Gio's numbers settle where its 30 fps comes from: the spike's own work is
1.4–2.9 ms, the rest of every frame (12–13 ms) is inside
`FrameEvent.Frame`, and frames arrive every other refresh. It is
presentation (GPU work and swap on NVIDIA's EGL path, plus frame-callback
pacing), not layout; the experiments in the section above narrow it
further.

**go-gui's `submit 0.00` and its 120 frames a second were measurement
faults, and the comparison was not fair.** go-gui does its GL draw and
buffer swap in the backend after the view function returns, and exposes no
timing for it, so the spike recorded frames from inside the view function
with submit 0. go-gui also runs the view function twice for some presented
frames (`FrameFn` re-runs its update pass whenever a deferred callback ran,
and the stress mode's queued command is one), so in the scroll test the
spike counted two "frames" per presented frame: hence an 8.33 ms interval at
60 Hz, zero "dropped", and, worse, the scroll test stepped twice per
presented frame, so go-gui scrolled twice as far per frame as Gio. Fixed:
`gogui/patches/0002-present-hook.patch` adds a hook go-gui calls after it
has drawn and presented a frame (Wayland and both X11 loops), the spike
counts frames there with submit = draw + swap, and the scroll test steps
there. Under Xvfb the go-gui scroll test went from 1,001 counted frames to
500 presented ones for the same run, with submit now measured. Every
spike's interval now means presented frames; the go-gui figures above
should be re-measured.

### The third toolkit: Qt 6 Widgets through miqt

The question it answers: **is there a mature toolkit that gives go-gui's
behaviour on this machine (cached glyphs, steady presentation) without
go-gui's longevity risk, and what does it give for free that klados would
otherwise write?** The owner has seen that the criteria that matter are
text caching and presentation pacing on NVIDIA Wayland, not "GPU-rendered"
as such; go-gui fits and Gio does not; go-gui's weakness is that it is
nine months old with one main author. A third Go-drawn toolkit would repeat
go-gui's risk or Gio's rendering; the mature toolkits are the only place a
different answer can come from.

Re-checking the field with those criteria:

- **Qt 6 Widgets (miqt)**: text through the raster engine's glyph cache,
  repaint of damaged regions only, presentation through `wl_shm` by default
  (no EGL, so no explicit-sync exposure; `QT_WIDGETS_RHI=1` composites on
  the GPU when wanted); native Wayland and X11; `QTableView` over a model
  that pulls rows while painting, which fits the realtime View exactly; Qt
  is 30 years old with LTS releases; the Go bindings are MIT, generated,
  two maintainers. Brings text selection, context menus, shortcuts, a
  splitter, accessibility and portal dialogs with no code.
- **GTK 4 via gotk4** (runner-up): the same rendering class (GSK with a
  glyph atlas, Vulkan by default), GtkColumnView, GtkSourceView,
  accessibility. Lost because it is the toolkit family whose GL path
  already died here with error 71, so it adds risk, not information;
  GtkColumnView needs a hand-written `GListModel` in Go for a windowed
  model (gotk4's interface subclassing is the hard part of gotk4); the Go
  bindings for GtkSourceView and VTE are one-person repositories with a
  handful of stars; and GTK is weaker than Qt on Windows and macOS.
- **unison**: the right rendering (Skia-style GPU canvas, glyph atlas) and
  a production app, but X11 only and one author: it changes neither the
  presentation question (XWayland) nor the longevity one.
- **Fyne**: mature and Go-drawn, but caches rendered text per string, so a
  long scroll rasterizes every new string on the CPU, the pattern that hurt
  Gio.
- **Cogent Core, BellUI**: CPU rasterizing, one author each.
- **gogpu/ui**: SDF text atlas (the right idea), no Linux IME, one author.

### What the Qt spike does and how it differs

The same demo on the same core: `core.Rows` windowing (the model's
`data()` asks it for each visible cell while the table paints), the same
three-line readout, `SPIKE_STRESS` and `SPIKE_SCROLLTEST`, arrows,
PageUp/PageDown by a screenful, Home/End, Ctrl+F, Escape, header-click
server sort, name filter, live YAML pane, dark palette (Fusion style).
Differences: the table, header, scrollbars, column resizing, splitter
and the pane's text selection, copy and context menu are Qt's; the YAML
pane is a read-only `QPlainTextEdit` with a 40-line `QSyntaxHighlighter`
(QScintilla was the plan; see "Working with each toolkit"); the readout's
text refreshes twice a second; frames are counted per `UpdateRequest`, in
which Qt paints and flushes a window once per frame callback (build = the
table's paint, submit = the rest of that event). The window follows every
configure, the first included, with no code. cgo over C++: a first build
compiles the bindings for QtCore, QtGui and QtWidgets (254 s clean on six cores, klados' dependencies included, against 34 s for Gio; 17 s incremental), the
binary is 315 MB unstripped and 183 MB stripped, plus Qt's shared libraries, and cross-compiling needs a Qt for the target.

Verified under virtual displays only (`spikes/nativeui/screenshots/qt-*`):
the scripted Xvfb run (wheel scroll, click selection with YAML, arrows,
End, Home, header sort both ways, Ctrl+F filter, Escape, then a resize to
1300x800 after the first frame); a headless Weston kiosk that configures
2400x1400 before the first frame (`qt-2400-wayland.png`, fills the window);
Weston at scale 2 (`qt-scale2-wayland.png`); Qt's offscreen platform with
no display at all (`qt-offscreen.png`); the scroll test with profiles
(1,001 presented frames; under software rendering the table's paint took
2.9 ms a frame with 0.9 MB allocated, against 2.6 ms and 5.3 MB for Gio's
layout and 2.4 ms and 5.1 MB for go-gui's build: the CPU work is
comparable, and the intervals mean nothing without a GPU); core tests with `-race`. Only the owner can judge frame
pacing, smoothness and text quality at 4K on the NVIDIA card, whether the
raster path keeps up at 3840x2160 (it repaints damaged regions on the CPU
and copies through `wl_shm`), and how `QT_WIDGETS_RHI=1` compares.

## Working with each toolkit

The same application written three times on one shared core
(`spikes/nativeui/core`, 780 lines: engine boot, the View as a table model,
windowing, selection, meter). **First-hand** means what happened while
building, running and verifying the spikes on 14 December 2026; **read**
means taken from documentation, changelogs or issue trackers (cited), not
experienced.

| | Gio v0.10.3 | go-gui v0.101.0 | Qt 6.10 via miqt v0.15.0 |
|---|---|---|---|
| 1. Programming model | Immediate: my layout code emits draw ops every frame; widget state structs live in my struct; events are polled during layout | A view function returns a tree of `Cfg` structs every frame; the toolkit lays out, focuses, scrolls; callbacks on the structs | Retained widget tree; model/view (Qt pulls rows from my model while painting); signals as Go closures; virtual methods overridable |
| 2. Written by me | 578 lines; the table (header, cells, widths, clipping, selection, hover), focus wiring, split pane | 393 lines + 2 patches to go-gui; table header and cells on `VirtualList`, selection follows the list's focused index | 470 lines; the model glue, selection colour, a 40-line YAML highlighter; the table, header, splitter, shortcuts are Qt's |
| 3. Layout and styling | `layout.Flex`, insets, constraints by hand; `material` theme palette; everything else is paint ops | Row/Column containers with Fill/Fit/Fixed sizing, padding/spacing roles, theme tokens; easy | Box layouts and a `QSplitter`; Fusion style plus a `QPalette`; header and table look native-ish, little control without style sheets |
| 4. Text and input | GPU path text, Go fonts only (no fontconfig), IME on Wayland/X11, editor with selection/copy; key focus model subtle | Atlas text, fonts by scanning directories (no fontconfig: no fonts, no text), IME, Input with selection/copy | Raster glyph cache, fontconfig fallback, IME, selection, copy, context menu, shortcuts, Tab order: all out of the box |
| 5. Extending | Everything is a custom widget: draw ops plus input filters; gio-x and gvcode to start from | Custom widgets via its cookbook (focus, keys, a11y); go-edit, go-term, go-charts exist (not checked) | Subclass any widget and override `paintEvent` etc. from Go; delegates for cells; QScintilla/QtCharts bound, but bindings can lag the C++ library |
| 6. Tooling | cgo (C), clean build 34 s, incremental 6.7 s, 101 MB stripped; `gpu/headless` for screenshots | no cgo, clean 32 s, incremental 2.8 s, 86 MB stripped; CPU renderer → PNG; inspector (F12) and time-travel in source | cgo (C++), clean 254 s, incremental 16.6 s, 183 MB stripped; offscreen platform + `QWidget::grab` |
| 7. Stability and upkeep | Seven years; small breaking changes per minor release, announced in newsletters; Elias Naur + Chris Waldon (paid via OpenCollective) | Nine months; 58 breaking changelog entries over 32 releases; one main author; answers within hours; the sizing bug is not reported upstream yet | Qt: decades, 5-year LTS; miqt: two maintainers, a release every 2–4 months, breaking entries in 2 of the last 6, answers in about 2 days |
| 8. Friction, in one line | Focus and key routing rules; building every widget; GPU text cost | Wayland sizing bug; no fonts without font dirs; frame timing not exposed; paged data grid | QScintilla binding out of step with nixpkgs; numbered overload names; 4-minute C++ builds |

Line counts are non-blank, non-comment Go lines in `spikes/nativeui/<toolkit>/`
excluding `wasmsize/`; build times are this machine (12-core Ryzen, six
parallel jobs), clean = empty Go build cache for that spike (klados' own
dependencies included, so the toolkit's share is the difference between
columns), incremental = one changed line in `main.go`, through
`mise run spike:<toolkit>:build`.

### 1. Programming model (first-hand)

The filter box, from each spike:

```go
// spikes/nativeui/gio/main.go:273 — events are polled from the widget's
// state during layout, then the widget is laid out.
for {
	ev, ok := u.filter.Update(gtx)
	if !ok {
		break
	}
	switch ev.(type) {
	case widget.ChangeEvent:
		u.tbl.SetSearch(u.filter.Text())
		u.list.ScrollTo(0)
	case widget.SubmitEvent:
		gtx.Execute(key.FocusCmd{Tag: &u.listTag})
	}
}
// ... later in the same function:
ed := material.Editor(u.th, &u.filter, "Filter by name (Ctrl+F)")
```

```go
// spikes/nativeui/gogui/main.go:271 — a value in the tree the view
// function returns every frame; the callback gets the window's state.
gui.Input(gui.InputCfg{
	ID:          filterID,
	Text:        app.filter,
	Placeholder: "Filter by name (Ctrl+F)",
	Width:       360,
	OnTextChanged: func(s string, ctx gui.EventCtx) {
		a := gui.State[App](ctx.Window)
		a.filter = s
		a.tbl.SetSearch(s)
		ctx.Window.ScrollToIndex(listID, 0)
	},
	OnEnter: func(ctx gui.EventCtx) { ctx.Window.SetFocus(listID) },
}),
```

```go
// spikes/nativeui/qt/main.go:176 — a widget created once; signals bound
// to closures.
u.filter = qt6.NewQLineEdit2()
u.filter.SetPlaceholderText("Filter by name (Ctrl+F)")
u.filter.SetFixedWidth(360)
u.filter.OnTextChanged(func(s string) {
	u.tbl.SetSearch(s)
	u.table.VerticalScrollBar().SetValue(0)
})
u.filter.OnReturnPressed(func() { u.table.SetFocus() })
```

Updates from the engine's goroutines: Gio's `Window.Invalidate` is safe to
call from any goroutine (`gio/main.go:116`); go-gui needs
`Window.QueueCommand` and a call to `UpdateWindow` inside it
(`gogui/main.go:117`); Qt needs `mainthread.Start` to run on the Qt thread
(`qt/main.go:125`). All three coalesce with one atomic flag in the spike.

Who decides what to redraw: in Gio, every frame re-runs all of my layout
code and Gio paces frames by the compositor's frame callbacks; in go-gui,
every refresh re-runs the whole view function (sometimes twice per
presented frame) and go-gui diffs nothing but re-lays out cheaply; in Qt,
`update()` marks a region dirty and Qt repaints only that, asking the model
for exactly the visible cells (`qt/main.go:356`, `data()`). Qt's pull
model fits the realtime View best: the spike never has to know which rows
are visible; Gio and go-gui tell `core.Rows` the first visible row from the
list's scroll position (go-gui only after its layout, so the spike tracks
the smallest row it was asked to build last frame).

### 2. What the toolkit gave and what I built (first-hand)

| Piece | Gio | go-gui | Qt |
|---|---|---|---|
| Virtualised list | given (`layout.List`) | given (`VirtualList`) | given (`QTableView`) |
| Table: header, columns, widths, sort indicator | built (about 120 lines) | built on containers (about 60 lines) | given; header clicks and indicator wired (15 lines) |
| Column resize by drag | not built | not built | given |
| Text input | given (`widget.Editor`) | given (`Input`) | given (`QLineEdit`) |
| Focus and keyboard navigation | built; the focus rules cost the most time | arrows/pages given by `VirtualList` (selection follows its focused index) | built over `keyPressEvent`; Tab order given |
| Scrolling and scrollbar | given (`material.List`) | given | given |
| Selection highlight | built | built | built (a `BackgroundRole` colour) |
| Theming, dark mode | palette given, the rest built | `ThemeDark` given, colours set per container | Fusion + `QPalette`; style sheets exist but cost paint time |
| Split pane | fixed 60/40 flex, no drag | fixed width, no drag (a splitter widget exists) | `QSplitter`, draggable, given |
| YAML pane: selection, copy | read-only `Editor`: given | read-only multiline `Input`: given | `QPlainTextEdit`: given, plus a context menu |
| Tooltips, context menus, dialogs | none in core (gio-x has tooltip, menu, context area) | in the library, not used | in the library, not used |

### 3. Layout and styling (first-hand)

Gio: constraints and dimensions are explicit; the table is a loop of
`op.Offset` and clip rectangles with column widths I compute. Precise and
predictable, verbose. Resize is free (every frame lays out from the
current size). Fonts: the embedded Go fonts unless I load others; icons
would be vector ops or images.

go-gui: `Row`/`Column` with `FillFill`/`FixedFill`/`FitFit` sizing, spacing
and padding roles; the closest to CSS flexbox of the three, and the
quickest to get right. One trap: `NoSpacing` vs zero `Spacing{}` (zero means
theme default). The window ignored the compositor's first size until
patched (`gogui/patches/0001`).

Qt: box layouts, stretch factors and a splitter; the table, header and
splitter needed no layout code. Dark mode through a palette on the Fusion
style gets 90% of the way; matching klados' design exactly would need
style sheets or a `QProxyStyle`, and style sheets slow painting. HiDPI and
resize work with no code; fonts come from fontconfig.

### 4. Text and input (first-hand)

Gio: IME, selection and copy in its editor worked; key handling needs care.
A `key.Filter` bound to a focus tag gets nothing unless the tag also
registers a `key.FocusFilter`, and a `key.FocusCmd` issued before the tag's
`event.Op` in the same frame silently clears focus: arrows did nothing in
the first Xvfb run until I read `io/input/key.go`. No fontconfig: Go fonts
only, no fallback for other scripts unless loaded by hand.

go-gui: `Input` gave IME, selection and copy. Shortcuts go through
`WindowCfg.OnEvent` for unconsumed events; the list consumes arrows, so the
spike lets the list's focused index drive the selection, which makes
PageUp/PageDown move 10 rows instead of a screenful. With no fonts in its
search path it drew no text at all and logged nothing.

Qt: everything worked out of the box: fontconfig fallback, IME,
selection, copy, a context menu in the text pane, `QShortcut` for Ctrl+F
and Escape, Tab between the filter and the table. Overriding
`keyPressEvent` from Go took five lines.

### 5. Extending it (first-hand for the mechanism, read for components)

Gio: a custom widget is a function that records ops and reads events; the
virtual table in the spike is one. Building pinned columns, a terminal or a
sparkline is the same work as the table. Components to start from:
gio-x (`component.Table/Grid`, tooltips, menus; v0.10.3), gvcode
(https://github.com/oligo/gvcode v0.8.2, an editor core with highlighting
hooks, completion and diff gutters; one maintainer), giocanvas for drawing.

go-gui: widgets are Go functions returning views; its
`docs/cookbook-add-widget.md` covers focus, keys and accessibility, and
custom drawing goes through its canvas API (not used in the spike). Read,
not checked: go-edit (editor with chroma highlighting), go-term
(terminal), go-charts, in the same organisation.

Qt: any widget can be subclassed from Go and its virtual methods
overridden (the spike overrides `QTableView::paintEvent` and
`keyPressEvent` and `QApplication::notify`), and `QStyledItemDelegate`
paints custom cells; pinned columns are Qt's "frozen column" pattern (a
second view sharing the model). Components: QScintilla (bound by miqt, but
see the friction log), `QSyntaxHighlighter`, QtCharts (bound), and Qt's
own model/view. No Go binding for qtermwidget; a terminal would be
charmbracelet/x/vt drawn in a custom widget, as on the other two. Every
override is a cgo callback; for the table that is about 700 `data()` calls
per frame, which cost about 3 ms per frame under software rendering.

### 6. Tooling and day-to-day work (first-hand)

Build: Gio needs C headers and pkg-config (a nix shell), builds in 34 s
clean and 7 s incremental. go-gui builds with `CGO_ENABLED=0` anywhere,
32 s clean, 3 s incremental, and runs only with `LD_LIBRARY_PATH` set on
NixOS (purego dlopens by soname). Qt needs a C++ toolchain and Qt's
development files, 254 s clean (most of it compiling miqt's generated C++),
17 s incremental (a large link). Stripped sizes include klados' engine
(about 80 MB of the total): Gio 101 MB, go-gui 86 MB, Qt 183 MB plus the Qt
shared libraries. Cross-compiling: go-gui from Linux to Windows and macOS
without a C toolchain (purego) is the easiest (read: it ships Metal and
Win32 backends); Gio needs a C cross toolchain for each target; miqt needs
a Qt for each target (its docs give MSYS2 and Docker recipes).

No live reload in any of them. Debugging: Gio has no inspector (I used
screenshots and reading the source); go-gui has an F12 inspector,
`GOGUI_DEBUG=1` audits and time-travel in source (seen, not used); Qt has
`QT_LOGGING_RULES`, GammaRay as an external inspector (read).

Testing UI code: all three were verified the same way (Xvfb with xdotool,
headless Weston, an offscreen mode). Offscreen screenshots were easiest
in go-gui (`soft.RenderToPNG`, a single call) and Qt
(`QT_QPA_PLATFORM=offscreen` and `QWidget::grab`), and needed a GPU
(llvmpipe) in Gio (`gpu/headless`). go-gui also has `gui.NewTestWindow`
and `Test*` input helpers for in-process tests (read, not used).

Documentation: Qt's documentation is the best by far, but miqt's Go names
are generated overload numbers (`NewQLabel3`, `NewQFont5`, `SetColor2`),
so I grepped miqt's generated sources for nearly every call. go-gui's
`llms.txt` and `docs/dx-cheat-sheet.md` are short and accurate and written
for AI tools; I still read its source four times (data grid paging,
`VirtualList` keys, the Wayland configure path, frame timing). Gio's godoc
is terse and correct; I read its source for focus routing and Wayland
pacing.

### 7. Stability and upkeep (read, except the bugs)

- **Gio** (read): minor releases about every 6–8 months (0.7 June 2024,
  0.8 January 2025, 0.9 September 2025, 0.10 May 2026), each with a few
  small breaking changes listed in a newsletter ("Breaking Changes by
  Author"); the big input rewrite was 0.5/0.6 in 2024. Issues on
  todo.sr.ht, about 40 new tickets a year; response times not measurable
  (the tracker blocks automated reads). Elias Naur owns it, Chris Waldon
  releases it, paid from OpenCollective. Unlicense or MIT. If one of them
  stops, the other remains; the code base is small enough to fork.
- **go-gui** (read): 145 versions in nine months, 58 breaking changelog
  entries over 32 releases (about one minor release in three breaks
  something); outside issues answered in a median of 3.3 hours and closed in
  15. One author wrote about 1,755 of the commits and filed 381 of the 547
  issues. MIT. If he stops, the project stops; a fork would be large (the
  `gui/` package alone has about 488,000 lines with tests, much of it written with
  AI help). First-hand: two bugs in one day (the Wayland initial size, and
  no presented-frame timing), both patched locally in a few lines; neither
  is reported upstream (this branch does not push; worth filing).
- **Qt via miqt** (read): Qt has 5-year LTS releases (6.8 until October
  2029; every fourth minor), patch releases after the first months for
  commercial customers only. miqt releases every 2–4 months, breaking
  entries in two of the last six releases, outside issues answered in a
  median of about two days, a third of issues open; two maintainers. Qt is
  LGPL; miqt is MIT. If miqt stops, the bindings are generated, so
  regenerating them is possible but not small. First-hand: QScintilla's
  binding did not compile against the QScintilla in the pinned nixpkgs.

### 8. Friction log (first-hand, most costly first)

Gio:
1. Key focus (about 20 minutes): arrows did nothing until I found that a
   focus tag needs `key.FocusFilter` and that a `FocusCmd` before the tag's
   `event.Op` clears focus.
2. Building the table: header, widths, clipping, hover, selection by hand.
3. Frame pacing on NVIDIA (the owner's 30 fps): reading the Wayland backend
   to understand it; still open.
4. Pleasant: everything is plain Go, explicit and debuggable; the headless
   renderer made screenshot tests easy; builds are quick.

go-gui:
1. The Wayland window kept its initial size under a tiling compositor
   (about 45 minutes with reproduction and patch; owner-visible).
2. Frame timing: `submit` was invisible and the view function runs twice
   for some frames, which made the first numbers wrong; second patch.
3. No fontconfig: the first virtual-display run drew a UI without any
   text.
4. The data grid takes paged sources, not a windowed one; `VirtualList`
   instead.
5. Pleasant: the fastest spike to write, the best numbers on the owner's
   machine, no cgo, quick builds, documentation written for AI tools.

Qt via miqt:
1. QScintilla: no pkg-config file in nixpkgs, headers under `Qsci/`, then
   a binding generated against QScintilla 2.13 that does not compile
   against 2.14 (`bytesAsText`); dropped for `QPlainTextEdit` (about 20
   minutes).
2. Names: generated overload numbers and enum constants; constant
   grepping of the generated sources.
3. Build time: four minutes of C++ on the first build, 17 s links after.
4. Frame accounting needs a `QApplication::notify` override, and a
   scroll-test bug of mine (a scroll value set to its current value
   schedules no paint) took a run to find.
5. Pleasant: the table, header, splitter, shortcuts, text selection,
   context menu and resize all worked with no code; the model's pull
   `data()` is the natural shape for a windowed View.

Not spiked, not first-hand: GTK 4 through gotk4 would share Qt's "toolkit
gives everything" side with slower cgo builds (read: gotk4's own README
warns of long compile times) and thin Go bindings for GtkSourceView and VTE;
unison's API is a retained widget tree similar in spirit to Qt (read).

### Judgement: which is least painful to live with

For a long-lived, text-heavy desktop application maintained mostly by one
person with AI help, **Qt through miqt would be the least painful to live
with, if the owner's machine shows it smooth**, and that differs from the
performance winner so far (go-gui). Qt gives, finished and stable for
decades, most of what klados would otherwise write and keep alive itself:
the table with resizable columns, text with fontconfig fallback, IME,
selection and context menus, shortcuts, splitters, accessibility, portal
dialogs, Windows and macOS. AI assistants know Qt's C++ API very well, and
miqt's names map to it once you know the numbering. Its worst day: a
nixpkgs bump moves Qt or a Qt library out of step with miqt's generated
bindings and the C++ build breaks (it happened today with QScintilla), or a
cgo callback misbehaves and the crash is in C++; plus 4-minute clean builds,
a C++ toolchain for every target, LGPL obligations, and no browser build
(serve keeps the Svelte frontend or goes).

go-gui is the most pleasant to write and the fastest on this machine, but
its worst day is the one that cannot be patched locally: a breaking release
every few weeks, or the one author stopping, with a code base too large to
take over. Gio is the safest Go-drawn base and the most work: every widget
is klados' to write, and its text rendering is the wrong shape for these
screens.

What a spike cannot tell: how Qt's CPU raster path holds up at 3840x2160
on the owner's machine (the next measurement); how miqt's Go-to-C++
object ownership behaves over months of real code (leaks, use-after-free in
callbacks); how often nixpkgs and miqt drift apart; whether AI assistance
stays accurate on miqt's naming at scale; how each toolkit's accessibility
works with Orca; and what the plugin story costs on any of them.

## klados serve and the browser

Does a native UI mean two frontends? Only if the browser keeps the Svelte
one. Both spiked toolkits compile the same UI code to WebAssembly
(`GOOS=js GOARCH=wasm`) and draw it into a canvas, so one Go UI could serve
both, with real losses for the browser user.

**The targets, from source:**

| Toolkit | Browser target | How it renders and takes input | Accessibility in the browser |
|---|---|---|---|
| Gio | In core, a supported platform (`app/os_js.go`, `app/gl_js.go`, v0.10.3) | WebGL2, falling back to WebGL1, on one canvas; keyboard and IME through a hidden `<textarea>`; `navigator.clipboard`; `devicePixelRatio`; `requestAnimationFrame` pacing; the browser's context menu suppressed | None (no ARIA) |
| go-gui | In core (`gui/backend/web`, `gogui.js`); its showcase runs in the browser (https://go-gui-org.github.io/showcase/) | WebGL, `devicePixelRatio`, clipboard, IME clause handling | A hidden ARIA DOM tree mirroring its accessibility tree (`gui/backend/web/a11y.go`), incremental; untested with a screen reader |
| Fyne / BellUI | Fyne has a WebGL wasm target; BellUI's not checked | CPU-rasterized, uploaded to WebGL | No |
| Cogent Core | Web target; its own documentation site runs as a Cogent Core wasm app | WebGPU/WebGL composite of CPU rasterizing | No |
| unison | None | | |
| gogpu/ui | A browser backend in gogpu/wgpu under a build tag (claim, not checked) | WebGPU | No |
| cimgui-go | None in Go (only through Ebitengine's wasm) | | No |
| Qt 6 (miqt), spiked | None for Go: Qt for WebAssembly is a C++/Emscripten build, and a cgo binding cannot target `GOOS=js` (or wasip1). A Qt desktop UI therefore means option 1 (keep the Svelte frontend for serve) or option 3 (drop serve) below | | Qt's own AT-SPI on the desktop only |
| GTK 4 | GTK's Broadway (HTML5 over a socket) exists, not through gotk4 in a browser tab | | |

Maturity: Gio's wasm target is as old as the toolkit and used for its own
demos; no large app is known to ship on it. go-gui's is months old like the
rest of it.

**Size, measured** (stripped `-ldflags=-s -w`, Go 1.26.11;
`spikes/nativeui/verify/wasmsize.sh`; the proxies `gio/wasmsize` and
`gogui/wasmsize` use the spikes' widgets over 100,000 synthetic rows plus
klados' realtime types and protobuf messages, since the browser cannot run
the engine):

| Build | Raw | gzip -9 | brotli -11 |
|---|---|---|---|
| Gio UI proxy with klados types | 26.7 MB | 6.4 MB | 4.3 MB |
| go-gui UI proxy with klados types | 33.6 MB | 7.4 MB | 5.2 MB |
| Gio UI proxy alone | 12.0 MB | 3.5 MB | |
| Today's Svelte frontend, every chunk (`frontend/dist` JS and CSS) | 6.3 MB | 1.4 MB | |

`internal/realtime` alone drags in k8s apimachinery (74 packages of
`k8s.io`, CEL and protobuf code), about 14 MB of the Gio build: a browser
client would want a light package of the wire types. The Svelte bundle is
split and loaded lazily; a Go wasm module is one download that must also be
compiled before the first frame. Load time was not measured.

**What a browser user loses against the DOM frontend:** browser find
(Ctrl+F does not see canvas text); selecting and copying arbitrary text
(only inside the toolkit's own text widgets); screen readers (Gio: nothing;
go-gui: its ARIA mirror); links (middle-click, open in new tab, link
preview); the browser's own context menu (both suppress it); shortcuts the
browser keeps (Ctrl+W, Ctrl+T, Ctrl+N, Ctrl+L, F5 are never delivered);
browser zoom and text-size settings; pop-out windows (one canvas per page;
a pop-out is another tab loading the whole module again, with its own
Session). IME goes through a hidden textarea in both and works, with the
usual canvas-IME rough edges (candidate window placement). HiDPI works
(`devicePixelRatio`). Clipboard reads need the browser's permission prompt.

**The seam it needs.** In the desktop app the UI calls `realtime.Views` and
`realtime.Objects` in process; in a browser the same code must reach them
over the Session protocol (Connect bidi over WebSocket). The UI should be
written against a small asynchronous data interface, not `realtime.View`
itself, because a remote window is not synchronous: the spikes' `core.Table`
and `core.Rows` already have that shape (ask for a window, draw what is
there, get notified). Two implementations: the in-process one (what
`core.Table` is) and a remote client that speaks the Session protocol
(OpenView, window updates, credits and acks, anchors, object watches,
topics, reconnect). What exists in Go today: the generated messages and
Connect clients (`gen/`, compiles to wasm), and
`internal/realtime/transport.NewClientTransport`, Connect over WebSocket with
`coder/websocket`, which supports the browser but fails to compile there on
two `DialOptions` fields (headers and HTTP client; the browser sends the
cookie itself), a small build-tagged change. The client state machine exists
only in TypeScript (`frontend/src/lib/realtime`, about 4,000 lines); the Go
side has the server (`internal/realtime/session`) and a test harness
(`internal/realtime/engine/harness_test.go`). A Go remote implementation:
roughly 2,000 to 3,000 lines plus tests, two to four weeks, plus a wire-types
package so the wasm build does not link the engine's dependencies. The
other RPCs (config, logs, exec, port-forward) need the same split.

**The owner's options:**

1. **Two frontends**: native on the desktop, the Svelte app kept for
   `klados serve`. Every feature twice, or serve frozen at today's
   features; plugin UIs twice. Browser users keep everything the DOM gives.
   The highest ongoing cost.
2. **One Go UI, native and wasm**: one codebase. Costs the remote
   implementation above, a wire-types package, a 4–7 MB compressed first
   load, and the browser losses listed (find, selection, links, browser
   shortcuts; accessibility only as good as go-gui's ARIA mirror, none with
   Gio). Plugins get one story (the declarative one) for both.
3. **Native only**: serve dropped or reduced to the API (for automation or a
   later client). The cheapest native path; loses remote hosting, which is
   experimental and ranks second.
4. **Stay on the webview for both**: no UI rewrite; desktop performance
   through the `dmabuf-nosync` path and the list engine work already done;
   keeps the WebKitGTK/NVIDIA/Wayland exposure and the webview's
   performance ceiling.

With the desktop app primary and serve experimental, options 2 and 3 are the
coherent native paths and 4 the cheap one; 1 doubles the UI work
indefinitely.

## What would be lost

The frontend is about 33,000 lines in `frontend/src` (132 Svelte
components) plus 3,000 in `packages/ui`. Each piece below has no drop-in
native equivalent; sizes are rough new Go code per toolkit.

| Piece (today) | Gio | go-gui |
|---|---|---|
| Virtual table: sticky header, pinned columns, resize, reorder, multi-select, context menu, renderers (badge, age, progress, containers), anchored windows (TanStack Virtual + ViewList) | 4–6k lines | 3–5k (VirtualList base; the data grid does not take a windowed source) |
| YAML editor: highlighting, schema completion, lint, diff/merge, search (CodeMirror 6 + codemirror-json-schema + yaml completion) | 6–10k on gvcode + chroma; schema completion ported from TypeScript | 6–10k on go-edit, if it holds up |
| Terminal (xterm.js + webgl, search, links, clipboard) | 3–5k on charmbracelet/x/vt | 1–3k integrating go-term, if it holds up |
| Log viewer (virtualised, ANSI colour, search, wrap, follow, download) | 2–3k | 2–3k |
| Charts and sparklines (metrics) | 1–2k | <1k (go-charts) |
| Rich tooltips, popovers, context menus, command palette, toasts | 2–4k | 1–2k (it has menus, tooltips, command examples) |
| Theming (Tailwind tokens, light/dark, plugin theming) | 1–2k | <1k |
| Everything else: routes, sidebar, tabs, drawers, detail pages, forms, settings, port-forward, Helm, plugin management, pop-out windows | the bulk: 15–25k | 12–20k |
| CEL column rendering | nothing to port: cells are computed in Go (cel-go in the realtime Projector) since the old list pipeline was removed | same |

Also lost: the DOM-based web deployment (see "klados serve and the
browser"), the frontend test suite (Vitest/Testing Library; Gio has no test
harness worth the name, go-gui has `NewTestWindow`), browser devtools, and
every plugin UI written as Svelte.

## Shape of a real migration

Staged, so the webview and the native UI live side by side:

1. **Native list window as a pop-out.** The engine is already in process; a
   native window per list (the spike, finished: anchoring, column
   management, row menu, plugin columns as text) opened from the webview app.
   Measures real use on the owner's machine. 1–2 months.
2. **Native shell, webview panes.** Native sidebar, tabs and list pages;
   detail pages, editor, terminal and plugin UIs stay in WebKitGTK views
   embedded per pane. On Linux this needs a toolkit that can host a native
   child surface (Gio cannot today; go-gui's webview is reported to open a separate window), so in
   practice this stage stays two windows or waits for toolkit support.
3. **Native editor, terminal, logs**, one at a time, each behind a setting,
   as the list engine was. 2–4 months.
4. **Plugins**: a declarative UI schema (sidebar entries, detail tabs,
   overview fields, columns, context menu items, status widgets, the slots
   of `docs/PLUGIN_ARCHITECTURE.md`) rendered natively from the Wasm half;
   the JS UI path kept in the webview until plugins move. Arbitrary plugin
   drawing either dropped or a later Wasm draw-op API.
5. **Remove the webview** from the desktop build; `klados serve` keeps the
   SPA or is retired.

Total: roughly 6–12 months for one person at the pace this codebase was
built, the table and editor being the long poles, accessibility unsolved.

## Risks specific to this machine

- **Explicit sync on NVIDIA Wayland.** The earlier Error 71 came from GTK 3
  committing on a surface egl-wayland had put on explicit sync without an
  acquire point (NVIDIA/egl-wayland#179). Gio and go-gui present only
  through `eglSwapBuffers` on their own `wl_surface`, so the mix that failed
  is absent; that is an inference from their code paths, not a test. If it
  fails: `__NV_DISABLE_EXPLICIT_SYNC=1`, or Gio built with
  `SPIKE_GIO_TAGS=noopengl` (Vulkan WSI, where the driver handles sync).
  Two EGL Wayland platforms are installed and egl-wayland2 1.0.2
  (`09_nvidia_wayland2.json`) is loaded before egl-wayland 1.1.24
  (`10_nvidia_wayland.json`); experiment 3 swaps them.
- **Frame pacing on NVIDIA Wayland.** Gio paces by frame callbacks with
  swap interval 0 and got 30 fps on EGL; go-gui (EGL, its own throttling)
  got 60. The cause is open (section "The owner's runs").
- **go-gui on Wayland loads libdecor**, whose GTK plugin brings GTK 3 into
  the process for decorations (cairo, not GL); it logged a harmless
  `Gdk-CRITICAL` under Weston. Hyprland draws no decorations, so libdecor may
  be in play there too.
- **NixOS library lookup.** purego binaries (go-gui) find no
  libwayland/libEGL/libxkbcommon by soname without `LD_LIBRARY_PATH`; cgo
  binaries (Gio) link them but dlopen libGLESv2 and libvulkan. The spike
  flake handles both; a packaged app needs a wrapper (`makeWrapper` with
  `--prefix LD_LIBRARY_PATH`) or patchelf'd RUNPATH. Fonts: go-gui scans
  `XDG_DATA_DIRS` (on this machine `/etc/profiles/per-user/vilsol/share/fonts`
  is found), so a packaged go-gui app should ship or depend on fonts.
- **Two 4K monitors at scale 1**: scale 1 is the easy case; moving a
  window between outputs and per-output scale were not tested (one virtual
  output here).

## Sources

Checked 14 December 2026 against proxy.golang.org (versions and dates),
the repositories at these revisions, and GitHub for activity:

- Gio: https://git.sr.ht/~eliasnaur/gio v0.10.3 (6cc1cf3, 28 Sep 2026): `app/os_unix.go`, `app/os_wayland.go` (EGL then Vulkan), `app/os_x11.go` (`vulkanBuggy`), `gpu/path.go`, `text/gotext.go`, `io/input/key.go`, `app/internal/ibus/ibus.go`, `gpu/headless`. gio-x https://git.sr.ht/~whereswaldon/gio-x v0.10.3. gvcode https://github.com/oligo/gvcode v0.8.2. gio-plugins https://github.com/gioui-plugins/gio-plugins v0.10.3.0. Tailscale Android left Gio on 2024-04-17 ("rip android_legacy").
- go-gui: https://github.com/go-gui-org/go-gui v0.101.0 and HEAD 0cb3312 (14 Dec 2026): `gui/backend/gl/egl_linux.go`, `renderer_env.go`, `runapp_x11.go`, `gui/view_virtual_list*.go`, `gui/datagrid/data_source.go`, `llms.txt`, `docs/dx-cheat-sheet.md`; go-glyph v1.31.0 `discover_linux.go` (font scan). MIT.
- unison: https://github.com/richardwilkes/unison v0.127.0, canvas https://github.com/richardwilkes/canvas v0.3.2 (MPL-2.0); GCS https://github.com/richardwilkes/gcs.
- BellUI: https://github.com/belluikit/bellui v1.17.0 (`docs/webgpu.md`, `ACCESSIBILITY.md`, `webview/host_offscreen_linux.go`, issue #113).
- gogpu: https://github.com/gogpu/ui v0.1.56, gogpu/wgpu v0.35.7, gogpu/gg v0.52.9 (issues #331, #332, #622).
- Fyne: https://github.com/fyne-io/fyne v2.8.4 (`internal/driver/glfw/accessibility_notdarwin.go`, `dialog/file_xdg_flatpak.go`).
- Cogent Core: https://github.com/cogentcore/core v0.5.63 (`paint/renderers/renderers_notjs.go`, `text/terminal`); https://github.com/oliverbestmann/webgpu v1.38.1.
- cimgui-go https://github.com/AllenDang/cimgui-go v1.6.1; giu v0.15.0; Ebitengine v2.10.7 (`internal/glfw/x11_*_linbsd.go`); guigui v0.1.0; ebitenui v0.7.3; go-webgpu/webgpu v0.6.0; miqt v0.15.0; gotk4 v0.4.1; puregotk (codeberg.org/puregotk/puregotk); Viva https://github.com/vivaui/viva v0.7.0 (`docs/conformance.md`); charmbracelet/x/vt v0.1.2; go-text/typesetting v0.3.5 and issue #316; purego-cef v0.15.0; energye/energy v3.0.17; accesskit-c https://github.com/AccessKit/accesskit-c.
- Owner's runs and follow-up: Gio `app/os_wayland.go` (`draw`, `gio_onFrameDone`), `app/egl_wayland.go:53` (`EnableVSync(false)`), `internal/egl/egl.go` (`eglSwapInterval`), `app/os_js.go`, `app/gl_js.go`, `text/lru.go` (cache of 1000); go-gui `gui/backend/gl/wayland_linux.go` (`resize`, `newWaylandBackend`, `applyConfigure`), `gui/window_event.go` (`handleResizedEvent`), `gui/view_virtual_list_build.go` (overscan, keys), `gui/backend/web/a11y.go`; NVIDIA frame-callback pacing report https://forums.developer.nvidia.com/t/vulkan-wayland-vkqueuepresentkhr-waits-for-gpu-to-finish/302203.
- NVIDIA explicit sync: https://github.com/NVIDIA/egl-wayland/issues/179, https://bugs.webkit.org/show_bug.cgi?id=280210, and `docs/audit/ui-perf-investigation.md`.

## Owner's results on the real machine, and where it leaves the choice (2026-12-15)

Measured by the owner with `SPIKE_SCROLLTEST=40` at 3840×2160, scale 1, Wayland (Hyprland), NVIDIA, with the corrected readout in all three spikes (presented frames; build and submit timed separately):

| | go-gui | Qt 6 Widgets (miqt) | Gio (EGL) |
|---|---|---|---|
| build, avg / p95 / max (ms) | 2.52 / 3.25 / 8.13 | 10.50 / 11.70 / 21.74 | 2.89 / 3.46 / 19.08 |
| submit, avg (ms) | 3.23 | 5.61 | 12.13 |
| frame interval, avg / p95 / max (ms) | 16.77 / 18.15 / 33.88 | 16.22 / 17.67 / 30.73 | 30.58 / 33.58 / 49.90 |
| dropped frames of 4,999 | 9 | 5 | 4,173 |
| allocated per frame (KB) | 2,955 | 1,956 | 6,907 |
| View windows per second | 60 | 118 | 35 |

Reading: go-gui and Qt both hold the 60 Hz refresh; Gio's EGL path misses every other one. go-gui spends about 5.8 ms of the 16.7 ms frame (build plus submit), Qt about 16.1 ms, because Qt Widgets paint the 4K window on the CPU (`widgets: raster`), so Qt has no headroom for richer rows. The Qt run with GPU compositing (`QT_WIDGETS_RHI=1`) and the Gio pacing experiments were not run; the owner saw no point after these results. By feel the owner ranks go-gui first ("super smooth", "basically instant" on long scrolls), Qt second, Gio third.

The owner's conclusion: **go-gui is the toolkit to continue with** if the native direction is pursued. That is a choice of toolkit for further experiments, not a decision to migrate. What it does not settle, and what a next spike would have to show: a YAML editor with highlighting, completion and diff on go-gui; a terminal; the plugin UI story; and how to live with go-gui's project risk (one main author, an API that breaks about every third release, two toolkit bugs hit in one day of spike work, both patched locally), for which the plan is a pinned fork.

## The editor on go-gui

Built 15 December 2026 on branch `worktree-agent-aea94127e9e3d8a10`. Code,
run commands, every measured number and the full list of limits are in
`spikes/nativeui/editor/README.md`. This section covers the design and the
verdict.

### What exists

There is a YAML editor for klados built on go-gui. You pick an object from the
fake cluster (Pods, Deployments, ConfigMaps, Secrets). It is read through the
real raw path (`ResourceService.GetResourceRaw`, in process). You edit it with
highlighting, schema completion, diagnostics and hover, and save it through
the real raw replace (`UpdateResourceRaw`). The conflict flow is the
product's:

- Save loses to a change at the source.
- The banner shows both resourceVersions and the changed fields.
- Refresh keeps your text, moves only its `metadata.resourceVersion`, and
  opens the side-by-side diff.
- Apply saves against the new version.

A Secret's values come from the API server, never from the realtime cache
(a test checks that the cache's copy is blanked while the editor's is not).
Nothing logs object contents. With `--big 20` the same editor opens a 20 MB
YAML file.

All six milestones are working. Two parts are partial:

- IME: implemented against go-gui's API but never exercised. Nothing here runs
  an input method.
- The editing helpers: auto-indent, Tab and Shift+Tab, comments, auto-close,
  move line, multiple cursors and search/replace are done. Folding and word
  wrap are not.

Verified without the owner's screen:

- Unit, property, golden and fuzz tests, with `-race`.
- go-gui's test window: real key, char and clipboard events through the widget.
- A scripted Xvfb session with 14 screenshots: open, type, auto-indent, undo,
  selection, search, conflict, Refresh into the diff, Apply, key and value
  completion, a diagnostic and its hover, field hover
  (`spikes/nativeui/screenshots/editor-*.png`).
- The 20 MB scroll and typing test under Xvfb.
- A native Wayland client of a headless Weston (`editor-wayland.png`).

### Design, and why

| Layer | Module | Lines (code / tests) | Depends on |
|---|---|---|---|
| Core: document, selections, undo, commands, YAML helpers, search, viewport math, completion popup model, session, background lint | `editor` | 1,439 / 695 | uniseg |
| Text: persistent rope, line index, graphemes, display columns, words | `editor/text` | 586 / 524 | uniseg |
| Tokeniser and structure (key path, siblings, documents) | `editor/yamlsyn` | 742 / 350 | — |
| Schema completion, hover, validation | `editor/schema` | 531 / 247 | yaml.v3 |
| Line and intra-line diff | `editor/diff` | 241 / 129 | — |
| go-gui widget: canvases, input, popups, search bar, diff view | `editor/gogui` | 1,625 / 192 | go-gui |
| klados integration (`objedit`) and the demo window | `editor/demo` | 1,047 / 215 | klados, spike core |

That is about 3,500 lines of toolkit-agnostic core, 1,600 of go-gui code and
1,000 of klados wiring, plus 2,300 lines of tests. Line counts are non-blank,
non-comment Go. The spike core gained 70 lines: OpenAPI serving and
accessors.

**Buffer: a persistent B-tree rope.** Leaves hold up to 2 KB and never split
a UTF-8 sequence. Nodes carry byte and newline counts. An edit copies
O(log n) nodes and leaves the old version intact. It was measured against a
gap buffer with a newline index on a 20 MB file:

| | rope | gap buffer |
|---|---|---|
| One keystroke in the middle | 0.7–2.6 µs | 113–396 µs |
| An edit anywhere | 4–11 µs | 0.8–1.8 ms |
| A version kept for undo or a background reader | 4–8 µs, 6 KB | 3–6 ms, 20 MB |
| A frame's 80 lines | 38–58 µs | 5–22 µs |
| Open | 0.6–2.2 ms (leaves share the file's string) | 14–23 ms |

The deciding row is the snapshot. Undo keeps whole versions (no inverse
operations to get wrong). Search counting and validation run on goroutines
over an immutable version while typing continues; with a gap buffer each of
those is a 20 MB copy. A piece table would give cheap snapshots too, but it
needs a tree of pieces for the same line-index performance, which is the rope
again with an extra indirection. Positions are byte offsets. Grapheme
clusters (uniseg) drive motion and deletion. Display columns count tabs and
wide characters, and drawing measures non-ASCII lines through the font, so
emoji, combining marks and CJK keep the caret aligned. Multiple cursors cost
nothing extra: every command is a transaction over a sorted selection list,
so the model supports them, and the widget exposes Alt+click and Ctrl+D.

**Tokeniser: hand-written, incremental, line-based.** The only state between
lines fits in a uint32: inside a block scalar with its parent's column,
inside a quoted string, flow depth. After an edit the highlighter re-lexes
from the edited line and stops when a line's start state equals the one
stored before the edit. Typing inside a line re-lexes about one line. Work is
on demand up to the last visible line, within 3 ms per frame, so an edit that
changes every following line (an opening quote) re-lexes only the screen.

- It runs at 280–300 MB/s (a whole 20 MB file in 70 ms, spread over frames).
- chroma's YAML lexer, which go-edit uses, runs at 1–4 MB/s (5–21 s) with no
  incremental mode.
- tree-sitter was not used: the Go bindings are cgo (smacker/go-tree-sitter),
  and go-gui's main appeal is building without cgo. A pure-Go tree-sitter
  runtime would also need tree-sitter-yaml's external scanner, which is C.
  None was evaluated.

The same lexer answers the structural questions completion needs (the key
path at the cursor, sibling keys, indentless sequences, document boundaries)
from the lines themselves. A real parse (yaml.v3) runs only in the
background validator.

**Completion and validation use klados' own schema.** The demo calls
`SchemaService.GetSchema`, the function behind the GetSchema RPC, in process:

- It fetches `/openapi/v3/api/v1` or `/openapi/v3/apis/<group>/<version>`, extracts
  the kind by `x-kubernetes-group-version-kind`, bundles the referenced
  definitions and rewrites `$ref`s.
- The fake cluster had no OpenAPI. The spike core now serves the real
  documents of a Kubernetes release embedded in client-go
  (`k8s.io/client-go/openapi/openapitest`) in front of it, so the backend
  code path is unchanged.
- The core's tests use that same output: `demo/objedit/fixtures_test.go`
  regenerates `editor/schema/testdata/*.schema.json` from the service and
  fails if they drift.

From the schema the core offers:

- Keys valid at the cursor that the mapping does not have yet, required ones
  first, with type (`[]Container`, `map[string]string`, `int-or-string`) and
  description.
- Enum values and booleans in a value position.
- The field's path, type and description on hover.
- Diagnostics with ranges: YAML syntax errors, wrong types (int-or-string
  and Quantity's `oneOf` understood), enum violations, missing required
  fields, duplicate keys, and unknown fields as warnings.

Validation runs on a goroutine after each edit, and a result is applied only
if the text has not changed since (0.2 ms for a Pod).

### What go-gui provided and what was built

go-gui provided:

- The window and its Wayland and X11 backends.
- A `DrawCanvas` with cached tessellation, text drawing through its glyph
  atlas, and a text measurer.
- Focus and key and char events with modifiers.
- IME plumbing: `AcceptsTextInput`, preedit state, the candidate rectangle,
  commit through `OnChar`.
- Clipboard, mouse lock for drags, cursor shapes.
- `Input` and `Button` for the search bar, `VirtualList` for the object list.
- A test window that injects real events, and a CPU renderer for screenshots.

Built on top: everything an editor is. That is text layout on the canvas,
gutter, selection and caret drawing, scrolling and scrollbars, hit testing,
click counting, completion popup, tooltip and the diff view.

No new go-gui patch was needed; the demo uses the two the list spike carries.
The one design surprise: a canvas draws all of its text after all of its
shapes, whatever the call order. Nothing can cover text within one canvas. So
the gutter is a second canvas, and popups and the IME preedit are a third,
stacked above the text. Text scrolled under the left edge is clipped by hand.
The other workarounds and the complete list of go-gui APIs the widget touches
are in the README ("go-gui: version, surface, patches"). go-edit (the same
organisation's editor) was read for how go-gui's IME and mouse-lock APIs are
meant to be used, but it is pinned to go-gui v0.88.1. Its buffer and chroma
highlighter would not have met the 20 MB targets.

### Against the current CodeMirror editor, feature by feature

| Feature | Today (CodeMirror 6) | Native now | Effort to finish |
|---|---|---|---|
| Syntax highlighting | lang-yaml, One Dark | Done (incremental, One Dark colours) | — |
| Line numbers, active line | Yes | Done | — |
| Undo/redo with grouping | history() | Done (pause and adjacency grouping; whole-version snapshots) | — |
| Cursor motion, selection, double/triple click, drag | Yes | Done (grapheme-aware, goal column, smart Home) | Autoscroll while the pointer rests outside: 0.5 d |
| Multiple cursors | Ctrl+D, Alt+click | Done | — |
| Clipboard | Yes, plus primary selection on Linux | Ctrl+C/X/V done (line copy with no selection); no middle-click primary paste | 1–2 d, needs go-gui primary-selection support (not checked) |
| Auto-close brackets and quotes | closeBrackets | Done | — |
| Tab / Shift+Tab (indentMore/indentLess) | Yes | Done | — |
| Auto-indent on Enter | lang-yaml | Done (key:, block scalars, `- ` items) | — |
| Toggle comment, delete line, move line | Yes | Done | — |
| Search panel: case, regexp, whole word, replace, replace all, select all matches | search() | Done; counting in the background | Highlight-as-you-type tuning: 0.5 d |
| Schema key completion with descriptions | codemirror-yaml-completion (+ fuzzy) | Done (prefix, substring, subsequence) | — |
| Enum and boolean value completion | codemirror-json-schema | Done | — |
| Schema hover | yamlSchemaHover | Done | Links in descriptions: 1 d |
| Lint: YAML errors and schema violations | yamlSchemaLinter | Done; only the first YAML syntax error, YAML 1.1 parser | Error recovery for several syntax errors: 1 w |
| Folding | foldGutter | Missing | 3–5 d (indent-based, from yamlsyn's structure) |
| Word wrap toggle | Yes | Missing | 1–2 w (the viewport assumes one row per line) |
| Rainbow indent guides | Yes | Missing | 1 d |
| Hide managedFields | Yes | Done (demo) | — |
| Edit / Save / Cancel, Format | Yes | Done (Format loses comments, as today's does) | — |
| Review changes: split / unified | DiffView.svelte | Split done (intra-line spans, change navigation); unified missing | Unified: 1–2 d |
| Conflict banner, Refresh, Apply | Yes | Done; Refresh edits only the resourceVersion line instead of re-serialising the document | — |
| Copy all / Export buttons | Yes | Missing (Ctrl+C after Ctrl+A works) | 1 d (export needs go-gui's zenity/kdialog dialog) |
| Unsaved-edit guard | trackUnsavedEdits | Partial (dirty state; the demo refuses to switch objects) | 1 d with the app's navigation |
| IME | Browser | Wired to go-gui's text-input-v3 / IBus path; **not exercised**; no surrounding text | 2–3 d once tested on Hyprland with fcitx5 |
| Accessibility (screen readers read the text) | contenteditable | Role and label only | 2–4 w, and depends on go-gui exposing an AT-SPI text interface (not checked) |
| Context menu | Browser's | Missing | 1–2 d |
| Bidi / RTL text | Yes | Missing | Large; go-text's bidi is itself incomplete (#316) |
| Large files | CodeMirror is fine to a few MB | 20 MB opens in about 1 ms and types at µs per key; validation off above 4 MB | — |

Summary: about 20 features done, 4 partial (clipboard, lint, unsaved guard,
IME), 8 missing (folding, wrap, indent guides, unified diff,
copy/export buttons, context menu, accessibility, bidi).

### Owner's run on the real machine (2026-12-15, 4K, 20 MB file)

`SPIKE_EDITOR_TEST=1 SPIKE_EDITOR_ARGS="--big 20" mise run spike:editor`:

| | Result |
|---|---|
| Open | 20,972,544 bytes and 572,628 lines in 1.7 ms, 2.7 MB heap |
| Vertical scroll | 2,004 frames; build avg 1.64, p95 2.20, max 3.75 ms; submit avg 2.71, max 5.28 ms; interval avg 16.67 ms; 0 dropped |
| Horizontal scroll | 42 frames; build avg 1.03, max 2.23 ms; submit avg 1.58, max 3.84 ms; 0 dropped |
| Typing | 300 frames; build avg 0.76, max 1.22 ms; submit avg 2.67, max 4.37 ms; 0 dropped |
| Keystroke | avg 0.02, p95 0.03, max 0.33 ms over 300 keystrokes in a 572,638-line document |

The owner's comment: "It is insanely smooth." IME remains untested.

### Revised estimate

The earlier guess was 6–10k new lines for a production editor on go-gui.
About 5,700 lines (plus 2,300 of tests) now do most of what the current
editor does, and do it on 20 MB files. To production quality:

- Folding, wrap, unified diff, indent guides, buttons, context menu, links,
  autoscroll and caret blink: 3–4 weeks.
- Syntax-error recovery: about 1 week.
- IME validation and fixes on the owner's machine: about 1 week.
- Hardening, and moving the core and widget into the app behind a setting:
  2–3 weeks.

Total: **6–10 weeks for one person**, giving roughly 8–10k lines.
Accessibility is open-ended on top of that, because it depends on what
go-gui's accessibility backends can carry (text content, caret, selection).

### Does the editor make a native klados realistic?

Yes: the editor is no longer the long pole it was assumed to be.

- **The design held up.** The hard parts of an editor (buffer, undo,
  incremental highlighting, completion, validation, diff) live in a core with
  no toolkit in it, and none of them was hard to fit to go-gui. The go-gui
  layer is about 1,600 lines that draw and map events. If go-gui went away,
  that is what would be rewritten for another toolkit.
- **Performance is not a concern on the CPU side.** A frame's build stays
  around 1 ms under software rendering while scrolling 20 MB with all-new
  text every frame. Keystrokes cost tens of microseconds.
- **go-gui needed no patch for this,** but it imposed one structural
  workaround (text always on top within a canvas).

What would change the answer:

- **IME on Hyprland.** go-gui's Wayland path has no surrounding text, and
  nobody has typed CJK into this yet.
- **Accessibility.** There is no answer yet for exposing the editor's text to
  a screen reader.
- **go-gui's API churn.** The widget surface listed in the README is what a
  breaking release would hit.

What I would want to know next, in order:

1. The owner's numbers: `SPIKE_EDITOR_TEST=1 SPIKE_EDITOR_ARGS="--big 20"
   mise run spike:editor` at 4K on the RTX 2080 Ti, plus an afternoon of real
   editing in `mise run spike:editor`.
2. An IME check with fcitx5 under Hyprland.
3. **The terminal**, the other large unknown. The same pattern should carry:
   charmbracelet/x/vt as a toolkit-agnostic core (damage tracking,
   scrollback) drawn on a go-gui `DrawCanvas`, with the canvas text cost
   measured on a full 4K screen of changing cells. go-gui's own go-term
   should be read first, as go-edit was here. Its value is the grid renderer
   (`TextStyle.CellWidth`/`CellHeight` and the built-in box-drawing glyphs
   exist for it), not necessarily its core.
4. Whether go-gui's AT-SPI backend can expose a custom text widget's
   contents. That decides whether accessibility is a fork patch or a rewrite.

## The terminal on go-gui

Built 15 December 2026 on branch `worktree-agent-af0f8512b6f9a6759`. Code,
run commands, keys, every measured number and the limits are in
`spikes/nativeui/terminal/README.md`. This section covers the design, the
library decision and the verdict.

### What exists

A terminal and a log viewer for klados on go-gui, wired to klados in
process:

- **Exec.** A shell in a pod of the fake cluster, through klados' real exec
  path: `ExecService` → `internal/exec.Manager` → client-go's SPDY executor
  → the fake API server's `/exec` → a PTY. The fake cluster had no exec;
  `spikes/nativeui/core/podstreams` adds it (SPDY, remote command protocol
  v4), running the system's bash, zsh or sh with a throwaway HOME and no rc
  files, so the owner can run vim, htop, less and tmux through it. Input,
  output and resize use the frames the WebSocket route uses today, through
  an in-memory `Conn` (`demo/kconn`).
- **Logs.** The pod's logs through `LogService` → `internal/logs.Streamer`
  → the fake `/log` (also new in `podstreams`: history, follow, tailLines,
  timestamps, previous), into the native log view: a million lines with
  follow, filter, search, wrap, timestamps, level colours, selection.

All six milestones are reached; IME and accessibility are the partial
parts, as in the editor.

Verified without the owner's screen:

- A conformance corpus of 77 cases, screens from tmux 3.6a as an
  independent oracle (13 hand overrides where xterm and tmux differ, each
  explained), and 13 recordings of vim, less, htop, nested tmux, a shell and
  seven vttest screens, compared on tmux's final screen.
- Unit, property and fuzz tests with `-race` (two fuzzers; they found two
  wide-character bugs, fixed).
- The widgets through go-gui's test window, with pixels from the CPU
  renderer.
- klados integration: echo through exec, a real shell with resize, logs
  with follow and tailLines.
- An Xvfb session with 14 screenshots (`spikes/nativeui/screenshots/terminal-*.png`):
  colours and Unicode, vim with a split, htop, less with search, the
  scrollback, selection, bracketed paste, search, resize, and the logs tab
  following, filtered, searched and wrapped.
- The scripted `TERMTEST` run under Xvfb (numbers below).

### Design, and why

| Layer | Module | Lines (code / tests) | Depends on |
|---|---|---|---|
| Parser | `terminal/vtparse` | 413 / 147 | — |
| Emulator: screen, modes, scrollback, reflow, selection, search, damage, input encoding | `terminal` | 3,049 / 599 | uniseg |
| Log view: store, filter, search, view model, selection, level colours | `terminal/logview` | 995 / 274 | the emulator's cells and SGR |
| go-gui widgets: `Terminal`, `LogView`, shared cell painter, search bar | `terminal/gogui` | 1,688 / 220 | go-gui |
| klados wiring (`kconn`) and the demo window, `TERMTEST` | `terminal/demo` | 777 / 156 | klados |
| Fake cluster exec and logs | `core/podstreams` | 369 / (tested through `kconn`) | klados, creack/pty |
| Evidence: corpus tools, comparison | `terminal/internal`, `terminal/compare` | 484 / 324 | cvt, go-term |

About 4,450 lines of toolkit-agnostic core, 1,700 of go-gui code and 1,150
of klados wiring and fake-cluster support. Line counts are non-blank,
non-comment Go.

**Our own emulator, chosen on evidence.** The editor section expected
charmbracelet/x/vt as the core. It is now charm.land/cvt v1.0.0. It was
measured against go-term v0.21.0 (go-gui's own terminal) and this core,
on the same corpus, recordings and benchmarks (`terminal/compare`):

| | this core | cvt | go-term |
|---|---|---|---|
| Corpus, screen right (77 / the 64 tmux-only) | **77 / 64** | 66 / 54 | 72 / 61 |
| Recorded sessions (13) | **11** (2 explained) | 9 | 10 |
| Throughput ASCII / SGR / Unicode / full-screen, 200x50 (MB/s) | **80 / 90 / 43 / 180** | 37 / 47 / 35 / 82 | 64 / 86 / 25 / 82 |
| Same at 480x135 (4K) | 54 / 59 / **38 / 178** | 40 / 44 / 19 / 75 | **62 / 68** / 16 / 64 |
| 100,000 scrollback lines | **25 MB** | 1,360 MB | — |
| Reflow, any byte stream in, toolkit-free | yes, yes, yes | no, yes, yes | yes, no, no |

cvt gets basic sequences wrong (ED 1, IND, NEL, IRM, DECALN, SCOSC, C0
inside CSI), has no reflow and keeps 14 KB per scrollback line. go-term is
the most complete of the three, but its emulator is unexported, welded to
its widget, and it spawns its own PTY: it cannot be fed an exec stream
without forking 13,500 lines and cutting them apart. The core here is
3,450 lines, passes everything the other two pass, and is shaped for what
klados needs. go-term remained the reference for drawing on go-gui (cell
boxes for wide glyphs, per-cell drawing of non-ASCII), as go-edit was for
the editor.

**Parser.** Paul Williams' DEC state machine with UTF-8, colon
sub-parameters, bounded OSC and DCS strings, and one call per run of
printable ASCII. It allocates nothing per byte, survives any split of its
input (fuzzed), and leaves the screen semantics to the emulator.

**Scrollback stores logical lines, not rows.** A row that scrolls off is
appended to a `StyledLine`: the text, one grapheme per cell, plus style
runs (16 bytes per change of style instead of 16 per cell). Soft-wrapped
rows join into one line. Result: 262 bytes per coloured 120-column line
(a million lines would be 250 MB; the default bound is 100,000 lines or
64 MB). Rows are numbered absolutely and keep their number while output
pushes them up, so selections, search hits and a scrolled-back view stay
put as output continues. On resize only the screen is re-wrapped; the
scrollback's row counts are recomputed (100,000 lines in 0.7 ms per resize).
Growing the window pulls lines back from the scrollback, as xterm.js does.

**Damage and bands.** The emulator marks changed rows. The widget copies
only those under the terminal's lock (the reader goroutine keeps parsing
meanwhile) and draws rows in bands of 8, one `DrawCanvas` each, bumping
the version only of bands with changed rows. A line of shell output redraws
one or two bands. A full-screen program redraws all of them. One go-gui
fact limits the gain: a canvas re-emits its cached text commands every
frame, so damage saves the cell walk and the tessellation, not the text
submission. Synchronized output (mode 2026) holds the last frame until the
program's update is complete.

**Log view: an append-only store.** Text goes into 1 MB chunks that never
move. Each line is 24 bytes of index: offset, length, an optional
style-run slot, and the timestamp, parsed at ingest even after internal/logs'
`[container]` prefix. Filter and search run on goroutines over an immutable
prefix of the store. Lines that arrive later are checked as they come.
Wrapping is computed for the visible rows only, so nothing is O(lines) per
frame.

### What go-gui provided and what was built

go-gui provided the window, `DrawCanvas`, the glyph atlas with colour emoji
and CJK fallback, `TextStyle.EmojiBoxWidth` and `CellWidth` for grid cells,
built-in box-drawing glyphs, bold and italic typefaces, keys and chars with
modifiers, `OnAnyClick` (right and middle presses, for mouse reporting),
mouse lock for drags, the clipboard, the IME plumbing, `Input` and `Button`
for the search and filter bars, the test window and the CPU renderer.

Built on top: everything a terminal is. The emulator, the cell painter
(runs, wide cells, decorations, cursor shapes, selection and match
highlights), scrolling and the scrollbar, selection by mouse, mouse
reporting, wheel handling (program, alternate scroll, scrollback), links,
search, the cursor blink and the log viewer.

No go-gui patch was needed; the demo builds with the two the other spikes
carry. The go-gui findings:

- Cached canvases still re-emit their text each frame (above).
- The focused widget sees keys before the window's handler, so the host's
  shortcuts have to be left unconsumed by the terminal.
- There is one clipboard: no Linux primary selection, so middle click
  pastes the clipboard.
- There is no fontconfig. Under Xvfb, CJK and emoji needed Noto fonts on
  `XDG_DATA_DIRS`; with them, wide glyphs, ZWJ emoji and flags fill their
  two cells correctly.

### Numbers

**The core** (this machine, `GOMAXPROCS=6`): the parser alone runs at
about 2 GB/s on plain text and 370–480 MB/s on SGR-heavy text; the
emulator, as in the table above, at 54–180 MB/s depending on content and
width. Fuzzing:
400,000 parser and 560,000 emulator executions without failure after the
fixes.

**The log view at a million lines** (116 MB, `TestMillionLines`): ingest
0.18 s (638 MB/s) into 137 MB of heap; the last page in 0.17 ms; filter
`error` 108 ms; regexp search 161 ms; scrolling 500 wrapped rows and
building a page 1.3 ms. Through klados (`TERMTEST logs-load`), a million
lines of history crossed `internal/logs` in 0.28 s (408 MB/s). Today's
panel keeps 50,000 lines.

**`TERMTEST` under Xvfb** (1600x1000, 202x48 cells, llvmpipe; submit and
intervals measure the CPU rasteriser and mean nothing for a GPU; build,
parse, reflow and the log view's times carry over):

| Scenario | Result |
|---|---|
| throughput | 64 MB parsed in 1.06 s, 60.5 MB/s while rendering; build avg 2.69, p95 4.19 ms |
| throughput-exec | 17.2 of 64 MB arrived through internal/exec in 0.39 s; 47 MB dropped (below) |
| fullscreen | 600 frames of 202x48 new coloured cells; parse avg 0.07 ms; build avg 0.94, p95 2.62 ms |
| scrollback | 100,000 lines, 100 rows a frame to the top and back, 2,003 frames; build avg 2.02, p95 2.63 ms |
| resize | 120 reflows with 99,953 scrollback lines, avg 0.56, p95 0.76, max 0.83 ms; build avg 0.64 ms |
| logs-load | 1,012,565 lines, 113.7 MB through internal/logs in 0.28 s (408 MB/s); process heap 365 MB |
| logs-scroll | 1,013,174 lines, 1,012 rows a frame, 1,001 frames; build avg 1.61, p95 2.12 ms |
| logs-filter | filter 115 ms (111,346 lines), regexp search 186 ms (2,841 matches) |
| logs-follow | 2,000 lines appended per frame, 300 frames; build avg 1.45, p95 1.77 ms |

For scale: the editor built a frame in 0.8 ms under the same Xvfb setup and
in 1.6 ms on the owner's 4K screen. The build figures here are of the
same order, so a terminal at 4K should fit the frame as the editor did. The
owner's run will tell.

**A backend bug this surfaced: exec drops output.** `internal/exec`'s
output writer has a 256-chunk buffer and discards a chunk when it is full
(`exec stdout dropped (backpressure)`, debug level). In `TERMTEST
throughput-exec` and in `TestExecFastStreamLoss`, roughly two thirds of a
fast stream never reached the terminal: 4.6 of 16.8 MB arrived in the
test, 17–21 of 64 MB in three demo runs. Today's web terminal has the same writer, so `cat`
of a large file in a pod loses output now. The fix belongs in the backend:
block, or flow-control the WebSocket. Smaller backend findings:

- `CloseExecSession` does not end a running stream; the context it cancels
  is not the stream's.
- `internal/logs` puts the `[container]` prefix before the timestamp.

### Against today's terminal and logs panel, feature by feature

**Terminal** (today: xterm.js 6.0 with fit, webgl and clipboard addons; the
DOM renderer is in use, search and web-links are installed but not loaded):

| Feature | Today | Native now | Effort to finish |
|---|---|---|---|
| Colours (16, 256, true) and attributes | Yes | Done, plus double and curly underline, overline | — |
| Full-screen programs (vim, htop, less, tmux) | Yes | Done (recordings match tmux) | — |
| Wide characters, combining marks, emoji | Unicode 6 widths (no unicode11 addon) | Done: grapheme clusters, ZWJ emoji, flags | — |
| Scrollback | 10,000 lines | Done: 100,000 lines or 64 MB, reflowed on resize | — |
| Resize sent to the program | Yes | Done, with reflow | — |
| Copy (Ctrl+Shift+C; Ctrl+C with a selection) | Yes | Done; word, line and block selection | — |
| Paste (Ctrl+Shift+V, Shift+Insert) | Yes | Done, bracketed, with the end marker stripped; middle click pastes the clipboard | Primary selection: needs go-gui support |
| Mouse reporting | Yes | Done (X10, 1000/1002/1003, SGR, UTF-8, urxvt, wheel, alternate scroll) | — |
| Font size −/+ (8–24, shared with logs) | Yes | Done | — |
| Cursor blink | Yes | Done (DECSCUSR respected) | — |
| Clear | Button | Done | — |
| Font family, theme | 'monospace', xterm's default colours | go-gui's monospace alias, klados' palette | Settings: 1 d |
| Session-ended notice | Line and banner | Line only | 0.5 d (host UI) |
| Shell choice (bash, sh, zsh) | Buttons | Demo flag | 0.5 d (host UI) |
| Container choice (with init containers) | Combobox | kconn takes any; demo uses `app` | 0.5 d (host UI) |
| Several sessions as tabs | Yes | Several widgets work; the demo has one | 1–2 d (host UI) |
| Pop-out window | Yes | Missing | 2–3 d (go-gui's multi-window) |
| IME | Browser | Wired, not exercised | 2–3 d with fcitx5 on Hyprland |
| Accessibility | Screen reader mode (off by default) | Role and label | Depends on go-gui's AT-SPI |
| Search | Not loaded | **Added**: scrollback and screen, case, regexp, count | — |
| Links | Not loaded | **Added**: OSC 8 and URLs, Ctrl+click | Open in the browser: 0.5 d |
| Window title (OSC 0/2) | Not shown | **Added** | — |

Summary: 11 done, 7 partial (paste, font and theme, ended notice, shell,
container, tabs, IME), 2 missing (pop-out, accessibility), and 3 added.

**Logs** (today: a virtualised list, ansi_up, 50,000-line cap):

| Feature | Today | Native now | Effort to finish |
|---|---|---|---|
| Stream with EOF and error frames | Yes | Done (kconn) | — |
| Line cap with a dropped-lines notice | 50,000 | Done: 2,000,000, footer counts dropped lines | — |
| Virtualised rendering | Yes | Done (only visible rows decoded) | — |
| ANSI colours | ansi_up | Done (runs at ingest) | — |
| Level colours (HL toggle) | Yes | Done (H) | — |
| Search: case, regexp, counter, Enter/Shift+Enter, F3, Ctrl+F, Esc | Yes | Done (background, 0.16–0.2 s over a million lines) | — |
| Filter | Yes | Done (background, incremental for new lines) | — |
| Wrap | Yes | Done (continuations indented under the timestamp) | — |
| Follow, jump to bottom | Yes | Done (F, End; scrolling up stops following) | Button: 0.25 d |
| Timestamps toggle | Raw RFC 3339 prefix | Done: parsed, formatted, also after `[container]` | — |
| Copy selected rows, Ctrl+A | Yes | Done; characters, lines, all | — |
| Footer: count, live, EOF | Yes | Done | — |
| Font size | Yes | Done | — |
| Containers (All, init, ephemeral) | Yes | kconn takes any; the demo shows All | 0.5 d (host UI) |
| Previous logs | Yes | Option supported, no UI | 0.25 d |
| Tail 200 and "Full history" | Yes | The demo loads the full history | 0.5 d |
| Download (visible or all) | Yes | Text of the visible lines, no save dialog | 1 d (go-gui's native dialog) |
| Load older history on scroll up (`load_history`) | Yes | Missing; with a million lines in memory and loaded in a quarter second, probably unneeded | 1 d if wanted |
| Format highlighting (JSON, logfmt, klog, CLF) | Yes | Missing | 2–3 d |
| Restart on pod or container restart | Yes | Missing | 1 d (host) |
| Pop-out | Yes | Missing | As for the terminal |

Summary: 13 done, 4 partial (containers, previous, tail, download), 4
missing (history paging, format highlighting, restart, pop-out).

### Estimate to production

Done here: about 4,450 lines of core, 1,700 of widgets and 1,150 of wiring,
plus 1,700 of tests. To ship:

- Terminal: host UI (tabs, shell and container choice, ended banner,
  pop-out), links to the browser, settings for font and theme, bell:
  1.5–2 weeks.
- IME validation and fixes on Hyprland: about 1 week (shared with the
  editor).
- Logs: format highlighting, tail and history UI, previous, restart,
  download: 1–1.5 weeks.
- Backend: exec without output loss and an in-process exec and log API,
  for web and native alike: 3–5 days.
- Hardening: real clusters and shells (busybox sh, distroless images with
  no shell), long sessions, the corpus and fuzzers in CI, moving the
  modules behind a setting: about 2 weeks.

Total: **6–8 weeks for one person**. Accessibility is open-ended on top, as
for the editor.

### Does the terminal make a native klados more realistic?

Yes. With the editor and the list, the three large custom widgets now
exist on go-gui. None of them needed a go-gui patch beyond the two the list
spike carries.

- The hard part, a correct and fast emulator, is toolkit-free. It is more
  correct than the two Go libraries measured, at least as fast, and 50
  times leaner in scrollback.
- go-gui's text path held for a grid. Its one cost to watch is the text
  re-emitted every frame, which the owner's 4K run will price.
- The spike found a real bug in today's product (exec output loss). It
  also showed that the backend's exec and log planes want an in-process
  API, which a native client and the web both gain from.

What would change the answer:

- **The owner's numbers at 4K:** `SPIKE_TERM_TEST=1 mise run spike:terminal`,
  maximised, plus an hour in vim, htop and a long log.
- **IME.**
- **Accessibility**, as for the editor.

### Owner's run on the real machine (2026-12-15, 4K Wayland, NVIDIA)

The owner ran the terminal demo and the plugin UI demo by hand; no `TERMTEST`
numbers were taken.

- **Terminal and log view:** "looks good and smooth".
- **One lag, minor:** selecting text in the log view and dragging rapidly up and
  down lags slightly. Not investigated. A first place to look is the selection
  redraw: a cached canvas still resends its text every frame (see the go-gui
  gaps above), and a drag changes the selection on every pointer event.
- **Plugin UI templates on go-gui** (`spikes/pluginui`): "look great and
  smooth". The Svelte rendering of the same templates looks like today's app.
- **Still untested:** IME, accessibility.

## The app shell on go-gui

Built 20 December 2026 on branch `worktree-agent-a905758dc8625034a`. Code,
run commands, keys and the scripted test are in
`spikes/nativeui/shell/README.md`. This section covers what the four
earlier spikes left open: the ordinary application around the hard
widgets, and whether those widgets live together in one go-gui window.

### What exists

A klados window on go-gui with the shape of today's app: a header with the
cluster switcher, connection dot and namespace multi-select; the sidebar's
resource tree from the real descriptors and discovery, collapsible and
resizable; a tab strip; routed pages; a bottom panel on a draggable
splitter; a status bar; a fuzzy command palette usable from the keyboard
alone; toasts; go-gui's modal dialog over a dimming backdrop, with its
focus trap; a typed confirmation; context menus; tooltips; a settings page
whose go-gui controls (segmented control, slider, select, switch, radio
group, text and numeric inputs) write config.json; shortcuts with the
user's overrides; Tab focus traversal with a visible ring; light and dark
themes from the app's tokens, switched live; a panel tab popped out into a
second OS window and brought back; open and save through the XDG desktop
portal; window size (and on X11 position) restored from session.json.

Everything runs against klados in process: `ListContexts` with ids and
display names (three kubeconfig files, two defining the same context name
and one context that refuses connections), connect and activate,
`ListNamespaces`, `GetDescriptors` and `ListAPIResources`,
`SwitchNamespace`, config.json through `config.Update`, session.json
through `SaveUIState` (plus the window geometry, which no RPC writes
today), all in a temporary XDG tree.

The four earlier widgets are hosted, not rebuilt: the list spike's table as
a list route's page (100,000 live pods, server-side sort and filter, the
selected namespaces sent to the View), the YAML editor in the detail page's
YAML tab (read through `GetResourceRaw` with objedit), the terminal and the
log view as bottom panel tabs (klados' exec and log paths into the fake
pod), and the hello-plugin's detail tab template evaluated over the live
Deployment and drawn by the plugin spike's go-gui renderer, its table
answered by realtime Views. Several of each can be open in tabs; each keeps
its state while hidden.

All six milestones are reached. Verified without the owner's display:

- The client core's unit tests with `-race` (a fake backend), and the same
  core over klados' real services (`kbackend`, config.json and
  session.json read back from disk).
- The shell in go-gui's test window: Ctrl+K from any focus, typing in the
  palette, Tab staying in it, Enter running the entry, a typed
  confirmation, a live theme switch.
- A 28-step Xvfb walk-through (`screenshots/shell-01-…` to `shell-28-…`),
  Weston at scale 2 as a native Wayland client (`shell-scale2-wayland.png`),
  Xvfb with `GOGUI_DEVICE_SCALE=1.5` (`shell-hidpi-1_5-xvfb.png`), bidi,
  CJK, emoji and combining marks in labels and inputs
  (`shell-text-samples.png`), window size restored by a second run.
- The portal client against a fake portal on a private D-Bus (the
  product's tests, copied).
- What a screen reader gets, measured on a private D-Bus against a stand-in
  registry and against the real at-spi2-registryd (below).
- `SHELLTEST` under Xvfb (below). Only the owner can measure the GPU.

### Design

| Layer | Module | Lines (code / tests) | Depends on |
|---|---|---|---|
| Client core: router and history, contexts and connections, namespaces, tabs and session, panel, sidebar tree, toasts, confirmations, settings fields, theme tokens, commands, chords, fuzzy palette | `shell` | 1,798 / 559 | nothing (testza) |
| The shell on go-gui: chrome, overlays, settings page, key bridge, theme | `shell/gogui` | 1,685 / 101 | `shell`, go-gui |
| klados backend, portal client, pages hosting the widgets, pop-outs, `SHELLTEST`, the AT-SPI probe | `shell/demo` | 1,925 / 304 | klados, the other spikes |
| Additions to the spike core: namespace-scoped tables, objects in any context, extra kubeconfigs, a kept state directory | `core/scope.go`, `engine.go` | 75 | |

The core is the Go equivalent of the Svelte stores (`cluster`, `session`,
`bottom-panel`, `notification`, `preferences`, `shortcuts`) plus the
router, and every method runs on the UI thread. It reaches klados through
a `Backend` interface of ten methods and the toolkit through two
callbacks: `Post` (run on the UI thread, go-gui's `QueueCommand`) and
`Changed` (redraw). Network calls (connect, namespaces, discovery) run on
goroutines and come back through `Post`, so nothing in a frame waits. The
palette, the dialogs' state, the settings validation and the shortcut
table are core state, so they are tested without a window, and a second
toolkit would redraw them rather than reimplement them.

The go-gui layer keeps one page per tab (`Pages` makes them; the shell
closes a page when its tab closes or navigates elsewhere), which is what
lets a 100k list, an editor and a terminal sit in background tabs with
their state.

### Composition: the four widgets in one window

They compose. Module versions agreed (all pin go-gui v0.101.0; one
`go mod tidy`), the widgets were already values with a `View(w)` method
and no window state of their own, and nothing conflicted between their
canvases, popups or input handling. What it took:

- **go-gui scopes IDs by their ancestors.** A widget's ID is joined to the
  IDs of every ID-bearing container above it (`gui/id_resolve.go`), so the
  editor's and terminal's `w.IsFocus(id)` and the list's `ScrollToIndex`
  addressed nothing once they sat inside the shell's containers; the
  palette's `SetFocus` failed the same way. The spikes had only ever run
  at the top of a window. Fix, no code change in the widgets: give every
  ID that code addresses a `:` (go-gui treats such an ID as absolute):
  `list:3`, `detail:4-yaml`, `term:2`. A real app needs that as a rule.
- **The list spike was a main package** welded to `gui.State[App]`; its
  table is now a page value (230 lines, the same code). The editor,
  terminal, log view and plugin renderer needed nothing.
- **Global shortcuts.** The focused widget sees a key before anything
  else, so Ctrl+K inside the editor or terminal never reached the window.
  The shell registers its app-wide chords as go-gui global commands, which
  run before focus dispatch (`gui/command.go`, `gui/window_event.go`), and
  keeps unmodified shortcuts (`?`, `/`) away from text widgets.
- **Theme.** The editor takes a colour set (a light one was added in the
  demo); the terminal and log view keep the terminal spike's dark palette
  in the light theme.
- Smoothness while switching: the `tabs` and `routes` scenarios below
  switch tab or route on every presented frame with all of them alive;
  the frame build stays under 3.4 ms at p95.

### Against today's app

Today = the Svelte app; "not possible" = not possible on go-gui v0.101.0
without changing go-gui.

| Shell feature | Today | Native | Status |
|---|---|---|---|
| Routes `/`, `/c/<id>`, `/c/<id>/<gvr>`, `/c/<id>/<gvr>/<ns>/<name>`, settings | svelte-spa-router | Parsed and built by the core; events and port-forward pages not built | done |
| Cluster switcher, connection dot | Header button to `/clusters` | Select over every context by display name, dot per state | done |
| Namespace selector, multi-select, "All Namespaces" | Combobox | go-gui Select (multiple), session.json keeps one as today | done |
| Plugin header widgets, drain pill | Yes | Not wired (the plugin spike renders the header slot) | missing |
| Read-only toggle in the header | Toggle | Badge; the toggle is in settings | partial |
| Sidebar from groups, discovery, Custom Resources, Helm | Yes | Yes; Custom Resources as a flat list by API group, not a tree | done |
| Sidebar plugin categories, port-forward list | Yes | No | missing |
| Sidebar resize 180–480, collapse, Ctrl+B | Yes | go-gui Splitter; collapse | done |
| Tabs | Store exists, nothing opens one | Working tabs, history per tab, context menu, middle click | done (new) |
| Tab drag to reorder | TabBar drag | Reorder by menu only | partial |
| Bottom panel tabs, resize, collapse | Yes | Yes (Splitter, 0.8 of the window max) | done |
| Pop-out panel windows | Wails window | Second OS window in-process, shared state, closed from either side | done |
| Command palette | Substring, 20 results | Fuzzy with highlights, categories, keyboard only; no plugin commands | done |
| Shortcuts with user overrides | Yes | Yes, conflicts detected; no capture UI | partial |
| Help overlay | Yes | Yes | done |
| Toasts: levels, details, 5 s, hover | Yes | Yes; no Copy action | done |
| Typed delete confirmation | Yes | Yes | done |
| Modal with dimmed backdrop and focus trap | Yes | go-gui Dialog plus the shell's scrim | done |
| Context menus | Browser and custom | Rows, tabs, sidebar | done |
| Context menu from the keyboard (menu key) | Browser | go-gui cannot open a context menu from code | not possible |
| Tooltips | Yes | Yes (each needs its own ID) | done |
| Settings: General and Appearance controls | Yes | A subset, every control kind; accent as a list of swatches, no colour picker | partial |
| Settings: per-cluster, keybindings, filters, columns, plugins | Yes | No | missing |
| Light, dark, system theme, live; accent, font size | Yes | Yes; "system" is not read from the desktop yet (go-gui has `FollowSystemAppearance`) | partial |
| Focus traversal, visible focus | Browser | Tab order of the tree; ring on every focus, not only keyboard focus | done |
| File open and save via the portal | Portal, then GTK | Portal on a goroutine, go-gui dialog as fallback | done |
| Clipboard | Yes | Yes (PRIMARY exists too, unused) | done |
| Window size and position restore | Not written today | Size; position on X11 only | done |
| HiDPI, fractional scale | WebKit | Scale 2 (Wayland) and 1.5 (X11) verified; per-monitor not verified | done |
| List page in a tab | ViewListPage | The list spike's table | done |
| Detail page | Many panels | Overview, YAML (read-only here), plugin tab | partial |
| Screen readers | Browser accessibility | Nothing reaches a screen reader (below) | not possible |
| IME | Browser | Wired by go-gui, never exercised | partial |

Summary: 21 done, 7 partial, 3 missing, 2 not possible on go-gui today.

### go-gui gaps and workarounds

| Gap | Where (go-gui v0.101.0) | Effect here | Workaround | Fork patch? |
|---|---|---|---|---|
| AT-SPI `Socket.Embed` sends its plug as `av`; the registry wants `(so)`, answers "Invalid arguments", the bridge closes | `gui/backend/atspi/atspi_linux.go` (`Init`) | No screen reader sees any go-gui window on Linux | `shell/patches/0001` (7 lines) | yes |
| AT-SPI exports Name, ChildCount, Parent, Description as methods; no `org.freedesktop.DBus.Properties`, no `GetChildren`, `GetInterfaces`, `GetAttributes`, `Application`, `Cache`, `Text`, `EditableText`, `Selection` | `gui/backend/atspi/atspi_linux.go` | Even embedded, libatspi clients read no names or children | none | yes, large |
| AT-SPI children are a contiguous range of a depth-first array | `atspi_linux.go` (`GetChildAtIndex`), `gui/a11y_tree.go` | Grandchildren appear as children (the probe's tree repeats nodes) | none | yes |
| A drawing canvas is an image or a button with a label; no text, caret or selection | `gui/view_draw_canvas.go` | The editor, terminal and log view are opaque | none | yes, large |
| No landmark, alert or status roles | `gui/shape.go` (`AccessRole*`) | Header, sidebar, toasts are plain groups | Groups with labels; toasts live regions | small |
| IDs are scoped by ID-bearing ancestors | `gui/id_resolve.go` | Widgets addressed by leaf IDs break when nested | Absolute IDs (with `:`) | no (convention) |
| A float with Fill sizing fits its content | `gui/layout_pipeline.go` (floats laid out as roots) | Full-window scrims and overlays collapse | Fixed window size from `WindowSize` | no |
| The dialog draws no backdrop | `gui/view_dialog.go` | | The shell's scrim beneath the dialog layer | no |
| A context menu wraps its content, takes every click, opens only on a right click | `gui/view_context_menu.go` | One wrapper per visible row; no menu key | Per-row wrappers | small (open at a point) |
| No click count on events | `gui/event.go` | | Double click timed by hand | small |
| File dialogs run zenity or kdialog synchronously on the frame thread; no portal | `gui/backend/filedialog/dialog_linux.go`, `gui/native_dialog.go` | The window stalls while a dialog is open | Own portal client on a goroutine; go-gui's dialog as fallback | worth upstreaming |
| Focus ring on every focus, not only keyboard focus | `gui/focus_ring.go` | Clicked buttons keep a ring | Accepted | small |
| No presented-frame hook | `gui/window_update.go` | Frame meters | `gogui/patches/0002` | yes (carried) |
| Wayland ignores the first configure's size | `gui/backend/gl/wayland_linux.go` | Tiling compositors | `gogui/patches/0001` | yes (carried) |
| No fontconfig, no text font shipped | go-glyph `discover_linux.go`, `gui/fonts.go` | No text without font dirs; fallback by scan | Ship fonts (DejaVu, Noto) on `XDG_DATA_DIRS` or `RegisterAppFont` | no (packaging) |
| Compose: a built-in Latin table, no `~/.XCompose`; IME without surrounding text | `gui/backend/gl/compose_x11.go`, `wayland_ime_linux.go` | See text input | none | maybe |
| Window position is a no-op on Wayland | `gui/window_placement.go` | Position not restored there | Protocol limit, not go-gui's | no |

Corrections to the earlier sections: go-gui does have the Linux PRIMARY
selection (`SetPrimary`/`GetPrimary`, `gui/window_clipboard.go`, over
`zwp_primary_selection` and X11 PRIMARY); the editor and terminal spikes
did not find it. go-gui also has `Splitter`, `ContextMenu`, `WithTooltip`,
`Dialog`, `Select`, `Switch`, `SegmentedControl`, `RadioButtonGroup`,
`Slider` and `NumericInput`, all used here as they are.

**Patches a pinned fork would carry:** the two the list spike has (Wayland
initial size, present hook), the Embed signature, and then the AT-SPI work
(properties, `GetChildren`, `GetInterfaces`, `Application`, the tree
order, `Text` for canvases, events), which is a rewrite of a 530-line
file rather than a patch. Smaller, optional: open a context menu at a
point, click counts, a keyboard-only focus ring, a portal file chooser.

### System integration

- **Several windows.** `gui.NewApp`, `backend.RunApp` and
  `App.OpenWindow` run every window on one locked OS thread
  (`gui/backend/gl/runapp_x11.go`), so both windows read and change the
  same client state with no locking; the pop-out draws the panel tab's
  existing page (the log view keeps following), the main window shows
  "shown in its own window", and either side closes it. Closing the main
  window ends the process (`ExitOnMainClose`); a pop-out's own close
  button goes through `OnCloseRequest`, which Xvfb without a window manager
  could not press.
- **Clipboard**: copy name, GVR and route path work; PRIMARY is available
  (above) and not used yet.
- **File dialogs**: through the portal (the product's client, its tests on
  a private bus); with no portal (the virtual display) go-gui's dialog
  takes over.
- **HiDPI**: under Weston at scale 2 the window is 3200x2000 pixels with
  the layout at 1600x1000 and crisp text; under X11 with
  `GOGUI_DEVICE_SCALE=1.5` everything scales. On Wayland go-gui uses
  `wp_fractional_scale_v1` with a viewport, else `preferred_buffer_scale`,
  else the output scale through surface enter and leave
  (`gui/backend/gl/wayland_linux.go`), per surface, so a move to a monitor
  of another scale should rescale. On X11, `Xft.dpi` wins for every
  monitor; without it RandR's per-monitor DPI is re-read after a move
  (`gui/backend/gl/dpi_x11.go`), and under XWayland without `Xft.dpi` the
  scale is 1.0. A second monitor was not tested.
- **Window geometry**: size restored from session.json by a second run
  (1300x820 back as 1300x820); position on X11 only. A tiling compositor
  decides the size anyway.

### Accessibility

Measured, not just read. `shell/demo/cmd/a11yprobe` runs a private D-Bus
daemon (no service activation, never the session bus), stands in for the
accessibility bus launcher, and either stands in for the AT-SPI registry
or runs the real `at-spi2-registryd` (at-spi2-core 2.62.1) on that bus;
then it reads the shell the way libatspi, and so Orca, reads an
application (`screenshots/shell-a11y-*.txt`):

- **Unpatched go-gui, real registry: nothing.** go-gui connects to the
  accessibility bus on every window's first frame (there is no opt-out),
  calls `Socket.Embed` with `av`, gets "Invalid arguments", and closes the
  connection. The registry lists no application.
- **With the 7-line Embed patch:** the registry lists the application,
  and the first thing a client asks, the `Name` property, fails:
  "Object does not implement the interface org.freedesktop.DBus.Properties".
  `GetChildren`, `GetInterfaces` and `GetAttributes` are unknown methods;
  there is no `Application` interface and no cache. A screen reader would
  announce an unnamed application with nothing in it.
- **Through go-gui's own methods** the tree exists and is mostly well
  labelled: 500 nodes walked on the pod list page, 16 without a name, 404 of them labels;
  roles toolbar, combo box, link, push button, page tab, list, entry,
  scroll bar; names "Header", "Cluster", "Namespaces", "Close tab …". But
  nodes repeat under the wrong parent (children are taken as a
  contiguous range of a depth-first array), the table's cells are loose
  labels with no grid or row structure, and the editor and terminal are a
  named area with no text.

macOS (`gui/backend/metal/a11y_darwin.go`: label, value, role, frame,
press) and Windows (`gui/backend/gl/uia_windows.go`: invoke, value, range,
selection, expand, toggle; no `TextPattern`) were read, not run; neither
exposes text in a canvas either.

What acceptable would take: on go-gui's side, a correct AT-SPI bridge
(properties, children, interfaces, application, the cache interface,
events, the tree order) and a `Text`/`EditableText` interface that a
custom widget can feed (content, caret, selection, character extents);
on klados' side, the table as a grid with rows and cells and the editor,
terminal and log view providing their text through it. That is weeks of
work in go-gui's backend (a fork, unless upstream takes it) plus a few
days per widget, and only Orca on the owner's machine can tell whether
it reads well.

### Text input

- **IME**: on Wayland go-gui speaks `zwp_text_input_v3` (preedit, commit,
  cursor rectangle; no surrounding text); on X11 its own IBus client over
  D-Bus (also fcitx5's IBus frontend), no XIM; on Windows IMM. Preedit is
  drawn inline at the caret in `Input`. Wired, never exercised here: the
  virtual displays have no input method.
- **Compose and dead keys**: a built-in table of the common Latin
  sequences on both X11 and Wayland (`gui/backend/gl/compose_x11.go`);
  `~/.XCompose` and xkbcommon's compose tables are not read, so custom
  compose sequences do nothing unless an IME daemon handles them.
- **Bidi, CJK, emoji**: labels and inputs reorder and shape Hebrew and
  Arabic correctly (numbers placed as the bidi algorithm says), CJK and
  colour emoji render from Noto, combining marks attach
  (`shell-text-samples.png`). Caret movement and selection inside RTL
  text were not tested. The editor spike lays out lines itself and has no
  bidi (its section above).
- **Fonts**: no fontconfig. go-glyph scans `$XDG_DATA_HOME/fonts`,
  `~/.fonts`, `$XDG_DATA_DIRS/*/fonts`, `/usr/local/share/fonts`,
  `/usr/share/fonts`; picks the CJK fallback by `LC_ALL`/`LC_CTYPE`/`LANG`;
  the module ships only an icon font. A packaged klados should ship its
  text fonts (DejaVu or Inter, a Noto CJK and an emoji font) and register
  them with `RegisterAppFont`, so it does not depend on the machine.

**What only the owner can try**, on Hyprland with fcitx5 running:

1. `mise run spike:shell`, open the palette (Ctrl+K), switch fcitx5 to
   Pinyin or Mozc, type `zhongwen` and pick a candidate: the preedit should
   underline at the caret, the candidate window should sit at the caret,
   the commit should land in the field. Repeat in the list filter (`/`), a
   settings text field, and the terminal (Shell in a pod's page).
2. With a dead-key layout (`us(intl)`): `'` then `e` gives `é`. Then a
   Compose sequence from your own `~/.XCompose`: expected not to work.
3. Palette entry "Demo: Text Samples": put the caret in the Hebrew and
   Arabic inputs and move with the arrows and Shift+arrows.
4. Accessibility: build as is (the Embed patch is applied), start Orca
   (`orca`), run `mise run spike:shell`, Tab through the header and
   sidebar, and run `accerciser` to see the tree. Expected from the probe:
   Orca finds the application but reads nothing; that is the gap to fix,
   not a setup problem.

### Measurements

`SHELLTEST` under Xvfb on this machine, 1600x1000, Mesa llvmpipe, half
the cores, the machine shared with other work: **submit and the intervals
measure the CPU rasterizer and mean nothing for the owner's GPU**; the
build (view, layout and render list on the CPU) carries over, as it did
for the other spikes (the list built 2.4 ms here and 2.5 ms on the owner's
4K screen). Two runs, the quieter first; build avg / p95 / max in ms:

| Scenario (one change per presented frame) | Frames | Build, run 1 | Build, run 2 | Allocated per frame |
|---|---|---|---|---|
| Idle, redrawing (100k list shown, panel open) | 300 | 1.58 / 2.01 / 3.58 | 2.09 / 3.38 / 5.17 | 2.2–3.0 MB |
| Switch between 4 tabs (list, YAML, plugin, settings) | 400 | 1.18 / 1.81 / 4.40 | 1.66 / 3.00 / 6.37 | 2.1–3.1 MB |
| Switch routes (pods, deployments, overview, settings, home) | 250 | 0.81 / 1.16 / 2.97 | 1.23 / 2.51 / 5.93 | 1.7–2.3 MB |
| Open and close the palette with a query | 300 | 1.47 / 2.06 / 2.41 | 2.13 / 3.32 / 6.96 | 2.4–3.1 MB |
| Open and close the typed confirmation | 300 | 1.07 / 1.57 / 2.27 | 1.48 / 2.12 / 4.56 | 2.6–3.0 MB |
| Move both splitters | 400 | 2.03 / 2.72 / 3.78 | 2.57 / 3.56 / 5.75 | 2.3–2.7 MB |
| Resize the window | 240 | 1.91 / 2.91 / 3.62 | 2.10 / 3.21 / 4.48 | 2.6–3.1 MB |
| All heavy widgets: list scrolling, terminal flooded, logs following in a pop-out, editor and plugin tab alive | 600 | 1.93 / 2.76 / 4.44 | 1.92 / 2.69 / 5.49 | 2.4–2.6 MB |

Under llvmpipe the interval held 16–17 ms in the quiet run except for
resizing (the X server reconfiguring), and the first open of go-gui's
dialog cost one 72–133 ms submit (its shadow on the CPU rasterizer; watch
it on the GPU).

| Start and memory | Shell (Xvfb) | Without any UI (`--baseline`) |
|---|---|---|
| Process start to first presented frame | 344 ms (921 ms loaded) | |
| Opening the pod list to 100,000 live rows | 13.4 s (27.9 s loaded) | 6.3 s |
| Resident memory, idle | 301 MB at the home page | 85 MB (engine and fake cluster, no View) |
| Resident memory, 100,000-pod list open | 1,816 MB | 1,531 MB |
| Binary | 124 MB, 89 MB stripped | |

Most of the memory is the fake cluster: its API server and its 100,000
objects live in the same process, with the realtime Store; the UI's share
is about 285 MB with the 100k list (go-gui, llvmpipe's buffers, fonts,
five tabs and two panel tabs) and about 215 MB idle. The list's time to
live rows doubles with the UI drawing on the same six cores under
llvmpipe; on the GPU the UI's share of the CPU is the build column. The
stripped binary is 3 MB more than the list spike's (86 MB) for the whole
shell, editor, terminal, log view and plugin renderer.

The webview app: no figures exist in the repository for its memory, start
or frame times, and they are not comparable headless (WebKitGTK's
footprint depends on its GPU process and the compositor). The Svelte
bundle is 6.3 MB (section "klados serve and the browser"). For the owner:
`SHELLTEST=1 mise run spike:shell` at 4K prints the same lines on the GPU;
compare `ps -o rss` of the running `klados` with the shell demo showing
the same 100k list.

### Verdict

**Nothing in the ordinary application is beyond go-gui, except
accessibility.** The shell needed no go-gui patch to work: its widgets
(splitter, select, switch, slider, dialogs, context menus, tooltips,
tabs of our own) were there, the four hard widgets composed in one window
after one convention (absolute IDs), state stayed per tab, two windows
shared state on one thread, and the frame build stayed at 1–3 ms whatever
the shell did around a live 100k list. The gaps that cost time were small
and local (scoped IDs, floats that do not fill, no backdrop, no click
count, menus only by right click, file dialogs that block the frame), each
worked around in a few lines.

Accessibility is the one thing go-gui cannot do today, on Linux at all:
its AT-SPI bridge is refused by the real registry, and once let in it
speaks a dialect no screen reader understands. Fixing it is a rewrite of
its Linux bridge plus a text interface for canvases, which a pinned fork
would carry unless upstream takes it. IME is the other open risk, and only
the owner's fcitx5 run will settle it. If accessibility is a requirement,
the native path costs that fork work on top of the estimates in the
earlier sections; if it is not, go-gui can carry the whole klados UI.

### Owner's run of the shell demo (2026-12-20, 4K Wayland, NVIDIA)

The owner ran `mise run spike:shell` by hand: "the spike shell works great".
No `SHELLTEST` numbers were taken, and IME, compose keys and a screen reader
were not reported on, so those stay open.
