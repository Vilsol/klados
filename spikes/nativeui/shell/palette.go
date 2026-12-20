package shell

// PaletteLimit is how many results the palette lists (CommandPalette.svelte).
const PaletteLimit = 20

// Palette is the command palette's state, keyboard-driven: typing sets the
// query, Up/Down move, Enter runs, Escape closes.
type Palette struct {
	Open    bool
	Query   string
	Sel     int
	Results []Match
}

// Hooks are what the toolkit layer does for commands it owns.
type Hooks struct {
	FocusSearch func()
	ShowHelp    func()
	PopOutPanel func()
	OpenFile    func()
	SaveFile    func()
	Quit        func()
}

// OpenPalette opens the palette with an empty query.
func (a *App) OpenPalette() {
	a.Palette = Palette{Open: true}
	a.Palette.Results = a.Cmds.Query("", PaletteLimit)
	a.notify()
}

// ClosePalette closes it.
func (a *App) ClosePalette() {
	a.Palette = Palette{}
	a.notify()
}

// SetPaletteQuery re-runs the query; the selection goes back to the top.
func (a *App) SetPaletteQuery(q string) {
	a.Palette.Query = q
	a.Palette.Sel = 0
	a.Palette.Results = a.Cmds.Query(q, PaletteLimit)
	a.notify()
}

// MovePalette moves the selection, wrapping.
func (a *App) MovePalette(step int) {
	if n := len(a.Palette.Results); n > 0 {
		a.Palette.Sel = ((a.Palette.Sel+step)%n + n) % n
		a.notify()
	}
}

// RunPalette runs result i (-1 is the selection) and closes the palette.
func (a *App) RunPalette(i int) {
	if i < 0 {
		i = a.Palette.Sel
	}
	if i >= len(a.Palette.Results) {
		return
	}
	run := a.Palette.Results[i].Run
	a.ClosePalette()
	if run != nil {
		run()
	}
}
