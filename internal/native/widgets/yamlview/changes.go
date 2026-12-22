package yamlview

import (
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/editor"
	coreeditor "github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/yamledit"
	core "github.com/Vilsol/klados/internal/ui/yamlview"
)

// side is whose changes are shown in place of the text.
type side int

const (
	noChanges side = iota
	mine
	theirs
)

type changes struct {
	of    side
	lines []yamledit.Line
	text  *editor.Editor
}

// banner says what there is to know about the edit, and what can be done.
func (v *View) banner(c *look.Colors, n core.Notice) gui.View {
	var do []gui.View
	button := func(id, label, says string, on bool, fn func(*gui.Window)) {
		do = append(do, look.Button{ID: v.id(id), Label: label, Says: says, On: on, Do: fn}.View(c))
	}
	switch {
	case v.Model.Saving():
	case v.Model.Has():
		button("done", "Done", "Stop editing: the cluster has all of it", true, func(*gui.Window) { v.Model.Cancel() })
	case v.Model.Newer():
		button("theirs", "What changed", "What changed in the cluster", false, v.toggle(theirs))
		button("rebase", "Put mine on top", "Put your changes on top of the version in the cluster", true, func(w *gui.Window) {
			v.Model.Rebase()
			v.compare(w, mine)
			v.Focus(w)
		})
		button("take", "Take the new one", "Take the version in the cluster in place of your changes; undo brings them back", false, func(w *gui.Window) {
			v.Model.Take()
			v.compare(w, noChanges)
			v.Focus(w)
		})
	}
	style := gui.CurrentTheme().TextStyleBody
	style.Color, style.Size = toneColor(c, n.Tone), 12
	text := gui.Row(gui.ContainerCfg{
		ID: v.id("banner"), Sizing: gui.FillFit, Padding: gui.NewPadding(3, 0, 3, 0), SizeBorder: gui.NoBorder,
		A11YRole: gui.AccessRoleStaticText, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: n.Text},
		Content: []gui.View{gui.Text(gui.TextCfg{Text: cut(n.Text), TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})},
	})
	if v.narrow() && len(do) > 0 {
		return gui.Column(gui.ContainerCfg{
			Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder,
			Content: []gui.View{look.Strip(v.id("banner-bar"), c, text), look.Strip(v.id("banner-do"), c, do...)},
		})
	}
	return look.Strip(v.id("banner-bar"), c, append([]gui.View{text}, do...)...)
}

// cut shortens the answer of an admission webhook, which may be of any length.
func cut(s string) string {
	const most = 600
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "…"
	}
	return s
}

func (v *View) toggle(of side) func(*gui.Window) {
	return func(w *gui.Window) {
		if v.changes.of == of {
			of = noChanges
		}
		v.compare(w, of)
		v.Focus(w)
	}
}

// compare shows the changes of one side as they are now, or the text.
func (v *View) compare(w *gui.Window, of side) {
	if of != noChanges && (!v.Model.Editing() || of == theirs && !v.Model.Newer()) {
		of = noChanges
	}
	was := v.changes.of
	switch {
	case of == noChanges:
		v.changes = changes{}
	default:
		lines := v.Model.Mine()
		if of == theirs {
			lines = v.Model.Theirs()
		}
		v.show(of, lines)
	}
	if of != was {
		if w.IsFocus(v.id("text")) || w.IsFocus(v.id("changes")) {
			w.QueueCommand(v.Focus)
		}
		w.InvalidateLayout()
	}
}

func (v *View) show(of side, lines []yamledit.Line) {
	var text strings.Builder
	marks := make([]editor.Mark, len(lines))
	for i, l := range lines {
		switch {
		case l.Old == 0 && l.New == 0:
			l.Text = "⋯"
		case l.New == 0:
			marks[i] = editor.Mark{Number: l.Old, Sign: '-'}
		case l.Old == 0:
			marks[i] = editor.Mark{Number: l.New, Sign: '+'}
		default:
			marks[i] = editor.Mark{Number: l.New, Sign: ' '}
		}
		text.WriteString(l.Text)
		if i < len(lines)-1 {
			text.WriteByte('\n')
		}
	}
	if v.changes.of == of && v.changes.text.S.Doc.Text().String() == text.String() {
		return
	}
	v.changes = changes{of: of, lines: lines, text: editor.New(coreeditor.NewSession(text.String()), editor.Options{ID: v.id("changes"), Label: "Changes of " + v.name()})}
	v.changes.text.Marks = marks
}

// changesBar says whose changes these are.
func (v *View) changesBar(c *look.Colors) gui.View {
	says := "What you changed. Saving sends all of the object with this in it."
	if v.changes.of == theirs {
		says = "What changed in the cluster since the version that you edit."
	}
	added, removed := 0, 0
	for _, l := range v.changes.lines {
		switch {
		case l.Old == 0 && l.New != 0:
			added++
		case l.New == 0 && l.Old != 0:
			removed++
		}
	}
	if added+removed == 0 {
		says = "Nothing is changed."
	}
	return look.Strip(v.id("changes-bar"), c,
		look.Small(says, c.Fg), look.Gap(),
		look.Button{ID: v.id("back"), Label: "Back to the text", Says: "Back to the text", Do: v.toggle(v.changes.of)}.View(c),
	)
}
