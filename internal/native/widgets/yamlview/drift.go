package yamlview

import (
	"context"
	"fmt"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/editor"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/yamledit"
	core "github.com/Vilsol/klados/internal/ui/yamlview"
)

// Drift is the tab with what changed since the object was last applied.
type Drift struct {
	Model *core.Drift
	Width float32 // as View.Width
	id    string
	name  string
	text  *editor.Editor // nil without a difference
	copy  copied
}

// OpenDrift shows it in w, until ctx ends. The kind of the object is for
// messages and screen readers.
func OpenDrift(ctx context.Context, w *gui.Window, b backend.Backend, ref realtime.ObjectRef, id, kind string) *Drift {
	d := &Drift{id: id, name: kind + " " + ref.Name, copy: copied{ctx: ctx}}
	d.Model = core.OpenDrift(ctx, b, ref, func() { d.changed(w) })
	return d
}

func (d *Drift) changed(w *gui.Window) {
	switch lines := d.Model.Lines; {
	case lines == nil:
		d.text = nil
	case d.text == nil:
		d.text = editor.NewDiff(lines, editor.Options{ID: d.id + ":text", Label: "Drift of " + d.name})
	default:
		d.text.SetLines(w, lines)
	}
	w.InvalidateLayout()
}

// HasText says whether it was found out what to show.
func (d *Drift) HasText() bool { return d.Model.Body() != core.Loading }

// FocusID is what has the keyboard: the comparison, or what stands in for it.
func (d *Drift) FocusID() string {
	if d.text != nil {
		return d.id + ":text"
	}
	return d.id + ":message"
}

// Focus, Types, Escape and Shortcut are those of a tab; F5 and Ctrl+R read the
// object again.
func (d *Drift) Focus(w *gui.Window)          { w.SetFocus(d.FocusID()) }
func (d *Drift) Types(*gui.Window) bool       { return false }
func (d *Drift) Escape(*gui.Window) bool      { return false }
func (d *Drift) refresh(w *gui.Window)        { d.Model.Refresh(); w.InvalidateLayout() }
func (d *Drift) copyAll(w *gui.Window)        { d.copy.take(w, yamledit.Unified(d.Model.Lines)) }
func (d *Drift) all(_ *gui.Window, on bool)   { d.Model.SetAll(on) }
func (d *Drift) whole(_ *gui.Window, on bool) { d.Model.SetWhole(on) }

func (d *Drift) Shortcut(ev *gui.Event, w *gui.Window) bool {
	if ev.Type == gui.EventKeyDown && (ev.KeyCode == gui.KeyF5 || ev.KeyCode == gui.KeyR && ev.Modifiers == gui.ModCtrl) {
		d.refresh(w)
		return true
	}
	return d.text != nil && d.text.Shortcut(ev, w)
}

// View is the widget, as large as there is room.
func (d *Drift) View(w *gui.Window) gui.View {
	c := look.Current()
	refresh := look.Button{ID: d.id + ":refresh", Label: "Try again", Do: d.refresh}.View(c)
	switch m := d.Model; {
	case m.Body() == core.Loading:
		return page(d.id, message(d.id, c, "", "Reading "+m.Ref().Name+" from the cluster…"))
	case m.Body() == core.Failed:
		p := m.Problem()
		return page(d.id, message(d.id, c, p.Title, p.Text, refresh))
	case !m.Applied():
		return page(d.id, message(d.id, c, "No last applied configuration",
			"kubectl apply keeps what it was given in an annotation of the object, and drift is what differs from that. This object has none: it was made in another way, or with kubectl apply --server-side."))
	case d.text == nil:
		return page(d.id, d.toolbar(c), look.Rule(c), message(d.id, c, "No drift", "All that the last applied configuration sets is there as it says."))
	}
	return page(d.id, d.toolbar(c), look.Rule(c), d.text.View(w))
}

func (d *Drift) toolbar(c *look.Colors) gui.View {
	m := d.Model
	says := "Nothing differs from what was last applied"
	if m.Lines != nil {
		says = "Lines since it was last applied: " + editor.Counted(m.Lines)
	}
	toggles := []gui.View{toggle(c, d.id+":whole", "Unchanged lines", m.Whole(), d.whole)}
	if n := m.Unset(); n > 0 {
		toggles = append(toggles, toggle(c, d.id+":all", fmt.Sprintf("What was not applied (%d)", n), m.All(), d.all))
	}
	if m.Hides() {
		toggles = append(toggles, look.Reveal(d.id+":values", d.name, m.Reveals(), func(*gui.Window) { m.Reveal(!m.Reveals()) }).View(c))
	}
	first := []gui.View{line(d.id+":notice", says, c.Muted)}
	last := d.copy.button(c, d.id+":copy", d.copyAll)
	if d.Width == 0 || d.Width >= look.Px(twoLines) {
		return look.Strip(d.id+":bar", c, append(append(first, toggles...), last)...)
	}
	return twoStrips(d.id, c, append(first, last), toggles)
}
