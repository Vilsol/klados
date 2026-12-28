package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/desktop/portal"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/visible"
)

// clusterList is what the list of clusters keeps.
type clusterList struct {
	filter string
	at     shell.Cursor
	on     string // the ID of its row
	// order and favorites are those of the session, once read.
	read      bool
	order     string
	favorites []string
	// table has the columns, nil until they are read.
	table *list.Table
	// problems are shown if they are open, or, before the user said, if there is
	// one with a file.
	problems, said bool
}

func (a *App) readClusterList() {
	if l := &a.clusters; !l.read {
		l.read = true
		a.svc.Session.Read(func(s *session.Session) { l.order, l.favorites = s.ContextOrder, slices.Clone(s.FavoriteContexts) })
		if l.order == "" && a.clusterTable().Sort().ColumnID != "" {
			l.order = shell.ByColumn // that of config.json
		}
	}
}

func (a *App) toggleCluster(id cluster.ContextID) {
	l := &a.clusters
	if i := slices.Index(l.favorites, string(id)); i >= 0 {
		l.favorites = slices.Delete(slices.Clone(l.favorites), i, i+1)
	} else {
		l.favorites = append(slices.Clone(l.favorites), string(id))
	}
	kept := l.favorites
	a.svc.Session.Update(func(s *session.Session) { s.FavoriteContexts = kept })
}

func (a *App) orderClusters(w *gui.Window) {
	var all []shell.Command
	for _, o := range [][2]string{{shell.ByName, "By name"}, {shell.ByState, "The connected ones first"}, {shell.ByFile, "As in the kubeconfigs"}} {
		all = append(all, shell.Command{Title: o[1], Do: func() {
			a.setClusterOrder(o[0])
		}})
	}
	p := a.sh.OpenChoice(all)
	p.Says = "Order of the clusters. The favourites come first"
	a.openOverlay(w, overlay{kind: overPalette, palette: p})
}

// clusterMenu has the user choose what to do with a cluster of the list.
func (a *App) clusterMenu(w *gui.Window, kc cluster.KubeContext) {
	var all []shell.Command
	add := func(title, detail string, do func()) {
		all = append(all, shell.Command{Title: title, Detail: detail, Do: do})
	}
	add("Open", "", func() { a.sh.OpenCluster(kc.ID) })
	if shell.ConnectionOf(kc).Up {
		add("Disconnect", "", func() { a.sh.Store.Disconnect(kc.ID) })
	} else {
		add("Connect", "", func() { a.sh.Store.Connect(kc.ID) })
	}
	if slices.Contains(a.clusters.favorites, string(kc.ID)) {
		add("No longer a favourite", "", func() { a.toggleCluster(kc.ID) })
	} else {
		add("Make it a favourite", "", func() { a.toggleCluster(kc.ID) })
	}
	add("Its settings", "", func() { a.openSettings(kc.ID, "") })
	if a.b.OwnKubeconfig(kc.SourcePath) {
		add("Remove its kubeconfig…", home(kc.SourcePath), func() { a.removeKubeconfig(w, kc.SourcePath) })
	}
	p := a.sh.OpenChoice(all)
	p.Says, p.Text = "What to do with "+kc.DisplayName, "From "+home(kc.SourcePath)
	a.openOverlay(w, overlay{kind: overPalette, palette: p})
}

// home is a path with ~ for the home directory.
func home(path string) string {
	dir, err := os.UserHomeDir()
	if rest, ok := strings.CutPrefix(path, dir+string(filepath.Separator)); err == nil && ok {
		return "~" + string(filepath.Separator) + rest
	}
	return path
}

func (a *App) removeKubeconfig(w *gui.Window, path string) {
	a.b.PreviewKubeconfigRemoval(a.ctx, path, func(text string) {
		a.asks(w, &question{title: "Remove the kubeconfig?", text: text, keep: "Keep it", lose: "Remove", done: func(lose bool) {
			if !lose {
				return
			}
			a.b.RemoveKubeconfig(a.ctx, path, func(err error) {
				if _, kept := errors.AsType[*services.KeptCopyError](err); kept {
					a.tell(w, "error", "The copy of the kubeconfig is still there", err.Error())
					return
				}
				if err != nil {
					a.tell(w, "error", "The kubeconfig was not removed", err.Error())
					return
				}
				a.sh.Say("Removed the kubeconfig")
			})
		}})
	})
}

// deleteCopy asks before it deletes a copy that klados left behind: it may be the only one.
func (a *App) deleteCopy(w *gui.Window, path string) {
	a.asks(w, &question{title: "Delete the copy?", text: home(path) + " is deleted for good, with its credentials. The file that you imported it from is not touched.", keep: "Keep it", lose: "Delete", done: func(lose bool) {
		if !lose {
			return
		}
		a.b.DeleteKubeconfigCopy(a.ctx, path, func(err error) {
			if err != nil {
				a.tell(w, "error", "The copy was not deleted", err.Error())
				return
			}
			a.sh.Say("Deleted the copy")
		})
	}})
}

// newFile is a kubeconfig that is added in a dialog.
type newFile struct {
	// paste: its text, and not a file.
	paste      bool
	path, text string
	// leave: klados reads the file where it is, and makes no copy.
	leave bool
	busy  bool
	wrong string
}

const mostOfAKubeconfig = 4 << 20

func (a *App) addKubeconfig(w *gui.Window) {
	f := &newFile{}
	a.openSheet(w, &sheet{title: "Add a kubeconfig", submit: func() func(*gui.Window) {
		if f.busy || (f.paste && strings.TrimSpace(f.text) == "") || (!f.paste && f.path == "") {
			return nil
		}
		return func(w *gui.Window) { a.sendKubeconfig(w, f) }
	}, view: func(w *gui.Window, c *look.Colors) []gui.View { return a.addedView(w, c, f) }}, sheetID+"path")
}

func (a *App) addedView(w *gui.Window, c *look.Colors, f *newFile) []gui.View {
	way := func(id, label string, on bool, do func(*gui.Window)) gui.View {
		return look.Button{ID: sheetID + id, Label: label, On: on, Do: do}.View(c)
	}
	out := []gui.View{choices(
		way("file", "A file", !f.paste, func(w *gui.Window) {
			f.paste, f.wrong = false, ""
			w.SetFocus(sheetID + "path")
		}),
		way("paste", "Paste it", f.paste, func(w *gui.Window) {
			f.paste, f.wrong = true, ""
			w.SetFocus(sheetID + "text")
		}),
	)}
	if f.paste {
		out = append(out, look.Small("Kubeconfig", c.Muted), a.manyLines(sheetID+"text", "Kubeconfig", "apiVersion: v1…", f.text, 10, func(t string) { f.text, f.wrong = t, "" }),
			wrapped("Klados keeps a copy that only you can read. One that has all of an older copy takes its place.", c.Muted, look.TextSmall.Set()))
	} else {
		out = append(out, a.fieldOf(w, "path", "File", "~/Downloads/kubeconfig.yaml", f.path, "", func(t string) { f.path, f.wrong = strings.TrimSpace(t), "" }),
			choices(
				look.Button{ID: sheetID + "browse", Label: "Choose a file…", Do: func(w *gui.Window) { a.pickKubeconfig(w, f) }}.View(c),
				way("copy", "Keep a copy", !f.leave, func(*gui.Window) { f.leave = false }),
				way("leave", "Read it where it is", f.leave, func(*gui.Window) { f.leave = true }),
			),
			wrapped(map[bool]string{false: "Klados keeps a copy that only you can read. What changes in the file later does not reach it.", true: "What changes in the file reaches klados. Its contexts go with it."}[f.leave], c.Muted, look.TextSmall.Set()))
	}
	if f.wrong != "" {
		out = append(out, live(sheetID+"wrong", f.wrong, c.Bad))
	}
	do := a.sheet.submit()
	return append(out, wrapped("Only this client has it. The desktop app has a list of its own.", c.Muted, look.TextSmall.Set()), buttons(
		look.Button{ID: sheetID + "cancel", Label: "Cancel", Do: a.closeSheet}.View(c),
		look.Button{ID: sheetID + "add", Label: "Add", Says: "Add the kubeconfig", On: true, Disabled: do == nil, Do: func(w *gui.Window) { do(w) }}.View(c),
	))
}

// manyLines is a text of several lines to type or paste into.
func (a *App) manyLines(id, says, hint, value string, lines int, typed func(string)) gui.View {
	c := look.Current()
	text := gui.CurrentTheme().TextStyleCodeSmall
	text.Size, text.Color = look.Size(look.CodeText.Set()), c.Fg
	faint := text
	faint.Color = c.Muted
	return gui.Input(gui.InputCfg{
		ID: id, Text: value, Placeholder: hint, Mode: gui.InputMultiline, Scrollable: true, Sizing: gui.FillFixed, Height: float32(lines)*look.CodeText.Px()*1.35 + 2*look.FieldPadY.Px(),
		A11YCfg: gui.A11YCfg{A11YLabel: says}, TextStyle: text, PlaceholderStyle: faint, Padding: look.Pad(look.FieldPadY, look.FieldPadX), Radius: look.FieldRadius.Radius(), SizeBorder: look.FieldBorder.Border(),
		Colors: gui.ColorSet{Base: c.Bg, Border: c.Border, BorderFocus: c.Accent},
		OnTextChanged: func(t string, ctx gui.EventCtx) {
			typed(t)
			ctx.Window.InvalidateLayout()
		},
	})
}

// pickKubeconfig has the user choose a file, as for a manifest.
func (a *App) pickKubeconfig(w *gui.Window, f *newFile) {
	go func() {
		defer caught.Panic(a.ctx, "choosing a file", nil)
		path, err := portal.OpenFile(a.ctx, "Choose a kubeconfig", portal.Filter{Name: "All files", Patterns: []string{"*"}})
		w.QueueCommand(func(w *gui.Window) {
			switch {
			case errors.Is(err, portal.ErrUnavailable):
				f.wrong = "There is no dialog for files here: type where it is"
			case err != nil:
				f.wrong = "No file was chosen: " + err.Error()
			case path != "":
				f.path, f.wrong = path, ""
			}
			w.InvalidateLayout()
		})
	}()
}

// sendKubeconfig adds it. What is in it is in no message and no log.
func (a *App) sendKubeconfig(w *gui.Window, f *newFile) {
	f.busy, f.wrong = true, ""
	add := func(from backend.NewKubeconfig) {
		a.b.AddKubeconfig(a.ctx, from, func(n int, err error) {
			f.busy = false
			if err != nil {
				f.wrong = err.Error()
				w.InvalidateLayout()
				return
			}
			a.closeSheet(w)
			switch n {
			case 0:
				a.sh.Say("Added the kubeconfig. It has no new context")
			default:
				a.sh.Say("Added " + counted(n, "context"))
			}
		})
	}
	if f.paste {
		add(backend.NewKubeconfig{Text: strings.TrimSpace(f.text) + "\n"})
		return
	}
	path := f.path
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if dir, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(dir, rest)
		}
	}
	switch {
	case !filepath.IsAbs(path):
		f.busy, f.wrong = false, "Say all of where it is, from the / or ~/"
	case f.leave:
		add(backend.NewKubeconfig{Path: path})
	default:
		go func() {
			data, err := readFile(path, mostOfAKubeconfig)
			if err == nil && len(data) > mostOfAKubeconfig {
				err = errors.New("it is too large for a kubeconfig")
			}
			w.QueueCommand(func(w *gui.Window) {
				if err != nil {
					f.busy, f.wrong = false, "The file was not read: "+err.Error()
					w.InvalidateLayout()
					return
				}
				add(backend.NewKubeconfig{Text: string(data)})
			})
		}()
	}
}

// issues are the problems with the kubeconfigs, and what is kept under names of
// contexts, with what the user can do about the latter.
func (a *App) issues(w *gui.Window, c *look.Colors) gui.View {
	snap := a.sh.Snapshot()
	var out []gui.View
	for i, e := range snap.Issues.Errors {
		what := home(e.Path)
		if e.Context != "" {
			what += ", context " + e.Context
		}
		out = append(out, a.note("clusters:error-"+strconv.Itoa(i), what+": "+e.Error, c.Tones[5], c))
	}
	for _, p := range snap.Issues.Parked {
		name := visible.Name(p.Name)
		text := "Kept for " + name + ", from before contexts had ids: " + shell.Kept(p) + ". " + p.Reason + " It applies to no context."
		if p.ReadOnly {
			text += " Until then every context called " + name + " is read-only."
		}
		var do []gui.View
		contexts := slices.Clone(p.Contexts)
		slices.SortStableFunc(contexts, func(x, _ services.ParkedTarget) int {
			if p.Target != nil && x.ID == p.Target.ID {
				return -1 // it was kept for this one
			}
			return 0
		})
		for _, to := range contexts {
			do = append(do, look.Button{ID: "clusters:apply-" + to.ID, Label: "Apply to " + to.DisplayName + "…", Do: func(w *gui.Window) { a.decide(w, p.Name, to) }}.View(c))
		}
		do = append(do, look.Button{ID: "clusters:discard-" + p.Name, Label: "Discard…", Says: "Discard what is kept for " + name, Danger: true, Outlined: true, Do: func(w *gui.Window) { a.decide(w, p.Name, services.ParkedTarget{}) }}.View(c))
		out = append(out, a.note("clusters:kept-"+p.Name, text, c.Tones[4], c, choices(do...)))
	}
	if text := snap.Issues.TLSNotice; text != "" {
		out = append(out, a.note("clusters:tls-notice", text, c.Tones[4], c, choices(look.Button{ID: "clusters:tls-read", Label: "Understood", Do: func(*gui.Window) { a.b.DismissTLSNotice() }}.View(c))))
	}
	for _, l := range snap.Issues.Left {
		text := "Klados keeps a copy of a kubeconfig that it does not use any more. It has credentials. " + home(l.Path)
		if len(l.Contexts) > 0 {
			text += " (contexts: " + strings.Join(l.Contexts, ", ") + ")"
		}
		id := filepath.Base(l.Path)
		out = append(out, a.note("clusters:left-"+id, text, c.Tones[4], c, choices(look.Button{ID: "clusters:delete-" + id, Label: "Delete…", Says: "Delete the copy " + id, Danger: true, Outlined: true, Do: func(w *gui.Window) { a.deleteCopy(w, l.Path) }}.View(c))))
	}
	for i, m := range snap.Issues.Merged {
		out = append(out, a.note("clusters:merged-"+strconv.Itoa(i), m.Text, c.Tones[1], c))
	}
	_, height := w.WindowSize()
	return gui.Column(gui.ContainerCfg{
		ID: "clusters:problems", Focusable: true, Sizing: gui.FillFit, MaxHeight: float32(height) * 0.4, Scrollable: true, Padding: gui.NewPadding(0, 0, look.SpaceS.Px(), 0), Spacing: gui.NoSpacing,
		SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Problems with the kubeconfigs"}, Content: out,
	})
}

// decide says what applying what is kept under a name to a context would do, or,
// without one, discarding it, and does it then.
func (a *App) decide(w *gui.Window, name string, to services.ParkedTarget) {
	into := cluster.ContextID(to.ID)
	a.b.PreviewKept(a.ctx, name, into, func(does services.MergeSummary, err error) {
		if err != nil {
			a.tell(w, "error", "What is kept for "+name+" could not be read", err.Error())
			return
		}
		q := &question{title: "Apply what is kept for " + name + " to " + to.DisplayName + "?", keep: "Cancel", lose: "Apply", harmless: len(does.Writable) == 0}
		if into == "" {
			q.title, q.lose, q.harmless = "Discard what is kept for "+name+"?", "Discard", false
		}
		q.text = does.Text + " This holds in this preview alone, also after a restart. config.json stays as it is: the desktop app asks for itself."
		q.done = func(yes bool) {
			if yes {
				a.b.DecideKept(a.ctx, name, into, func(err error) {
					if err != nil {
						a.tell(w, "error", "What is kept for "+name+" stays", err.Error())
					}
					a.dress(w)
					a.redraw()
				})
			}
		}
		a.asks(w, q)
	})
}

func (a *App) issueCount() int {
	issues := a.sh.Snapshot().Issues
	n := len(issues.Errors) + len(issues.Parked) + len(issues.Left)
	if issues.TLSNotice != "" {
		n++
	}
	return n
}

func (a *App) problemsShown() bool {
	if a.clusters.said {
		return a.clusters.problems
	}
	issues := a.sh.Snapshot().Issues
	return len(issues.Errors) > 0 || issues.TLSNotice != ""
}
