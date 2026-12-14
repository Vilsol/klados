# Native GPU UI for klados: research and spike

Checked 14 December 2026. Spikes: `spikes/nativeui/` (README there for how to
run them). Owner's input: the report "Discord Phoenix and Go" (12 December
2026, transcribed in `docs/audit/native-ui-owner-report.md`, not tracked).

## Verdict

Updated after the owner's first runs (section "The owner's runs"). A native
Go UI drawn on the GPU works for the part of klados that matters most and is
hardest in a webview: both spikes drive the real realtime engine in process
(no HTTP, no WebSocket, no JSON) and show 100,000 live pods with server-side
sort and filter, keyboard navigation and a live YAML pane. On the owner's
RTX 2080 Ti at 4K under Hyprland, **go-gui ran smoothly at 60 fps** and
scrolled long distances "basically instant"; **Gio paced at 30 fps on EGL**,
better on Vulkan, and stutters on long scrolls on both. The stutter is
Gio's design, not the spike: Gio draws text as GPU paths built from glyph
outlines, so every frame of new text (a long scroll) decodes outlines and
stencils paths again, where go-gui draws cached glyphs from an atlas. The
30 fps pacing is unexplained; the new readout and the experiment list below
are how to pin it. What no Go toolkit gives today is the rest of the app: a
YAML editor at CodeMirror's level, a terminal at xterm.js's level,
accessibility tested with a screen reader, and a way to keep JavaScript
plugin UIs; those are months of work whichever toolkit is chosen.
**On the evidence so far, go-gui's architecture fits klados better than
Gio's**, and its risk is the project (nine months old, one main author,
heavily AI-assisted, four outside dependents), not the code: a fork is
cheap insurance (MIT, pure Go). Gio stays the mature fallback if go-gui's
project risk turns out to be real. Before committing to either, compare
with the webview on the `dmabuf-nosync` path from
`docs/audit/ui-perf-investigation.md`, and answer the browser question
(section "klados serve and the browser"): a native UI either means two
frontends, or one Go UI compiled to WebAssembly with real losses for the
browser user.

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
| Qt (miqt) / GTK 4 (gotk4) | Not drawn by Go (the question asked); cgo and C++/GTK toolchains; GTK is the stack that already failed here once (GTK 3) |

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
criterion this machine makes decisive.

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
average, p95, worst), `submit` (Gio: `FrameEvent.Frame`; go-gui: not timed,
0), heap allocated per frame; `frame interval` (time between frame ends:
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
| GTK 4 / Qt | GTK's Broadway (HTML5) and Qt for WebAssembly exist, not through these Go bindings | | |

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
