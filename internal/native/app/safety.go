package app

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/podlogs"
	"github.com/Vilsol/klados/internal/native/widgets/podshell"
	"github.com/Vilsol/klados/internal/native/widgets/yamlview"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/manifest"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// safety keeps a panic in the part of a window that it is in (internal/caught). All that
// a window runs passes through go-gui's WindowCfg.OnPanic, which is panicked here, and
// its view is made of parts:
//
//   - A part whose view panics has a few words in its place, with a button that makes
//     it anew and one that copies what was typed in it.
//   - Of a layout, or a drawing, that panics nobody knows whose it was. So the next
//     frames find out: the first has no part, and each one after it one more. The one
//     with which a frame fails again, twice, is left out; if that does not help, the one
//     before it, and so on, as one can fail only at the size that it has beside another.
//     Of one that fails in turns this finds nothing. Then the window is shown whole but
//     for one part, another one each time that it fails.
//   - An event, or a queued function, has no further effect, and a toast says so.
type safety struct {
	a *App
	w *gui.Window // nil until it is open
	// drawn are the parts of the last frame, in the order in which they came: one in
	// another one after it.
	drawn []*part
	// broken are left out, by what they show, until that is not on the screen any more.
	broken map[any]bool
	// trying is 0, or one more than how many parts the frame may have, while it is
	// being found out which one it fails with. focus had the keyboard before.
	trying int
	focus  string
	// out is what the part shows that is left out to see whether it is that one, nil for
	// none. once: the frame with one part more failed, and is tried again. found: that
	// one was found. turns: it was not.
	out                any
	once, found, turns bool
	failed             bool // the last frame, at failedAt
	failedAt           time.Time
	over               bool // it fails without any part

	told    any // of what the last toast was, at toldAt
	toldAt  time.Time
	telling bool
	// vain: the keyboard was to go there, where nothing takes it.
	vain string
}

// part is one of a window.
type part struct {
	of   any    // what it shows
	name string // for the user: "the list"
	// line: there is room for one only. width is that of the part, 0 for all there is.
	line  bool
	width float32
	// again makes what it shows anew; without it, it is drawn again. typed is what
	// somebody typed in it that is nowhere else, "" for nothing.
	again func(*gui.Window)
	typed func() string

	layout gui.Layout
}

const (
	brokenID = "broken:"
	mistake  = "That is a mistake in klados itself, and its log says where. "
	// sameToast is how long the same is not said again.
	sameToast = 10 * time.Second
)

func (a *App) newNet() *safety { return &safety{a: a, broken: map[any]bool{}} }

// contain has n take the panics of the window that cfg is for, but not under go test
// (caught.Stops).
func (n *safety) contain(cfg gui.WindowCfg) gui.WindowCfg {
	cfg.State = n
	if caught.Stops() {
		cfg.OnPanic = n.panicked
	}
	return cfg
}

// view is what the window shows: what draw returns, whose parts pass through part.
func (n *safety) view(draw func(*gui.Window) gui.View) func(*gui.Window) gui.View {
	return func(w *gui.Window) gui.View {
		if n.over {
			return n.words(brokenID+"window", "Klados cannot draw this window", mistake+"What runs goes on.", false, append([]gui.View{
				n.button("window", "Draw it again", func(*gui.Window) { n.over, n.trying, n.turns = false, 0, false }),
			}, n.copies()...)...)
		}
		n.begin(w)
		return draw(w)
	}
}

func (n *safety) begin(w *gui.Window) {
	if n.trying > 0 {
		switch {
		case n.failed:
		case n.once && n.out == nil:
			n.trying, n.turns = 0, true
		default:
			n.found = n.found || n.out != nil
			n.trying, n.out, n.once = n.trying+1, nil, false
		}
		if n.trying > len(n.drawn)+1 { // the last frame had them all
			n.trying, n.turns = 0, !n.found
		}
		if n.trying == 0 {
			if focus := n.focus; focus != "" && w.FocusID() != focus {
				w.QueueCommand(func(w *gui.Window) { w.SetFocus(focus) })
			}
		}
		w.QueueCommand(func(w *gui.Window) { w.InvalidateLayout() })
	} else if len(n.broken) > 0 {
		shown := map[any]bool{}
		for _, p := range n.drawn {
			if n.broken[p.of] {
				shown[p.of] = true
			}
		}
		n.broken = shown
	}
	n.failed, n.drawn = false, n.drawn[:0]
}

// part is what draw returns, or what there is to say in its place.
func (n *safety) part(p *part, draw func() gui.View) (view gui.View) {
	n.drawn = append(n.drawn, p)
	if n.broken[p.of] {
		return n.instead(p)
	}
	if n.trying > 0 && len(n.drawn) >= n.trying {
		if p.line {
			return nil
		}
		return box(gui.FillFill, look.Current().Bg)
	}
	defer caught.Panic(n.a.svc.App.Ctx(), p.name, func(error) {
		n.breaks(p)
		view = n.instead(p)
	})
	if view = draw(); view == nil {
		return nil
	}
	return drawing{n, p, view}
}

// parts is a part of several views, or of none.
func (n *safety) parts(p *part, draw func() []gui.View) (out []gui.View) {
	if said := n.part(p, func() gui.View { out = draw(); return nil }); said != nil {
		return []gui.View{said}
	}
	for i, v := range out {
		out[i] = drawing{n, p, v}
	}
	return out
}

// drawing is the view of a part, whose views in it are made after draw returned.
type drawing struct {
	n    *safety
	p    *part
	view gui.View
}

func (d drawing) GenerateLayout(w *gui.Window) (out gui.Layout) {
	defer caught.Panic(d.n.a.svc.App.Ctx(), d.p.name, func(error) {
		d.n.breaks(d.p)
		out = gui.GenerateViewLayout(d.n.instead(d.p), w)
	})
	d.p.layout = gui.GenerateViewLayout(d.view, w)
	return d.p.layout
}

func (n *safety) breaks(p *part) {
	n.broken[p.of] = true
	n.w.QueueCommand(func(w *gui.Window) { w.InvalidateLayout() })
}

// instead is what stands where a part was.
func (n *safety) instead(p *part) gui.View {
	id := strconv.Itoa(len(n.drawn))
	do := []gui.View{n.button(id, "Open it again", func(w *gui.Window) {
		delete(n.broken, p.of)
		if p.again != nil {
			p.again(w)
		}
	})}
	if p.typed != nil && n.read(p.typed) != "" {
		do = append(do, n.copy(id, "Copy what you typed", p.typed))
	}
	title := "Klados failed to show " + p.name
	view := n.words(brokenID+"part-"+id, title, mistake+"The rest goes on.", p.line, do...)
	if p.width > 0 {
		view = gui.Column(gui.ContainerCfg{Sizing: gui.FixedFill, Width: p.width, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true, Content: []gui.View{view}})
	}
	return view
}

func (n *safety) words(id, title, text string, line bool, do ...gui.View) gui.View {
	c := look.Current()
	if line {
		return note(id, title, list.Bad, c, do...)
	}
	// As a message, which does not scroll where there is little room.
	return gui.Column(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFill, Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Color: c.Bg, Padding: look.PadAll(look.SpaceXXL), Spacing: look.SpaceL.Gap(), SizeBorder: gui.NoBorder,
		Focusable: true, FocusSkip: true, Radius: gui.NoRadius, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: title + ". " + text},
		Content: []gui.View{look.Strong(title, c.Fg, look.TextTitle.Set()), para(text, c.Muted), gui.Wrap(gui.ContainerCfg{
			Sizing: gui.FillFit, HAlign: gui.HAlignCenter, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, Content: do,
		})},
	})
}

func (n *safety) button(id, label string, do func(*gui.Window)) gui.View {
	return look.Button{ID: brokenID + id + "-again", Label: label, On: true, Do: func(w *gui.Window) {
		do(w)
		w.InvalidateLayout()
	}}.View(look.Current())
}

func (n *safety) copy(id, label string, text func() string) gui.View {
	return look.Button{ID: brokenID + id + "-copy", Label: label, Do: func(w *gui.Window) { w.SetClipboard(text()) }}.View(look.Current())
}

// read is what was typed, or "" if klados fails at that, too.
func (n *safety) read(typed func() string) string {
	text, _ := caught.Do(n.a.svc.App.Ctx(), "reading what was typed", func() (string, error) { return typed(), nil })
	return text
}

// copies are for all that was typed and is not saved.
func (n *safety) copies() (out []gui.View) {
	for i, v := range n.a.yamls() {
		if text := typedIn(v); n.read(text) != "" {
			out = append(out, n.copy("window-"+strconv.Itoa(i), "Copy your YAML of "+v.Model.Ref().Name, text))
		}
	}
	if f := n.a.draft; f != nil && n.read(f.typed) != "" {
		out = append(out, n.copy("window-draft", "Copy your manifest", f.typed))
	}
	if d := n.a.dialog; d != nil && n.read(d.p.Entered) != "" {
		out = append(out, n.copy("window-dialog", "Copy what you entered in "+cmp.Or(d.p.DialogTitle(), d.name), d.p.Entered))
	}
	if p := n.a.page; p != nil {
		for i, t := range slices.Sorted(maps.Keys(p.open)) {
			if t, ok := p.open[t].(*panelTab); ok && n.read(t.p.Entered) != "" {
				out = append(out, n.copy("window-form-"+strconv.Itoa(i), "Copy what you entered in "+t.tab.Label, t.p.Entered))
			}
		}
	}
	if text := entered(n.a.added.page, n.a.added.settings); n.read(text) != "" {
		out = append(out, n.copy("window-forms", "Copy what you entered", text))
	}
	return out
}

// panicked is go-gui's OnPanic.
func (n *safety) panicked(w *gui.Window, p gui.Panicked) {
	ctx := n.a.svc.App.Ctx()
	switch p.During {
	case gui.DuringFrame:
		caught.Log(ctx, "a frame of a window", p.Value)
		if n.over {
			panic(p.Value) // nothing can be shown at all
		}
		n.frameFailed(w)
	case gui.DuringEvent:
		if at := n.at(p.Event); at != nil {
			caught.Log(ctx, "an event of "+at.name, p.Value)
			n.tell(at.of, "Klados failed at something in "+at.name, "Open it again", func() {
				if at.again != nil {
					at.again(w)
				}
				w.InvalidateLayout()
			})
			return
		}
		caught.Log(ctx, "an event", p.Value)
		n.tell(nil, "Klados failed at something you did", "", nil)
	case gui.DuringA11y:
		caught.Log(ctx, "what a screen reader gets", p.Value)
	default:
		caught.Log(ctx, "a queued function", p.Value)
		n.tell(nil, "Klados failed at something", "", nil)
	}
}

// frameFailed goes on to find out with which part.
func (n *safety) frameFailed(w *gui.Window) {
	now := n.a.now()
	soon := now.Sub(n.failedAt) < sameToast
	n.failed, n.failedAt = true, now
	switch last := n.trying - 2; { // of drawn: the one that came with this frame
	case n.trying == 0 && n.turns && soon:
		n.leaveOut(len(n.drawn))
	case n.trying == 0:
		n.trying, n.focus, n.out, n.once, n.found, n.turns = 1, w.FocusID(), nil, false, false, false
	case last < 0 || last >= len(n.drawn):
		n.over = true
	case n.out == nil && !n.once:
		n.once = true
	default:
		n.leaveOut(last + 1)
	}
}

// leaveOut has the next frames be without one part: the last of the first n that were
// drawn, or, if the frame was without one, the one before that.
func (n *safety) leaveOut(of int) {
	if n.out != nil {
		delete(n.broken, n.out)
		if i := slices.IndexFunc(n.drawn, func(p *part) bool { return p.of == n.out }); i >= 0 {
			of = i
		}
	}
	for of--; of >= 0; of-- {
		if p := n.drawn[of]; !n.broken[p.of] {
			n.out = p.of
			n.breaks(p)
			return
		}
	}
	n.over, n.out = true, nil
}

// at is the part that an event was for, nil if it is not known.
func (n *safety) at(e *gui.Event) *part {
	focus := n.w.FocusID()
	for i := len(n.drawn) - 1; i >= 0; i-- {
		p := n.drawn[i]
		if n.broken[p.of] || p.layout.Shape == nil {
			continue
		}
		switch e.Type {
		case gui.EventKeyDown, gui.EventKeyUp, gui.EventChar, gui.EventIMEComposition:
			if _, in := p.layout.FindByID(focus); in && focus != "" {
				return p
			}
		default:
			s := p.layout.Shape
			if e.MouseX >= s.X && e.MouseX < s.X+s.Width && e.MouseY >= s.Y && e.MouseY < s.Y+s.Height {
				return p
			}
		}
	}
	return nil
}

// tell says once in a while that something failed which is not to be seen. If that
// fails too, nothing is told any more.
func (n *safety) tell(of any, text, button string, do func()) {
	now := n.a.now()
	if n.telling || n.told == of && now.Sub(n.toldAt) < sameToast {
		return
	}
	n.told, n.toldAt, n.telling = of, now, true
	n.a.w.QueueCommand(func(w *gui.Window) {
		toast := panelview.Toast{Tone: "error", Text: text, Details: mistake + "What you did last may not have happened. The rest goes on.", For: sameToast, Button: button, Do: do}
		n.a.toasts.Tell(w, toast)
		n.telling = false
	})
}

// tellOf is for what failed outside of the window (caught.OnPanic), on any goroutine.
func (a *App) tellOf(where string) {
	a.w.QueueCommand(func(*gui.Window) {
		a.net.tell(where, "Klados failed at "+where, "", nil)
	})
}

// reachable is where the keyboard goes when it is to go to id: what stands there
// instead, if that is in a part that is broken.
func (n *safety) reachable(id string) string {
	if n.vain != id || len(n.broken) == 0 {
		n.vain = id
		return id
	}
	for i, p := range n.drawn {
		if n.broken[p.of] {
			return brokenID + strconv.Itoa(i+1) + "-again"
		}
	}
	return id
}

// quitOf is WindowCfg.OnCloseRequest: a window can be closed though klados fails at
// asking about what would be lost.
func (n *safety) quitOf(quit func(*gui.Window)) func(*gui.Window) {
	failed := false
	return func(w *gui.Window) {
		defer caught.Panic(n.a.svc.App.Ctx(), "closing a window", func(error) {
			if failed {
				w.Close()
				return
			}
			failed = true
			n.a.tell(n.a.w, "error", "Klados failed at closing", mistake+"Close the window once more, and it closes without asking about what is not saved.")
		})
		quit(w)
	}
}

// nameOfTab is what the user calls it.
func nameOfTab(t tab) string {
	switch t.(type) {
	case *yamlview.View:
		return "the YAML"
	case *yamlview.Drift:
		return "the changes"
	case *podlogs.View:
		return "the logs"
	case *podshell.Tab:
		return "the terminal"
	case *volumeTab:
		return "the volume"
	}
	return "this tab"
}

// partOf is that of a tab, which may be on the page, in the bottom panel or in a
// window.
func (a *App) partOf(t tab) *part {
	p := &part{of: t, name: nameOfTab(t), again: func(w *gui.Window) { a.anew(w, t) }}
	switch v := t.(type) {
	case *yamlview.View:
		p.typed = typedIn(v)
	case *panelTab:
		p.typed = func() string {
			if edit, ok := v.p.Unsaved().(yamlTool); ok {
				return typedIn(edit.View)()
			}
			return v.p.Entered()
		}
	}
	return p
}

// entered is what was typed into the forms of these, and not sent.
func entered(lists ...slots) func() string {
	return func() string {
		var out []string
		for _, l := range lists {
			for _, p := range l.list {
				if text := p.p.Entered(); text != "" {
					out = append(out, text)
				}
			}
		}
		return strings.Join(out, "\n\n")
	}
}

func typedIn(v *yamlview.View) func() string {
	return func() string {
		if !v.Model.Unsaved() {
			return ""
		}
		return v.Model.Session.Doc.Text().String()
	}
}

// typed is what is in the text, while that is written.
func (f *draft) typed() string {
	if f.m.Stage != manifest.Writing {
		return ""
	}
	return f.m.Session.Doc.Text().String()
}

// anew makes a tab from the start, with what was typed in it. A shell and a form stay
// what they are, as they are in nothing else.
func (a *App) anew(w *gui.Window, t tab) {
	switch v := t.(type) {
	case *yamlview.View:
		v.Anew(w)
	case *podlogs.View:
		for _, b := range a.allBelow() {
			if b.tab == t {
				b.end()
				b.shows(a.readLogs(w, b.ref, b.id, ""))
				return
			}
		}
		if p := a.page; p != nil && p.open[p.on] == t {
			p.endLogs()
			delete(p.open, p.on)
			a.show(w, p.on)
		}
	case *panelTab:
		if p := a.page; p != nil && p.open[p.on] == t && v.p.Unsaved() == nil && !v.p.Typed() {
			v.close()
			delete(p.open, p.on)
			a.show(w, p.on)
		}
	}
}

// listAnew makes the widget of the list from the start; what it shows stays.
func (a *App) listAnew(w *gui.Window) {
	if a.list != nil {
		a.list.Close()
		a.list = nil
	}
	a.changed(w)
}
