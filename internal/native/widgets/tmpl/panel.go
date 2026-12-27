// Package tmpl draws the panels that UI templates evaluate to
// (docs/PLUGIN_UI.md), the native half of frontend/src/lib/plugins/ui.
//
//	p := tmpl.New(ctx, tmpl.Options{ID: "panel", Plugin: "cert-manager-ui", Memory: session.Memory(scope), Handlers: …})
//	p.Set(w, model)       // for every PanelState.Model, on the UI goroutine
//	…
//	p.Width = 640         // the room there will be
//	p.View(w)             // in the view function: as high as it has to be
//	p.Close()
//
// A model is data from a plugin: its texts are only ever text, its sizes are
// bounded, only http and https are links, and whatever still makes the drawing
// panic costs the panel one block.
//
// Blocks that another file or package draws register themselves:
//
//	func init() { tmpl.Register("table", drawTable) }
//
//	func drawTable(at tmpl.Place, b *panelview.Block) gui.View {
//		t := b.V.(*model.BlockTable)
//		…
//	}
//
// The states pending, error and unavailable are drawn before a block gets that
// far. Place has what a block may know: the window, the colours, how wide it
// may be, IDs and the parts that blocks share (Value, Blocks, Text, Press).
// Nothing a block keeps belongs in it: what the user chose is in Memory, and
// focus and scroll positions follow the IDs.
//
// Actions run through Options.Host. Their questions are dialogs of the window,
// which dims what is behind them; their news go to Options.Tell, a Toasts that
// belongs to the window and outlives the panel.
package tmpl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// Handlers is what a panel's elements ask of whoever draws it. An element that
// needs a missing one is drawn as text.
type Handlers struct {
	// Open follows a reference to an object, External a web address.
	Open     func(*gui.Window, *model.Ref)
	External func(w *gui.Window, url string)
	Copy     func(w *gui.Window, text string)
	// Filter shows the list of a kind with a label.
	Filter func(w *gui.Window, gvr, key, value string)
	// Action does what a window does by itself: open, navigate, external,
	// dialog, openPanel. Everything else is the Host's.
	Action func(*gui.Window, *model.Action)
	// SelectTab says that the user chose a tab the model has no blocks for: the
	// host evaluates only the chosen one. For a list, k, id is the number of
	// entries to show (next).
	SelectTab func(k, id string)
	// OpenRows says which rows of a table are open, by their k, when one lacks
	// its blocks or was closed: the host evaluates only those of open rows.
	OpenRows func(k string, rows []string)
	// Page asks for another page of a paged table.
	Page func(k string, page panelview.Page)
	// Reveal reads a value of a Secret, in base64, to show it or only to copy it,
	// and gives it to done on the UI goroutine.
	Reveal func(secret *model.ValueSecret, copy bool, done func(b64 string, err error))
	// Text reads the whole of a long text of the state on screen, by the k of its
	// block, and gives it to done on the UI goroutine.
	Text func(k string, done func(text string, err error))
	// Asset is the file of an image of the plugin ("/plugins/x/assets/a.png"),
	// "" if there is none.
	Asset func(src string) (file string)
}

// Options of a Panel.
type Options struct {
	// ID is unique in the window, and the start of the IDs in the panel.
	ID string
	// Plugin is named where one of its blocks fails.
	Plugin   string
	Handlers Handlers
	// Host runs the actions; without one those that need klados are not drawn.
	Host panelview.ActionHost
	// Tell shows news about them, wherever the user is by then (Toasts.Tell).
	Tell func(*gui.Window, panelview.Toast)
	// Input gives klados what is typed into a form (backend.Panel.SetInput);
	// without one the form has only the checks that a window can do.
	Input func(realtime.PanelInput)
	// Bare: whoever is around the panel has the button of its form (Ready).
	Bare    bool
	Sources Sources
	// Frame is the window of a dialog that the panel is in, nil for none.
	Frame *Frame
	// Memory is where the user's choices are kept; the zero one keeps them for
	// as long as the panel.
	Memory panelview.Memory
	// Site is where the panel stands, for its host blocks; without one they show
	// nothing.
	Site  *detail.Site
	Tools Tools
	// Said: whoever draws the panel says how it stands with its object, so its
	// blocks do not say it again.
	Said bool
	// Level is that of the first heading, 3 if not set.
	Level int
	// Now is the clock, time.Now if nil.
	Now func() time.Time
}

// Panel is one drawn panel. It belongs to the UI goroutine.
type Panel struct {
	// Width is the room there will be, 0 for as much as there was last time.
	Width float32
	// High is what a list may take before it scrolls inside itself, 0 for a
	// part of a page.
	High float32
	// Waits says, if it is set, that the first model is still to come: its place shows
	// as that of a block does.
	Waits func() bool

	ctx   context.Context
	opt   Options
	model *panelview.Model
	data  []byte // that the model was read from

	width   float32 // as laid out last
	used    map[string]int
	memo    map[memoKey]*memoized
	frame   uint64
	secrets map[string]*secret
	hosts   map[hostKey]*hosted
	shown   map[string]uint64  // the frame in which a Tool was drawn last, by its FocusID
	views   map[string]*viewed // tables over views, by block
	charts  map[string]*charted
	spans   map[string]*shared // by BlockChart.RangeKey
	longs   map[string]*long   // texts that were read, by block
	wishes  map[string]*wish   // more of a list, by its k
	spots   map[string]*spot   // of parts whose place matters
	focus   string             // what had the keyboard when it was looked at last
	asked   map[string]string  // the tab that was asked for, by block
	tip     tip
	// What a panel keeps until it closes: its actions, what the user did to its
	// tables and trees, the open menu, the question on the screen, and where the keyboard
	// can stop.
	actions *panelview.Actions
	tables  map[string]*panelview.TableState
	trees   map[string]*panelview.TreeState
	graphs  map[string]*graphed
	// pictures are the regions of pictures where the keyboard was.
	pictures map[string]*panelview.Stop
	// drawings are the SVG files of images as klados writes them.
	drawings map[drawingFile]string
	menu     string
	asking   *panelview.Question
	sighted  string // what had the keyboard when it was brought into sight
	stops    map[string]kept
	reveal   reveal
	forms    map[string]*formView // by the key of the block
	dialog   *dialogView
	aside    bool // the dialog that the panel is in made room for a question
	// copied is the code whose copy button says so, since copiedAt.
	copied   string
	copiedAt time.Time
	w        *gui.Window

	// Made counts what was worked out and not only drawn again, for tests.
	Made int

	wake   time.Time // when a text of the last frame is no longer right
	timer  *time.Timer
	timeAt time.Time
	closed bool
	now    time.Time // of this frame
}

// New is a panel that shows nothing until Set.
func New(ctx context.Context, opt Options) *Panel {
	if opt.Level == 0 {
		opt.Level = 3
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Memory == (panelview.Memory{}) {
		opt.Memory = panelview.NewSession().Memory(panelview.Scope{})
	}
	p := &Panel{
		ctx: ctx, opt: opt, used: map[string]int{}, memo: map[memoKey]*memoized{},
		secrets: map[string]*secret{}, hosts: map[hostKey]*hosted{}, shown: map[string]uint64{}, views: map[string]*viewed{}, longs: map[string]*long{}, charts: map[string]*charted{}, spans: map[string]*shared{}, wishes: map[string]*wish{}, spots: map[string]*spot{}, asked: map[string]string{}, tables: map[string]*panelview.TableState{}, trees: map[string]*panelview.TreeState{}, graphs: map[string]*graphed{}, pictures: map[string]*panelview.Stop{}, drawings: map[drawingFile]string{}, stops: map[string]kept{}, forms: map[string]*formView{},
	}
	p.actions = panelview.NewActions(p.window())
	return p
}

// window is what the actions of the panel need of its window.
func (p *Panel) window() panelview.Window {
	out := panelview.Window{
		Host: p.opt.Host, Copy: func(text string) { p.opt.Handlers.copy(p.w, text) }, Changed: func() { p.w.InvalidateLayout() },
		Tell: func(t panelview.Toast) {
			if p.opt.Tell != nil {
				p.opt.Tell(p.w, t)
			}
		},
		After: p.after,
	}
	if f := p.opt.Frame; f != nil {
		out.Close = f.Done
	}
	if do := p.opt.Handlers.Action; do != nil {
		out.Do = func(a *model.Action) { do(p.w, a) }
	}
	return out
}

func (p *Panel) after(d time.Duration, fn func()) (stop func()) {
	on, w := true, p.w
	t := time.AfterFunc(d, func() {
		w.QueueCommand(func(*gui.Window) {
			if on {
				fn()
			}
		})
	})
	return func() {
		on = false
		t.Stop()
	}
}

// Set shows a model, the JSON that the host evaluated. What it has in common
// with the last one stays as it is. A model that cannot be read is an error,
// and the last one goes on.
func (p *Panel) Set(w *gui.Window, data []byte) error {
	for _, l := range p.longs {
		if l.Late {
			l.Again()
			w.InvalidateLayout()
		}
	}
	if p.model != nil && bytes.Equal(data, p.data) {
		return nil
	}
	m, err := panelview.Decode(data)
	if err != nil {
		return err
	}
	p.w, p.data = w, data
	if m = panelview.Share(p.model, m); m != p.model {
		p.model = m
		w.InvalidateLayout()
	}
	return nil
}

// Blank says whether nothing is in it.
func (p *Panel) Blank() bool { return p.model == nil || len(p.model.Blocks) == 0 }

// Close ends the panel's timers, forgets the Secrets it shows, and says no to
// its questions. An action that runs goes on, and its news still comes.
func (p *Panel) Close() {
	p.closed = true
	p.Rest()
	for key, h := range p.hosts {
		h.end()
		delete(p.hosts, key)
	}
	for _, v := range p.views {
		v.l.Close()
	}
	clear(p.secrets)
	for k := range p.forms {
		p.closeForm(k)
	}
	if p.dialog != nil {
		p.dialog.close()
	}
	p.actions.Close()
	p.ask()
	if p.timer != nil {
		p.timer.Stop()
	}
}

// Inline is the panel of a slot that has one value, on a line that is no wider
// than Width.
func (p *Panel) Inline(w *gui.Window) gui.View {
	content := p.draw(w)
	return contained{p, gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFit, MaxWidth: p.Width, Padding: gui.PaddingNone, Spacing: look.SpaceXS.Gap(), SizeBorder: gui.NoBorder, Radius: gui.NoRadius, VAlign: gui.VAlignMiddle, Clip: true, Content: content,
	})}
}

// Tend is for a panel that is not drawn, whose actions are elsewhere: in a menu,
// a toolbar or the palette. It has their questions come, in each frame.
func (p *Panel) Tend(w *gui.Window) {
	p.w = w
	p.ask()
}

// Model is what the panel shows, nil for nothing.
func (p *Panel) Model() *panelview.Model { return p.model }

// Clicks is what a click on the value of the model does, nil for nothing.
func (p *Panel) Clicks() *model.Action {
	if p.model == nil {
		return nil
	}
	if v := valueOf(p.model.Value); v != nil && v.OnClick != nil {
		return v.OnClick
	}
	return p.model.OnClick
}

// Run does an action of the model, and Off says why it cannot, "" if it can.
func (p *Panel) Run(w *gui.Window, a *model.Action) {
	p.Tend(w)
	p.actions.Run(a)
}

func (p *Panel) Off(a *model.Action) string { return p.actions.Off(a) }

// Running says whether that action is under way, and Busy whether any is.
func (p *Panel) Running(a *model.Action) bool { return p.actions.Running(a) }
func (p *Panel) Busy() bool                   { return p.actions.Busy() || p.asking != nil }

// draw is what View and Inline have in them.
func (p *Panel) draw(w *gui.Window) []gui.View {
	p.w, p.now, p.wake = w, p.opt.Now(), time.Time{}
	clear(p.used)
	p.settleMenu(w)
	if w.FocusID() != p.sighted {
		p.sighted = ""
	}
	width := p.Width
	if width == 0 {
		width = p.width
	}
	at := Place{Window: w, Colors: look.Current(), Width: width, Level: p.opt.Level, Top: true, Panel: p}
	p.frame++
	p.tip.start(w)
	content := at.panel()
	p.forget()
	p.ask()
	p.setTimer(w)
	return content
}

// View is the panel, as high as it has to be.
func (p *Panel) View(w *gui.Window) gui.View {
	content := p.draw(w)
	return contained{p, gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SectionGap.Gap(), SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Content: content,
		AmendLayout: func(ctx gui.EventCtx) {
			look.RevealFocus(w, ctx.Layout, &p.focus)
			if width := ctx.Layout.Shape.Width; width != p.width {
				if p.width = width; p.Width == 0 {
					w.QueueCommand(func(w *gui.Window) { w.InvalidateLayout() })
				}
			}
		},
	})}
}

// panel is all of the model.
func (at Place) panel() (out []gui.View) {
	p := at.Panel
	if p.model == nil && p.Waits != nil && at.Width > 0 && p.Waits() {
		return []gui.View{at.skeleton("", "panel")}
	}
	if p.model == nil || at.Width <= 0 {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			out = []gui.View{at.failed(p.log("panel", "", r))}
		}
	}()
	m := p.model
	switch {
	case m.Blocks != nil:
		out = at.Blocks(m.Blocks)
	case m.Value != nil:
		v := valueOf(m.Value)
		if v != nil && v.OnClick == nil && m.OnClick != nil {
			clicked := *v
			clicked.OnClick = m.OnClick
			v = &clicked
		}
		out = append(out, at.Value(at.ID("value"), v, panelview.Or(m.Label, "")))
	case m.Entry != nil && m.Entry.Badge != nil:
		out = append(out, at.Value(at.ID("badge"), valueOf(m.Entry.Badge), ""))
	case m.Action != nil:
		out = append(out, at.Block(actionsBlock("panel", *m.Action)))
	case m.Actions != nil:
		out = append(out, at.Block(actionsBlock("panel", m.Actions...)))
	case m.Dialog != nil:
		out = append(out, at.dialog(m.Dialog))
	}
	for i, notice := range m.Notices {
		out = append(out, at.group(gui.ContainerCfg{ID: at.ID(fmt.Sprintf("notice-%d", i)), A11YRole: gui.AccessRoleGroup},
			at.Text(panelview.Clean(notice), Ink{Size: small(), Color: at.Colors.Muted})))
	}
	return out
}

// contained keeps a panic of the toolkit over what a model says in the panel.
type contained struct {
	p    *Panel
	view gui.View
}

func (c contained) GenerateLayout(w *gui.Window) (out gui.Layout) {
	defer func() {
		if r := recover(); r != nil {
			at := Place{Window: w, Colors: look.Current(), Width: max(c.p.width, look.Px(200)), Panel: c.p}
			out = at.failed(c.p.log("panel", "", r)).GenerateLayout(w)
		}
	}()
	return c.view.GenerateLayout(w)
}

// memoKey is what something was worked out for: a part of the model, which is
// the same pointer for as long as it says the same (panelview.Share).
type memoKey struct {
	of   any
	what string
}

type memoized struct {
	v     any
	width float32
	c     *look.Colors
	drawn look.Measure
	frame uint64
}

// memo is what make returns for a part of the model in this place, worked out
// once. It is forgotten in the first frame that does not ask for it.
func memo[T any](at Place, of any, what string, make func() T) T {
	p, key := at.Panel, memoKey{of, what}
	if m := p.memo[key]; m != nil && m.width == at.Width && m.c == at.Colors && m.drawn == look.Measured() {
		m.frame = p.frame
		return m.v.(T)
	}
	p.Made++
	v := make()
	p.memo[key] = &memoized{v: v, width: at.Width, c: at.Colors, drawn: look.Measured(), frame: p.frame}
	return v
}

func (p *Panel) forget() {
	for key, m := range p.memo {
		if m.frame != p.frame {
			delete(p.memo, key)
		}
	}
	for id, s := range p.stops {
		if s.frame != p.frame {
			delete(p.stops, id)
		}
	}
	for id, s := range p.secrets {
		if s.frame != p.frame {
			delete(p.secrets, id)
		}
	}
	for k, v := range p.forms {
		if v.frame != p.frame {
			p.closeForm(k)
		}
	}
	for k, l := range p.longs {
		if l.frame != p.frame && l.editor == nil { // else the reader comes back to it
			delete(p.longs, k)
		}
	}
	for id, s := range p.spots {
		if s.frame != p.frame {
			delete(p.spots, id)
		}
	}
	for _, v := range p.views {
		if v.frame != p.frame {
			v.rest()
		}
	}
	for key, h := range p.hosts {
		switch {
		case h.frame == p.frame:
		case h.tool != nil && h.tool.Unsaved():
			h.tool.Rest(true) // until the block is there again, or the panel closes
		default:
			h.end()
			delete(p.hosts, key)
		}
	}
}

func (p *Panel) log(kind, key string, r any) error {
	caught.Log(p.ctx, "drawing "+kind+" "+key+" of "+p.opt.Plugin, r)
	return caught.Err
}

func (p *Panel) setTimer(w *gui.Window) {
	at := p.wake
	if at.Equal(p.timeAt) {
		return
	}
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	if p.timeAt = at; at.IsZero() || p.closed {
		return
	}
	p.timer = time.AfterFunc(max(at.Sub(p.now), 0), func() {
		w.QueueCommand(func(w *gui.Window) {
			if p.timeAt = (time.Time{}); !p.closed {
				w.InvalidateLayout()
			}
		})
	})
}

// Draw draws one type of block, whose V is not nil.
type Draw func(Place, *panelview.Block) gui.View

var drawn = map[string]Draw{}

// Register makes draw the way to draw blocks of a type, or "codeSource": code
// that names an object to read and has no text of its own; or "viewTable": a
// table over a view. Call it from init.
func Register(kind string, draw Draw) { drawn[kind] = draw }

// Missing are the types of the vocabulary that this renderer has no way to draw,
// for realtime.RendererCaps: the host puts the fallbacks of the template there.
func Missing() []string {
	var out []string
	for _, kind := range panelview.BlockTypes() {
		if drawn[kind] == nil {
			out = append(out, kind)
		}
	}
	return out
}

// Place is where a block stands. Those of what it holds come from In, Raise and
// Under.
type Place struct {
	Window *gui.Window
	Colors *look.Colors
	// Width there is, in logical pixels.
	Width float32
	// Level of the next heading.
	Level int
	// Raised: on the surface colour, not the page's. Boxes inside take the
	// other one.
	Raised bool
	// Top: in no section or card.
	Top bool
	// Ink of the values.
	Ink Ink
	// Short: times are, as in the cells of a table.
	Short bool
	// Keys are those of a Press that has none of its own.
	Keys  func(gui.EventCtx)
	Panel *Panel
	// notes takes what a repeat says below its items, where those are cells.
	notes *[]gui.View
}

// In is a place of another width.
func (at Place) In(width float32) Place {
	at.Width = max(width, 1)
	return at
}

// Memory is what the user chose in the panel, by the k of its blocks.
func (at Place) Memory() panelview.Memory { return at.Panel.opt.Memory }

// Handlers of the panel.
func (at Place) Handlers() Handlers { return at.Panel.opt.Handlers }

// Now is the time of this frame. What shows it says with Until when it has to
// be drawn again.
func (at Place) Now() time.Time { return at.Panel.now }

// Until asks for another frame at a time, a zero one for none.
func (at Place) Until(then time.Time) {
	if p := at.Panel; !then.IsZero() && (p.wake.IsZero() || then.Before(p.wake)) {
		p.wake = then
	}
}

// maxID bounds the part of an ID that comes from a model.
const maxID = 80

// ID is one for the part of the panel that is called name in the model, and
// unique in the frame.
func (at Place) ID(name string) string {
	id := at.Panel.opt.ID + ":" + strings.ReplaceAll(panelview.Head(panelview.Plain(name), maxID), ":", ".")
	at.Panel.used[id]++
	if n := at.Panel.used[id]; n > 1 {
		id = fmt.Sprintf("%s~%d", id, n)
	}
	return id
}

// Blocks are drawn one after another.
func (at Place) Blocks(blocks []model.Block) []gui.View {
	out := make([]gui.View, 0, len(blocks))
	for _, b := range blocks {
		if b, ok := b.(*panelview.Block); ok {
			// What holds nothing but other blocks leaves no trace, so that they
			// can be the cells of a grid.
			switch v := b.V.(type) {
			case *model.BlockGroup:
				if b.State == "" {
					out = append(out, at.Blocks(v.Blocks)...)
					continue
				}
			case *model.BlockRepeat:
				if b.State == "" {
					out = append(out, at.repeat(b.Key, v)...)
					continue
				}
			}
			out = append(out, at.Block(b))
		}
	}
	return out
}

// Block draws one block: its state, or what its type says.
func (at Place) Block(b *panelview.Block) (view gui.View) {
	p := at.Panel
	at.notes = nil
	broken := memoKey{b, "broken"}
	if m := p.memo[broken]; m != nil { // until it is another block
		m.frame = p.frame
		return at.broken(b.Key, m.v.(error))
	}
	defer func() {
		if r := recover(); r != nil {
			err := p.log(b.Type, b.Key, r)
			p.memo[broken] = &memoized{v: err, frame: p.frame}
			view = at.broken(b.Key, err)
		}
	}()
	if v, ok := b.V.(*model.BlockForm); ok && p.forms[b.Key] != nil {
		return at.form(b, v)
	}
	switch b.State {
	case panelview.Pending:
		return at.skeleton(b.Type, b.Key)
	case panelview.Failed:
		return at.failure(errors.New(b.Error))
	case panelview.Unavailable:
		return at.Text(because("Not available", b.Error), Ink{Size: small(), Color: at.Colors.Muted})
	}
	draw := drawn[kindOf(b)]
	if draw == nil || b.V == nil {
		return at.unknown(kindOf(b))
	}
	return draw(at, b)
}

// kindOf is the type that a block is registered as: code that names an object
// to read is another thing than code with a text, and a table over a view than
// one with its rows in the model.
func kindOf(b *panelview.Block) string {
	switch d := b.V.(type) {
	case *model.BlockCode:
		if d.Source != nil {
			return "codeSource"
		}
	case *model.BlockTable:
		if panelview.Or(d.Source, "") == model.BlockTableSourceView {
			return "viewTable"
		}
	}
	return b.Type
}

func because(what, why string) string {
	if why == "" {
		return what
	}
	return what + ": " + panelview.Plain(why)
}

// broken stands for a block that klados panicked at. Its form stays, with what the user
// typed, for when it is another block.
func (at Place) broken(key string, err error) gui.View {
	v := at.Panel.forms[key]
	if v == nil {
		return at.failure(err)
	}
	v.frame = at.Panel.frame
	if !v.unsent() {
		return at.failure(err)
	}
	return at.failure(err, at.copyTyped(v.id, v.form.Text()))
}

// failed stands for all of the panel.
func (at Place) failed(err error) gui.View {
	for _, v := range at.Panel.forms {
		v.frame = at.Panel.frame
	}
	if text := at.Panel.Entered(); text != "" {
		return at.failure(err, at.copyTyped(at.ID("panel"), text))
	}
	return at.failure(err)
}

func (at Place) copyTyped(id, text string) gui.View {
	return at.formButton(id+":copy-typed", "Copy what you typed", "", false, false, false, "", func(w *gui.Window) { at.Panel.opt.Handlers.copy(w, text) })
}

// failure is what stands for a block that could not be shown, with buttons.
func (at Place) failure(err error, buttons ...gui.View) gui.View {
	c := at.Colors
	why := panelview.Plain(err.Error())
	if why == "" {
		why = "No reason was given"
	}
	in := at.In(at.Width - inset(look.CalloutPadX, look.CalloutBorder) - look.IconLarge.Px() - look.CalloutGap.Px())
	content := []gui.View{
		in.Text("This part could not be shown", Ink{Size: medium(), Color: c.Tones[toneError].Text, Bold: true}),
		in.Text(why, Ink{Size: small(), Color: c.Fg, Mono: true}),
	}
	if plugin := at.Panel.opt.Plugin; plugin != "" {
		content = append(content, in.Text("Plugin "+panelview.Plain(plugin), Ink{Size: small(), Color: c.Muted}))
	}
	return at.box(toneError, gui.ContainerCfg{
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "This part could not be shown", A11YDescription: why},
	}, at.Icon("circle-x", "", look.IconLarge, c.Tones[toneError].Text), in.column(look.SpaceXXS, append(content, buttons...)...))
}

// unknown is what stands for a type that this renderer cannot draw. The host
// puts a fallback in its place, so it shows a mistake, and says so: a part that
// is missing without a word reads as "nothing there".
func (at Place) unknown(kind string) gui.View {
	kind = panelview.Head(panelview.Plain(kind), 40)
	return at.group(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: look.Pad(look.CalloutPadY, look.CalloutPadX), SizeBorder: look.CalloutBorder.Border(), ColorBorder: at.Colors.Border, Radius: look.CalloutRadius.Radius(),
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: missingLabel + kind},
	}, at.In(at.Width-inset(look.CalloutPadX, look.CalloutBorder)).Text("This part needs a newer version of this klados window ("+kind+")", Ink{Size: small(), Color: at.Colors.Muted}))
}

const missingLabel = "Not shown: "

// flash is how long something loads before the panel says so.
const flash = 150 * time.Millisecond

// overdue says that what has the key loads for longer than that.
func (at Place) overdue(key string) bool {
	p, pending := at.Panel, memoKey{key, "pending"}
	since := p.memo[pending]
	if since == nil {
		since = &memoized{v: p.now}
		p.memo[pending] = since
	}
	since.frame = p.frame
	show := since.v.(time.Time).Add(flash)
	if p.now.Before(show) {
		at.Until(show)
		return false
	}
	return true
}

// skeleton is where a block will be. Its room is taken at once, so that nothing
// moves when the bars show; they do not pulse, which would have the window drawn
// all the time.
func (at Place) skeleton(kind, key string) gui.View {
	color := at.Colors.Placeholder
	if !at.overdue(key) {
		color = gui.ColorTransparent
	}
	bar := func(width, height float32) gui.View { return at.bar(min(width, at.Width), height, color) }
	var content gui.View
	pair := func(a, b gui.View) gui.View { return at.column(look.SpaceS, a, b) }
	switch kind {
	case "text":
		content = bar(at.Width*2/3, look.Px(12))
	case "input":
		content = bar(at.Width, look.Px(30))
	case "fields":
		content = at.cells(columnsFor(at.Width, look.Px(160), look.FieldsColumnGap.Px(), 3), look.FieldsColumnGap, look.FieldsRowGap, func(int, Place) []gui.View {
			return []gui.View{pair(bar(look.Px(64), look.Px(12)), bar(look.Px(112), look.Px(12)))}
		}, 3)
	case "stats":
		content = at.cells(columnsFor(at.Width, look.TileWidth.Px(), look.TileGap.Px(), 3), look.TileGap, look.TileGap, func(int, Place) []gui.View {
			return []gui.View{pair(bar(look.Px(40), look.Px(24)), bar(look.Px(64), look.Px(12)))}
		}, 3)
	default:
		content = at.column(look.SpaceM, bar(at.Width/3, look.Px(12)), bar(at.Width, look.Px(12)), bar(at.Width*5/6, look.Px(12)))
	}
	return at.group(gui.ContainerCfg{Sizing: gui.FillFit, A11YRole: gui.AccessRoleImage, A11YState: gui.AccessStateBusy, A11YCfg: gui.A11YCfg{A11YLabel: "Loading"}}, content)
}

// actionsBlock is the block that draws the actions of another one, nil for none.
func actionsBlock(k string, actions ...model.Action) *panelview.Block {
	if len(actions) == 0 {
		return nil
	}
	start := model.BlockActionsAlignStart
	return &panelview.Block{Type: "actions", Key: k + ":actions", V: &model.BlockActions{T: "actions", K: model.Key(k + ":actions"), Actions: slices.Clone(actions), Align: &start}}
}
