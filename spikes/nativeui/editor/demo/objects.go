package main

import (
	"errors"
	"fmt"
	"log"
	"sync/atomic"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/spikes/nativeui/core"
	"github.com/Vilsol/klados/spikes/nativeui/editor/demo/objedit"
	"github.com/Vilsol/klados/spikes/nativeui/editor/gogui"
)

var redraw atomic.Bool

// wake schedules one redraw from any goroutine.
func wake(w *gui.Window) {
	if redraw.CompareAndSwap(false, true) {
		w.QueueCommand(func(w *gui.Window) {
			redraw.Store(false)
			w.UpdateWindow()
		})
	}
}

// openKind shows the list of one kind.
func (a *App) openKind(w *gui.Window, i int) {
	if a.tbl != nil {
		a.tbl.Close()
	}
	a.kind = i
	a.tbl = a.eng.OpenTable(kinds[i].GVR, func() { wake(w) })
	a.rows = core.Rows{T: a.tbl}
	a.first, a.filter = 0, ""
	w.ScrollToIndex(listID, 0)
}

func (a *App) listView(w *gui.Window) gui.View {
	page := max((a.h-140)/rowH, 1)
	if a.seen < 1<<62 {
		a.first = a.seen
	}
	a.seen = 1 << 62
	a.rows.Frame(a.first, page)
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FixedFill,
		Width:   listW,
		Color:   colSurface,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		Content: []gui.View{
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PadAll(6), Content: []gui.View{
				gui.Input(gui.InputCfg{
					ID:          filterID,
					Text:        a.filter,
					Placeholder: "Filter by name (Ctrl+Shift+F)",
					Sizing:      gui.FillFit,
					OnTextChanged: func(s string, ctx gui.EventCtx) {
						a := gui.State[App](ctx.Window)
						a.filter = s
						a.tbl.SetSearch(s)
						ctx.Window.ScrollToIndex(listID, 0)
					},
				}),
			}}),
			gui.VirtualList(gui.VirtualListCfg{
				ID:         listID,
				ItemCount:  a.rows.Total,
				Sizing:     gui.FillFill,
				Color:      colBg,
				SizeBorder: gui.NoBorder,
				OverscanPx: rowH,
				Padding:    gui.PaddingNone,
				ItemHeight: func(int, float32) float32 { return rowH },
				ItemView:   func(i int, _ float32) gui.View { return a.rowView(i) },
			}),
		},
	})
}

func (a *App) rowView(i int) gui.View {
	a.seen = min(a.seen, i)
	rec := a.rows.At(i)
	if rec == nil {
		return gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: rowH})
	}
	bg := gui.Color{}
	if a.selOK && rec.UID == a.sel.UID {
		bg = colSel
	}
	key := realtime.ObjectKey{UID: rec.UID, Namespace: rec.Namespace, Name: rec.Name}
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFixed,
		Height:  rowH,
		Color:   bg,
		Padding: gui.NewPadding(0, 8, 0, 8),
		Spacing: gui.SpacingSmall,
		VAlign:  gui.VAlignMiddle,
		OnClick: func(ctx gui.EventCtx) {
			gui.State[App](ctx.Window).selectObject(ctx.Window, key)
			ctx.Consume()
		},
		Content: []gui.View{text(rec.Name, colFg, 13), text(rec.Namespace, colMuted, 12)},
	})
}

// selectObject opens an object: read from the API server, watched through
// the realtime engine only to learn when a newer version exists.
func (a *App) selectObject(w *gui.Window, key realtime.ObjectKey) {
	if a.obj != nil && a.obj.Editing && a.sess.Doc.Dirty() {
		a.say("Finish or cancel the edit first (Save or Cancel).", true)
		return
	}
	a.closeObject()
	k := kinds[a.kind]
	a.sel, a.selOK = key, true
	o, err := objedit.Open(a.be, k.GVR, k.Kind, key.Namespace, key.Name)
	if err != nil {
		a.say(err.Error(), true)
		return
	}
	a.obj = o
	a.openText(o.YAML(nil))
	a.ed.SetReadOnly(true)
	a.handedRV = objedit.ResourceVersion(o.Full)
	ref := realtime.ObjectRef{Context: a.eng.Context, GVR: k.GVR, Namespace: key.Namespace, Name: key.Name}
	if wt, release, err := a.eng.Objects.Watch(a.eng.Ctx(), ref, realtime.FidelityFull, nil); err == nil {
		cancel := wt.Subscribe(func() { wake(w) })
		a.watch, a.unwatch = wt, func() { cancel(); release() }
	}
	a.say("", false)
	a.loadSchema(w)
	w.SetFocus(editorID)
}

func (a *App) closeObject() {
	if a.unwatch != nil {
		a.unwatch()
	}
	a.watch, a.unwatch, a.obj, a.diff = nil, nil, nil, nil
}

// pollObject follows the object while it is only viewed: a newer version
// in the realtime cache is re-read from the API server (as LiveYamlEditor
// does); while editing, the conflict flow takes over.
func (a *App) pollObject(w *gui.Window) {
	if a.watch == nil || a.obj == nil {
		return
	}
	rec, _ := a.watch.Current()
	if rec == nil || rec.ResourceVersion == a.handedRV {
		return
	}
	a.handedRV = rec.ResourceVersion
	if a.obj.Editing {
		return
	}
	if err := a.obj.Reload(); err != nil {
		a.say("Could not read the latest version: "+err.Error(), true)
		return
	}
	a.load(a.obj.YAML(nil))
	a.ed.Invalidate()
}

func (a *App) say(msg string, isErr bool) { a.msg, a.msgErr = msg, isErr }

// load replaces the editor's text (a new version, edit start, cancel) and
// revalidates it.
func (a *App) load(text string) {
	a.sess.Doc.Load(text)
	a.sess.Lint(a.ed.Wake)
	a.ed.Invalidate()
}

func (a *App) textChanged() {}

// editorPane: the object's header and buttons, the conflict banner, and
// the editor or the diff.
func (a *App) editorPane(w *gui.Window) gui.View {
	content := []gui.View{}
	if a.obj != nil {
		content = append(content, a.objectHeader())
		if a.obj.Conflict != "" {
			content = append(content, a.conflictBanner())
		}
	}
	if a.msg != "" {
		c := colOK
		if a.msgErr {
			c = colErr
		}
		content = append(content, gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.NewPadding(2, 8, 2, 8), Content: []gui.View{text(a.msg, c, 12)}}))
	}
	if a.diff != nil {
		content = append(content, a.diffBar(), a.diff.View(w))
	} else {
		content = append(content, a.ed.View(w))
	}
	return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, Content: content})
}

func btn(id, label string, v gui.ButtonVariant, fn func(a *App, w *gui.Window)) gui.View {
	return gui.Button(gui.ButtonCfg{ID: id, Label: label, Variant: v, OnClick: func(ctx gui.EventCtx) {
		fn(gui.State[App](ctx.Window), ctx.Window)
		ctx.Consume()
	}})
}

func (a *App) objectHeader() gui.View {
	o := a.obj
	row := []gui.View{text(fmt.Sprintf("%s  %s/%s  rv %s", o.Kind, o.Namespace, o.Name, objedit.ResourceVersion(o.Full)), colFg, 13)}
	if !o.Editing {
		row = append(row, btn("edit", "Edit", gui.ButtonSecondary, (*App).startEdit))
	} else {
		row = append(row,
			btn("save", "Save", gui.ButtonPrimary, func(a *App, w *gui.Window) { a.save() }),
			btn("cancel", "Cancel", gui.ButtonSecondary, (*App).cancelEdit),
			btn("format", "Format", gui.ButtonGhost, (*App).format),
			btn("review", "Review changes", gui.ButtonGhost, (*App).review),
		)
	}
	row = append(row,
		btn("bump", "Change at source", gui.ButtonGhost, (*App).bump),
		btn("managed", map[bool]string{true: "Show managedFields", false: "Hide managedFields"}[o.HideManagedFields], gui.ButtonGhost, (*App).toggleManaged),
	)
	return gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Color: colSurface, Padding: gui.PadAll(4), Spacing: gui.SpacingSmall, VAlign: gui.VAlignMiddle, Content: row})
}

func (a *App) conflictBanner() gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFit,
		Color:   gui.RGBA(239, 68, 68, 40),
		Padding: gui.PadAll(4),
		Spacing: gui.SpacingSmall,
		VAlign:  gui.VAlignMiddle,
		Content: []gui.View{
			text(a.obj.Conflict, colErr, 12),
			btn("refresh", "Refresh", gui.ButtonSecondary, (*App).refresh),
			btn("conflict-cancel", "Cancel", gui.ButtonGhost, (*App).cancelEdit),
		},
	})
}

func (a *App) startEdit(w *gui.Window) {
	if a.obj == nil {
		return
	}
	a.load(a.obj.StartEdit())
	a.ed.SetReadOnly(false)
	a.say("", false)
	w.SetFocus(editorID)
}

func (a *App) cancelEdit(w *gui.Window) {
	a.obj.Cancel()
	a.diff = nil
	a.load(a.obj.YAML(nil))
	a.ed.SetReadOnly(true)
	a.ed.Invalidate()
	a.say("", false)
}

// save is Ctrl+S and the Save button (and Apply in the diff).
func (a *App) save() {
	if a.obj == nil || !a.obj.Editing {
		return
	}
	err := a.obj.Save(a.sess.Doc.Text().String())
	switch {
	case err == nil:
		a.diff = nil
		if w := a.window; w != nil {
			w.QueueCommand(func(w *gui.Window) { w.SetFocus(editorID) })
		}
		a.load(a.obj.YAML(nil))
		a.handedRV = objedit.ResourceVersion(a.obj.Full)
		a.ed.SetReadOnly(true)
		a.say("Changes applied.", false)
	case errors.Is(err, objedit.ErrConflict):
		a.diff = nil
		a.say("", false)
	default:
		a.say(err.Error(), true)
	}
	a.ed.Invalidate()
}

// refresh keeps the user's text, moves its resourceVersion to the latest
// and shows the diff against the latest version.
func (a *App) refresh(w *gui.Window) {
	defer w.QueueCommand(func(w *gui.Window) { w.SetFocus(diffID) })
	rv, err := a.obj.Refresh()
	if err != nil {
		a.say(err.Error(), true)
		return
	}
	if !a.sess.SetScalar("metadata.resourceVersion", `"`+rv+`"`) {
		a.say("The text has no metadata.resourceVersion; Apply will replace whatever the latest version is.", true)
	}
	a.openDiff("conflict")
}

func (a *App) review(w *gui.Window) {
	a.openDiff("review")
	w.QueueCommand(func(w *gui.Window) { w.SetFocus(diffID) })
}

func (a *App) openDiff(mode string) {
	left := "Saved (rv " + objedit.ResourceVersion(a.obj.EditFrom) + ")"
	if mode == "conflict" {
		left = "Latest on the server (rv " + objedit.ResourceVersion(a.obj.Full) + ")"
	}
	a.diff = gogui.NewDiffView(diffID, a.ed, a.obj.YAML(a.obj.EditFrom), a.sess.Doc.Text().String())
	a.diff.LeftTitle, a.diff.RightTitle = left, "Your edit"
	a.diff.OnApply = a.save
	a.diff.OnClose = func() {
		a.diff = nil
		if w := a.window; w != nil {
			w.QueueCommand(func(w *gui.Window) { w.SetFocus(editorID) })
		}
	}
	a.diffMode = mode
}

func (a *App) closeDiff(w *gui.Window) {
	a.diff = nil
	w.QueueCommand(func(w *gui.Window) { w.SetFocus(editorID) })
}

func (a *App) diffBar() gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFit,
		Color:   colSurface,
		Padding: gui.PadAll(4),
		Spacing: gui.SpacingSmall,
		VAlign:  gui.VAlignMiddle,
		Content: []gui.View{
			text("Review changes: "+a.diff.Summary()+"   (N/P next/previous change, Esc back)", colFg, 12),
			btn("diff-prev", "Previous", gui.ButtonGhost, func(a *App, _ *gui.Window) { a.diff.NextHunk(-1) }),
			btn("diff-next", "Next", gui.ButtonGhost, func(a *App, _ *gui.Window) { a.diff.NextHunk(1) }),
			btn("diff-back", "Back to edit", gui.ButtonSecondary, (*App).closeDiff),
			btn("diff-apply", "Apply", gui.ButtonPrimary, func(a *App, _ *gui.Window) { a.save() }),
		},
	})
}

func (a *App) format(w *gui.Window) {
	out, err := objedit.Format(a.sess.Doc.Text().String())
	if err != nil {
		a.say("Invalid YAML — cannot format", true)
		return
	}
	a.sess.Doc.SetText(out, "format")
	a.ed.Invalidate()
}

func (a *App) bump(w *gui.Window) {
	o := a.obj
	if err := objedit.Bump(a.eng.Cluster, o.GVR, o.Namespace, o.Name); err != nil {
		a.say(err.Error(), true)
		return
	}
	a.say("Changed at the source; the next save of this edit will conflict.", false)
}

func (a *App) toggleManaged(w *gui.Window) {
	a.obj.HideManagedFields = !a.obj.HideManagedFields
	if !a.obj.Editing {
		a.load(a.obj.YAML(nil))
		a.ed.Invalidate()
	}
}

// loadSchema fetches the kind's schema through klados' schema service in
// the background and installs completion and validation (schema.go).
func (a *App) loadSchema(w *gui.Window) {
	k := kinds[a.kind]
	a.schema = "schema: loading"
	go func() {
		s, err := a.be.Schema(k.GVR, k.Kind)
		w.QueueCommand(func(w *gui.Window) {
			if a.obj == nil || a.obj.GVR != k.GVR {
				return
			}
			if err != nil {
				a.schema = "schema: unavailable"
				log.Printf("schema for %s: %v", k.GVR, err)
				return
			}
			a.installSchema(w, k, s)
			w.UpdateWindow()
		})
	}()
}
