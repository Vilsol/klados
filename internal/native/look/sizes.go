package look

// The sizes of klados' own components, in pixels at the usual text size of 16: change a
// number here, and all of that kind follow. All of them grow with the text of the
// settings, and the user may have other ones (SetSizes). Those that the web app has too
// are as large there; docs/NATIVE_SIZES.md compares them.
//
// A line of text is as high as its letters here, and higher in the web app: 16 for text
// of 12, 20 for 14. So the space above and below a text is 1 or 2 more than there, and
// the component is as high.
//
// Each line is: id, name, then the size, the least and the most it can be set to, and
// the step between two. The id is in the settings of users: it stays as it is. What is no
// component takes a step of the scale of spaces, and what is there once only Px.
var (
	// The spaces between and around what is no component.
	space    = component("space", "Spaces")
	SpaceXXS = space.size("xxs", "Hairline", 2, 0, 16, 1)
	SpaceXS  = space.size("xs", "Smallest", 4, 0, 24, 1)
	SpaceS   = space.size("s", "Small", 6, 0, 24, 1)
	SpaceM   = space.size("m", "Medium", 8, 0, 32, 1)
	SpaceL   = space.size("l", "Large", 12, 0, 48, 1)
	SpaceXL  = space.size("xl", "Larger", 16, 0, 64, 1)
	SpaceXXL = space.size("xxl", "Largest", 24, 0, 96, 1)

	// Text that belongs to no component with a size of its own.
	text      = component("text", "Text")
	TextSmall = text.size("small", "Labels, bars and notes", 12, 8, 24, 0.5).in("strip")
	TextBody  = text.size("body", "Text to read", 14, 8, 28, 0.5)

	// The button of the window: bars, dialogs, pages.
	button       = component("button", "Button")
	ButtonText   = button.size("text", "Text", 12, 8, 24, 0.5)
	ButtonIcon   = button.size("icon", "Icon", 13, 8, 32, 1)
	ButtonPadX   = button.size("pad-x", "Space left and right", 10, 0, 40, 1)
	ButtonPadY   = button.size("pad-y", "Space above and below", 5, 0, 24, 1)
	ButtonGap    = button.size("gap", "Between icon and text", 6, 0, 24, 1)
	ButtonRadius = button.size("radius", "Corners", 4, 0, 24, 1)

	badge       = component("badge", "Badge")
	BadgeText   = badge.size("text", "Text", 12, 8, 24, 0.5)
	BadgePadX   = badge.size("pad-x", "Space left and right", 6, 0, 32, 1)
	BadgePadY   = badge.size("pad-y", "Space above and below", 3, 0, 16, 1)
	BadgeRadius = badge.size("radius", "Corners", 4, 0, 24, 1)

	// A bar of buttons and words across what it belongs to.
	strip     = component("strip", "Bar of tools")
	StripPadX = strip.size("pad-x", "Space left and right", 12, 0, 40, 1)
	StripPadY = strip.size("pad-y", "Space above and below", 6, 0, 24, 1)
	StripGap  = strip.size("gap", "Between its parts", 6, 0, 32, 1)

	field       = component("field", "Text field")
	FieldText   = field.size("text", "Text", 14, 8, 28, 0.5)
	FieldPadX   = field.size("pad-x", "Space left and right", 10, 0, 40, 1)
	FieldPadY   = field.size("pad-y", "Space above and below", 8, 0, 24, 1)
	FieldRadius = field.size("radius", "Corners", 4, 0, 24, 1)

	smallField       = component("field-small", "Text field in a bar")
	SmallFieldText   = smallField.size("text", "Text", 12, 8, 24, 0.5)
	SmallFieldPadX   = smallField.size("pad-x", "Space left and right", 8, 0, 40, 1)
	SmallFieldPadY   = smallField.size("pad-y", "Space above and below", 5, 0, 24, 1)
	SmallFieldRadius = smallField.size("radius", "Corners", 4, 0, 24, 1)

	menu           = component("menu", "Menu")
	MenuPad        = menu.size("pad", "Space around the items", 4, 0, 24, 1)
	MenuRadius     = menu.size("radius", "Corners", 4, 0, 24, 1)
	MenuItemPadX   = menu.size("item-pad-x", "Item: space left and right", 12, 0, 40, 1)
	MenuItemPadY   = menu.size("item-pad-y", "Item: space above and below", 8, 0, 24, 1)
	MenuItemRadius = menu.size("item-radius", "Item: corners", 4, 0, 24, 1)

	tip       = component("tip", "Hint").about("What shows under something that the pointer or the keyboard is on.")
	TipText   = tip.size("text", "Text", 12, 8, 24, 0.5)
	TipPadX   = tip.size("pad-x", "Space left and right", 8, 0, 32, 1)
	TipPadY   = tip.size("pad-y", "Space above and below", 5, 0, 24, 1)
	TipRadius = tip.size("radius", "Corners", 4, 0, 24, 1)
	TipGap    = tip.size("gap", "Distance to what it is about", 4, 0, 24, 1)

	bar      = component("scroll-bar", "Scroll bar")
	BarSize  = bar.size("width", "Width", 12, 4, 32, 1).about("With the space around its thumb, which takes the pointer too.")
	BarPad   = bar.size("pad", "Space beside the thumb", 3, 0, 12, 1)
	BarThumb = bar.size("thumb", "Shortest thumb", 32, 12, 120, 1)
)
