package tmpl

import (
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// Toasts are the news of a window, in its corner over everything else.
type Toasts struct {
	// ID is the start of the IDs in it, "toasts" if not set.
	ID string
	// Now is the clock, time.Now if nil.
	Now   func() time.Time
	list  panelview.Toasts
	timer *time.Timer
}

// Tell shows one.
func (t *Toasts) Tell(w *gui.Window, toast panelview.Toast) {
	t.list.Tell(t.now(), toast)
	w.InvalidateLayout()
}

// None says whether there is none to show.
func (t *Toasts) None() bool {
	shown, _ := t.list.At(t.now())
	return len(shown) == 0
}

// Close ends what they do by themselves.
func (t *Toasts) Close() {
	if t.timer != nil {
		t.timer.Stop()
	}
}

func (t *Toasts) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

// Views are the toasts, for the end of the content of a window.
func (t *Toasts) Views(w *gui.Window) []gui.View {
	now := t.now()
	shown, _ := t.list.At(now)
	for _, s := range shown {
		if id := t.id(s); w.IsHovered(id) || strings.HasPrefix(w.FocusID(), id) {
			t.list.Hold(s, now)
		}
	}
	shown, until := t.list.At(now)
	if t.timer != nil {
		t.timer.Stop()
	}
	if len(shown) == 0 {
		return nil
	}
	t.timer = time.AfterFunc(until.Sub(now), func() { w.QueueCommand(func(w *gui.Window) { w.InvalidateLayout() }) })
	c := look.Current()
	window, _ := w.WindowSize()
	at := Place{Window: w, Colors: c, Width: min(look.ToastWidth.Px(), float32(window)-2*look.SpaceL.Px()), Panel: &Panel{now: now}}
	views := make([]gui.View, len(shown))
	for i, s := range shown {
		views[i] = t.view(at, s)
	}
	return []gui.View{gui.Column(bare(gui.ContainerCfg{
		ID: or(t.ID, "toasts") + ":all", Float: true, FloatZIndex: 200, FloatAnchor: gui.FloatBottomRight, FloatTieOff: gui.FloatBottomRight, FloatOffsetX: -look.SpaceL.Px(), FloatOffsetY: -look.SpaceL.Px(),
		Sizing: gui.FixedFit, Width: at.Width, Spacing: look.ToastGap.Gap(), Content: views,
	}))}
}

func (t *Toasts) id(s *panelview.Shown) string { return or(t.ID, "toasts") + ":" + strconv.Itoa(s.N) }

// brief is what of a text a toast has room for.
func brief(s string) string {
	const lines = 8
	if all := strings.SplitN(s, "\n", lines+1); len(all) > lines {
		s = strings.Join(all[:lines], "\n") + "…"
	}
	return panelview.Head(s, 500)
}

func (t *Toasts) view(at Place, s *panelview.Shown) gui.View {
	c, id := at.Colors, t.id(s)
	tone := toneOf(s.Tone)
	sign := signs[tone]
	in := at.In(at.Width - inset(look.ToastPadX, look.ToastBorder) - 2*(look.Px(20)+look.SpaceM.Px()))
	says, details := brief(s.Text), brief(s.Details)
	texts := []gui.View{in.Silent(says, Ink{Size: medium()}, true)}
	if details != "" {
		texts = append(texts, in.Silent(details, Ink{Color: c.Muted}, true))
		says += ". " + details
	}
	if s.Button != "" {
		texts = append(texts, gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.NewPadding(look.SpaceS.Px(), 0, 0, 0), Content: []gui.View{Press{
			ID: id + ":do", Role: gui.AccessRoleButton, Says: s.Button, Border: c.Border, Hot: c.Hover, Radius: look.ButtonRadius.Px(), Edge: look.ButtonBorder, Padding: look.Pad(look.ButtonPadY, look.ButtonPadX), Do: func(w *gui.Window) {
				t.list.Close(s)
				s.Do()
				w.InvalidateLayout()
			},
		}.View(in, in.Silent(s.Button, Ink{}, false))}})))
	}
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFit, Color: look.Over(at.Colors.Tones[tone].Fill, c.Surface), ColorBorder: c.Tones[tone].Line, SizeBorder: look.ToastBorder.Border(), Radius: look.ToastRadius.Radius(), Padding: look.Pad(look.ToastPadY, look.ToastPadX), Spacing: look.SpaceM.Gap(),
		Shadow:   &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 90), OffsetY: 8, BlurRadius: 24},
		A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: says},
		Content: []gui.View{
			at.Icon(sign[0], sign[1], look.IconLarge, at.tint(s.Tone, c.Fg)),
			in.sized(in.Width, texts...),
			Press{ID: id + ":close", Role: gui.AccessRoleButton, Says: "Dismiss", Sizing: gui.FixedFixed, Width: look.Px(20), Height: look.Px(20), Hot: c.Hover, Do: func(w *gui.Window) {
				t.list.Close(s)
				w.InvalidateLayout()
			}}.View(at, at.Icon("x", "", look.IconSmall, c.Muted)),
		},
	})
}
