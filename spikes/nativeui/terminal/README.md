# The native terminal and log view on go-gui

> **A spike of December 2026, kept as a record**; `mise run spike:check` still builds it. The terminal and the log view moved into the product: `internal/ui/term`, `internal/ui/logview`, `internal/native/widgets/term` and `logview`.

The second large custom widget a native klados needs, after the YAML
editor (`../editor`): the exec terminal and the logs panel. It is built the
way the editor is, so that it can move into the product. Research and
verdict: `docs/NATIVE_UI_SPIKE.md` ("The terminal on go-gui").

| Module (directory) | Imports | What it is |
|---|---|---|
| `terminal/` (`github.com/Vilsol/klados/spikes/nativeui/terminal`) | uniseg | The toolkit-agnostic core. `vtparse`: the escape-sequence parser. Root package `terminal`: the emulator (screen, modes, scrollback, reflow, selection, search, damage, key/mouse/paste/focus encoding). `logview`: the log viewer's store and view model. `internal/corpus`, `internal/sample`: test support. |
| `terminal/gogui/` | the core, go-gui | The widgets: `Terminal` (rows drawn in bands of `DrawCanvas`es, input, clipboard, scrollbar, search bar, IME) and `LogView` (toolbar, rows, scrollbar). Shared cell painter. No klados import. |
| `terminal/demo/` | klados, `spikes/nativeui/core`, the core, the widgets, go-gui (patched) | The demo window and `kconn`: exec sessions and log streams through `internal/exec` and `internal/logs` in process. |
| `terminal/compare/` | the core, charm.land/cvt, go-term | The evidence for the library decision: corpus, recorded sessions, throughput and memory against two Go emulators, plus the tools that recorded the sessions and produced the screens (`cmd/record`, `cmd/golden`). |
| `core/podstreams/` (in the spikes' core module) | klados, creack/pty | Pod `exec` (SPDY, remote command v4) and `log` for the fake cluster, which had neither. |

Rules, as for the editor: the core imports no toolkit and no klados; the
widgets import no klados; only the demo wires them. Everything that is not
drawing or event mapping lives in the core and is tested there.

### How the modules move out of `spikes/`

1. The core moves as it is (`github.com/Vilsol/klados/terminal` or its own
   repository). Its testdata (corpus, recorded sessions) goes with it.
2. The widgets move next to it and pin the go-gui fork.
3. `demo/kconn` moves into the application (`internal/ui/termconn`). With it
   the exec and log planes would grow an in-process API instead of the
   `Conn` shim (see "What klados' backend needs" below).
4. `core/podstreams` is test support: the fake cluster's exec and logs. It
   belongs in `internal/realtime/synthetic` once the product's tests want
   exec and logs against the fake cluster.

## Run on NixOS

From the repository root:

```sh
mise run spike:terminal                 # a shell in a fake pod, and the pod's logs
SPIKE_TERM_ARGS="--shell zsh" mise run spike:terminal
SPIKE_TERM_ARGS="--tab logs --log-lines 1000000" mise run spike:terminal
SPIKE_TERM_TEST=1 mise run spike:terminal    # the scripted TERMTEST measurements
mise run spike:terminal:test            # core, comparison, widgets, klados integration (-race, sandboxed)
mise run spike:terminal:bench           # parser, throughput against cvt and go-term, memory, 1M-line log view
mise run spike:terminal:verify          # screenshots under Xvfb (never your display)
mise run spike:terminal:build           # bin/klados-terminal-demo only
```

**The shell is a real local shell.** The fake cluster has no containers, so
`exec` into its pod starts your system's bash (or zsh, sh) in a PTY. It
runs with a scrubbed environment: `HOME` and the XDG directories are the
demo's temporary directory, no rc files (`--norc`, `zsh -f`), no
`DISPLAY`, `WAYLAND_DISPLAY`, session bus or `KUBECONFIG`, the prompt says
`pod`. Programs you start there still run as you on this machine, with
`PATH` from the demo's shell: `vim`, `htop`, `less`, `git` work, and so
would `rm`. `--no-local-shell` offers only the built-in `klados-echo`.
Everything else is as in the other spikes: config, state and the kubeconfig
go to a temporary directory, and your `~/.kube` and `~/.config/klados` are
never read.

Output from the shell travels klados' own exec path: `ExecService` →
`internal/exec.Manager` → client-go's SPDY executor → the fake API server's
`/exec` endpoint → the PTY, and back through `Manager`'s output buffer
into the widget. Input goes the other way as binary frames, resizes as
`{"type":"resize"}` text frames, exactly as the WebSocket route carries them
today. The logs tab is fed by `LogService` → `internal/logs.Streamer` →
the fake `/log` endpoint (generated lines for the pod's two containers,
`[app]` and `[sidecar]`, with timestamps, then new ones every 50 ms).

### Things to try

1. In the shell: `vim`, `htop`, `less /etc/services`, `tmux`, `man ls`,
   `ls --color`, `git log --graph --color` in a repository, a long `seq 1
   100000` (then Shift+PageUp, the scrollbar, Shift+Home).
2. Resize the window while vim or a long wrapped line is on screen: vim
   redraws, the shell's lines reflow, the cursor stays in its line.
3. Select with the mouse (double click: word, triple: line, Alt: block,
   Shift+click extends), Ctrl+Shift+C, then Ctrl+Shift+V or middle click.
   In vim or htop, which take the mouse, hold Shift to select.
4. Ctrl+Shift+F: search the scrollback (Enter goes to older matches).
5. Ctrl+click a URL, or an OSC 8 link (`printf '\e]8;;https://example.com\e\\link\e]8;;\e\\\n'`):
   the status bar shows the target (the demo does not open a browser).
6. `printf '\e[?2004h'` is what readline does; paste several lines and they
   arrive as one bracketed paste.
7. Ctrl+PageDown: the logs. Scroll up (follow stops; End resumes), Ctrl+L
   filter (`error`, or a regexp with `.*`), Ctrl+F search (Enter, Shift+Enter),
   W wrap, T timestamps, F follow, H level colours, drag to select, Ctrl+C.
   A− and A+ in the toolbar change the font size of both tabs; Clear empties
   the terminal and its scrollback.
8. Try an input method (fcitx5 with mozc or pinyin) in the shell. Nothing
   here has exercised one yet.

### The scripted test, for numbers on your GPU

```sh
SPIKE_TERM_TEST=1 mise run spike:terminal
```

It waits a second for the prompt, then prints one `TERMTEST` line per
scenario (frame figures as the editor's `EDITORTEST`: build, submit,
interval, dropped, allocations; dropped counts against `SPIKE_REFRESH_HZ`,
default 60):

| Line | What happens |
|---|---|
| `throughput` | 64 MB (`SPIKE_TERM_MB`) of coloured log-like output written into the terminal as fast as it parses, while frames render. MB/s is the emulator's rate with the widget drawing |
| `throughput-exec` | the same 64 MB from the pod's built-in `klados-stream` through klados' exec path; how much arrived and how much `internal/exec` dropped |
| `fullscreen` | 600 frames, each a synchronized redraw of every cell in new colours (htop or a dashboard at full speed); parse time per frame |
| `scrollback` | scrolling the scrollback (100,000 lines after `throughput`) from the end to the top and back |
| `resize` | 120 resizes, one per frame, alternating 17 columns narrower and back, with the full scrollback: reflow time |
| `logs-load` | the logs tab's history (500,000 lines per container, a million in all) through `internal/logs`: time, MB/s, heap |
| `logs-scroll` | the million lines from the top to the end, about 1,000 frames |
| `logs-filter` | filter `error` and regexp search `items/9\d\d` over them |
| `logs-follow` | follow mode while 2,000 lines arrive per frame |

`SPIKE_TERM_TEST_EXIT=1` quits after the last line. Run it maximised at 4K
for the full-screen figures: the terminal is then about 480x130 cells.

## Keyboard

**Terminal** (today's xterm.js keys where it has them):

| Keys | Action |
|---|---|
| Ctrl+Shift+C, or Ctrl+C while text is selected | Copy (Ctrl+C otherwise goes to the program) |
| Ctrl+Shift+V, Shift+Insert, middle click | Paste (bracketed when the program asked for it) |
| Ctrl+Shift+F; Enter / Shift+Enter; Esc | Search the scrollback and screen: older / newer match |
| Shift+PageUp/PageDown, Shift+Home/End, Ctrl+Shift+Up/Down, wheel | Scroll the scrollback; typing returns to the bottom |
| Ctrl+Shift+A | Select all |
| Mouse: drag, double, triple, Alt+drag, Shift+click | Select characters, words, lines, a block; extend |
| Shift + mouse | Select even when the program takes the mouse |
| Ctrl+click | Open an OSC 8 link or a URL (`Options.OnOpenLink`) |
| Ctrl+PageUp/PageDown | Left to the host (the demo switches tabs) |
| everything else | To the program, encoded as xterm does (modifiers, application cursor keys, F1–F12) |

**Logs**: Ctrl+F search, Ctrl+L (or Ctrl+Shift+F) filter, Enter/Shift+Enter
next/previous match, Esc back from a field, PageUp/PageDown, arrows,
Home, End (follow), W wrap, T timestamps, F follow, H level colours, Ctrl+A, Ctrl+C,
Shift+wheel or Left/Right scroll sideways without wrap.

## Library or our own: the evidence

Three candidates were run through the same corpus and benchmarks
(`compare/`, `mise run spike:terminal:bench`):

- **charm.land/cvt v1.0.0** (MIT): Charm's emulator, the renamed
  charmbracelet/x/vt. Toolkit-agnostic, takes any `io` stream.
- **go-term v0.21.0** (MIT): go-gui's own terminal widget, very complete
  (reflow, search, kitty graphics, bidi). Its emulator is unexported; it
  was reached through its test helper `CaptureFixture`.
- **this core**.

The corpus: `testdata/conformance.in` holds 77 escape-sequence cases
(cursor motion, erase, insert and delete, scroll regions, origin mode,
autowrap and the pending-wrap edge cases, tabs, alternate screens, insert
mode, charsets, wide characters, combining marks, emoji, REP, DECALN,
RIS, DECSTR, C0 inside CSI, CAN, LNM, invalid UTF-8, DECCOLM).
`compare/cmd/golden` ran each through **tmux 3.6a** as an independent
oracle. 64 screens are tmux's untouched; 13 follow xterm where tmux
differs (each says why in `testdata/conformance.override`: tmux keeps a
pending wrap one column past the edge, prints tabs and DEC line drawing
raw in captures, and lacks CHT, HPR, VPR and LNM). `testdata/sessions/`
holds 13 recordings of real programs (`compare/cmd/record`: vim with
syntax, a split and Unicode, less with search, htop, a nested tmux with
splits, a colourful bash, seven vttest screens), compared on tmux's final
screen.

| | this core | cvt | go-term |
|---|---|---|---|
| Corpus, 77 cases, screen right | **77** | 66 | 72 |
| … of them the 64 tmux-only cases | **64** | 54 | 61 |
| Recorded sessions, 13 | **11** (2 known: a contested flag-emoji width in vim; vttest's autowrap screen, where tmux is the one that is wrong) | 9 | 10 |
| Throughput, ASCII lines, 200x50 / 480x135 (MB/s) | **80 / 54** | 37 / 40 | 64 / **62** |
| Throughput, SGR-heavy logs | **90** / 59 | 47 / 44 | 86 / **68** |
| Throughput, CJK, emoji, combining | **43 / 38** | 35 / 19 | 25 / 16 |
| Throughput, full-screen colour redraws | **180 / 178** | 82 / 75 | 82 / 64 |
| Scrollback, 100,000 coloured 120-column lines | **25 MB** (262 B/line) | 1,360 MB (14 KB/line) | not measurable from outside |
| Reflow on resize | yes (scrollback recounted, not rewritten) | no | yes |
| Feed from any byte stream (exec over SPDY) | yes | yes | no: it spawns its own PTY (`Cfg.Command`); a stream needs a fork |
| Toolkit-free | yes | yes | no: emulator and widget are one package that imports go-gui |
| Dependencies | uniseg | ultraviolet (a pseudo-version), x/ansi | go-gui, go-glyph, creack/pty, x/text |

Throughput: `GOMAXPROCS=6` on a 12-core Ryzen while other work ran; each
figure is three 8 MB passes, ±15 % between runs.

**Decision: our own core.** cvt fails basic cases (ED 1, IND/NEL, IRM,
DECALN, SCOSC, C0 inside CSI), has no reflow, and keeps 14 KB per
scrollback line, which rules out long sessions. go-term's emulator is the
most complete of the three and as fast, but it is not separable: it is
unexported, welded to its widget and its PTY, so using it means forking
13,500 lines and cutting them apart. The core here is 3,400 lines, passes
everything the other two pass, and was shaped for what klados needs (an
exec stream in, a compact scrollback, damage for banded drawing). go-term
stays the reference for the drawing side, as go-edit was for the editor.

## Measured

On this machine (12-core Ryzen, `GOMAXPROCS=6`, others' work running;
±15 % between runs).

**Core**

| | |
|---|---|
| Parser alone, ASCII / SGR-heavy (`BenchmarkParser*`) | 1.9–2.1 GB/s / 370–480 MB/s |
| Emulator, see the table above | 54–180 MB/s depending on content and width |
| Fuzzing | `FuzzParser` 400,000 execs in 60 s and `FuzzTerminal` (with resizes, checking screen invariants) 560,000 in 90 s, no failure after the fixes they found (two wide-character edge cases) |

**Log view** (`TestMillionLines`, 1,000,000 generated lines, 116 MB)

| | |
|---|---|
| Ingest (ANSI to style runs, timestamps split) | 182 ms (638 MB/s), 137 MB heap |
| The last page (follow) | 0.17 ms |
| Filter `error` (122,642 lines) | 108 ms, on a goroutine |
| Regexp search `items/9\d\d` (7,383 matches) | 161 ms, on a goroutine |
| Scroll 500 wrapped rows and build a page | 1.3 ms |

Today's panel keeps 50,000 lines.

**klados' exec path** (`demo/kconn`, `TestExecFastStreamLoss`):
`klados-stream 16` sent 16.8 MB through `internal/exec`; **4.6 MB reached
the terminal, 12.2 MB were dropped** by `Manager`'s output writer, which
discards a chunk when its 256-chunk buffer is full instead of applying
backpressure (`exec stdout dropped (backpressure)` at debug level). The
web terminal has the same writer: `cat` of a large file through today's
exec loses output too. The fix is in the backend (block, or flow-control
the WebSocket), not in any client.

**TERMTEST under Xvfb** (`verify/terminal-termtest.sh`, 1600x1000, 202x48
cells, llvmpipe: submit and intervals measure the CPU rasteriser; build,
parse and reflow carry over):

| Scenario | Result |
|---|---|
| throughput | 64 MB in 1.06 s (60.5 MB/s) while rendering; build avg 2.69, p95 4.19 ms |
| throughput-exec | 17.2 of 64 MB arrived through internal/exec; 47 MB dropped |
| fullscreen | 600 frames, every cell new; parse avg 0.07 ms; build avg 0.94, p95 2.62 ms |
| scrollback | 100,000 lines, 2,003 frames; build avg 2.02, p95 2.63 ms |
| resize | reflow with 99,953 scrollback lines avg 0.56, max 0.83 ms; build avg 0.64 ms |
| logs-load | 1,012,565 lines (113.7 MB) through internal/logs in 0.28 s; process heap 365 MB |
| logs-scroll | 1,001 frames over a million lines; build avg 1.61, p95 2.12 ms |
| logs-filter | filter 115 ms, regexp search 186 ms |
| logs-follow | 2,000 lines a frame; build avg 1.45, p95 1.77 ms |

**Tests.** `mise run spike:terminal:test`: the corpus and the sessions;
unit tests for scrollback, reflow (narrowing, widening, wide characters,
height changes with pull-back), alternate screen, selection modes, search
(plain, case, regexp, across a soft wrap, after wide characters), SGR,
replies, OSC, input, mouse and paste encoding, damage; property tests of
random escape streams with random resizes; two fuzzers; log view store,
filter, search, follow, wrap, selection, a million lines, concurrent
append; the widgets through go-gui's test window (typing, keys, resize,
copy and paste, scrollback view, damage to bands, mouse reporting and
wheel, pixels from the CPU renderer, a 4K-sized full redraw); and klados
integration (echo through exec, a real shell with resize, logs with follow
and tailLines, the exec output loss).

## go-gui: version, surface, patches

**Pinned:** `github.com/go-gui-org/go-gui v0.101.0` and go-glyph v1.31.0
(for `Typeface`), MIT. The demo builds against the patched copy
(`demo/build.sh`, patches 0001 and 0002 from `../gogui/patches`, as the
editor). No new patch was needed.

**APIs the widgets use** (check these after a go-gui upgrade):

- Views: `gui.Column`, `gui.Row`, `gui.Stack`, `ContainerCfg` (`ID`,
  `Focusable`, `AcceptsTextInput`, `Sizing`, `Padding`, `Spacing`, `Clip`,
  `Color`, `A11YRole`, `A11YCfg`, `OnKeyDown`, `OnChar`, `AmendLayout`,
  `Content`, `Height`).
- `gui.DrawCanvas` with `DrawCanvasCfg` `ID`, `Sizing`, `Height`, `Version`,
  `Clip`, `OnDraw`, `OnAnyClick` (right and middle presses for mouse
  reporting), `OnMouseMove`, `OnMouseScroll`, `OnMouseLeave`.
- `DrawContext`: `FilledRect`, `Rect`, `FilledRoundedRect`, `Text`,
  `TextWidth`, `Width`, `Height`.
- `TextStyle`: `Family`, `Size`, `Color`, `Typeface` (bold, italic),
  `EmojiBoxWidth` and `CellWidth` (wide cells; go-glyph sizes colour emoji
  and CJK fallback faces to the two-cell box).
- `gui.Input`, `gui.Button`, `gui.Text`, `gui.ScopeID`, `gui.ScopeIDN`.
- `Window`: `TextMeasurer`, `BackingScale`, `IsFocus`, `SetFocus`,
  `QueueCommand`, `UpdateWindow`, `MouseLock`/`MouseUnlock`,
  `SetMouseCursorIBeam`/`Arrow`/`PointingHand`, `SetClipboard`,
  `GetClipboard`, `IMEComposing`, `IMECompText`, `IMESetRect`.
- `Event`: `KeyCode`, `Modifiers`, `CharCode`, `IMEText`, `MouseX`,
  `MouseY`, `MouseButton`, `ScrollY`.
- Tests: `NewTestWindow`, `TestRender`, `TestFocus`, `TestKey`, `TestType`,
  `SetClipboardFn`, `SetClipboardGetFn`, `soft.RenderToImage`.

**Workarounds and findings:**

1. **Text is emitted every frame.** A `DrawCanvas`'s `Version` caches its
   tessellation and skips `OnDraw`, but go-gui re-emits the cached text
   commands each frame (with a width measure). Damage tracking therefore
   saves the cell walk and run building of unchanged bands, not the text
   submission. The frame cost of a full terminal is proportional to its
   text runs whether they changed or not.
2. **Bands.** One canvas per 8 rows (`Options.BandRows`): a line of output
   redraws one or two bands; a full-screen program redraws all.
3. **Grid alignment.** Runs of ASCII share one `Text` call at the cell
   width measured from the font; any non-ASCII cell is drawn alone at its
   column (fallback fonts have their own advances), as go-term does.
4. **Canvas text above shapes** (the editor's finding) suits a terminal:
   backgrounds, selection, matches and the block cursor are shapes behind
   the text; the cursor cell's text is drawn in the background colour.
5. **Key routing.** The focused widget sees keys before the window's
   `OnEvent`, so the host's shortcuts (Ctrl+PageUp/PageDown) must be left
   unconsumed by the terminal.
6. **No primary selection.** go-gui has one clipboard; middle click pastes
   it. No `PRIMARY` on Linux.
7. **Fonts.** No fontconfig: go-gui scans `XDG_DATA_DIRS/fonts`. Under
   Xvfb, CJK and emoji needed Noto CJK and Noto Color Emoji added
   (`spike:terminal:verify` does it); on a desktop the system's font
   directories are on `XDG_DATA_DIRS`.

## What klados' backend needs for a native terminal

- `internal/exec`: output must not be dropped (above). An in-process API
  (`Open(ctx, …) (io.ReadWriteCloser, resize func)`) instead of a
  WebSocket-shaped `Conn`; `CloseSession` should end a running stream (its
  context is not the stream's today).
- `internal/logs`: an in-process reader of the same frames; the
  `[container]` prefix before the timestamp makes timestamps harder to
  parse than necessary (the log view handles it).

## Dependencies and licences

| Module | Licence | Used by |
|---|---|---|
| github.com/rivo/uniseg v0.4.7 | MIT | core |
| github.com/go-gui-org/go-gui v0.101.0, go-glyph v1.31.0 | MIT | widgets, demo |
| github.com/creack/pty v1.1.18 | MIT | `core/podstreams` (local shell), `compare/cmd/record` (v1.1.24) |
| charm.land/cvt v1.0.0 | MIT | `compare` only |
| github.com/go-gui-org/go-term v0.21.0 | MIT | `compare` only |
| k8s.io/* (through klados) | Apache-2.0 | demo, podstreams |

No cgo in the core, widgets or demo (`CGO_ENABLED=0`).

## Known limits

- **IME is not verified.** Wired as in the editor (preedit drawn at the
  cursor, candidate rectangle, commit sent to the program); no input method
  was run.
- **Accessibility:** a text-area role and a label; the screen's text is
  not exposed.
- **Not implemented:** sixel and kitty graphics, kitty keyboard protocol,
  DECSLRM (left/right margins), DECCOLM's width change (its clear and home
  are done), double-width and double-height lines, blinking text (drawn
  steady), bidi (left to right), JSON/logfmt/klog highlighting in the log
  view (level words are coloured), paging older history in, OSC 52
  clipboard reads (writes go to `Options.OnClipboard`, off by default),
  hyperlink hover underline only with Ctrl held, a visual bell, right-click
  menu, URL detection in non-ASCII rows.
- **Scrollback:** 100,000 lines or 64 MB by default. A row's width at the
  time it scrolled off is kept, so reflow of the scrollback is exact; rows
  pushed by a scroll region that does not reach the bottom shift absolute
  row numbers of the screen below it (a selection there may move).
- **Log view:** a wrapped line's rows are counted per frame from the top
  of the view, so the scrollbar is by lines, not rows. Two million lines
  are kept by default; older ones drop with their text chunks. ANSI cursor
  movement in logs is ignored (colours and tabs are kept).
- **Contested widths:** flags and some emoji sequences are as wide as
  uniseg says; programs that use another table (vim's) can disagree, as
  they do in every terminal.
