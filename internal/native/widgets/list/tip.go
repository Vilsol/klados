package list

import (
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/list"
)

const (
	// tipAfter is how long the pointer has to stay on a cell.
	tipAfter = 500 * time.Millisecond
	tipLines = 12
)

// tip is what the cell under the pointer says (core.Table.Tip).
type tip struct {
	uid   string
	col   int
	x, y  float32 // of the pointer over the rows
	timer *time.Timer
	shown bool
}

// pointAt has the tip follow the pointer, which is over a canvas of the rows.
func (l *List) pointAt(ctx gui.EventCtx) {
	x, y := ctx.Event.MouseX, ctx.Event.MouseY
	if ctx.Layout.Shape.ID == l.id("body-main") {
		x += l.T.PinnedWidth()
	}
	col, _ := l.columnUnder(x)
	uid := l.rowUID(y)
	if uid == l.tip.uid && col == l.tip.col {
		if !l.tip.shown {
			l.tip.x, l.tip.y = x, y
		}
		return
	}
	l.noTip(ctx.Window)
	if uid == "" || col < 0 || l.T.Tip(l.T.RowAt(y), col) == "" {
		return
	}
	l.tip = tip{uid: uid, col: col, x: x, y: y}
	l.tip.timer = time.AfterFunc(tipAfter, func() {
		ctx.Window.QueueCommand(func(w *gui.Window) {
			if l.tip.uid == uid && l.tip.col == col {
				l.tip.shown = true
				w.InvalidateLayout()
			}
		})
	})
}

func (l *List) rowUID(y float32) string {
	uid, at := "", l.T.RowAt(y)
	l.T.Rows(func(i int, _ float32, r *core.Row) {
		if i == at && r != nil {
			uid = r.Key.UID
		}
	})
	return uid
}

func (l *List) noTip(w *gui.Window) {
	if l.tip.timer != nil {
		l.tip.timer.Stop()
	}
	if l.tip.shown {
		w.InvalidateLayout()
	}
	l.tip = tip{}
}

// tipView is the tip, as long as the row is where the pointer is.
func (l *List) tipView() []gui.View {
	if !l.tip.shown || l.rowUID(l.tip.y) != l.tip.uid {
		return nil
	}
	text := l.T.Tip(l.T.RowAt(l.tip.y), l.tip.col)
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	if len(lines) > tipLines {
		lines = append(lines[:tipLines], "…")
	}
	var views []gui.View
	width := float32(0)
	for _, s := range lines {
		s = core.Cut(s, look.Px(520), l.measureSmall)
		width = max(width, l.measureSmall(s))
		views = append(views, l.text(s, l.small, l.c.Fg))
	}
	return []gui.View{gui.Column(gui.ContainerCfg{
		ID: l.id("tip"), Float: true, FloatOffsetX: min(l.tip.x, max(l.width-width-2*look.TipPadX.Px(), 0)), FloatOffsetY: l.tip.y + look.Px(18), FloatAutoFlip: true, FloatZIndex: 40,
		Sizing: gui.FitFit, Color: l.c.Surface, ColorBorder: l.c.Border, SizeBorder: look.TipBorder.Border(), Radius: look.TipRadius.Radius(), Padding: look.Pad(look.TipPadY, look.TipPadX), Spacing: look.SpaceXXS.Gap(),
		Shadow:   &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 80), OffsetY: 3, BlurRadius: 10},
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: text}, Content: views,
	})}
}
