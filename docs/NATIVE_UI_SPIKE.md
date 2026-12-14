# Native GPU UI for klados: research and spike

Checked 14 December 2026. Spikes: `spikes/nativeui/` (README there for how to
run them). Owner's input: the report "Discord Phoenix and Go" (12 December
2026, transcribed in `docs/audit/native-ui-owner-report.md`, not tracked).

## Verdict

A native Go UI drawn on the GPU works for the part of klados that matters
most and is hardest in a webview: both spikes drive the real realtime engine
in process (no HTTP, no WebSocket, no JSON) and show 100,000 live pods with
server-side sort and filter, keyboard navigation and a live YAML pane, in
590 lines (Gio) and 380 lines (go-gui) over a 610-line shared core. They render correctly on
X11 and as native Wayland clients under software rendering; their speed on
the owner's RTX 2080 Ti under Hyprland is what the owner now has to measure.
What no Go toolkit gives today is the rest of the app: a YAML editor at
CodeMirror's level (schema completion, diff), a terminal at xterm.js's level,
desktop accessibility that has been tested with a screen reader, and a way
to keep JavaScript plugin UIs. Those are months of work whichever toolkit is
chosen, and two of them (accessibility, plugin UI) have no good answer yet.
**Gio** is the toolkit to build on if the owner goes native: the most
mature, several active maintainers, GPU-rasterized paths and text, its own
Wayland client. **go-gui**, the report's pick, is the one with the most
widgets (data grid, AT-SPI, separate editor and terminal modules, no cgo),
but it is nine months old and mostly one author's very fast, largely
AI-assisted output: promising, not yet a safe base for a long-lived app.
Before choosing either, compare their frame times with the webview on the
`dmabuf-nosync` path from `docs/audit/ui-perf-investigation.md`, which may
close most of the gap that motivated this at a tiny fraction of the cost.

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

## The two chosen, and why

**Gio**: the only Go toolkit that rasterizes paths and text on the GPU, with
its own Wayland and X11 clients (no GLFW, no GTK), IME on both, multiple
windows, several active maintainers (133 commits in a year from at least four
people) and seven years of history. It is low level, so klados would write
its widgets (the spike's table is ours), but nothing hides behind a widget
library that might not fit. Risks: cgo, no desktop accessibility, no Linux
DnD from other apps, EGL first on NVIDIA Wayland (forceable to Vulkan with
`-tags noopengl`).

**go-gui**: the report's recommendation, tested on klados as asked. It is a
different kind from Gio: a high-level widget library (view function rebuilt
per frame, layout engine, focus model, themes, accessibility tree) rather
than draw ops, purego instead of cgo, a GL triangle renderer with a CPU
atlas for text instead of GPU path rendering. The spike shows its
`VirtualList` handles 100k live rows with no special effort. Its risks are
the project's age and authorship, not the code we saw.

Not unison: XWayland only on the owner's Wayland session (the stack where
presentation is the problem), Go 1.27.5, no editor or terminal. Not the
others: CPU-rasterized (Fyne, BellUI, Cogent Core), XWayland-only (Ebitengine,
guigui, Viva by default), or no IME and Wayland scale (cimgui-go). GTK 4 is
the feature-complete baseline but is not "drawn directly on the GPU by Go".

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

Also lost: the web deployment (`klados serve` serves the same SPA to a
browser; a native UI needs either a second frontend for serve or dropping
serve), the frontend test suite (Vitest/Testing Library; Gio has no test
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
  Two EGL Wayland platforms are installed (egl-wayland 1.1.24 and
  egl-wayland2 1.0.2); which one glvnd picks decides the sync behaviour.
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
- NVIDIA explicit sync: https://github.com/NVIDIA/egl-wayland/issues/179, https://bugs.webkit.org/show_bug.cgi?id=280210, and `docs/audit/ui-perf-investigation.md`.
