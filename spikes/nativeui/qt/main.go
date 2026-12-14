// Command qt is the Qt spike: klados' pod list from the in-process realtime
// engine over the fake cluster, in Qt 6 Widgets through the miqt bindings
// (cgo, C++). A QTableView over a QAbstractTableModel whose rows come from
// the View on demand, a read-only QPlainTextEdit with a small YAML
// QSyntaxHighlighter for the object pane. (miqt's QScintilla binding does
// not compile against the QScintilla 2.14 in nixpkgs; see the README.)
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"

	"github.com/Vilsol/klados/internal/logging"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/spikes/nativeui/core"
)

const (
	gvr  = "core.v1.pods"
	rowH = 26
)

// The app's dark tokens (packages/ui/src/lib/theme.css).
const (
	colBg      = 0x0f172a
	colFg      = 0xf8fafc
	colMuted   = 0x94a3b8
	colSurface = 0x1e293b
	colHover   = 0x334155
	colSel     = 0x1d4ed8
)

func rgb(c uint) *qt6.QColor { return qt6.NewQColor3(int(c>>16&0xff), int(c>>8&0xff), int(c&0xff)) }

type ui struct {
	eng  *core.Engine
	tbl  *core.Table
	obj  *core.ObjectPane
	rows core.Rows

	root    *qt6.QWidget
	filter  *qt6.QLineEdit
	readout [3]*qt6.QLabel
	table   *qt6.QTableView
	model   *qt6.QAbstractTableModel
	status  *qt6.QLabel
	pane    *qt6.QWidget
	title   *qt6.QLabel
	yaml    *qt6.QPlainTextEdit
	yamlSrc string

	count   int // rows Qt has been told about
	sel     core.Selection
	meter   *core.FrameMeter
	mode    core.Mode
	scroll  core.ScrollTest
	now     time.Time
	selBg   *qt6.QVariant
	pending atomic.Bool

	inUpdate   bool
	painted    bool
	paintBuild time.Duration
}

func main() {
	spec := flag.String("fake-cluster", "pods=100000,churn=1000", "synthetic cluster spec, as klados --fake-cluster")
	shot := flag.String("screenshot", "", "once the list is live, scroll to the middle, select a row, grab the window into this PNG and exit")
	flag.Parse()

	ctx := logging.Setup()
	core.Profile()
	eng, err := core.Start(ctx, *spec)
	if err != nil {
		log.Fatal(err)
	}

	app := qt6.NewQApplication(os.Args)
	qt6.QApplication_SetStyleWithStyle("Fusion")
	qt6.QApplication_SetPalette(palette())

	u := &ui{eng: eng, meter: core.NewFrameMeter(), mode: core.ModeFromEnv(), selBg: rgb(colSel).ToQVariant()}
	u.scroll.Step = u.mode.ScrollStep
	u.tbl = eng.OpenTable(gvr, u.changed, "Node")
	u.rows.T = u.tbl
	u.build()
	u.measure(app)

	if *shot != "" {
		u.screenshot(*shot)
	}
	u.root.Show()
	code := qt6.QApplication_Exec()
	if u.obj != nil {
		u.obj.Close()
	}
	u.tbl.Close()
	eng.Close()
	os.Exit(code)
}

func palette() *qt6.QPalette {
	p := qt6.NewQPalette()
	for role, c := range map[qt6.QPalette__ColorRole]uint{
		qt6.QPalette__Window: colBg, qt6.QPalette__WindowText: colFg, qt6.QPalette__Base: colBg,
		qt6.QPalette__AlternateBase: colSurface, qt6.QPalette__Text: colFg, qt6.QPalette__Button: colSurface,
		qt6.QPalette__ButtonText: colMuted, qt6.QPalette__Highlight: colSel, qt6.QPalette__HighlightedText: colFg,
		qt6.QPalette__PlaceholderText: colMuted,
	} {
		p.SetColor2(role, rgb(c))
	}
	return p
}

// changed runs on engine goroutines: one queued refresh at a time.
func (u *ui) changed() {
	if u.pending.CompareAndSwap(false, true) {
		mainthread.Start(func() {
			u.pending.Store(false)
			u.refresh()
		})
	}
}

// refresh tells Qt the row count and repaints; the table asks the model
// for the visible cells while it paints, so nothing else is pushed.
func (u *ui) refresh() {
	total := u.tbl.Window(0, 0).Total
	root := qt6.NewQModelIndex()
	switch {
	case total > u.count:
		u.model.BeginInsertRows(root, u.count, total-1)
		u.count = total
		u.model.EndInsertRows()
	case total < u.count:
		u.model.BeginRemoveRows(root, total, u.count-1)
		u.count = total
		u.model.EndRemoveRows()
	}
	u.table.Viewport().Update()
	u.updateStatus()
	if u.obj != nil {
		if y := u.obj.YAML(); y != u.yamlSrc {
			u.yamlSrc = y
			u.yaml.SetPlainText(y)
		}
	}
}

func (u *ui) build() {
	u.root = qt6.NewQWidget2()
	u.root.SetWindowTitle("klados native spike: Qt")
	u.root.Resize(1600, 1000)
	outer := qt6.NewQVBoxLayout2()
	outer.SetContentsMargins(0, 0, 0, 0)
	outer.SetSpacing(0)

	// Toolbar: title, filter, readout.
	bar := qt6.NewQHBoxLayout2()
	bar.SetContentsMargins(8, 8, 8, 8)
	bar.SetSpacing(16)
	title := qt6.NewQLabel3("Pods")
	f := title.Font()
	f.SetBold(true)
	title.SetFont(f)
	bar.AddWidget(title.QWidget)
	u.filter = qt6.NewQLineEdit2()
	u.filter.SetPlaceholderText("Filter by name (Ctrl+F)")
	u.filter.SetFixedWidth(360)
	u.filter.OnTextChanged(func(s string) {
		u.tbl.SetSearch(s)
		u.table.VerticalScrollBar().SetValue(0)
	})
	u.filter.OnReturnPressed(func() { u.table.SetFocus() })
	bar.AddWidget(u.filter.QWidget)
	bar.AddStretch()
	ro := qt6.NewQVBoxLayout2()
	ro.SetSpacing(0)
	mono := qt6.QFontDatabase_SystemFont(qt6.QFontDatabase__FixedFont)
	mono.SetPointSize(8)
	for i := range u.readout {
		l := qt6.NewQLabel2()
		l.SetFont(mono)
		l.SetAlignment(qt6.AlignRight)
		l.SetPalette(mutedPalette())
		ro.AddWidget(l.QWidget)
		u.readout[i] = l
	}
	bar.AddLayout(ro.QLayout)
	outer.AddLayout(bar.QLayout)

	// Table and object pane side by side.
	split := qt6.NewQSplitter3(qt6.Horizontal)
	u.table = qt6.NewQTableView2()
	u.model = qt6.NewQAbstractTableModel()
	u.model.OnRowCount(func(*qt6.QModelIndex) int { return u.count })
	u.model.OnColumnCount(func(*qt6.QModelIndex) int { return len(u.tbl.Columns) })
	u.model.OnData(u.data)
	u.model.OnHeaderData(func(super func(int, qt6.Orientation, int) *qt6.QVariant, section int, o qt6.Orientation, role int) *qt6.QVariant {
		if o == qt6.Horizontal && role == int(qt6.DisplayRole) && section < len(u.tbl.Columns) {
			return qt6.NewQVariant14(u.tbl.Columns[section].Title)
		}
		return super(section, o, role)
	})
	u.table.SetModel(u.model.QAbstractItemModel)
	u.table.SetShowGrid(false)
	u.table.SetWordWrap(false)
	u.table.SetSelectionMode(qt6.QAbstractItemView__NoSelection)
	u.table.SetEditTriggers(qt6.QAbstractItemView__NoEditTriggers)
	u.table.SetFocusPolicy(qt6.StrongFocus)
	vh := u.table.VerticalHeader()
	vh.Hide()
	vh.SetSectionResizeMode(qt6.QHeaderView__Fixed)
	vh.SetDefaultSectionSize(rowH)
	hh := u.table.HorizontalHeader()
	hh.SetSectionsClickable(true)
	hh.SetSortIndicatorShown(false)
	hh.SetHighlightSections(false)
	for i, c := range u.tbl.Columns {
		if c.Width == 0 {
			hh.SetSectionResizeMode2(i, qt6.QHeaderView__Stretch)
		} else {
			hh.ResizeSection(i, c.Width)
		}
	}
	hh.OnSectionClicked(func(i int) {
		u.tbl.ToggleSort(u.tbl.Columns[i].ID)
		id, desc := u.tbl.Sort()
		hh.SetSortIndicatorShown(id != "")
		order := qt6.AscendingOrder
		if desc {
			order = qt6.DescendingOrder
		}
		hh.SetSortIndicator(i, order)
		u.table.VerticalScrollBar().SetValue(0)
	})
	u.table.OnClicked(func(idx *qt6.QModelIndex) {
		if k, ok := u.tbl.KeyAt(idx.Row()); ok {
			u.selectRow(k, idx.Row())
		}
	})
	u.table.OnKeyPressEvent(func(super func(*qt6.QKeyEvent), ev *qt6.QKeyEvent) {
		if nav := navOf(qt6.Key(ev.Key())); nav != core.NavNone {
			u.navigate(nav)
			return
		}
		super(ev)
	})
	u.table.OnPaintEvent(u.paint)
	split.AddWidget(u.table.QWidget)

	u.pane = qt6.NewQWidget2()
	pl := qt6.NewQVBoxLayout2()
	pl.SetContentsMargins(10, 10, 10, 10)
	u.title = qt6.NewQLabel2()
	u.title.SetPalette(mutedPalette())
	pl.AddWidget(u.title.QWidget)
	u.yaml = qt6.NewQPlainTextEdit2()
	u.yaml.SetReadOnly(true)
	u.yaml.SetLineWrapMode(qt6.QPlainTextEdit__NoWrap)
	code := qt6.NewQFont5(mono)
	code.SetPointSize(10)
	u.yaml.SetFont(code)
	u.yaml.SetPalette(surfacePalette())
	yamlHighlighter(u.yaml.Document())
	pl.AddWidget(u.yaml.QWidget)
	u.pane.SetLayout(pl.QLayout)
	u.pane.Hide()
	split.AddWidget(u.pane)
	split.SetSizes([]int{960, 640})
	outer.AddWidget2(split.QWidget, 1)

	u.status = qt6.NewQLabel2()
	u.status.SetContentsMargins(8, 4, 8, 4)
	u.status.SetPalette(mutedPalette())
	outer.AddWidget(u.status.QWidget)
	u.root.SetLayout(outer.QLayout)

	// Ctrl+F and Escape work wherever the focus is.
	ctrlF := qt6.NewQShortcut2(qt6.NewQKeySequence2("Ctrl+F"), u.root.QObject)
	ctrlF.OnActivated(func() {
		u.filter.SetFocus()
		u.filter.SelectAll()
	})
	esc := qt6.NewQShortcut2(qt6.NewQKeySequence2("Escape"), u.root.QObject)
	esc.OnActivated(func() {
		if u.obj != nil {
			u.obj.Close()
			u.obj = nil
		}
		u.pane.Hide()
		u.table.SetFocus()
	})

	// The readout changes text twice a second, not every frame: a label
	// set per frame would itself ask for the next frame.
	t := qt6.NewQTimer()
	t.OnTimeout(u.updateReadout)
	t.Start(500)
	u.table.SetFocus()
}

func mutedPalette() *qt6.QPalette {
	p := palette()
	p.SetColor2(qt6.QPalette__WindowText, rgb(colMuted))
	return p
}

func surfacePalette() *qt6.QPalette {
	p := palette()
	p.SetColor2(qt6.QPalette__Base, rgb(colSurface))
	return p
}

// yamlHighlighter colours keys, comments, numbers and document markers:
// the part of a YAML lexer a read-only pane needs.
func yamlHighlighter(doc *qt6.QTextDocument) *qt6.QSyntaxHighlighter {
	h := qt6.NewQSyntaxHighlighter2(doc)
	key, comment, number, marker := rgb(0x7dd3fc), rgb(colMuted), rgb(0xfb923c), rgb(0xc084fc)
	h.OnHighlightBlock(func(line string) {
		trimmed := strings.TrimLeft(line, " ")
		indent := len(line) - len(trimmed)
		switch {
		case strings.HasPrefix(trimmed, "#"):
			h.SetFormat2(0, len(line), comment)
			return
		case trimmed == "---" || trimmed == "...":
			h.SetFormat2(0, len(line), marker)
			return
		}
		body := strings.TrimPrefix(trimmed, "- ")
		start := indent + len(trimmed) - len(body)
		if k := strings.Index(body, ": "); k > 0 || strings.HasSuffix(body, ":") {
			if k < 0 {
				k = len(body) - 1
			}
			h.SetFormat2(start, k, key)
			value := strings.TrimSpace(body[k+1:])
			if _, err := strconv.ParseFloat(value, 64); err == nil {
				h.SetFormat2(len(line)-len(value), len(value), number)
			}
		}
	})
	return h
}

func (u *ui) data(idx *qt6.QModelIndex, role int) *qt6.QVariant {
	switch role {
	case int(qt6.DisplayRole):
		if rec := u.rows.At(idx.Row()); rec != nil && idx.Column() < len(u.tbl.Columns) {
			return qt6.NewQVariant14(core.CellText(rec, u.tbl.Columns[idx.Column()], u.now))
		}
	case int(qt6.BackgroundRole):
		if rec := u.rows.At(idx.Row()); rec != nil && u.sel.Valid && rec.UID == u.sel.Key.UID {
			return u.selBg
		}
	}
	return qt6.NewQVariant()
}

// paint wraps QTableView's paint: the rows on screen are fetched once
// (core.Rows), the paint is the frame's build time, and in stress or
// scroll-test mode the next frame is asked for.
func (u *ui) paint(super func(*qt6.QPaintEvent), ev *qt6.QPaintEvent) {
	start := time.Now()
	u.now = start
	visible := max(u.table.Viewport().Height()/rowH, 1)
	first := max(u.table.RowAt(0), 0)
	u.rows.Frame(first, visible)
	u.sel.Track(u.rows.Window())
	super(ev)
	end := time.Now()
	if u.inUpdate {
		u.painted = true
		u.paintBuild += end.Sub(start)
	} else {
		u.meter.End(start, end, end)
	}
	if u.scroll.Step > 0 {
		if pos := u.scroll.Next(u.rows.Total, visible, u.tbl.Live()); pos >= 0 {
			u.meter.Record(true)
			u.table.VerticalScrollBar().SetValue(pos)
		} else if u.scroll.Done {
			u.scroll.Step = 0
			u.meter.Record(false)
			fmt.Fprintln(os.Stderr, u.meter.History().Summary("qt", u.rows.WindowsPerSecond()))
		}
	}
	if u.mode.Stress || u.scroll.Step > 0 {
		// A scroll value already set schedules nothing, so ask for the frame.
		u.table.Viewport().Update()
	}
}

// measure counts presented frames: Qt paints widgets and flushes the
// window (wl_surface commit on Wayland) while handling one UpdateRequest,
// which the Wayland platform sends once per frame callback. build is the
// table's paint inside it, submit the rest (other widgets, the flush).
func (u *ui) measure(app *qt6.QApplication) {
	app.OnNotify(func(super func(*qt6.QObject, *qt6.QEvent) bool, obj *qt6.QObject, ev *qt6.QEvent) bool {
		if ev.Type() != qt6.QEvent__UpdateRequest || u.inUpdate {
			return super(obj, ev)
		}
		u.inUpdate, u.painted, u.paintBuild = true, false, 0
		start := time.Now()
		r := super(obj, ev)
		end := time.Now()
		u.inUpdate = false
		u.meter.End(start, start.Add(u.paintBuild), end)
		return r
	})
}

func navOf(k qt6.Key) core.Nav {
	switch k {
	case qt6.Key_Up:
		return core.NavUp
	case qt6.Key_Down:
		return core.NavDown
	case qt6.Key_PageUp:
		return core.NavPageUp
	case qt6.Key_PageDown:
		return core.NavPageDown
	case qt6.Key_Home:
		return core.NavHome
	case qt6.Key_End:
		return core.NavEnd
	}
	return core.NavNone
}

func (u *ui) navigate(nav core.Nav) {
	page := max(u.table.Viewport().Height()/rowH, 1)
	i := u.sel.Target(nav, page, u.count)
	if i < 0 {
		return
	}
	k, ok := u.tbl.KeyAt(i)
	if !ok {
		return
	}
	u.selectRow(k, i)
	u.table.ScrollTo(u.model.Index(i, 0, qt6.NewQModelIndex()), qt6.QAbstractItemView__EnsureVisible)
}

func (u *ui) selectRow(k realtime.ObjectKey, i int) {
	if u.sel.Valid && u.sel.Key.UID == k.UID {
		u.sel.Index = i
		return
	}
	u.sel = core.Selection{Key: k, Index: i, Valid: true}
	if u.obj != nil {
		u.obj.Close()
	}
	o, err := u.eng.OpenObject(gvr, k, u.changed)
	if err != nil {
		log.Println(err)
		u.obj = nil
		return
	}
	u.obj = o
	u.title.SetText(k.Namespace + "/" + k.Name + "   (Esc closes)")
	u.yamlSrc = ""
	u.pane.Show()
	u.refresh()
}

func (u *ui) updateStatus() {
	line := u.tbl.StatusLine(u.count)
	if id, desc := u.tbl.Sort(); id != "" {
		line += fmt.Sprintf(" · sorted by %s %s", id, map[bool]string{false: "asc", true: "desc"}[desc])
	}
	if u.sel.Valid {
		line += fmt.Sprintf(" · row %d selected", u.sel.Index+1)
	}
	if s := strings.TrimSpace(u.filter.Text()); s != "" {
		line += fmt.Sprintf(" · filter %q", s)
	}
	u.status.SetText(line)
}

func (u *ui) updateReadout() {
	lines := u.meter.Stats().Lines()
	mode := "redraw on change"
	switch {
	case u.scroll.Step > 0 && !u.scroll.Done:
		mode = "SCROLL TEST"
	case u.mode.Stress:
		mode = "STRESS: redraw every frame"
	}
	dpr := u.root.DevicePixelRatioF()
	lines = append(lines, fmt.Sprintf("%dx%d px  scale %.2g  %s  widgets: raster  loaded: %s   View.Window %.0f/s   %s",
		int(float64(u.root.Width())*dpr), int(float64(u.root.Height())*dpr), dpr, qt6.QGuiApplication_PlatformName(),
		core.GraphicsInfo(), u.rows.WindowsPerSecond(), mode))
	for i, l := range lines {
		u.readout[i].SetText(l)
	}
	u.updateStatus()
}

// screenshot waits for the View to be live, scrolls to the middle, selects
// a row (opening the YAML pane), grabs the window into path and quits.
func (u *ui) screenshot(path string) {
	t := qt6.NewQTimer()
	step := 0
	t.OnTimeout(func() {
		switch {
		case step == 0 && !u.tbl.Live():
			return
		case step == 0:
			u.refresh()
			u.table.VerticalScrollBar().SetValue(u.count / 2)
			u.sel = core.Selection{Index: u.count/2 + 3, Valid: true}
			u.navigate(core.NavDown)
		case step == 6:
			u.updateReadout()
			if !u.root.Grab().Save(path) {
				log.Println("screenshot: save failed")
			}
			qt6.QCoreApplication_Quit()
		}
		step++
	})
	t.Start(250)
}
