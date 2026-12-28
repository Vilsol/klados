# The sizes of the native client

Every size of a component of the native client is a line in
[`internal/native/look/sizes.go`](../internal/native/look/sizes.go): its id, its name, the size in pixels at the
usual text size of 16, the least and the most that it can be set to, and the step between two. Change a number
there, and every component of that kind follows; `mise run native:dev` shows it at each save.

- **They grow with the text.** Whoever draws asks for `look.ButtonPadX.Px()`, or `look.Pad(y, x)`, `.Gap()` and
  `.Radius()` of it, and gets it for the text size of the settings, as whole pixels. A length that is there once
  is `look.Px(48)`. Lines of 1 px stay 1 px.
- **The user can have others**, by their ids, under `native.sizes` of the settings (`{"button.pad-x": 14}`, see
  [CONFIG.md](CONFIG.md)). Only what differs is kept. An id that klados does not know, or a size out of its
  bounds, is passed over. An id therefore stays what it is, whatever becomes of the name in the code.
- **They can change while klados runs** (`look.SetSizes`, on the UI goroutine): a theme that is made then has
  another name, and what is kept of a drawing is kept under that name.

## Beside the web app

The web app is the measure (headless Chromium, `klados serve --fake-cluster`, `getComputedStyle` and
`getBoundingClientRect` at a text size of 16, 28 December 2026). A line of text is higher than its letters there (16 px
for text of 12, 20 for text of 14) and as high as its letters here (14.5 and 17), so the space above and below a text
is 1 or 2 px more here, for the same height. "4/10" is the space above and below, and left and right.

| Component | Web app | Native before | Native now |
|---|---|---|---|
| Button of a bar | text 12, 4/10, 26 high | 4/10, 24.5 high, 14 between icon and text | 5/10, 26.5 high, 6 between |
| Large button (forms, dialogs, pages) | text 14, 6/12, 34 high | 6/12, 31 high | 8/12, 35 high |
| Button in a row of a table | text 12, 2/8, 24 high | 4/8, 24.5 high | the same |
| Badge | text 12, 2/6, 22 high | 1/7 in bars, 1/6 on pages, 18.5 high; 20 in lists | 3/6, 22.5 high, one everywhere |
| Text field of a form | text 14, 6/12, 34 high | 6/10, 31 high | 8/10, 35 high |
| Text field of a bar | text 12, 4/8, 26 high | text 14, 3/8, 25 high | text 12, 5/8, 26.5 high |
| Filter of a list | text 14, 4/8, 30 high | 29 high | 31 high |
| Line of a menu | text 14, 6/12, 32 high | 2/5, 23 high | 7/12, 33 high |
| Hint | text 12, 4/8 | 6/6; 7/7 in lists | 5/8 everywhere |
| Bar of tools | 6/12 | 5/10 | 6/12 |
| Row, compact row, titles of a list | 36, 28, 32 | 36, 28, 32 | the same |
| Box to tick | 16, corners 4, in 36 | 14, corners 3, in 28 | 16, corners 4, in 36 |
| Dot of the health | 10 | 9 in lists, 6 to 10 elsewhere | 10 |
| Container square | 10, the next one after 19 | 10, after 18 | 10, after 19 |
| Section of a page | 16 around, 16 between | the same | the same |
| Card, tile | 12 around, 12 between | the same | the same |
| Fields: one row to the next | 50 | 43 | 50 |
| Tabs within a page | text 14, 6/12, 34 high | 5/11, 29 high | 8/12, 35 high |
| Table on a page | text 14, 6/8, rows of 37 | text 12, 4/8, rows of 34 | text 14, 6/8, rows of 36 |
| Dialog | 20 to 24 around, 448 to 560 wide, titles 14 to 16 | 18 around, 440 to 560 wide, titles 15 | 20 around, 520 wide, titles 16 |
| Head of an object | path 8/16, name 14 bold | 0/12, 58 high | 8/16, 63 high |
| Actions of an object | 8/16, 43 high | 0/12, 34 high, 6 between | 8/16, 43 high, 8 between |
| Tab of an object | text 12, 8/16, 34 high | 4/12, 27 high | 8/16, 35 high |
| Small button on a tab | icon 12, 4 around | icon 11, 2/5 | icon 12, 5 around |
| Tab of the bottom panel | text 12, 8/12, 30 high | 32 high, 172 to 290 wide | 34 high, 184 to 300 wide |
| Message across a page | text 12, 8/16 | 4/12 | 8/16 |
| Page of an object, of a plugin | 16 around, 16 between | 16 around, 12 between | 16 around, 16 between |
| Round switch of the events | text 12, 2/8, 22 high | 4/11, 24.5 high | 5/12, 26.5 high, as the buttons beside it |
| Object of a manifest | text 12, 6/10, 28 high | text 13, 0/10, 24 high | text 12, 0/10, 28 high |
| Message in the corner | 8/12, corners 4 | 12/12, corners 8 | 10/12, corners 6 |
| Header | 48 high, 16 left and right, 16 between | 46 high, 12, 8 | 48, 16, 16 (half of that in a window under 800) |
| Cluster and namespaces in it | text 14, 32 high, 8 left and right, 254 wide | text 13 and 12, 24 and 28 high, 245 wide | text 14, 32 high, 10 left and right, up to 256 wide |
| A namespace in the list | text 14, 6/8, 32 high, box 14 | text 13, 30 high, box 14 | text 14, 32 high, 10 left and right, box 16 |
| Sidebar | 240 wide; groups 28 high, text 12 bold, 6/12; kinds 28 high, text 14, 4/12, 16 further in, corners 4 | 232 wide; both 26 high, text 13, 10 at the left, 14 further in | as the web app |
| Title of a list, of the clusters, of the settings | 51 high, text 14 bold, 12/16 | 34 to 41 high, text 15, 12 left and right | 51 high with the line below it, text 14 bold, 16 left and right |
| Palette and the choices like it | 560 wide, corners 12; field 12/16; lines 36 high, 8/12, 12 between; titles of groups 28 high, 6/12; line below 8/16 | 620 wide, corners 8, 8 around, lines and titles 30 high, 10 left, 8 between | 560 wide, corners 12, 12 around; lines 36 high, 12 left and right, 12 between; titles 28 high |
| Key in the help | text 12, 22 high, 2/6, at least 24 wide | text 11, 20 high, 6 left and right | text 12, 22 high, 6 left and right |
| Settings | pages 32 high, text 14, 6/12, in 192; 24 around, 32 between two settings, 672 wide | pages 30 high, text 13, in 196; 14 to 24 around, each in a box with 8/12, 10 between | pages 32 high, text 14, in 192; 24 around, 32 between two settings, without boxes, up to 760 wide |
| Line of a cluster | 36 high, 12 left and right, text 14 (one line) | 48 high, 11, text 14 and 11 (two lines) | 52 high, 16, text 14 and 12 (two lines) |
| Status bar | has none | 26 high, 12 left and right | 28 high, 16 left and right |


The cells of a list have 8 px left and right here and 4 in the web app, where the text nearly touches the line between
two columns.

## The page where they are changed

Settings, **Components**, or "Change the sizes" in the palette (Ctrl+K).

- On the left all components, in groups; the number says how many sizes of one you changed. The search finds a size by
  its name, too.
- In the middle the component as klados draws it. It can be pointed at, pressed and typed into, and does nothing.
  The buttons above show it in the other colours and with other text, and change nothing else.
- On the right its sizes. Drag, type a number, or use the arrow keys (Shift: ten steps, Home and End: the least and
  the most). It holds at once in all of klados, and is saved. The page itself keeps klados' own sizes, so that it can
  always be used.
- **Undo** takes back what you did since you opened the settings, one drag at a time.
- **Copy my values** puts a line for each size that you changed onto the clipboard (`button.pad-x 14, was 10`): send
  them, and they can become the defaults. **Paste values** takes such lines, once you agreed to what they change.

The way back without that page is "Reset all sizes" in the palette. Without klados: quit it, and take the lines
`native/sizes/…` out of `settings` in `session-native.json` (and `native.sizes` out of `config.json`, if you wrote it
there).

## A new component, or a new size

A line in `sizes.go`, and what draws it asks for it. The page needs nothing more but a demo in
[`internal/native/widgets/gallery`](../internal/native/widgets/gallery/gallery.go): `gallery.Register` with the id of
the component and its states, drawn by the functions that klados draws it with. The test there fails for a component
without a demo, and for a size that changes nothing in it. What the window draws itself has its demos in
`internal/native/app/demos_window.go` and `demos_object.go`, and the same test in `demos_test.go`.

- A component is in the group that `.under(look.Pages)` names, or without one in the group "Window".
- A size that is seen in another component too, where nobody would look for it, says so: `.in("list")` behind it, with
  the ids.
- Most demos are a few blocks of a template (`states` in `pages.go`), which klados' own renderer draws. What is there
  for more than a frame, such as a list or an editor, is made with `keep`, and ends with the page.
- A demo is drawn in a `look.Scope`, in colours, a text size and sizes of its own, which hold while its views are
  made. A widget asks for sizes and colours in its `View`, and not later, when its canvas is drawn or an event comes:
  then those of the window hold. The test draws each demo in windows of two themes, and fails if that shows.

## The ids

Written by `go test ./look -run TestSizes_Doc -update` in `internal/native`.

<!-- ids -->

**Spaces.** Shared by all that has no size of its own: around pages, between things in a row, in lists of a few lines.

| Id | What | Size | From, to |
|---|---|---|---|
| `space.xxs` | Hairline. | 2 | 0, 16 |
| `space.xs` | Smallest. | 4 | 0, 24 |
| `space.s` | Small. | 6 | 0, 24 |
| `space.m` | Medium. | 8 | 0, 32 |
| `space.l` | Large. | 12 | 0, 48 |
| `space.xl` | Larger. | 16 | 0, 64 |
| `space.xxl` | Largest. | 24 | 0, 96 |

**Text.** Shared by all text that belongs to no component with a size of its own.

| Id | What | Size | From, to |
|---|---|---|---|
| `text.small` | Labels, bars and notes. | 12 | 8, 24 |
| `text.body` | Text to read. | 14 | 8, 28 |
| `text.title` | Titles of dialogs and of empty pages. | 16 | 10, 40 |

**Button.** Of bars, dialogs and pages. The larger one of templates and forms is another component.

| Id | What | Size | From, to |
|---|---|---|---|
| `button.text` | Text. | 12 | 8, 24 |
| `button.icon` | Icon. | 13 | 8, 32 |
| `button.pad-x` | Space left and right. | 10 | 0, 40 |
| `button.pad-y` | Space above and below. | 5 | 0, 24 |
| `button.gap` | Between icon and text. | 6 | 0, 24 |
| `button.radius` | Corners. | 4 | 0, 24 |
| `button.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Badge.** In lists, on pages and in bars, and the words of a filter.

| Id | What | Size | From, to |
|---|---|---|---|
| `badge.text` | Text. | 12 | 8, 24 |
| `badge.pad-x` | Space left and right. | 6 | 0, 32 |
| `badge.pad-y` | Space above and below. | 3 | 0, 16 |
| `badge.radius` | Corners. | 4 | 0, 24 |
| `badge.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Bar of tools.**

| Id | What | Size | From, to |
|---|---|---|---|
| `strip.pad-x` | Space left and right. | 12 | 0, 40 |
| `strip.pad-y` | Space above and below. | 6 | 0, 24 |
| `strip.gap` | Between its parts. | 6 | 0, 32 |

**Text field.**

| Id | What | Size | From, to |
|---|---|---|---|
| `field.text` | Text. | 14 | 8, 28 |
| `field.pad-x` | Space left and right. | 10 | 0, 40 |
| `field.pad-y` | Space above and below. | 8 | 0, 24 |
| `field.radius` | Corners. | 4 | 0, 24 |
| `field.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Text field in a bar.**

| Id | What | Size | From, to |
|---|---|---|---|
| `field-small.text` | Text. | 12 | 8, 24 |
| `field-small.pad-x` | Space left and right. | 8 | 0, 40 |
| `field-small.pad-y` | Space above and below. | 5 | 0, 24 |
| `field-small.radius` | Corners. | 4 | 0, 24 |
| `field-small.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Menu.**

| Id | What | Size | From, to |
|---|---|---|---|
| `menu.pad` | Space around the items. | 4 | 0, 24 |
| `menu.radius` | Corners. | 4 | 0, 24 |
| `menu.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |
| `menu.item-pad-x` | Item: space left and right. | 12 | 0, 40 |
| `menu.item-pad-y` | Item: space above and below. | 7 | 0, 24 |
| `menu.item-radius` | Item: corners. | 4 | 0, 24 |

**Hint.** What shows under something that the pointer or the keyboard is on.

| Id | What | Size | From, to |
|---|---|---|---|
| `tip.text` | Text. | 12 | 8, 24 |
| `tip.pad-x` | Space left and right. | 8 | 0, 32 |
| `tip.pad-y` | Space above and below. | 5 | 0, 24 |
| `tip.radius` | Corners. | 4 | 0, 24 |
| `tip.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |
| `tip.gap` | Distance to what it is about. | 4 | 0, 24 |

**Icon.** Shared by all icons beside text, and those alone on small buttons.

| Id | What | Size | From, to |
|---|---|---|---|
| `icon.small` | Small. | 12 | 8, 32 |
| `icon.medium` | Medium. | 14 | 8, 40 |
| `icon.large` | Large. | 16 | 8, 48 |
| `icon.huge` | Of an empty page. | 24 | 12, 96 |

**Dot.** Shared by the health of an object in lists and on pages, and the state of a cluster.

| Id | What | Size | From, to |
|---|---|---|---|
| `dot.size` | Size. | 10 | 4, 32 |
| `dot.small` | Small one. In a status and along a time line. | 8 | 3, 24 |
| `dot.gap` | Distance to its name. | 6 | 0, 24 |

**Container square.** One for each container of a pod, in lists and on pages.

| Id | What | Size | From, to |
|---|---|---|---|
| `square.size` | Size. | 10 | 6, 32 |
| `square.radius` | Corners. | 3 | 0, 16 |
| `square.gap` | Between two. | 9 | 2, 24 |
| `square.group-gap` | Between groups. What is added between the init containers, the main ones and the ephemeral ones. | 12 | 0, 48 |

**Box to tick.** Shared by the rows of lists and tables, forms and the switches of bars.

| Id | What | Size | From, to |
|---|---|---|---|
| `check.size` | Size. | 16 | 10, 40 |
| `check.radius` | Corners. | 4 | 0, 20 |
| `check.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Bar of a share.**

| Id | What | Size | From, to |
|---|---|---|---|
| `gauge.height` | Height. | 6 | 2, 24 |
| `gauge.width` | Width on a page. | 128 | 32, 400 |

**List of objects.**

| Id | What | Size | From, to |
|---|---|---|---|
| `list.text` | Text. | 14 | 8, 28 |
| `list.head-text` | Text of the titles. | 12 | 8, 24 |
| `list.row` | Height of a row. | 36 | 18, 96 |
| `list.row-compact` | Height of a compact row. | 28 | 16, 96 |
| `list.head` | Height of the titles. | 32 | 18, 96 |
| `list.pad-x` | Cell: space left and right. | 8 | 0, 40 |
| `list.check-room` | Width of the boxes to tick. | 36 | 16, 96 |
| `list.bar-pad-x` | Bar above: space left and right. | 12 | 0, 48 |
| `list.bar-pad-y` | Bar above: space above and below. | 8 | 0, 32 |
| `list.bar-gap` | Bar above: between its parts. | 8 | 0, 48 |

**Filter of a list.**

| Id | What | Size | From, to |
|---|---|---|---|
| `filter.pad-x` | Space left and right. | 7 | 0, 40 |
| `filter.pad-y` | Space above and below. | 4 | 0, 24 |
| `filter.radius` | Corners. | 4 | 0, 24 |
| `filter.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |
| `filter.offer` | Height of a suggestion. | 32 | 18, 80 |

**Large button.** Of forms, dialogs and the pages of templates.

| Id | What | Size | From, to |
|---|---|---|---|
| `button-large.text` | Text. | 14 | 8, 28 |
| `button-large.pad-x` | Space left and right. | 12 | 0, 48 |
| `button-large.pad-y` | Space above and below. | 8 | 0, 32 |
| `button-large.gap` | Between icon and text. | 6 | 0, 24 |
| `button-large.radius` | Corners. | 4 | 0, 24 |
| `button-large.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Button in a row.** Of tables and lists on pages.

| Id | What | Size | From, to |
|---|---|---|---|
| `button-row.text` | Text. | 12 | 8, 24 |
| `button-row.pad-x` | Space left and right. | 8 | 0, 40 |
| `button-row.pad-y` | Space above and below. | 4 | 0, 24 |
| `button-row.gap` | Between icon and text. | 6 | 0, 24 |
| `button-row.radius` | Corners. | 4 | 0, 24 |
| `button-row.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Section of a page.**

| Id | What | Size | From, to |
|---|---|---|---|
| `section.title-text` | Text of the title. | 12 | 8, 28 |
| `section.pad` | Space around its content. | 16 | 0, 48 |
| `section.gap` | Between its parts. Between two sections, too. | 16 | 0, 48 |
| `section.head-gap` | Below the title. | 12 | 0, 48 |
| `section.radius` | Corners. | 8 | 0, 32 |
| `section.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Card.**

| Id | What | Size | From, to |
|---|---|---|---|
| `card.title-text` | Text of the title. | 14 | 8, 28 |
| `card.pad` | Space around its content. | 12 | 0, 48 |
| `card.gap` | Between its parts. Between two cards, too. | 12 | 0, 48 |
| `card.radius` | Corners. | 8 | 0, 32 |
| `card.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Tile with a number.**

| Id | What | Size | From, to |
|---|---|---|---|
| `tile.text` | Text of the number. | 22 | 10, 48 |
| `tile.pad` | Space around its content. | 12 | 0, 48 |
| `tile.gap` | Between two. | 12 | 0, 48 |
| `tile.width` | Least width. | 112 | 60, 400 |
| `tile.radius` | Corners. | 8 | 0, 32 |
| `tile.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Notice on a page.**

| Id | What | Size | From, to |
|---|---|---|---|
| `callout.pad-x` | Space left and right. | 12 | 0, 48 |
| `callout.pad-y` | Space above and below. | 10 | 0, 48 |
| `callout.gap` | Between icon and text. | 8 | 0, 32 |
| `callout.radius` | Corners. | 8 | 0, 32 |
| `callout.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Fields.** The names and values of an object.

| Id | What | Size | From, to |
|---|---|---|---|
| `fields.text` | Text. | 12 | 8, 24 |
| `fields.label-gap` | Name to the value below it. | 5 | 0, 24 |
| `fields.row-gap` | Between two rows. | 16 | 0, 48 |
| `fields.column-gap` | Between two columns. | 24 | 0, 96 |
| `fields.stack-gap` | Between two rows, where the value stands beside the name. | 9 | 0, 48 |

**Tabs within a page.**

| Id | What | Size | From, to |
|---|---|---|---|
| `tab-inner.text` | Text. | 14 | 8, 28 |
| `tab-inner.pad-x` | Space left and right. | 12 | 0, 48 |
| `tab-inner.pad-y` | Space above and below. | 8 | 0, 32 |
| `tab-inner.line` | Line under the open one. It stays as wide whatever the size of the text. | 2 | 0, 8 |

**Table on a page.**

| Id | What | Size | From, to |
|---|---|---|---|
| `table.text` | Text. | 14 | 8, 28 |
| `table.head-text` | Text of the titles. | 12 | 8, 24 |
| `table.head` | Height of the titles. | 36 | 18, 96 |
| `table.row` | Least height of a row. | 36 | 16, 96 |
| `table.pad-x` | Cell: space left and right. | 8 | 0, 40 |
| `table.pad-y` | Cell: space above and below. | 6 | 0, 32 |
| `table.radius` | Corners. | 4 | 0, 24 |
| `table.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Entry of a list on a page.**

| Id | What | Size | From, to |
|---|---|---|---|
| `entry.pad-y` | Space above and below. | 8 | 0, 32 |
| `entry.gap` | Text to what stands beside it. | 12 | 0, 48 |

**Line of a tree.**

| Id | What | Size | From, to |
|---|---|---|---|
| `branch.height` | Least height. | 28 | 16, 64 |
| `branch.indent` | Indentation of each level. | 18 | 4, 64 |

**Label of an object.**

| Id | What | Size | From, to |
|---|---|---|---|
| `label.pad-x` | Space left and right. | 8 | 0, 32 |
| `label.pad-y` | Space above and below. | 4 | 0, 24 |
| `label.gap` | Between two. | 6 | 0, 32 |
| `label.radius` | Corners. | 4 | 0, 24 |
| `label.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Text with its own lines.** Code, commands and differences on a page.

| Id | What | Size | From, to |
|---|---|---|---|
| `listing.pad-x` | Space left and right. | 12 | 0, 48 |
| `listing.pad-y` | Space above and below. | 9 | 0, 48 |
| `listing.radius` | Corners. | 8 | 0, 32 |
| `listing.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Form.**

| Id | What | Size | From, to |
|---|---|---|---|
| `form.gap` | Between two inputs. | 16 | 0, 64 |
| `form.label-gap` | Name to the input below it. | 6 | 0, 32 |

**Switch.**

| Id | What | Size | From, to |
|---|---|---|---|
| `switch.width` | Width. | 36 | 20, 96 |
| `switch.height` | Height. | 20 | 12, 48 |
| `switch.pad` | Space around its knob. | 3 | 0, 12 |

**Dialog.**

| Id | What | Size | From, to |
|---|---|---|---|
| `dialog.pad` | Space around its content. | 20 | 0, 64 |
| `dialog.gap` | Between its parts. | 12 | 0, 48 |
| `dialog.width` | Width of a question. | 520 | 240, 1200 |
| `dialog.radius` | Corners. | 8 | 0, 32 |
| `dialog.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Message in the corner.**

| Id | What | Size | From, to |
|---|---|---|---|
| `toast.pad-x` | Space left and right. | 12 | 0, 48 |
| `toast.pad-y` | Space above and below. | 10 | 0, 48 |
| `toast.gap` | Between two. | 8 | 0, 48 |
| `toast.width` | Width. | 380 | 200, 800 |
| `toast.radius` | Corners. | 6 | 0, 32 |
| `toast.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Tab with a cross.** The shells of a pod.

| Id | What | Size | From, to |
|---|---|---|---|
| `chip.text` | Text. | 12 | 8, 24 |
| `chip.pad-x` | Space left and right. | 8 | 0, 40 |
| `chip.pad-y` | Space above and below. | 5 | 0, 24 |
| `chip.radius` | Corners. | 4 | 0, 24 |
| `chip.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Chart.**

| Id | What | Size | From, to |
|---|---|---|---|
| `chart.height` | Height. | 200 | 80, 800 |
| `chart.title-text` | Text of the title. | 14 | 8, 28 |
| `chart.axis-text` | Text of the axes. | 11 | 7, 20 |
| `chart.line` | Width of the lines. They stay as wide whatever the size of the text. | 1.5 | 0.5, 6 |

**Code.** YAML, manifests and what differs in them.

| Id | What | Size | From, to |
|---|---|---|---|
| `code.text` | Text. | 13 | 8, 32 |
| `code.pad-x` | Space beside the line numbers. | 10 | 0, 40 |
| `code.foot` | Height of the line below. | 28 | 16, 64 |

**Scroll bar.**

| Id | What | Size | From, to |
|---|---|---|---|
| `scroll-bar.width` | Width. With the space around its thumb, which takes the pointer too. | 12 | 4, 32 |
| `scroll-bar.pad` | Space beside the thumb. | 3 | 0, 12 |
| `scroll-bar.thumb` | Shortest thumb. | 32 | 12, 120 |

**Header.** The bar at the top of the window.

| Id | What | Size | From, to |
|---|---|---|---|
| `header.height` | Height. | 48 | 28, 80 |
| `header.pad-x` | Space left and right. | 16 | 0, 64 |
| `header.gap` | Between its parts. In a narrow window it is half of that. | 16 | 0, 64 |

**Cluster and namespaces.** The two fields in the header, and the list of namespaces below the second.

| Id | What | Size | From, to |
|---|---|---|---|
| `picker.text` | Text. | 14 | 8, 28 |
| `picker.height` | Height of the fields. | 32 | 18, 96 |
| `picker.width` | Most width of the namespaces. | 256 | 100, 640 |
| `picker.pad-x` | Space left and right. | 10 | 0, 40 |
| `picker.gap` | Between dot, name and arrow. In the list, between the box to tick and the name. | 8 | 0, 32 |
| `picker.row` | Height of a namespace in the list. | 32 | 18, 96 |
| `picker.radius` | Corners. | 4 | 0, 24 |
| `picker.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Sidebar.** The kinds of a cluster, at the left.

| Id | What | Size | From, to |
|---|---|---|---|
| `sidebar.width` | Width. Until you drag its edge. A double click on the edge brings this width back. | 240 | 180, 480 |
| `sidebar.row` | Height of a line. | 28 | 16, 96 |
| `sidebar.text` | Text of the kinds. | 14 | 8, 28 |
| `sidebar.title-text` | Text of the groups. | 12 | 8, 24 |
| `sidebar.pad-x` | Space left and right. | 12 | 0, 48 |
| `sidebar.indent` | Kinds: further in than their group. | 16 | 8, 64 |
| `sidebar.radius` | Corners of the line that is chosen. | 4 | 0, 24 |

**Title of a page.** The bar with the name of what a page shows: a list, the clusters, the settings.

| Id | What | Size | From, to |
|---|---|---|---|
| `title-bar.text` | Text. | 14 | 8, 28 |
| `title-bar.height` | Height. At least so much: it grows with what is in it. | 50 | 24, 120 |
| `title-bar.pad-x` | Space left and right. | 16 | 0, 64 |
| `title-bar.gap` | Between its parts. | 10 | 0, 48 |

**Status bar.** The line at the bottom of the window.

| Id | What | Size | From, to |
|---|---|---|---|
| `status-bar.height` | Height. | 28 | 18, 56 |
| `status-bar.pad-x` | Space left and right. | 16 | 0, 64 |
| `status-bar.gap` | Between its parts. | 6 | 0, 32 |

**Palette and choices.** What opens over the window: the palette (Ctrl+K), the keys, and where you choose a cluster, columns or a filter.

| Id | What | Size | From, to |
|---|---|---|---|
| `palette.width` | Width. | 560 | 280, 1200 |
| `palette.pad` | Space around its content. | 12 | 0, 48 |
| `palette.gap` | Between the field and the lines. | 8 | 0, 48 |
| `palette.text` | Text of a line. | 14 | 8, 28 |
| `palette.row` | Height of a line. | 36 | 18, 96 |
| `palette.row-pad-x` | Line: space left and right. | 12 | 0, 48 |
| `palette.row-gap` | Line: between its parts. | 12 | 0, 48 |
| `palette.row-radius` | Line: corners. | 4 | 0, 24 |
| `palette.head` | Height of the title of a group. | 28 | 16, 96 |
| `palette.radius` | Corners. | 12 | 0, 32 |
| `palette.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Key in the help.** The boxes with the keys, in the help (?).

| Id | What | Size | From, to |
|---|---|---|---|
| `key.text` | Text. | 12 | 8, 24 |
| `key.height` | Height. | 22 | 12, 64 |
| `key.pad-x` | Space left and right. | 6 | 0, 24 |
| `key.gap` | Between keys that are pressed together. | 3 | 0, 24 |
| `key.radius` | Corners. | 4 | 0, 24 |
| `key.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Settings.** The pages of the settings, but for this one, which stays as it is.

| Id | What | Size | From, to |
|---|---|---|---|
| `setting.nav-width` | Width of the list of pages. | 192 | 100, 480 |
| `setting.nav-row` | Height of a page in the list. | 32 | 18, 96 |
| `setting.nav-pad-x` | List of pages: space left and right. | 12 | 0, 48 |
| `setting.title-text` | Text of the name of a setting. | 14 | 8, 28 |
| `setting.pad` | Space around a page. | 24 | 0, 96 |
| `setting.gap` | Between two settings. | 32 | 0, 96 |
| `setting.part-gap` | Setting: between its name, its help and its buttons. | 8 | 0, 48 |
| `setting.width` | Most width of a setting. | 760 | 240, 1600 |

**Line of a cluster.** In the list of clusters.

| Id | What | Size | From, to |
|---|---|---|---|
| `cluster.row` | Height. | 52 | 24, 120 |
| `cluster.text` | Text. | 14 | 8, 28 |
| `cluster.pad-x` | Space left and right. | 16 | 0, 64 |
| `cluster.gap` | Between its columns. | 10 | 0, 48 |
| `cluster.line-gap` | Between the name and what is below it. | 3 | 0, 24 |

**Head of an object.** Its name, where it belongs, and what can be done with it.

| Id | What | Size | From, to |
|---|---|---|---|
| `object.text` | Text of the name. | 14 | 8, 28 |
| `object.pad-x` | Space left and right. | 16 | 0, 64 |
| `object.pad-y` | Space above the name. And below what it belongs to. | 8 | 0, 48 |
| `object.line-gap` | Name to what it belongs to, below it. | 2 | 0, 32 |
| `object.bar-pad-y` | Actions: space above and below. | 8 | 0, 32 |
| `object.bar-gap` | Actions: between two. | 8 | 0, 48 |

**Tab of an object.** Overview, Logs, YAML and so on.

| Id | What | Size | From, to |
|---|---|---|---|
| `tab.text` | Text. | 12 | 8, 24 |
| `tab.pad-x` | Space left and right. | 16 | 0, 48 |
| `tab.pad-y` | Space above and below. | 8 | 0, 32 |
| `tab.radius` | Corners. | 4 | 0, 24 |
| `tab.line` | Line under the open one. It stays as wide whatever the size of the text. | 2 | 0, 8 |

**Small button on a tab.** On the tabs of an object and of the bottom panel: into the panel, into a window, close.

| Id | What | Size | From, to |
|---|---|---|---|
| `tab-button.icon` | Icon. | 12 | 8, 32 |
| `tab-button.pad` | Space around the icon. | 5 | 0, 24 |
| `tab-button.radius` | Corners. | 4 | 0, 24 |
| `tab-button.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Tab of the bottom panel.**

| Id | What | Size | From, to |
|---|---|---|---|
| `tab-bottom.text` | Text. | 12 | 8, 24 |
| `tab-bottom.icon` | Icon. | 12 | 8, 32 |
| `tab-bottom.height` | Height. That of the whole bar. | 34 | 20, 80 |
| `tab-bottom.pad-x` | Space left and right. | 8 | 0, 40 |
| `tab-bottom.gap` | Between its parts. | 6 | 0, 32 |
| `tab-bottom.least-width` | Least width. | 184 | 100, 600 |
| `tab-bottom.most-width` | Largest width. With few tabs. They get narrower as there are more of them. | 300 | 100, 800 |

**Message across a page.** What is wrong with an object, a panel or a dialog, in the colour of what it says.

| Id | What | Size | From, to |
|---|---|---|---|
| `notice.text` | Text. | 12 | 8, 24 |
| `notice.pad-x` | Space left and right. | 16 | 0, 64 |
| `notice.pad-y` | Space above and below. | 8 | 0, 32 |

**Page.** What the tabs of an object show, the overview of a cluster and the pages of plugins.

| Id | What | Size | From, to |
|---|---|---|---|
| `page.title-text` | Text of the title. Of the overview of a cluster and the pages of plugins. | 18 | 10, 40 |
| `page.pad` | Space around it. | 16 | 0, 64 |
| `page.gap` | Between its parts. | 16 | 0, 64 |

**Round switch.** Warning and Normal, above the events.

| Id | What | Size | From, to |
|---|---|---|---|
| `pill.text` | Text. | 12 | 8, 24 |
| `pill.pad-x` | Space left and right. | 12 | 0, 40 |
| `pill.pad-y` | Space above and below. | 5 | 0, 24 |
| `pill.radius` | Corners. | 13 | 0, 32 |
| `pill.border` | Line around it. It stays as wide whatever the size of the text. | 1 | 0, 8 |

**Object of a manifest.** A line of the list in the dialog that applies YAML.

| Id | What | Size | From, to |
|---|---|---|---|
| `manifest.text` | Text. | 12 | 8, 24 |
| `manifest.row` | Height. | 28 | 16, 64 |
| `manifest.pad-x` | Space left and right. | 10 | 0, 40 |
| `manifest.gap` | Between its parts. | 8 | 0, 40 |

<!-- /ids -->
