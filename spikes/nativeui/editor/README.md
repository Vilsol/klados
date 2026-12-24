# The native YAML editor on go-gui

> **A spike of December 2026, kept as a record**; `mise run spike:check` still builds it. The editor moved into the product: `internal/ui/editor`, `internal/ui/yamledit`, `internal/ui/yamlview`, `internal/native/widgets/editor`.

This is the first real component of a possible native klados: a YAML editor that should
survive into the product. It is built in three layers so that the editor logic
does not depend on go-gui or on klados. The research and the verdict are in
`docs/NATIVE_UI_SPIKE.md` ("The editor on go-gui").

| Module (directory) | Imports | What it is |
|---|---|---|
| `editor/` (`github.com/Vilsol/klados/spikes/nativeui/editor`) | uniseg, go.yaml.in/yaml/v3; chroma in a benchmark only | The toolkit-agnostic core: no go-gui and no klados. Packages: `text` (the rope, columns and graphemes), `yamlsyn` (incremental tokeniser and structure queries), `schema` (completion, hover and validation from a JSON Schema), `diff` (line and intra-line diff), and the root `editor` (document, selections, undo, commands, YAML helpers, search, viewport math, the completion popup model, the session and background linting). |
| `editor/gogui/` (`…/editor/gogui`) | the core, go-gui | The widget: it maps go-gui events to core commands and draws a `Session` on three `DrawCanvas`es (gutter, text, overlay). It also has the search bar (go-gui `Input`s) and the side-by-side `DiffView`. It does not import klados. |
| `editor/demo/` (`…/editor/demo`) | klados, `spikes/nativeui/core`, the core, the widget, go-gui (patched) | The demo window, plus `objedit`: the klados side of editing one object (raw read, raw replace, the conflict flow, Format). |

Rules that keep the layers usable later:

- The core has no go-gui import and no klados import.
- The widget has no klados import.
- Only the demo wires them together.
- Everything the widget does that is not drawing or event mapping lives in the core and is tested there.

### How the modules move out of `spikes/`

1. The core moves with no code changes. Change its module path (for example
   `github.com/Vilsol/klados/editor`, or a separate repository). `internal/sample` is test
   support only.
2. The widget moves next to it (`…/editor/gogui`) and pins the go-gui fork.
3. `objedit` moves into the application, probably under `internal/ui/yamledit`.
   The demo's `main.go` does not move; it is reference wiring.
4. The schema fixtures (`schema/testdata/*.schema.json`) come from klados' own
   `SchemaService.GetSchema`, through `demo/objedit/fixtures_test.go`. After the
   move, that test goes where `internal/services` can be imported.

## Run on NixOS

From the repository root:

```sh
mise run spike:editor                  # the demo against the fake cluster
SPIKE_EDITOR_ARGS="--big 20" mise run spike:editor    # a generated 20 MB YAML file
SPIKE_EDITOR_ARGS="--file some.yaml" mise run spike:editor
mise run spike:editor:test             # core, widget and klados integration tests (-race, sandboxed)
mise run spike:editor:bench            # benchmarks (BENCH=Rope BENCHTIME=2s ... to narrow)
mise run spike:editor:build            # bin/klados-editor-demo only
```

The run task wraps the binary in the `gogui` shell of `spikes/nativeui/flake.nix`
(libwayland, libxkbcommon, libEGL, libdecor and libgbm on `LD_LIBRARY_PATH`, and
DejaVu fonts). Config, state and the kubeconfig go to a temporary directory, as in
the list spike. Your `~/.kube` and `~/.config/klados` are never read.

### What to try in the window

1. Pick **Deployments** and an object. The YAML is read from the API server
   (`GetResourceRaw`), not from the realtime cache.
2. **Edit** (or Ctrl+E). Type, Enter (auto-indent), Tab and Shift+Tab, Ctrl+/,
   Ctrl+Z and Ctrl+Shift+Z, Ctrl+D, Alt+click, double and triple click,
   Ctrl+F (search, regexp, replace).
3. Completion. On a new line under `spec:` type a few letters, or press
   Ctrl+Space. Up/Down select an entry; Enter or Tab inserts it. Each entry shows
   its type and description. Hover a key for its description.
4. Diagnostics. Type `replicas: three` or a key the kind does not have. A red or
   yellow underline and a gutter dot appear; hover them for the message.
5. **Save** (Ctrl+S). Then the conflict: Edit, change something, press
   **Change at source** (Ctrl+Shift+B; the fake cluster then changes the object
   the way another client would), and Save. The banner shows both
   resourceVersions and the changed fields. **Refresh** (Ctrl+R) keeps your text,
   moves only its `metadata.resourceVersion`, and opens the diff. **Apply**
   (Ctrl+Enter in the diff) saves against the new version.
6. **Review changes** (Ctrl+Shift+D): the side-by-side diff. N and P jump
   between changes; Esc goes back.
7. **Secrets**: the values are there (raw read). The list's cached copy blanks
   them, and the editor never starts from it.
8. With `--big 20`: scroll with the wheel and the scrollbars, use Ctrl+End, and
   type in the middle of the file.

### The scripted test, for numbers on your GPU

```sh
SPIKE_EDITOR_TEST=1 SPIKE_EDITOR_ARGS="--big 20" mise run spike:editor
```

The test opens 20 MB (841,000 lines). It scrolls top to end and back at about
1,000 frames each way, so every frame shows lines not drawn before. Then it
scrolls sideways along the long `last-applied-configuration` lines and back.
Then it types 300 characters one per frame in the middle, with a newline every
30. It prints `EDITOR open …` and one `EDITORTEST …` line per phase, in the same
format as the list spikes' `SCROLLTEST`, plus a keystroke-cost line. Other knobs:

- `SPIKE_EDITOR_SCROLL=<lines per frame>` sets the scroll speed.
- `SPIKE_REFRESH_HZ` sets the refresh rate used to count dropped frames.
- `SPIKE_CPUPROFILE`, `SPIKE_MEMPROFILE` and `SPIKE_PROFILE_SECONDS` write profiles.

The three-line readout (top right) is the list spikes' readout: build, submit
and allocations; frame interval and dropped frames; window and GPU. A fourth
line holds editor figures: lines, size, tokenise time and lines for the last
edit, highlighter frontier, draw time and open time.

## Keyboard (matches the current CodeMirror editor where it has the key)

| Keys | Action |
|---|---|
| Arrows, Home/End (smart Home), PageUp/PageDown, Ctrl+Home/End | Move; with Shift, extend |
| Ctrl+Left/Right | Word left/right |
| Ctrl+Up/Down | Scroll by a line |
| Backspace, Delete, Ctrl+Backspace, Ctrl+Delete | Delete a grapheme or a word; an empty auto-closed pair is deleted whole |
| Enter | Newline with YAML indentation: one level deeper after `key:` or a block-scalar header, and at the item's content column inside a `- ` item |
| Tab / Shift+Tab, Ctrl+] / Ctrl+[ | Indent or dedent the lines the selections touch (as indentMore/indentLess do today) |
| Ctrl+/ | Toggle line comments |
| Ctrl+Shift+K | Delete line |
| Alt+Up / Alt+Down | Move lines |
| Ctrl+A, Ctrl+L | Select all; select the line |
| Ctrl+D | Select the word, then each next occurrence (multiple cursors) |
| Alt+click | Add a cursor; Esc collapses to one |
| Double / triple click, then drag | Select words / lines |
| Ctrl+C / Ctrl+X / Ctrl+V | Clipboard. With no selection, the whole line. A paste with one line per cursor gives each cursor its own line |
| Ctrl+Z, Ctrl+Shift+Z, Ctrl+Y | Undo and redo. Typing groups by pause (1 s) and by position; a newline or a motion starts a new group |
| Ctrl+F; Enter/Shift+Enter, F3/Shift+F3, Ctrl+G | Search bar: next/previous match, wrapping around |
| Ctrl+Shift+L (bar open) | Select every match |
| Ctrl+Space | Completion; Up/Down, PageUp/PageDown, Enter or Tab, Esc |
| Ctrl+S | Save (the demo's handler) |
| `[` `{` `"` `'` | Auto-close; typing the closer steps over it |

## Measured

All figures below were taken on this machine, a 12-core Ryzen, with
`GOMAXPROCS=6` and Go 1.26.11, while the owner and another agent were also
using it. Repeated runs differed by up to 3×, so each range gives the best and
the worst run. The test file is `internal/sample`'s multi-document Pod stream,
grown to 20 MB. It has 571,000 lines, with a 700-character
`last-applied-configuration` line in every document, ünïcödé text and emoji.

**Buffer: the rope against a gap buffer with a newline index** (`text/bench_test.go`)

| 20 MB | rope | gap buffer |
|---|---|---|
| Open (build from the file's string) | 0.6–2.2 ms, 1 MB of nodes; leaves share the source string | 14–23 ms, a 20 MB copy plus the index |
| One keystroke in the middle | 0.7–2.6 µs | 113–396 µs (shifting half a million newline offsets) |
| An edit at a random place | 3.7–10.7 µs | 0.77–1.75 ms |
| A frame's 80 lines at a random place | 38–58 µs | 5–22 µs |
| Keeping a version (undo, background readers) | 4–8 µs, about 6 KB | 2.7–5.7 ms, 20 MB |
| Offset to line | 0.1–0.4 µs | (binary search) |

The rope wins where an editor spends its time. Edits cost microseconds wherever
they land, and versions cost almost nothing: undo keeps whole versions, and
search counting and validation read a snapshot on a goroutine while you type.
The gap buffer is faster only at reading lines, and both are far under a frame.

**Editor operations on the 20 MB document**

| | |
|---|---|
| Open: `NewSession` plus tokenising the first screen | 0.9–1.3 ms; 2.6–3.7 MB of heap on top of the file's own 20 MB (rope nodes plus 4 bytes of lexer state per line) |
| Typing a character, including undo record and selection mapping (`BenchmarkDocType20MB`) | 0.9–2.6 µs |
| Enter with YAML auto-indent | 3.5–37 µs |
| Keystroke plus re-tokenising the visible lines (`BenchmarkTypeAndRelex20MB`) | 38–82 µs |
| A keystroke that changes every following line's state (an opening quote) | 11–103 µs; only the visible lines are re-lexed |
| Tokenising the whole file from nothing (`yamlsyn`) | 69–75 ms (280–300 MB/s); spread over frames at 3 ms each |
| The same with chroma's YAML lexer (what go-edit uses) | 5.2–21 s (1–4 MB/s), no incremental mode |
| Search count, plain text (`readinessProbe`, `web`, case-insensitive) | 0.2–1.9 ms (substring search over a lowercased copy) |
| Search count, regular expression (`image: \S+:1\.4\d\.0`) | 0.37–1.5 s on a goroutine (Go's RE2 is linear, but slow on 20 MB); the count shows "…" until it finishes, and typing does not wait |
| Line diff of two 20 MB versions with 20 changed lines | 26–46 ms |
| Validating a Pod against its schema | 0.18 ms |
| Validating 1 MB of Deployments | 0.2 s on a goroutine; validation is off above 4 MB |
| A completion list at a key position | 0.08 ms |

**The window, under Xvfb with software rendering** (`verify/editor-bigfile.sh`,
1600×1000). Mesa llvmpipe rasterises on the CPU, so `submit` and the frame
interval say nothing about the owner's GPU. `build` (go-gui's view, layout
and render-list build, which includes the editor's drawing) and allocations
do carry over.

| Phase | build avg / p95 / max | allocated per frame |
|---|---|---|
| Vertical scroll, top to end and back, 571 lines per frame (every frame all new text), 2,004 frames | 0.80–0.99 / 1.11–1.58 / 3.4–4.5 ms | 132–143 KB |
| Sideways along the long lines | 0.56–0.69 / 0.91–1.36 / 1.4–2.4 ms | 47–54 KB |
| Typing in the middle, one key per frame | 0.76–1.32 / 1.6–2.6 / 5.0 ms | 104–107 KB |
| Keystroke cost (edit, undo, re-highlight of the visible lines) | 0.06–0.07 ms avg, 0.09–0.12 ms p95, 3.4–7.5 ms worst (a GC) | |

For comparison, the go-gui list spike's scroll test under the same software
setup built a frame in 2.4 ms and allocated 5.1 MB. On the owner's machine at
4K it built in 2.5 ms and submitted in 3.2 ms. A full screen of
highlighted YAML costs less than that table.

**Tests.** 51 tests, 2 fuzzers and 17 benchmarks, all run with `-race`.

- `FuzzRope`: random replaces against a string model; tree invariants and line
  index are checked. About 750,000 executions in 40 s, no failure.
- `FuzzEditUndo`: random command sequences, change envelopes checked,
  undo-all and redo-all round trips. About 205,000 executions in 45 s.
- Property tests: random edits against a model for the rope; random command
  sequences for the document; the incremental highlighter against a full
  re-lex after every edit (40 seeds).
- Golden files:
  - tokens for seven real Kubernetes files: Deployment, Pod, ConfigMap with
    block scalars, Secret, a cert-manager Certificate (a CRD object), a
    multi-document file, malformed input;
  - completion and diagnostics for the same seven files, against schemas
    produced by klados' `SchemaService.GetSchema`.
- The widget, through go-gui's test window: typing, Enter, undo/redo, Tab,
  comments, clipboard, read-only, search bar, completion popup, hover, and
  drawing a 20 MB document with the CPU renderer.
- klados integration over the fake cluster: save, the conflict flow, Secret
  values from the server but not the cache, and the schema fixtures.

Fuzzers run with `go test -fuzz FuzzRope ./text/` and
`go test -fuzz FuzzEditUndo .`.

## go-gui: version, surface, patches

**Pinned version:** `github.com/go-gui-org/go-gui v0.101.0`, MIT. The demo builds
against a copy with `spikes/nativeui/gogui/patches/*.patch` applied
(`demo/build.sh`, the same mechanism as the list spike). The widget module builds
and tests against the unpatched release.

**APIs the widget uses** (`gogui/*.go`; check these first after a go-gui upgrade):

- Views: `gui.Column`, `gui.Row`, `gui.Stack` with `ContainerCfg` fields `ID`,
  `Focusable`, `AcceptsTextInput`, `Sizing`, `Padding`, `Spacing`, `Clip`,
  `Color`, `A11YRole` and `A11YCfg`, `OnKeyDown`, `OnChar`, `AmendLayout`,
  `Content`.
- `gui.DrawCanvas` with `DrawCanvasCfg` fields `ID`, `Sizing`, `Width`, `Version`,
  `Clip`, `OnDraw`, `OnClick`, `OnMouseMove`, `OnMouseScroll`, `OnMouseLeave`.
- `gui.Input` with `InputCfg` fields `ID`, `Text`, `Placeholder`, `Width`,
  `OnTextChanged`, `OnKeyDown`, `OnEnter`.
- `gui.Button` with `ButtonCfg` fields `ID`, `Label`, `Variant`, `OnClick`.
- `gui.Text`, `gui.ScopeID`, `gui.ScopeIDN`.
- `DrawContext`: `FilledRect`, `FilledRoundedRect`, `FilledCircle`, `Polyline`,
  `Text`, `TextWidth`, `Width`, `Height`.
- `Window`: `TextMeasurer` (`TextWidth`, `FontHeight`), `IsFocus`, `SetFocus`,
  `QueueCommand`, `UpdateWindow`, `MouseLock`, `MouseUnlock`,
  `SetMouseCursorIBeam`, `SetClipboard`, `GetClipboard`, `IMEComposing`,
  `IMECompText`, `IMESetRect`.
- `Event` fields `KeyCode`, `Modifiers` (with `Has`), `CharCode`, `IMEText`,
  `MouseX`, `MouseY`, `ScrollX`, `ScrollY`; `EventCtx` fields `Event`, `Window`,
  `Layout` (`Shape`: X, Y, Width, Height, `Children`) and `Consume`.
- Key constants, `ModCtrl`, `ModShift`, `ModAlt`, `ModSuper`; `gui.Hex`,
  `gui.RGBA`; `CurrentTheme().TextStyleCodeSmall.Family`, `TextStyleBody`.
- Tests only: `NewTestWindow`, `TestRender`, `TestFocus`, `TestKey`, `TestType`,
  `SetClipboardFn`, `SetClipboardGetFn`, `backend/soft.RenderToImage`.

**The demo also uses** `VirtualList`, `ScrollToIndex`, `WindowSize`, `Timings`,
`backend.Run`, `soft.RenderToPNG`, and `gui.OnPresented` (patch 0002).

**Patches.** The editor needed no new patch. The demo depends on the two that
exist:

- 0001 makes the window follow the compositor's first size under tiling.
- 0002 adds a hook for presented-frame timing, used by the readout and the
  scripted test.

Upstream (main at 0cb3312, 14 Dec 2026) still has both bugs. Neither is
reported; this branch does not push.

**Workarounds** (go-gui behaviour that is by design, not a bug):

1. **A canvas draws all of its text after all of its shapes, whatever the call
   order** (`render_draw_canvas.go`: "text always the front"). A rectangle
   cannot cover text in the same canvas. So the gutter is its own canvas, beside
   the text canvas rather than over it. The completion popup, hover tooltip and
   IME preedit are drawn on a third canvas stacked above the text canvas
   (`gui.Stack`). Text scrolled under the left edge is clipped by hand,
   cluster by cluster, in `drawClipped`.
2. **Redraw is by version.** `DrawCanvas` caches its tessellation per `Version`,
   so the widget bumps a counter on every visible change. Results from
   background work (search counts, validation) arrive through `QueueCommand`.
3. **AmendLayout holds the window lock.** Focus changes go through
   `QueueCommand`; `IMESetRect` from the hook is fine (go-edit does the same).
4. **A single-line `Input` handles Enter itself.** Find-next is wired to
   `OnEnter`, not `OnKeyDown`.
5. **When the focused widget leaves the tree** (the editor replaced by the diff
   view), a later Enter went to the focused button and pressed it. The demo now
   moves focus explicitly to the diff view and back.
6. **No fontconfig.** `monospace` resolves through go-glyph's alias table to
   DejaVu Sans Mono, Liberation Mono or Noto Sans Mono. There is no
   "JetBrains Mono, Fira Code" fallback list as in today's CSS.

**What a fork would carry:**

- Patches 0001 and 0002.
- Nothing else for the editor today.

If go-gui changed the canvas text ordering or the `DrawCanvasCfg` and `Event`
fields above, only `gogui/draw.go` and `gogui/input.go` would need edits.

**go-edit.** go-edit is the same organisation's code editor: v0.12.0, about
12k lines, MIT, chroma highlighting. It was read but not used. It pins go-gui
v0.88.1, thirteen minor versions behind the release the spikes use. Its buffer
is a slice of lines with a 32 MiB load cap. Its highlighter is chroma, which is
20 times too slow for 20 MB here (Measured). It is also tied to go-gui by
construction. Its source was a useful guide to go-gui's IME, mouse-lock and
canvas APIs.

## Dependencies and licences

| Module | Licence | Used by |
|---|---|---|
| github.com/rivo/uniseg v0.4.7 | MIT | core: grapheme clusters, display widths |
| go.yaml.in/yaml/v3 v3.0.4 | MIT and Apache-2.0 | core: validation parse; demo: YAML output |
| github.com/alecthomas/chroma/v2 v2.27.0 | MIT | core, one benchmark only (the comparison) |
| github.com/go-gui-org/go-gui v0.101.0 | MIT | widget, demo |
| sigs.k8s.io/yaml, k8s.io/* (through klados) | Apache-2.0 | demo |

There is no cgo anywhere: the demo builds with `CGO_ENABLED=0`.

## Known limits

- **IME is not verified.** On Wayland, go-gui speaks text-input-v3
  (`backend/gl/wayland_ime_linux.go`): preedit and commit, and the caret
  rectangle, which the widget sets from `AmendLayout`. It sends **no
  surrounding text**, so input methods that read or delete text around the
  caret (some Korean, Thai and Vietnamese setups, and predictive ones) cannot.
  On X11 it uses IBus over D-Bus. The widget draws the preedit underlined at
  the caret and inserts the commit. Nothing here has a running input method,
  so composition was never exercised. To check it, try fcitx5 with mozc or
  pinyin under Hyprland and type into an edited object.
- **Missing against the current editor:** folding, word wrap, the unified
  diff mode, rainbow indent guides, Copy and Export buttons, opening links
  from tooltips, a context menu, middle-click (primary selection) paste,
  caret blink, and autoscroll while a drag rests outside the view. Bidi text
  is drawn left to right.
- **Accessibility:** the editor reports a text-area role and a label to
  go-gui's accessibility tree, but not its text, caret or selection. A
  screen reader would hear "YAML editor" and nothing more.
- **Validation:**
  - Only the first YAML syntax error is reported (yaml.v3 stops there).
  - yaml.v3 parses YAML 1.1 and rejects a `%YAML 1.2` directive.
  - Documents over 4 MB are not validated.
  - The fake cluster's OpenAPI comes from client-go's test data, which has
    no `enum` lists for core types, so enum completion shows only on schemas
    that have them (the Certificate fixture, and newer clusters).
- **Fonts:** go-gui finds fonts by scanning directories, not through
  fontconfig. Emoji show as boxes unless a colour emoji font is in
  `XDG_DATA_DIRS`; the spike shell adds DejaVu only. CJK and other wide text
  is placed by measuring it, so the caret stays aligned even with a
  proportional fallback font.
- **Not a product:**
  - The demo replaces the whole editor session when another object is opened.
  - The fake cluster stores a saved body only until that object churns.
  - "Change at source" and Ctrl+E, Ctrl+R and Ctrl+Shift+B are demo
    shortcuts.
