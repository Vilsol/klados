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
	space    = component("space", "Spaces").about("Shared by all that has no size of its own: around pages, between things in a row, in lists of a few lines.")
	SpaceXXS = space.size("xxs", "Hairline", 2, 0, 16, 1)
	SpaceXS  = space.size("xs", "Smallest", 4, 0, 24, 1)
	SpaceS   = space.size("s", "Small", 6, 0, 24, 1)
	SpaceM   = space.size("m", "Medium", 8, 0, 32, 1)
	SpaceL   = space.size("l", "Large", 12, 0, 48, 1)
	SpaceXL  = space.size("xl", "Larger", 16, 0, 64, 1)
	SpaceXXL = space.size("xxl", "Largest", 24, 0, 96, 1)

	// Text that belongs to no component with a size of its own.
	text      = component("text", "Text").about("Shared by all text that belongs to no component with a size of its own.")
	TextSmall = text.size("small", "Labels, bars and notes", 12, 8, 24, 0.5).in("strip")
	TextBody  = text.size("body", "Text to read", 14, 8, 28, 0.5)
	TextTitle = text.size("title", "Titles of dialogs and of empty pages", 16, 10, 40, 0.5)

	// The button of the window: bars, dialogs, pages.
	button       = component("button", "Button").about("Of bars, dialogs and pages. The larger one of templates and forms is another component.")
	ButtonText   = button.size("text", "Text", 12, 8, 24, 0.5)
	ButtonIcon   = button.size("icon", "Icon", 13, 8, 32, 1)
	ButtonPadX   = button.size("pad-x", "Space left and right", 10, 0, 40, 1)
	ButtonPadY   = button.size("pad-y", "Space above and below", 5, 0, 24, 1)
	ButtonGap    = button.size("gap", "Between icon and text", 6, 0, 24, 1)
	ButtonRadius = button.size("radius", "Corners", 4, 0, 24, 1)
	ButtonBorder = button.line()

	badge       = component("badge", "Badge").about("In lists, on pages and in bars, and the words of a filter.")
	BadgeText   = badge.size("text", "Text", 12, 8, 24, 0.5)
	BadgePadX   = badge.size("pad-x", "Space left and right", 6, 0, 32, 1)
	BadgePadY   = badge.size("pad-y", "Space above and below", 3, 0, 16, 1)
	BadgeRadius = badge.size("radius", "Corners", 4, 0, 24, 1)
	BadgeBorder = badge.line()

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
	FieldBorder = field.line()

	smallField       = component("field-small", "Text field in a bar")
	SmallFieldText   = smallField.size("text", "Text", 12, 8, 24, 0.5)
	SmallFieldPadX   = smallField.size("pad-x", "Space left and right", 8, 0, 40, 1)
	SmallFieldPadY   = smallField.size("pad-y", "Space above and below", 5, 0, 24, 1)
	SmallFieldRadius = smallField.size("radius", "Corners", 4, 0, 24, 1)
	SmallFieldBorder = smallField.line()

	menu           = component("menu", "Menu")
	MenuPad        = menu.size("pad", "Space around the items", 4, 0, 24, 1)
	MenuRadius     = menu.size("radius", "Corners", 4, 0, 24, 1)
	MenuBorder     = menu.line()
	MenuItemPadX   = menu.size("item-pad-x", "Item: space left and right", 12, 0, 40, 1)
	MenuItemPadY   = menu.size("item-pad-y", "Item: space above and below", 7, 0, 24, 1)
	MenuItemRadius = menu.size("item-radius", "Item: corners", 4, 0, 24, 1)

	tip       = component("tip", "Hint").about("What shows under something that the pointer or the keyboard is on.")
	TipText   = tip.size("text", "Text", 12, 8, 24, 0.5)
	TipPadX   = tip.size("pad-x", "Space left and right", 8, 0, 32, 1)
	TipPadY   = tip.size("pad-y", "Space above and below", 5, 0, 24, 1)
	TipRadius = tip.size("radius", "Corners", 4, 0, 24, 1)
	TipBorder = tip.line()
	TipGap    = tip.size("gap", "Distance to what it is about", 4, 0, 24, 1)

	icon       = component("icon", "Icon").about("Shared by all icons beside text, and those alone on small buttons.")
	IconSmall  = icon.size("small", "Small", 12, 8, 32, 1)
	IconMedium = icon.size("medium", "Medium", 14, 8, 40, 1)
	IconLarge  = icon.size("large", "Large", 16, 8, 48, 1)
	IconHuge   = icon.size("huge", "Of an empty page", 24, 12, 96, 1)

	dot      = component("dot", "Dot").about("Shared by the health of an object in lists and on pages, and the state of a cluster.")
	DotSize  = dot.size("size", "Size", 10, 4, 32, 1)
	DotSmall = dot.size("small", "Small one", 8, 3, 24, 1).about("In a status and along a time line.")
	DotGap   = dot.size("gap", "Distance to its name", 6, 0, 24, 1)

	square         = component("square", "Container square").about("One for each container of a pod, in lists and on pages.")
	SquareSize     = square.size("size", "Size", 10, 6, 32, 1)
	SquareRadius   = square.size("radius", "Corners", 3, 0, 16, 1)
	SquareGap      = square.size("gap", "Between two", 9, 2, 24, 1)
	SquareGroupGap = square.size("group-gap", "Between groups", 12, 0, 48, 1).about("What is added between the init containers, the main ones and the ephemeral ones.")

	check       = component("check", "Box to tick").about("Shared by the rows of lists and tables, forms and the switches of bars.")
	CheckSize   = check.size("size", "Size", 16, 10, 40, 1)
	CheckRadius = check.size("radius", "Corners", 4, 0, 20, 1)
	CheckBorder = check.line()

	gauge       = component("gauge", "Bar of a share")
	GaugeHeight = gauge.size("height", "Height", 6, 2, 24, 1).about("In lists, too.")
	GaugeWidth  = gauge.size("width", "Width on a page", 128, 32, 400, 4)

	objects        = component("list", "List of objects")
	ListText       = objects.size("text", "Text", 14, 8, 28, 0.5)
	ListHeadText   = objects.size("head-text", "Text of the titles", 12, 8, 24, 0.5)
	ListRow        = objects.size("row", "Height of a row", 36, 18, 96, 1)
	ListRowCompact = objects.size("row-compact", "Height of a compact row", 28, 16, 96, 1)
	ListHead       = objects.size("head", "Height of the titles", 32, 18, 96, 1)
	ListPadX       = objects.size("pad-x", "Cell: space left and right", 8, 0, 40, 1)
	ListCheckRoom  = objects.size("check-room", "Width of the boxes to tick", 36, 16, 96, 1)
	ListBarPadX    = objects.size("bar-pad-x", "Bar above: space left and right", 12, 0, 48, 1)
	ListBarPadY    = objects.size("bar-pad-y", "Bar above: space above and below", 8, 0, 32, 1)
	ListBarGap     = objects.size("bar-gap", "Bar above: between its parts", 8, 0, 48, 1)

	filter       = component("filter", "Filter of a list")
	FilterPadX   = filter.size("pad-x", "Space left and right", 7, 0, 40, 1)
	FilterPadY   = filter.size("pad-y", "Space above and below", 4, 0, 24, 1)
	FilterRadius = filter.size("radius", "Corners", 4, 0, 24, 1)
	FilterBorder = filter.line()
	FilterOffer  = filter.size("offer", "Height of a suggestion", 32, 18, 80, 1)

	largeButton       = component("button-large", "Large button").about("Of forms, dialogs and the pages of templates.")
	LargeButtonText   = largeButton.size("text", "Text", 14, 8, 28, 0.5)
	LargeButtonPadX   = largeButton.size("pad-x", "Space left and right", 12, 0, 48, 1)
	LargeButtonPadY   = largeButton.size("pad-y", "Space above and below", 8, 0, 32, 1)
	LargeButtonGap    = largeButton.size("gap", "Between icon and text", 6, 0, 24, 1)
	LargeButtonRadius = largeButton.size("radius", "Corners", 4, 0, 24, 1)
	LargeButtonBorder = largeButton.line()

	rowButton       = component("button-row", "Button in a row").about("Of tables and lists on pages.")
	RowButtonText   = rowButton.size("text", "Text", 12, 8, 24, 0.5)
	RowButtonPadX   = rowButton.size("pad-x", "Space left and right", 8, 0, 40, 1)
	RowButtonPadY   = rowButton.size("pad-y", "Space above and below", 4, 0, 24, 1)
	RowButtonGap    = rowButton.size("gap", "Between icon and text", 6, 0, 24, 1)
	RowButtonRadius = rowButton.size("radius", "Corners", 4, 0, 24, 1)
	RowButtonBorder = rowButton.line()

	section        = component("section", "Section of a page")
	SectionTitle   = section.size("title-text", "Text of the title", 12, 8, 28, 0.5)
	SectionPad     = section.size("pad", "Space around its content", 16, 0, 48, 1)
	SectionGap     = section.size("gap", "Between its parts", 16, 0, 48, 1).about("Between two sections, too.")
	SectionHeadGap = section.size("head-gap", "Below the title", 12, 0, 48, 1)
	SectionRadius  = section.size("radius", "Corners", 8, 0, 32, 1)
	SectionBorder  = section.line()

	card       = component("card", "Card")
	CardTitle  = card.size("title-text", "Text of the title", 14, 8, 28, 0.5)
	CardPad    = card.size("pad", "Space around its content", 12, 0, 48, 1)
	CardGap    = card.size("gap", "Between its parts", 12, 0, 48, 1).about("Between two cards, too.")
	CardRadius = card.size("radius", "Corners", 8, 0, 32, 1)
	CardBorder = card.line()

	tile       = component("tile", "Tile with a number")
	TileText   = tile.size("text", "Text of the number", 22, 10, 48, 1)
	TilePad    = tile.size("pad", "Space around its content", 12, 0, 48, 1)
	TileGap    = tile.size("gap", "Between two", 12, 0, 48, 1)
	TileWidth  = tile.size("width", "Least width", 112, 60, 400, 4)
	TileRadius = tile.size("radius", "Corners", 8, 0, 32, 1)
	TileBorder = tile.line()

	callout       = component("callout", "Notice on a page")
	CalloutPadX   = callout.size("pad-x", "Space left and right", 12, 0, 48, 1)
	CalloutPadY   = callout.size("pad-y", "Space above and below", 10, 0, 48, 1)
	CalloutGap    = callout.size("gap", "Between icon and text", 8, 0, 32, 1)
	CalloutRadius = callout.size("radius", "Corners", 8, 0, 32, 1)
	CalloutBorder = callout.line()

	fields          = component("fields", "Fields").about("The names and values of an object.")
	FieldsText      = fields.size("text", "Text", 12, 8, 24, 0.5)
	FieldsLabelGap  = fields.size("label-gap", "Name to the value below it", 5, 0, 24, 1)
	FieldsRowGap    = fields.size("row-gap", "Between two rows", 16, 0, 48, 1)
	FieldsColumnGap = fields.size("column-gap", "Between two columns", 24, 0, 96, 1)
	FieldsStackGap  = fields.size("stack-gap", "Between two rows, where the value stands beside the name", 9, 0, 48, 1)

	innerTab     = component("tab-inner", "Tabs within a page")
	InnerTabText = innerTab.size("text", "Text", 14, 8, 28, 0.5)
	InnerTabPadX = innerTab.size("pad-x", "Space left and right", 12, 0, 48, 1)
	InnerTabPadY = innerTab.size("pad-y", "Space above and below", 8, 0, 32, 1)
	InnerTabLine = innerTab.size("line", "Line under the open one", 2, 0, 8, 1).about("It stays as wide whatever the size of the text.")

	table         = component("table", "Table on a page")
	TableText     = table.size("text", "Text", 14, 8, 28, 0.5)
	TableHeadText = table.size("head-text", "Text of the titles", 12, 8, 24, 0.5)
	TableHead     = table.size("head", "Height of the titles", 36, 18, 96, 1)
	TableRow      = table.size("row", "Least height of a row", 36, 16, 96, 1)
	TablePadX     = table.size("pad-x", "Cell: space left and right", 8, 0, 40, 1)
	TablePadY     = table.size("pad-y", "Cell: space above and below", 6, 0, 32, 1)
	TableRadius   = table.size("radius", "Corners", 4, 0, 24, 1)
	TableBorder   = table.line()

	entry     = component("entry", "Entry of a list on a page")
	EntryPadY = entry.size("pad-y", "Space above and below", 8, 0, 32, 1)
	EntryGap  = entry.size("gap", "Between its parts", 12, 0, 48, 1)

	branch       = component("branch", "Line of a tree")
	BranchHeight = branch.size("height", "Least height", 28, 16, 64, 1)
	BranchIndent = branch.size("indent", "Indentation of each level", 18, 4, 64, 1)

	label       = component("label", "Label of an object")
	LabelPadX   = label.size("pad-x", "Space left and right", 8, 0, 32, 1)
	LabelPadY   = label.size("pad-y", "Space above and below", 4, 0, 24, 1)
	LabelGap    = label.size("gap", "Between two", 6, 0, 32, 1)
	LabelRadius = label.size("radius", "Corners", 4, 0, 24, 1)
	LabelBorder = label.line()

	listing       = component("listing", "Text with its own lines").about("Code, commands and differences on a page.")
	ListingPadX   = listing.size("pad-x", "Space left and right", 12, 0, 48, 1)
	ListingPadY   = listing.size("pad-y", "Space above and below", 9, 0, 48, 1)
	ListingRadius = listing.size("radius", "Corners", 8, 0, 32, 1)
	ListingBorder = listing.line()

	form         = component("form", "Form")
	FormGap      = form.size("gap", "Between two inputs", 16, 0, 64, 1)
	FormLabelGap = form.size("label-gap", "Name to the input below it", 6, 0, 32, 1)

	toggle       = component("switch", "Switch")
	SwitchWidth  = toggle.size("width", "Width", 36, 20, 96, 1)
	SwitchHeight = toggle.size("height", "Height", 20, 12, 48, 1)
	SwitchPad    = toggle.size("pad", "Space around its knob", 3, 0, 12, 1)

	dialog       = component("dialog", "Dialog")
	DialogPad    = dialog.size("pad", "Space around its content", 20, 0, 64, 1)
	DialogGap    = dialog.size("gap", "Between its parts", 12, 0, 48, 1)
	DialogWidth  = dialog.size("width", "Width of a question", 520, 240, 1200, 10)
	DialogRadius = dialog.size("radius", "Corners", 8, 0, 32, 1)
	DialogBorder = dialog.line()

	toast       = component("toast", "Message in the corner")
	ToastPadX   = toast.size("pad-x", "Space left and right", 12, 0, 48, 1)
	ToastPadY   = toast.size("pad-y", "Space above and below", 10, 0, 48, 1)
	ToastGap    = toast.size("gap", "Between two", 8, 0, 48, 1)
	ToastWidth  = toast.size("width", "Width", 380, 200, 800, 10)
	ToastRadius = toast.size("radius", "Corners", 6, 0, 32, 1)
	ToastBorder = toast.line()

	chip       = component("chip", "Tab with a cross").about("The shells of a pod.")
	ChipText   = chip.size("text", "Text", 12, 8, 24, 0.5)
	ChipPadX   = chip.size("pad-x", "Space left and right", 8, 0, 40, 1)
	ChipPadY   = chip.size("pad-y", "Space above and below", 5, 0, 24, 1)
	ChipRadius = chip.size("radius", "Corners", 4, 0, 24, 1)
	ChipBorder = chip.line()

	chart         = component("chart", "Chart")
	ChartHeight   = chart.size("height", "Height", 200, 80, 800, 10)
	ChartTitle    = chart.size("title-text", "Text of the title", 14, 8, 28, 0.5)
	ChartAxisText = chart.size("axis-text", "Text of the axes", 11, 7, 20, 0.5)
	ChartLine     = chart.size("line", "Width of the lines", 1.5, 0.5, 6, 0.5).about("They stay as wide whatever the size of the text.")

	code     = component("code", "Code").about("YAML, manifests and what differs in them.")
	CodeText = code.size("text", "Text", 13, 8, 32, 0.5)
	CodePadX = code.size("pad-x", "Space beside the line numbers", 10, 0, 40, 1)
	CodeFoot = code.size("foot", "Height of the line below", 28, 16, 64, 1)

	bar      = component("scroll-bar", "Scroll bar")
	BarSize  = bar.size("width", "Width", 12, 4, 32, 1).about("With the space around its thumb, which takes the pointer too.")
	BarPad   = bar.size("pad", "Space beside the thumb", 3, 0, 12, 1)
	BarThumb = bar.size("thumb", "Shortest thumb", 32, 12, 120, 1)

	// The window (internal/native/app).

	// The page of an object, the bottom panel, the dialogs.
	object        = component("object", "Head of an object").about("Its name, where it belongs, and what can be done with it.")
	ObjectText    = object.size("text", "Text of the name", 14, 8, 28, 0.5)
	ObjectPadX    = object.size("pad-x", "Space left and right", 16, 0, 64, 1)
	ObjectPadY    = object.size("pad-y", "Space above the name", 8, 0, 48, 1).about("And below what it belongs to.")
	ObjectLineGap = object.size("line-gap", "Name to what it belongs to, below it", 2, 0, 32, 1)
	ObjectBarPadY = object.size("bar-pad-y", "Actions: space above and below", 8, 0, 32, 1)
	ObjectBarGap  = object.size("bar-gap", "Actions: between two", 8, 0, 48, 1)

	tab       = component("tab", "Tab of an object").about("Overview, Logs, YAML and so on.")
	TabText   = tab.size("text", "Text", 12, 8, 24, 0.5)
	TabPadX   = tab.size("pad-x", "Space left and right", 16, 0, 48, 1)
	TabPadY   = tab.size("pad-y", "Space above and below", 8, 0, 32, 1)
	TabRadius = tab.size("radius", "Corners", 4, 0, 24, 1)
	TabLine   = tab.size("line", "Line under the open one", 2, 0, 8, 1).about("It stays as wide whatever the size of the text.")

	tabButton       = component("tab-button", "Small button on a tab").about("On the tabs of an object and of the bottom panel: into the panel, into a window, close.")
	TabButtonIcon   = tabButton.size("icon", "Icon", 12, 8, 32, 1)
	TabButtonPad    = tabButton.size("pad", "Space around the icon", 5, 0, 24, 1)
	TabButtonRadius = tabButton.size("radius", "Corners", 4, 0, 24, 1)
	TabButtonBorder = tabButton.line()

	belowTab       = component("tab-bottom", "Tab of the bottom panel")
	BelowTabText   = belowTab.size("text", "Text", 12, 8, 24, 0.5)
	BelowTabIcon   = belowTab.size("icon", "Icon", 12, 8, 32, 1)
	BelowTabHeight = belowTab.size("height", "Height", 34, 20, 80, 1).about("That of the whole bar.")
	BelowTabPadX   = belowTab.size("pad-x", "Space left and right", 8, 0, 40, 1)
	BelowTabGap    = belowTab.size("gap", "Between its parts", 6, 0, 32, 1)
	BelowTabLeast  = belowTab.size("least-width", "Least width", 184, 100, 600, 4)
	BelowTabMost   = belowTab.size("most-width", "Largest width", 300, 100, 800, 4).about("With few tabs. They get narrower as there are more of them.")

	notice     = component("notice", "Message across a page").about("What is wrong with an object, a panel or a dialog, in the colour of what it says.")
	NoticeText = notice.size("text", "Text", 12, 8, 24, 0.5)
	NoticePadX = notice.size("pad-x", "Space left and right", 16, 0, 64, 1)
	NoticePadY = notice.size("pad-y", "Space above and below", 8, 0, 32, 1)

	page     = component("page", "Page").about("What the tabs of an object show, the overview of a cluster and the pages of plugins.")
	PageText = page.size("title-text", "Text of the title", 18, 10, 40, 0.5).about("Of the overview of a cluster and the pages of plugins.")
	PagePad  = page.size("pad", "Space around it", 16, 0, 64, 1)
	PageGap  = page.size("gap", "Between its parts", 16, 0, 64, 1)

	pill       = component("pill", "Round switch").about("Warning and Normal, above the events.")
	PillText   = pill.size("text", "Text", 12, 8, 24, 0.5)
	PillPadX   = pill.size("pad-x", "Space left and right", 12, 0, 40, 1)
	PillPadY   = pill.size("pad-y", "Space above and below", 5, 0, 24, 1)
	PillRadius = pill.size("radius", "Corners", 13, 0, 32, 1)
	PillBorder = pill.line()

	manifest     = component("manifest", "Object of a manifest").about("A line of the list in the dialog that applies YAML.")
	ManifestText = manifest.size("text", "Text", 12, 8, 24, 0.5)
	ManifestRow  = manifest.size("row", "Height", 28, 16, 64, 1)
	ManifestPadX = manifest.size("pad-x", "Space left and right", 10, 0, 40, 1)
	ManifestGap  = manifest.size("gap", "Between its parts", 8, 0, 40, 1)
)
