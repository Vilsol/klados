package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/go-gui-org/go-gui/gui"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const (
	picksID   = "picks:"
	changeID  = "change:"
	changeOut = changeID + "cancel"
	// narrowList is too narrow for a button for each thing to do.
	narrowList = 640
)

// ask opens the question whether to do op to objects of the list.
func (a *App) ask(w *gui.Window, op services.BulkOp, objects []realtime.ObjectKey) {
	if why := a.sh.Locked(a.sh.Place().GVR); why != "" {
		a.sh.Say("Nothing was changed: " + why)
		return
	}
	if len(objects) == 0 {
		a.sh.Say("Nothing was changed: no object is selected, or the list is still being filtered")
		return
	}
	if why := a.sh.Refused(a.sh.Place().Context, string(op), a.sh.Place().GVR, objects...); why != "" {
		a.sh.Say("Nothing was changed: " + why)
		return
	}
	if c := a.sh.Ask(op, objects); c != nil {
		a.openChange(w, c)
	}
}

// openChange opens the dialog of a change.
func (a *App) openChange(w *gui.Window, c *shell.Change) {
	a.change, a.toSize = c, c.Op == services.BulkExpand
	// The dangerous button never has the keyboard first.
	focus := changeOut
	switch {
	case c.Running, c.Finished:
	case c.Expected() != "":
		focus = changeID + "typed"
	case c.Op == services.BulkScale:
		focus = changeID + "replicas"
	case c.Op == services.BulkLabel, c.Op == services.BulkAnnotate:
		focus = changeID + "key-0"
	}
	popup{name: c.Title, focus: focus, width: dialogWidth, view: a.changeView}.show(w)
}

// leaveChange is Escape and the button for it: it closes the question, or the
// answer, and in between it stops what was not begun.
func (a *App) leaveChange(w *gui.Window) {
	if a.change.Running {
		a.change.Stop()
		return
	}
	a.change.Close()
	a.putDown(w)
}

func (a *App) putDown(w *gui.Window) {
	a.change = nil
	w.DialogDismiss()
	w.InvalidateLayout()
}

// putAside closes the dialog of a change that goes on: the header has it now.
func (a *App) putAside(w *gui.Window) {
	a.doing = append(a.doing, a.change)
	a.putDown(w)
}

func (a *App) runChange(w *gui.Window) {
	if !a.change.CanRun() {
		return
	}
	a.change.Run()
	w.SetFocus(changeOut) // what had it is gone or off now
}

func (a *App) changeView(w *gui.Window) gui.View {
	c, ch := look.Current(), a.change
	if ch == nil {
		return box(gui.FitFit, c.Surface)
	}
	_, height := w.WindowSize()
	var middle []gui.View
	switch {
	case ch.Running, ch.Finished:
		middle = a.changeResults(c, ch)
	default:
		middle = a.changeQuestion(w, c, ch)
	}
	out := look.Button{ID: changeOut, Label: "Cancel", Do: a.leaveChange}
	buttons := []gui.View{look.Gap()}
	switch {
	case ch.Running:
		out.Label, out.Says = "Stop", "Stop: begin with no more of them"
	case ch.Finished:
		out.Label = "Close"
	}
	if ch.Running {
		buttons = append(buttons, look.Button{ID: changeID + "aside", Label: "Go on in the background", Do: a.putAside}.View(c))
	}
	buttons = append(buttons, out.View(c))
	if !ch.Running && !ch.Finished {
		do := look.Button{ID: changeID + "do", Label: ch.Verb(), Disabled: !ch.CanRun(), Do: a.runChange, On: true}
		do.Danger = ch.Op == services.BulkDelete
		buttons = append(buttons, do.View(c))
	}
	column := func(cfg gui.ContainerCfg, content ...gui.View) gui.View {
		cfg.Sizing, cfg.Padding, cfg.Spacing, cfg.SizeBorder, cfg.Content = gui.FillFit, gui.PaddingNone, look.DialogGap.Gap(), gui.NoBorder, content
		return gui.Column(cfg)
	}
	return column(gui.ContainerCfg{},
		wrappedStrong(ch.Title(), c.Fg, look.TextTitle.Set()),
		column(gui.ContainerCfg{ID: changeID + "body", MaxHeight: max(float32(height)-look.Px(170), look.Px(90)), Scrollable: true}, middle...),
		gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, Content: buttons}),
	)
}

// live is text that a screen reader says when it changes.
func live(id, text string, color gui.Color) gui.View {
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive,
		A11YCfg: gui.A11YCfg{A11YLabel: text}, Content: []gui.View{wrapped(text, color, look.TextBody.Set())},
	})
}

func (a *App) changeQuestion(w *gui.Window, c *look.Colors, ch *shell.Change) []gui.View {
	small, body := look.TextSmall.Set(), look.TextBody.Set()
	out := []gui.View{wrapped(ch.About(), c.Muted, body)}
	if sample := ch.Sample(); len(sample) > 0 {
		for i, s := range sample {
			sample[i] = look.Cut(w, s, small, false, insideDialog(w))
		}
		out = append(out, wrapped(strings.Join(sample, "\n"), c.Muted, small))
	}
	tick := func(id, label string, on bool, ink gui.Color, set func(bool)) gui.View {
		return gui.Checkbox(gui.CheckboxCfg{
			ID: changeID + id, Label: label, Selected: on, TextStyleLabel: look.PlainStyle(ink, body), Size: gui.SomeF(look.CheckSize.Px()), Radius: look.CheckRadius.Radius(), SizeBorder: look.CheckBorder.Border(),
			OnClick: func(ctx gui.EventCtx) {
				set(!on)
				ctx.Consume()
				ctx.Window.InvalidateLayout()
			},
		})
	}
	field := func(id, label, value string, set func(string)) gui.View {
		return a.input(changeID+id, label, value, set, a.runChange, func(gui.KeyCode, *gui.Window) bool { return false })
	}
	if ch.Owns() {
		out = append(out, a.propagation(c, ch)...)
	}
	text, busy := ch.Goes()
	if text != "" {
		ink := c.Fg
		if busy {
			ink = c.Muted
		}
		out = append(out, live(changeID+"goes", text, ink))
	}
	if why := ch.Wrong(); why != "" {
		return append(out, live(changeID+"wrong", why, c.Bad))
	}
	if why := ch.RefusedSome(); why != "" {
		out = append(out, live(changeID+"some", why, c.Bad))
	}
	switch ch.Op {
	case services.BulkDelete:
		if !ch.Set() {
			out = append(out, tick("force", "Force (grace period 0)", ch.Force, c.Fg, func(on bool) { ch.Force = on }))
		}
	case services.BulkScale:
		out = append(out, wrapped("Replicas", c.Fg, small), field("replicas", "Replicas", ch.Replicas, func(t string) { ch.Replicas = t }))
		if text := ch.Meanwhile(); text != "" {
			out = append(out, live(changeID+"meanwhile", text, c.Muted))
		}
	case services.BulkExpand:
		if !busy {
			if a.toSize && w.FocusID() == changeOut {
				w.QueueCommand(func(w *gui.Window) { w.SetFocus(changeID + "size") })
			}
			a.toSize = false
			if ch.Now != "" {
				out = append(out, wrapped("Current size: "+ch.Now, c.Muted, body))
			}
			out = append(out, wrapped("New size", c.Fg, small), field("size", "New size, e.g. 20Gi", ch.Size, func(t string) { ch.Size = t }))
		}
	case services.BulkRollback:
		out = append(out, a.revisions(w, c, ch)...)
	case services.BulkLabel, services.BulkAnnotate:
		out = append(out, wrapped("Add or update", c.Fg, small))
		for i := range ch.Pairs {
			out = append(out, gui.Row(gui.ContainerCfg{
				Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, Content: []gui.View{
					field(fmt.Sprint("key-", i), numbered("Key", i), ch.Pairs[i][0], func(t string) { ch.Pairs[i][0] = t }),
					field(fmt.Sprint("value-", i), numbered("Value", i), ch.Pairs[i][1], func(t string) { ch.Pairs[i][1] = t }),
				},
			}))
		}
		out = append(out,
			look.Button{ID: changeID + "more", Label: "One more", Do: func(w *gui.Window) {
				ch.Pairs = append(ch.Pairs, [2]string{})
				w.SetFocus(fmt.Sprint(changeID, "key-", len(ch.Pairs)-1))
			}}.View(c),
			wrapped("Remove", c.Fg, small),
			field("remove", "Keys to remove, separated by commas", ch.Remove, func(t string) { ch.Remove = t }),
		)
	}
	if text := ch.Warning(); text != "" {
		out = append(out, wrapped(text, c.Bad, body))
	}
	if typed := ch.Expected(); typed != "" {
		out = append(out, wrapped("Type "+typed+" to confirm", c.Fg, body), field("typed", "Type "+typed+" to confirm", ch.Typed, func(t string) { ch.Typed = t }))
	}
	if text := ch.ToTick(); text != "" {
		out = append(out, tick("understood", text, ch.Understood, c.Bad, func(on bool) { ch.Understood = on }))
	}
	return out
}

func numbered(what string, i int) string {
	if i == 0 {
		return what
	}
	return fmt.Sprint(what, " ", i+1)
}

// propagation is the choice of what becomes of the objects that these own.
func (a *App) propagation(c *look.Colors, ch *shell.Change) []gui.View {
	choices := []struct {
		is          metav1.DeletionPropagation
		label, text string
	}{
		{metav1.DeletePropagationBackground, "Background", "This is deleted at once, and what it owns after it."},
		{metav1.DeletePropagationForeground, "Foreground", "What it owns is deleted first; this stays until that is gone."},
		{metav1.DeletePropagationOrphan, "Orphan", "What it owns stays, without an owner."},
	}
	row := []gui.View{look.Small("What it owns", c.Fg)}
	text := ""
	for _, o := range choices {
		if ch.Propagation == o.is {
			text = o.text
		}
		row = append(row, look.Button{ID: changeID + strings.ToLower(o.label), Label: o.label, Says: o.label + ": " + o.text, On: ch.Propagation == o.is, Do: func(*gui.Window) { ch.Propagation = o.is }}.View(c))
	}
	return []gui.View{
		gui.Wrap(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: row}),
		wrapped(text, c.Muted, look.TextSmall.Set()),
	}
}

func (a *App) changeResults(c *look.Colors, ch *shell.Change) []gui.View {
	if ch.Err != nil {
		return []gui.View{live(changeID+"told", ch.Err.Error(), c.Bad)}
	}
	out := []gui.View{live(changeID+"told", ch.Progress(), c.Fg)}
	for _, p := range ch.Problems() {
		out = append(out, wrapped(p.Text, c.Bad, look.TextBody.Set()), wrapped(p.Objects, c.Muted, look.TextSmall.Set()))
	}
	return out
}

func wrappedStrong(s string, color gui.Color, size float32) gui.View {
	style := look.StrongStyle(color, size)
	return gui.Text(gui.TextCfg{Text: s, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})
}

// picksBar stands in place of the title of the list while something is picked:
// how much, and what can be done to it.
func (a *App) picksBar(c *look.Colors, l *shell.List, width float32) []gui.View {
	n := counted(l.Table.PickedCount(), "object")
	says := n + " selected"
	if l.Table.AllPicked() {
		says = "All " + n + " that match selected"
	}
	content := []gui.View{
		gui.Row(gui.ContainerCfg{
			ID: picksID + "count", Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive,
			A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{look.Strong(says, c.Fg, look.TextBody.Set())},
		}),
		look.Button{ID: picksID + "clear", Icon: gui.IconClose, Says: "Clear the selection", Bare: true, Do: func(*gui.Window) { l.Table.Unpick() }}.View(c),
	}
	why := a.sh.Locked(l.GVR)
	ops := shell.Ops(l.GVR)
	button := func(op shell.Op) gui.View {
		b := look.Button{ID: picksID + string(op.Do), Label: op.Label, Disabled: why != "" || !l.Table.PicksKnown(), Do: func(w *gui.Window) { a.ask(w, op.Do, l.Table.Picks()) }}
		if why != "" {
			b.Says = op.Label + ": not possible, " + why
		} else {
			b.Off = a.sh.RefusedPicks(string(op.Do))
		}
		return look.Tip(a.w, b.ID, b.Off, b.View(c))
	}
	content = append(content, button(ops[len(ops)-1]))
	if width < look.Px(narrowList) {
		return append(content, look.Button{ID: picksID + "more", Label: "More…", Says: "What else can be done", Do: a.list.OpenPicksMenu}.View(c))
	}
	for _, op := range ops[:len(ops)-1] {
		content = append(content, button(op))
	}
	if why != "" {
		content = append(content, look.Small("Not possible: "+why, c.Muted))
	}
	return content
}

// rowMenu is the menu of a row: of all picked ones, if it is one of them.
func (a *App) rowMenu(row realtime.ObjectKey) []gui.MenuItemCfg {
	l := a.sh.List()
	many := 0
	refused := func(action string) string { return a.sh.Refused(a.sh.Place().Context, action, l.GVR, row) }
	if l.Table.IsPicked(row.UID) {
		many, refused = l.Table.PickedCount(), a.sh.RefusedPicks
	}
	// offer is the line of an action, or of why the cluster does not let the user
	// do it. The menu stays as it was opened: a line that changes under the
	// pointer would be missed. What is found out later is told by the action.
	if n := a.list.Menus(); a.menuRefused.of != a.list || a.menuRefused.n != n {
		a.menuRefused.of, a.menuRefused.n, a.menuRefused.why = a.list, n, map[string]string{}
	}
	offer := func(action, id, label string) gui.MenuItemCfg {
		why, known := a.menuRefused.why[action]
		if !known {
			why = refused(action)
			a.menuRefused.why[action] = why
		}
		if why != "" {
			return gui.MenuSubtitle(label + ": " + why)
		}
		return gui.MenuItemText(id, label)
	}
	var items []gui.MenuItemCfg
	if many > 1 {
		items = append(items, gui.MenuSubtitle(counted(many, "object")+" selected"), gui.MenuItemText("names", "Copy the names"))
	} else {
		items = append(items,
			gui.MenuItemText("open", "Open"), gui.MenuItemText("yaml", "View YAML"), gui.MenuItemText("yaml-below", "View YAML in the bottom panel"))
		if own, ok := a.sh.OwnerOf(row); ok {
			items = append(items, gui.MenuItemText("owner", "Go to "+own.Kind+" "+look.CutMiddle(a.w, own.Name, look.TextBody.Set(), false, look.Px(260))))
		}
		if row.Namespace != "" && !slices.Equal(a.sh.Snapshot().Selected, []string{row.Namespace}) {
			items = append(items, gui.MenuItemText("namespace", "Show only namespace "+look.CutMiddle(a.w, row.Namespace, look.TextBody.Set(), false, look.Px(260))))
		}
		items = append(items, gui.MenuSeparator(),
			gui.MenuItemText("names", "Copy name"), gui.MenuItemText("copy-yaml", "Copy YAML"))
		if detail.LogsOf(l.GVR) != "" {
			items = append(items, gui.MenuSeparator(), offer("logs", "logs", "Logs in the bottom panel"))
		}
		if l.GVR == podsGVR {
			if of := logsOf(l.Table.Row(row.UID)); len(of) > 1 {
				items = append(items, gui.MenuSubmenu("containers", "Logs of a container", of))
			}
			if a.sh.ReadOnly() == "" {
				items = append(items, offer("exec", "terminal", "Terminal in the bottom panel"))
			} else {
				items = append(items, gui.MenuItemText("terminal", "Terminal in the bottom panel"))
			}
		}
	}
	if shell.CanForward(l.GVR) && many <= 1 {
		if off := a.sh.NoForwards(); off != "" {
			items = append(items, gui.MenuSubtitle("Forward Port…"))
		} else {
			items = append(items, offer(shell.Forward, shell.Forward, "Forward Port…"))
		}
	}
	why := a.sh.Locked(l.GVR)
	items = append(items, gui.MenuSeparator())
	if why != "" {
		items = append(items, gui.MenuSubtitle("Not possible: "+why))
	}
	if l.GVR == shell.Claims && many <= 1 {
		if why != "" {
			items = append(items, gui.MenuSubtitle("Browse Volume"))
		} else {
			items = append(items, offer(shell.Browse, shell.Browse, "Browse Volume"))
			if a.menuRefused.why[shell.Browse] == "" {
				items = append(items, gui.MenuItemText(browseWith, "Browse Volume With…"))
			}
		}
	}
	for _, op := range shell.Ops(l.GVR) {
		if op.Do == services.BulkDelete && why == "" {
			items = append(items, gui.MenuSeparator())
		}
		if why != "" {
			items = append(items, gui.MenuSubtitle(op.Label+"…"))
		} else {
			items = append(items, offer(string(op.Do), string(op.Do), op.Label+"…"))
		}
	}
	return append(items, a.menuItems(row)...)
}

// logsOfOne has no ":", as the toolkit would not take the line for one of the menu then.
const logsOfOne = "logs of "

// logsOf is a line of the menu for each container of a pod.
func logsOf(row *list.Row) (out []gui.MenuItemCfg) {
	if row == nil {
		return nil
	}
	known := map[string]bool{"": true} // go-gui panics at two lines of one ID
	for i := range row.Cells {
		for _, c := range row.Cells[i].Containers {
			if known[c.Name] {
				continue
			}
			known[c.Name] = true
			out = append(out, gui.MenuItemText(logsOfOne+c.Name, c.Name))
		}
	}
	return out
}

func (a *App) onRowMenu(w *gui.Window, what string, row realtime.ObjectKey) {
	l := a.sh.List()
	if l == nil || a.onPluginItem(w, what) {
		return
	}
	id := shell.ObjectID{GVR: l.GVR, Namespace: row.Namespace, Name: row.Name}
	ref := realtime.ObjectRef{Context: string(a.sh.Place().Context), GVR: l.GVR, Namespace: row.Namespace, Name: row.Name}
	if container, ok := strings.CutPrefix(what, logsOfOne); ok {
		a.showBelow(w, detail.Logs, ref, container)
		return
	}
	switch what {
	case "namespace":
		a.sh.SelectNamespaces(row.Namespace)
	case "logs":
		a.goBelow(w, a.logsBelow(w, ref))
	case "yaml-below":
		a.goBelow(w, a.yamlBelow(w, ref))
	case "terminal":
		a.showBelow(w, detail.Terminal, ref, "")
	case shell.Browse:
		a.browse(w, ref)
	case browseWith:
		a.browseWith(w, ref)
	case shell.Forward:
		a.forward(w, ref, 0)
	case "open":
		a.sh.OpenObject(id)
		a.sh.SetFull(true)
	case "owner":
		if own, ok := a.sh.OwnerOf(row); ok {
			a.sh.OpenObject(own.ID)
		}
	case "yaml":
		l.Table.SetOpened(row.UID)
		a.chosen[l.GVR] = detail.YAML
		a.sh.OpenObject(id)
		a.sh.SetFull(false)
		if a.page.has(detail.YAML) && a.page.on != detail.YAML {
			a.show(w, detail.YAML)
		}
	case "names":
		a.copyNames(w, l.ChosenWith(row))
	case "copy-yaml":
		a.sh.ReadYAML(id, func(text string) { w.SetClipboard(text) })
	default:
		a.ask(w, services.BulkOp(what), l.ChosenWith(row))
	}
}

func (a *App) copyNames(w *gui.Window, objects []realtime.ObjectKey) {
	if len(objects) == 0 {
		return
	}
	names := make([]string, len(objects))
	for i, k := range objects {
		names[i] = k.Name
	}
	w.SetClipboard(strings.Join(names, "\n"))
	a.sh.Say("Copied " + counted(len(names), "name"))
}
