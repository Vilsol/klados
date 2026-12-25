# FluidUI (Wails v3.2.0) against go-gui

Checked 24 December 2026. Compared: **FluidUI** in Wails v3.2.0 (tag of 23
December 2026, announced on the 24th) and **go-gui** v0.101.0 as klados used it that
day, patched (v0.102.0 since, see "What staying costs"). The spike is `spikes/nativeui/wailsgpu`. The criteria are those of
[NATIVE_UI_SPIKE.md](NATIVE_UI_SPIKE.md) and of sections 5, 6 and 8.5 of
[NATIVE_PORT_PLAN.md](NATIVE_PORT_PLAN.md).

## Verdict

**Stay with go-gui and finish the native client.** FluidUI is better on paper where
go-gui is weakest (screen readers on three systems, input methods, an established
project behind it), but it was released on 23 December as an experiment, its maintainers
call the two types that klados' own widgets would stand on unstable, and a move means
writing 33,000 lines again that are nearly done. **Take one thing from it**: its
adapters for screen readers on Windows and macOS (MIT, no cgo, about 5,000 lines) have
what klados still has to write for go-gui. **Look again** when one of the events in the
last section happens, and not before the cut-over.

If the native client did not exist, FluidUI would deserve a full spike beside go-gui.
It would not be the choice today.

How sure: very, that klados should not move now. Less, about which one is better in
two years: nobody has seen FluidUI on this machine's NVIDIA card under Hyprland, and
that is what ruled out other toolkits. One command answers it (section "Measured").

## What it is

"doc" is the documentation at the tag (`docs/mpress/content/experimental/fluidui/`),
"code" the source below `v3/`, "GitHub" its public API on 24 December.

| | | From |
|---|---|---|
| Name | FluidUI, `github.com/wailsapp/wails/v3/pkg/fluidui`. With it came Constructor, a visual editor, which klados has no use for | announcement |
| State | "FluidUI and Constructor are **experimental**. Their APIs and file formats may change between releases" | announcement |
| | Elements, properties and themes "are the contract". "`Widget` and `Renderer` are public but unstable. Reach for them [...] to paint a custom element, and expect them to change" | code, `pkg/fluidui/doc.go` |
| Licence | MIT. Inside: a changed copy of Ebitengine 2.10.4 (Apache-2.0) as renderer, go-text and its HarfBuzz port as text shaper. Fixes of Ebitengine "are taken one at a time, not by rebasing" | code, `THIRD_PARTY.md`, `gpu/README.md` |
| Who, since when | Wails is by Lea Anthony, since December 2018, 37,400 stars. FluidUI came in one pull request (#6770: 216 commits, 1.85 million added lines, opened and merged on 23 December within 5 h 14 min), from a repository that is not public. All 31 commits that touch `pkg/fluidui` are by `taliesin-ai`, and the last 60 commits before the tag have 50 AI co-author lines | GitHub |
| Size | 128,000 lines public, 346,000 internal (with Constructor), 264,000 of tests | counted |
| API | Retained. A function describes the window once; values bound to `Property` change it afterwards. Own painting through a `Renderer` with rectangles, text, lines, clips | doc, code |
| Renderer | OpenGL or GLES on Linux, Direct3D 11 on Windows, Metal on macOS. Only what changed is drawn again. Text from a cache of glyphs. No fallback to the CPU: without a GPU it refuses to start, unless `WAILS_FLUIDUI_SOFTWARE=1` accepts a software driver | doc, code |
| Platforms | Linux, Windows, macOS. The announcement says that the same app runs on iOS and Android; its own list of limits says "nothing has run on an Android device yet" | doc |
| Links or loads | **GTK 4 on Linux, always.** The window is a `GtkApplicationWindow` with a `GtkGLArea`, and GTK puts the picture on the screen. The default build is cgo and also links WebKitGTK 6.0. With `CGO_ENABLED=0 -tags purego` both are loaded at run time and WebKitGTK may be missing: it was here | code; seen in the spike |

## Side by side

| Criterion | go-gui as klados uses it | FluidUI v3.2.0 | Evidence |
|---|---|---|---|
| Big list, own cells | klados' own canvas list; 60 fps at 4K on the owner's machine | `VirtualList` paints rows by index and is enough for the spike; pinned and resizable columns, selection by object would be ours again. No GPU number | spike; NATIVE_UI_SPIKE |
| Text | go-glyph: shaping, bidi incomplete, own fonts by a patch, warns of missing glyphs by a patch | HarfBuzz port, clusters kept whole, own UI and code font by an option, system fonts as fallback. Seen: Chinese, Korean, Hebrew, Arabic, a joined emoji in colour, a flag. One mixed line came out in the wrong order: an Arabic word moved to the end | spike, code |
| Measuring | The width of a string is all that klados' editor and terminal use | The same call is there | code, `Renderer.Measure` |
| Code editor | klados' own core and widget | Text area with undo and line numbers; highlighting for Go, JSON, JS, TS, Python and shell, **not YAML**. klados' core would stay, the widget be new | doc, code |
| Input methods | text-input-v3, IBus, fcitx (4 since 0.102.0); never tried by us | GTK's own on Linux; a canvas can take part through a public interface. Tried by them with real IBus and Microsoft Pinyin; Wayland and macOS "still need" it | their `host-capabilities.md`; our headless test |
| Terminal, log view | klados' own on canvases, readable by a screen reader | A terminal of 5,400 lines without anything for screen readers; log lines through `VirtualList`. klados' own would be ported | code |
| SVG | yes | yes | code |
| Several windows | yes, one goroutine draws all | yes, one main thread and one GL context for all | code |
| Menus, dialogs, tooltips, clipboard, drag | yes; file dialogs through klados' portal code | yes, and native menus, tray, notifications, GTK's portal dialogs. `PointerEvent` has no button, so back and forward of a mouse are lost | code |
| Wayland, scale | Native; a patch for the first size; fractional scale by the compositor's protocol | Native through GTK 4. It takes GTK's whole-number scale, so at 1.5 it draws at 2 and GTK shrinks the picture (read, not tried). Seen at 1 and 2 | code, `surface_linux_cgo.go`; spike |
| NVIDIA | Measured by the owner: 9 of 4,999 frames dropped | Its authors saw 31 to 34 frames a second on Wayland with GTK's Vulkan renderer, and force the GL one, with which they report 60, at 1440x900 | code, `gsk_linux.go`; not measured by us |
| NixOS | Needs a library path | The same with more libraries. Software rendering looks for Mesa in `/usr/share` and does not start; the spike patches it | spike |
| Screen readers, Linux | Names, roles, text and caret, by two patches of 3,500 lines | The same, built in; tried by them with Orca 50.3 | code, their `accessibility-linux.md` |
| Windows, macOS | Names and roles; no text | Text, caret and ranges on both; tried by them with Narrator and VoiceOver. Windows on amd64 only | code, their documents |
| Headless tests | Find by role and name, use, and **draw** in a test window | Find by role and name and use, without any display: seen. Drawing needs a window or `wails3 shot`; the test renderer is internal to Wails | our `headless_test.go` |
| Packages | One binary that loads Wayland or X11 and GL; no GTK | One binary that needs GTK 4 (4.8 or newer) on the user's machine | code |
| Frames | klados' code runs at each frame, on one goroutine; frames come when something changed | Sleeps until something changes; own code on the UI thread, slow work off it | doc |
| Changes of the API | 17 entries marked BREAKING in 0.102.0 (22 December) alone | One release so far | release notes |

## Measured

The list of the earlier spikes: the same core (`spikes/nativeui/core`), 100,000
synthetic pods, 8 columns, a filter field, sort by header. Both spikes ran in turns on 24
December 2026 on the owner's machine under Xvfb with Mesa's software GL, bound to two
cores, while ten agents worked on it. Each frame scrolled 1,000 rows, 201 frames a run,
nothing changing in the cluster. The load is that of one minute before and after. The
scroll runs are from before a repair of the spike that concerns only what it does at rest;
the numbers at rest are from after it.

| | go-gui | FluidUI | Load (go-gui; FluidUI) |
|---|---|---|---|
| 1600x1000: building a frame, avg / p95 (ms), turn 1 | 2.45 / 4.37 | 7.61 / 12.20 | 22 to 51; 51 to 37 |
| turn 2 | **1.43 / 1.94** | **5.94 / 6.30** | 37 to 32; 32 to 32 |
| allocated per frame (KB), turns 1, 2 | 524, 524 | 1,411, 1,105 | |
| 3840x2160: building a frame, avg / p95 (ms), turn 1 | 5.90 / 9.61 | 20.61 / 51.81 | 59 to 46; 46 to 38 |
| turn 2 | **3.09 / 4.34** | **14.98 / 25.18** | 38 to 31; 31 to 36 |
| allocated per frame (KB), turns 1, 2 | 1,401, 1,129 | 4,085, 4,315 | |
| Memory with 100,000 pods open, 4K (MB) | 1,804, 1,814 | 2,063, 2,094 | |
| Memory with 1,000 pods, 1600x1000, not shared (MB, 3 turns) | 123 to 138 | 284 to 300 | 27 to 37 |
| Start to a window, 1,000 pods (ms), fastest of 3 | 1,485 | 1,031 | 27 to 34 |
| CPU while nothing changes (% of a core) | 0.2 to 0.4 | 5 to 9 | 27 to 37 |
| Threads | 6 or 7 | 19 or 20 | |
| Binary, stripped, with klados' services (MB) | 98.0 | 108.2, and GTK 4 beside it | |

How to read it:

- `build` is not quite the same thing. For go-gui it is view, layout and render list; for
  FluidUI layout, painting and the recording of GL calls. What the GPU does is in neither:
  go-gui draws on the CPU by itself when GL is software, FluidUI leaves it to Mesa, so the
  time after `build` and the frame rate compare nothing here and are left out.
- FluidUI took three to five times go-gui's CPU time for a frame of new rows, and two to
  four times its allocations. **About a third of that is the spike's**: it clips each cell.
  Without that, in turns with it at 1600x1000 (load 35 to 47): 4.23 ms and 760 KB against
  5.91 ms and 1,260 KB. A better list would come to about three times go-gui's.
- In December, on a quiet machine and the real card, go-gui had 2.52 ms on average at 4K.
  If the factor holds there, FluidUI needs 8 to 12 of the 16.7 ms of a frame before GTK
  presents it [inferred]. The budget is 4 ms (8.5 of the plan).
- A scroll by less than a page is cheaper for FluidUI, which moves the pixels it has.
- While idle it wakes once a second, paints nothing, and GTK presents the same picture
  again. With a GPU that costs less than here.

**What this does not say.** No GPU was involved, and no Wayland compositor in the numbers.
Whether FluidUI holds 60 frames a second at 4K on the owner's card is open, and only the owner
can see it, with the same test as in December:

```sh
SPIKE_SCROLLTEST=40 mise run spike:wailsgpu    # and spike:gogui, one after the other
```

**The rest of the spike.** Typing in the filter field, selecting all and filtering worked
under Xvfb; typing Chinese through `xdotool` lost letters, which may be `xdotool`. As a
Wayland client of a private Weston it drew at scale 1 and 2. Four tests without a display
find a field by role and name, type mixed text, delete a joined emoji as one character,
undo, commit a preedit, pick a row of 100,000, and check that a dialog has its name and
that a password is not in the tree (`headless_test.go`, `dialog_test.go`).

Writing the spike took one patch for a number that FluidUI keeps to itself (when a
frame was drawn) and one for the path of Mesa. Beside klados' modules it did not
compile until `clipperhouse/displaywidth` was raised to v0.11.0 by hand.

## What a move would cost

| | Lines | Tests |
|---|---|---|
| Stays: `internal/ui` (state, list, editor, terminal, logs, templates, screens' logic) | 38,543 | 17,748 |
| Written again: `internal/native` (109 of its 113 files use go-gui) | 33,410 | 22,187 |

- The largest parts: `app` 12,100 lines, the renderer of templates 10,000, list 2,400,
  editor 2,200, terminal 1,600.
- It is not a translation. go-gui rebuilds its views at each frame from the state;
  FluidUI builds them once and binds values. Every screen changes its form.
- 101 of 111 features are there now ([NATIVE_PARITY.md](NATIVE_PARITY.md)). They would
  have to be shown to work a second time, while the webview client goes on being kept.
- klados' eight patches of go-gui and the one of go-glyph:

| Patch | With FluidUI |
|---|---|
| Wayland size of the first frame | not needed, GTK does it |
| AT-SPI registration; AT-SPI protocol (1,885 lines); text for screen readers (1,656) | not needed |
| Name of a dialog; password on the bus | not needed, tested |
| Fonts from memory (go-glyph) | mostly not needed; no word about missing glyphs |
| Hook for a drawn frame | **comes back** |
| Back and forward of a mouse | **comes back** |

- New gaps: GTK 4 on every Linux machine, whole-number scale, no public way to draw in a
  test, an unstable `Renderer` under all of klados' canvases.

## What staying costs

- Nine patches, 4,200 lines, nothing upstream. Since 26 December they are commits in
  forks of go-gui and go-glyph ([NATIVE_PORT_PLAN.md](NATIVE_PORT_PLAN.md), 5.2).
- **It is getting cheaper.** go-gui merged #1680 on 24 December, which rewrites its
  AT-SPI bridge as our largest patch does (registration, protocol, roles, window). It is
  in no release yet, and it does not have `Text`, so our patch for text stays and has to
  be fitted to it.
- Version 0.102.0 (22 December) ended the pause that the plan recorded. klados moved to
  it on the 24th: no change of its code was needed, seven of the nine patches apply as
  they are and two were fitted. All nine are still needed. What
  changed, and what #1680 will replace: [NATIVE_PORT_PLAN.md](NATIVE_PORT_PLAN.md), 5.2.1.
- People: since 1 December 65 commits by Olaf Sabatschus, 30 by Mike Ward, 5 by a third.
  FluidUI has one maintainer and an AI account; go-gui is the smaller project, but not
  the one with fewer people in the code.
- The exit stays what section 5.3 of the plan says: keep the fork. FluidUI is now a better
  second exit than Gio or Qt were, without cgo and with accessibility.

## Can the two share something?

| | |
|---|---|
| Accessibility adapters | **Yes, as source.** `accessibility/windows` (2,900 lines, UI Automation with text ranges) and `accessibility/macos` (2,000, NSAccessibility) are Go without cgo and take a plain list of nodes. They are `internal` to Wails: copy with the MIT notice, do not import. The parity document has this gap at 400 lines a system; these show that it is more |
| One process, both toolkits | No. go-gui and GTK (or AppKit) each want the main thread and its event loop |
| Webview beside native views | With FluidUI, yes: it has windows of both kinds in one app and a web view inside a window. But that needs GTK 4 and WebKitGTK 6.0, and klados' shell is on Wails v3.0.0-alpha.92 with GTK 3 and WebKit2GTK 4.1. It would make sense only with a move |
| Updater | Possible: `v3/pkg/updater` imports nothing of Wails' windows itself. Not tried |
| Packaging | Nothing to gain: `internal/native/packaging` uses the same nfpm |

While both clients exist they stay two processes, as section 7.3 of the plan has it.

## What would change the verdict, and when to look again

Look again when **one** of these is true:

1. go-gui stops for three months, changes its licence, or breaks something that the fork
   cannot carry (5.4 of the plan).
2. The owner's weeks with the native client find something in go-gui that cannot be
   repaired: pace with two windows, input methods, a card that is not NVIDIA.
3. Wails calls FluidUI stable, `Widget` and `Renderer` with it, **and** the scroll test at
   4K on the owner's machine drops no more frames than go-gui's.

Otherwise once, in **June 2027**: by then FluidUI has half a year of releases, and one can
see whether its API holds, who writes it, and what its users report. The spike is kept
for that day.

## Not verified

- Anything on a real display, a GPU, Windows or macOS. What is said of Narrator,
  VoiceOver, Orca and input methods with FluidUI is what its authors wrote down.
- The page of the announcement refuses automated readers (403). Its text was read from
  the repository at the tag, `docs/mpress/content/blog/wails-v3-2-released.md`.
- "100+ components": the reference has 115 pages. Not counted as components.
- go-gui 0.102.0 on a real display: klados was built on it and tested without one.
