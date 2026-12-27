// Package podshell is the Terminal tab of a pod: the terminal widget over the
// shells of internal/ui/podshell, with what there is to choose and to say about
// them.
//
//	shells := podshell.New(ctx, w, backend, podshell.Options{ID: "terminal"}) // one for a window
//	tab := shells.Tab(ctx, ref)  // for the pod on screen, until ctx ends
//	tab = shells.Docked(ctx, ref, id) // for its shells in the bottom panel
//	…
//	shells.Hide()                // before a frame is built
//	tab.View(w)                  // in the view function
//
// A program in a shell can write what it wants into its terminal and nowhere
// else: klados takes no title and no clipboard from it (OSC 0, 2 and 52), answers
// what it asks about the terminal and nothing of what is on it, and opens a link
// of the web only when the user clicks it with Ctrl.
package podshell

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/exec"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/term"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	model "github.com/Vilsol/klados/internal/ui/podshell"
)

const (
	smallest, largest = 8, 24 // sizes of the font, as in the web app
	// oneLine is the width from which a tab in the bottom panel has everything
	// above the terminal in one line.
	oneLine = 900
)

// Options of Shells.
type Options struct {
	// ID is unique in the window, and the start of the IDs in the tab of a page.
	ID string
	// Refused is why no shell may be opened in the cluster on screen, "" for
	// nothing.
	Refused func(pod realtime.ObjectRef) string
	// FontSize is the one to begin with, 0 for the usual one; OnFontSize is
	// told another one that the user wants.
	FontSize   int
	OnFontSize func(int)
	// OnLink opens a page of the web that the user has clicked with Ctrl.
	OnLink func(w *gui.Window, uri string)
	// OnGo goes to a shell of the pod that is in its other tab.
	OnGo func(*gui.Window, *model.Session)
	// Changed runs after something changed, to draw again.
	Changed func()
}

// Shells are those of a window. It belongs to the UI goroutine.
type Shells struct {
	Model *model.Shells
	opt   Options
	size  int
	w     *gui.Window
	// terms has the *terminal of each *model.Session. What a shell writes is
	// told on a goroutine of its own.
	terms sync.Map
	last  int
}

type terminal struct {
	*term.Terminal
	n string // part of its ID, wherever it is
}

// New has no shell yet. All that will be opened end with ctx.
func New(ctx context.Context, w *gui.Window, b backend.Backend, opt Options) *Shells {
	s := &Shells{opt: opt, size: opt.FontSize, w: w}
	if s.size == 0 {
		s.size = term.FontSize
	}
	s.Model = model.New(ctx, b, model.Options{
		Changed: opt.Changed,
		Written: func(x *model.Session) {
			if t, ok := s.terms.Load(x); ok {
				t.(*terminal).Wake()
			}
		},
		After: func(d time.Duration, fn func()) {
			time.AfterFunc(d, func() { w.QueueCommand(func(*gui.Window) { fn() }) })
		},
	})
	return s
}

// Hide has all terminals of the window out of sight, until one is drawn, and
// HideIn those that were drawn in another.
func (s *Shells) Hide() { s.HideIn(s.w) }

func (s *Shells) HideIn(w *gui.Window) {
	s.terms.Range(func(_, t any) bool {
		t.(*terminal).Hide(w)
		return true
	})
}

func (s *Shells) close(x *model.Session) {
	s.terms.Delete(x)
	s.Model.Close(x)
}

// Size is that of the font, and SetSize changes it, within bounds.
func (s *Shells) Size() int { return s.size }

func (s *Shells) SetSize(px int) {
	s.size = min(max(px, smallest), largest)
	s.opt.OnFontSize(s.size)
	s.opt.Changed()
}

// Tab is that of one pod.
type Tab struct {
	Model *model.Tab
	// Width is the room there will be.
	Width float32
	// ID takes the place of that of the Shells where there is more than one Tab
	// on screen. Fits: without a shell the tab is as high as what it says.
	ID     string
	Fits   bool
	s      *Shells
	docked bool
	menu   look.Menu // of the containers
}

// Tab shows the shells of a pod on its page, until ctx ends. They stay after
// that.
func (s *Shells) Tab(ctx context.Context, ref realtime.ObjectRef) *Tab {
	return &Tab{Model: s.Model.Tab(ctx, ref), s: s}
}

// Docked shows those that are in the bottom panel.
func (s *Shells) Docked(ctx context.Context, ref realtime.ObjectRef, id string) *Tab {
	return &Tab{Model: s.Model.Docked(ctx, ref), ID: id, s: s, docked: true}
}

// Close ends the shells of the tab, and forgets them.
func (t *Tab) Close() {
	for _, x := range t.Model.Sessions() {
		t.s.close(x)
	}
}

func (t *Tab) all() string           { return cmp.Or(t.ID, t.s.opt.ID) }
func (t *Tab) id(part string) string { return t.all() + ":" + part }

// term is the terminal on screen, nil for none.
func (t *Tab) term() *term.Terminal {
	if x := t.Model.Shown(); x != nil {
		return t.termOf(x)
	}
	return nil
}

// termOf is the terminal of a shell. Its ID says where the shell is, and not which
// Tab asks: on the page of its pod several may, of which one is to draw it.
func (t *Tab) termOf(x *model.Session) *term.Terminal {
	at := t.s.opt.ID
	if t.docked {
		at = t.ID
	}
	label := x.Title() + " of pod " + x.In.Pod
	if there, ok := t.s.terms.Load(x); ok {
		on := there.(*terminal)
		on.SetID(at + ":" + on.n)
		on.SetLabel(label)
		return on.Terminal
	}
	t.s.last++
	n := strconv.Itoa(t.s.last)
	on := term.New(x.Term, term.Options{
		ID: at + ":" + n, Label: label, CursorBlink: true,
		Says:  func() string { says, _ := x.Says(); return says },
		Input: x.Input, OnResize: x.Resize,
		OnOpenLink: t.s.opt.OnLink,
	})
	t.s.terms.Store(x, &terminal{on, n})
	return on
}

// Grabs says whether all keys are those of the shell on screen.
func (t *Tab) Grabs(w *gui.Window) bool {
	on := t.term()
	return on != nil && on.Grabs(w)
}

// HasText says whether there is something to give the keyboard to: a terminal, or
// the button that opens one, unless one opens in a moment.
func (t *Tab) HasText() bool { return t.term() != nil || t.canBegin() && !t.comes() }

// comes says whether a shell opens by itself as soon as the cluster has said that it may.
func (t *Tab) comes() bool { return t.Model.Wanted() && t.Model.Waits() == "" }

// Settled says whether the tab has what it is there for, or why not.
func (t *Tab) Settled() bool { return t.HasText() || t.refused() != "" }

// FocusID is what has the keyboard then.
func (t *Tab) FocusID() string {
	if on := t.term(); on != nil {
		return on.ID()
	}
	return t.id("begin")
}

func (t *Tab) Focus(w *gui.Window) { w.SetFocus(t.FocusID()) }

// Types reports whether keys without Ctrl go into the terminal or a field of it.
func (t *Tab) Types(w *gui.Window) bool {
	on := t.term()
	return on != nil && (w.IsFocus(on.ID()) || w.IsFocus(on.ID()+":find"))
}

// Escape and Shortcut are for what the terminal did not take.
func (t *Tab) Escape(*gui.Window) bool               { return false }
func (t *Tab) Shortcut(*gui.Event, *gui.Window) bool { return false }

func (t *Tab) refused() string { return t.s.opt.Refused(t.Model.Ref()) }

func (t *Tab) canBegin() bool {
	return t.refused() == "" && t.Model.Container() != "" && !t.Model.Gone()
}

// Open opens a shell without waiting for the user to ask for it.
func (t *Tab) Open(shell, container string) {
	t.Model.Choose(container)
	t.termOf(t.Model.BeginWith(shell))
}

func (t *Tab) begin(w *gui.Window) {
	t.termOf(t.Model.Begin())
	t.Focus(w)
}

// arrive opens the shell that the user asked for, if it can be opened now.
func (t *Tab) arrive(w *gui.Window) {
	switch {
	case !t.Model.Wanted():
	case t.refused() != "" || t.Model.Gone():
		t.Model.Drop()
	case t.Model.Due():
		t.termOf(t.Model.Begin())
		// They may have gone elsewhere meanwhile.
		w.QueueCommand(func(w *gui.Window) {
			if strings.HasPrefix(w.FocusID(), t.id("")) {
				t.Focus(w)
			}
		})
	}
}

// View is the tab, as large as there is room.
func (t *Tab) View(w *gui.Window) gui.View {
	c := look.Current()
	t.arrive(w)
	x := t.Model.Shown()
	what, more := t.choice(w, c)
	sizing, content := gui.FillFill, []gui.View{}
	if x != nil && t.docked && t.Width >= look.Px(oneLine) {
		content = append(content, t.sessions(w, c, append(what, more...)...), look.Rule(c))
	} else {
		content = append(content, look.Strip(t.id("bar"), c, append(append(what, look.Gap()), more...)...), look.Rule(c))
		if x != nil {
			content = append(content, t.sessions(w, c), look.Rule(c))
		}
	}
	if x != nil {
		on := t.termOf(x)
		on.Over = x.Ended()
		on.SetFontSize(float32(t.s.size))
		if x.Ended() {
			content = append(content, t.over(x, c), look.Rule(c))
		}
		content = append(content, gui.Row(gui.ContainerCfg{
			Sizing: gui.FillFill, Color: c.Bg, Padding: gui.NewPadding(look.SpaceXS.Px(), 0, 0, look.SpaceM.Px()), SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Content: []gui.View{on.View(w)},
		}), look.Rule(c), t.foot(w, c, x, on))
	} else {
		if t.Fits {
			sizing = gui.FillFit
		}
		content = append(content, t.none(c, sizing))
	}
	return gui.Column(gui.ContainerCfg{
		ID: t.all(), Sizing: sizing, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing,
		SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true, Content: content,
	})
}

// choice is what is opened, a shell in a container, and the button for another
// one.
func (t *Tab) choice(w *gui.Window, c *look.Colors) (content, more []gui.View) {
	all, label := t.Model.Containers(), "No container"
	items := make([]gui.MenuItemCfg, len(all))
	for i, k := range all {
		if items[i] = gui.MenuItemText(k.Name, k.Label()); k.Name == t.Model.Container() {
			label = k.Label()
		}
	}
	names := model.Names
	if t.Model.Command != "" {
		names, content = nil, append(content, look.Small("Runs "+t.Model.Command, c.Fg))
	}
	for _, name := range names {
		label := name
		if name == exec.Auto {
			label = "Automatic"
		}
		content = append(content, look.Button{ID: t.id("shell-" + name), Label: label, Says: "Shell: " + label, On: name == t.Model.Name, Do: func(*gui.Window) {
			t.Model.Name = name
		}}.View(c))
	}
	// Last, because it gets its width only once the pod is known.
	content = append(content, look.Small("in", c.Muted), t.menu.View(w, c, look.Button{
		ID: t.id("container"), Label: look.Cut(w, label, look.ButtonText.Set(), false, look.Px(160)) + "  ▾", Says: "Container: " + label, Disabled: len(all) < 2,
	}, items, func(w *gui.Window, name string) {
		if t.Model.Want(name); !t.Model.Wanted() { // there is one
			t.Focus(w)
		}
	}))
	if t.Model.Shown() != nil {
		says := "Open another shell in " + t.Model.Container()
		if name := t.Model.Next(); name != exec.Auto {
			says += ": " + name
		}
		if why := t.refused(); why != "" {
			says = "No shell can be opened: " + why
		}
		more = append(more, look.Button{ID: t.id("begin"), Icon: gui.IconPlus, Label: "New shell", Says: says, Disabled: !t.canBegin(), Do: t.begin}.View(c))
	}
	return content, more
}

// sessions are the shells of the pod, after what else is in their line.
func (t *Tab) sessions(w *gui.Window, c *look.Colors, before ...gui.View) gui.View {
	shown := t.Model.Shown()
	var chips []gui.View
	for i, x := range t.Model.Sessions() {
		says := x.Title()
		if x.Ended() {
			says += ", ended"
		}
		chips = append(chips, Chip(w, t.id("session-"+strconv.Itoa(i)), x.Title(), says, dot(c, x), x == shown, func(w *gui.Window) {
			t.Model.Show(x)
			t.Focus(w)
		}, func(w *gui.Window) {
			t.s.close(x)
			if t.HasText() {
				t.Focus(w)
			}
		}))
	}
	tools := []gui.View{
		look.Button{ID: t.id("clear"), Label: "Clear", Says: "Clear the terminal", Bare: true, Do: func(w *gui.Window) {
			shown.Term.Clear()
			t.Focus(w)
		}}.View(c),
		look.Button{ID: t.id("smaller"), Icon: gui.IconMinus, Says: "Smaller text", Bare: true, Disabled: t.s.size <= smallest, Do: func(*gui.Window) { t.s.SetSize(t.s.size - 1) }}.View(c),
		look.Small(strconv.Itoa(t.s.size), c.Muted),
		look.Button{ID: t.id("larger"), Icon: gui.IconPlus, Says: "Larger text", Bare: true, Disabled: t.s.size >= largest, Do: func(*gui.Window) { t.s.SetSize(t.s.size + 1) }}.View(c),
	}
	return gui.Row(gui.ContainerCfg{
		ID: t.id("sessions"), Sizing: gui.FillFit, Color: c.Surface, Padding: look.Pad(look.StripPadY, look.StripPadX), Spacing: look.StripGap.Gap(), SizeBorder: gui.NoBorder,
		Radius: gui.NoRadius, VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleTab, A11YCfg: gui.A11YCfg{A11YLabel: "Shells of the pod"},
		Content: slices.Concat(before, []gui.View{gui.Row(gui.ContainerCfg{
			Sizing: gui.FillFit, Wrap: true, Padding: gui.PaddingNone, Spacing: look.SpaceXS.Gap(), SizeBorder: gui.NoBorder, Content: chips,
		})}, tools),
	})
}

// Chip is a tab with a dot and a cross, as the shells of a pod have.
func Chip(w *gui.Window, id, title, says string, dot gui.Color, on bool, show, end func(*gui.Window)) gui.View {
	c := look.Current()
	state, line, ink := gui.AccessStateNone, c.Border, c.Muted
	if on {
		state, line, ink = gui.AccessStateSelected, c.Accent, c.Fg
	}
	clear := c.Surface.WithOpacity(0)
	button := func(id, says string, pad gui.Padding, role gui.AccessRole, state gui.AccessState, content gui.View, do func(*gui.Window)) gui.View {
		return gui.Button(gui.ButtonCfg{
			ID: id, Padding: pad, SizeBorder: gui.BorderPx(1), Radius: look.ChipRadius.Radius(), A11YRole: role, A11YState: state,
			Colors:  gui.ColorSet{Base: clear, Hover: c.Hover, Click: c.Hover, Focus: clear, Border: clear, BorderFocus: c.Accent},
			A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{content},
			OnClick: func(ctx gui.EventCtx) {
				do(ctx.Window)
				ctx.Consume()
			},
		})
	}
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, ColorBorder: line, SizeBorder: look.ChipBorder.Border(), Radius: look.ChipRadius.Radius(), VAlign: gui.VAlignMiddle,
		Content: []gui.View{
			button(id, says, gui.NewPadding(look.ChipPadY.Px()-1, look.SpaceXXS.Px(), look.ChipPadY.Px()-1, look.ChipPadX.Px()), gui.AccessRoleTabItem, state, gui.Row(gui.ContainerCfg{
				Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: look.DotGap.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle,
				Content: []gui.View{look.Dot(dot, look.DotSmall.Set()), look.Text(look.Cut(w, title, look.ChipText.Set(), false, look.Px(180)), ink, look.ChipText.Set())},
			}), show),
			button(id+"-close", "Close "+title, gui.PadVH(look.ChipPadY.Px()-1, look.SpaceS.Px()), gui.AccessRoleNone, gui.AccessStateNone, look.Icon(gui.IconClose, c.Muted, look.ChipText.Set()-1), end),
		},
	})
}

func dot(c *look.Colors, x *model.Session) gui.Color {
	if x.Ended() {
		return c.Thumb
	}
	if _, tone := x.Says(); tone == list.Warn {
		return c.Creating
	}
	return c.Healthy
}

func inkOf(c *look.Colors, tone list.Tone) gui.Color {
	switch tone {
	case list.Bad:
		return c.Bad
	case list.Warn:
		return c.Warn
	}
	return c.Muted
}

// over is why a shell has ended, with another one to open in its place.
func (t *Tab) over(x *model.Session, c *look.Colors) gui.View {
	says, tone := x.Says()
	again, name := "Open it again", x.Asked
	if x.Missing() && t.Model.Command == "" && name != exec.Auto {
		again, name = "Open another one instead", exec.Auto
	}
	return gui.Row(gui.ContainerCfg{
		ID: t.id("over"), Sizing: gui.FillFit, Color: c.Surface, Padding: look.Pad(look.StripPadY, look.StripPadX), Spacing: look.StripGap.Gap(), VAlign: gui.VAlignMiddle,
		SizeBorder: gui.NoBorder, Radius: gui.NoRadius, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: says},
		Content: []gui.View{
			look.Wrapped(says, inkOf(c, tone), look.TextSmall.Set(), 0, gui.TextAlignLeft),
			look.Button{ID: t.id("again"), Label: again, Disabled: !t.canBegin(), Do: func(w *gui.Window) {
				if t.Model.Command == "" {
					t.Model.Name = name
				}
				t.Model.Choose(x.In.Name)
				t.begin(w)
			}}.View(c),
		},
	})
}

// foot says what there is to know about a shell that runs, and how the keyboard
// gets out of it.
func (t *Tab) foot(w *gui.Window, c *look.Colors, x *model.Session, on *term.Terminal) gui.View {
	says, tone := x.Says()
	ink := inkOf(c, tone)
	switch {
	case x.Missing():
		says, ink = "Nothing was started in the container", c.Muted
	case x.Ended():
		says, ink = "What it wrote stays until you close it", c.Muted
	case says != "":
	case !w.IsFocus(on.ID()):
		says = "Click the terminal to type in it"
	case on.Leaves():
		says, ink = "Tab leaves the terminal now, and Klados has its keys. Ctrl+Shift+M: back to the shell", c.Fg
	default:
		says = "The shell gets all keys. Ctrl+Shift+M, then Tab: leave it"
	}
	return gui.Row(gui.ContainerCfg{
		ID: t.id("foot"), Sizing: gui.FillFit, Color: c.Surface, Padding: look.Pad(look.SpaceXS, look.StripPadX), SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true,
		A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{look.Small(look.Cut(w, says, look.TextSmall.Set(), false, t.Width-2*look.StripPadX.Px()), ink)},
	})
}

// none is the tab of a pod without a shell.
func (t *Tab) none(c *look.Colors, sizing gui.Sizing) gui.View {
	says, note, tone := "Nothing runs in the pod until you open a shell. What you do there changes the container.", "", list.Info
	if why := t.refused(); why != "" {
		says = "No shell can be opened: " + why
	} else {
		if note = t.Model.Waits(); note != "" {
			tone = list.Warn
		}
		switch {
		case t.comes():
			says = "Opening a shell in " + t.Model.Container() + "…"
		case t.Model.Wanted():
			says = "A shell opens as soon as the container runs."
		}
	}
	content := []gui.View{look.Wrapped(says, c.Muted, look.TextBody.Set(), 460, gui.TextAlignCenter)}
	if note != "" {
		content = append(content, look.Wrapped(note, inkOf(c, tone), look.TextSmall.Set(), 460, gui.TextAlignCenter))
	}
	if t.refused() == "" && !t.comes() {
		what := t.Model.Next()
		if what == exec.Auto {
			what = "a shell"
		}
		content = append(content, look.Button{ID: t.id("begin"), Label: "Open " + what + " in " + t.Model.Container(), On: true, Disabled: !t.canBegin(), Do: t.begin}.View(c))
	}
	if there := t.Model.Elsewhere(); len(there) > 0 {
		label := "Go to the shell in the bottom panel"
		if t.docked {
			label = "Go to the shell on the page of the pod"
		}
		content = append(content, look.Button{ID: t.id("elsewhere"), Label: label, Do: func(w *gui.Window) { t.s.opt.OnGo(w, there[len(there)-1]) }}.View(c))
	}
	return gui.Column(gui.ContainerCfg{
		ID: t.id("none"), Sizing: sizing, Color: c.Bg, Padding: look.PadAll(look.SpaceXXL), Spacing: look.SpaceL.Gap(), SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: says, A11YDescription: note}, Content: content,
	})
}
