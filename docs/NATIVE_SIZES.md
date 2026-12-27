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

## The page where they are changed

Settings, **Components**, or "Change the sizes" in the palette (Ctrl+K).

- On the left all components; the number says how many sizes of one you changed. The search finds a size by its
  name, too.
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
without a demo, and for a size that changes nothing in it.

- A size that other components have too says so: `.in("strip", …)` behind it, with their ids.
- A demo is drawn in a `look.Scope`, in colours, a text size and sizes of its own, which hold while its views are
  made. A widget asks for sizes and colours in its `View`, and not later, when its canvas is drawn or an event comes:
  then those of the window hold.
