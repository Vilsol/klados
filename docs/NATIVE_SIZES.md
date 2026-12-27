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
