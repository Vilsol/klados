package app

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// bad is a tab that panics on purpose.
type bad struct {
	noTab
	view func(*gui.Window) gui.View
}

func (b *bad) View(w *gui.Window) gui.View { return b.view(w) }

const mine = "# mine"

// busy is a user with a shell in the bottom panel and an edit that is not saved.
func busy(t *testing.T) (u *user, prod *uitest.Cluster, name string) {
	t.Helper()
	u, prod, name = operator(t)
	u.press("Alt+T")
	u.isAt("button", "Open bash in app")
	u.press("Enter")
	u.reads("terminal", "bash in app of pod "+name, "$")
	u.types("echo before")
	u.press("Enter")
	u.writes("\nbefore\n")
	u.press("Ctrl+Shift+M", "Alt+J")
	u.sees("group", "Bottom panel")
	u.press("Ctrl+Shift+M")
	u.client.choose(u.w, detail.YAML)
	u.isAt("textarea", "YAML of Pod "+name)
	u.press("Ctrl+E")
	u.sees("text", "Editing the version of…")
	u.press("Ctrl+Home")
	u.types(mine)
	u.press("Enter")
	return u, prod, name
}

// saves are without the shells, which are writes, too.
func saves(c *uitest.Cluster) (n int) {
	for _, w := range c.Writes() {
		if strings.HasPrefix(w, "PUT ") {
			n++
		}
	}
	return n
}

// goesOn checks that both are what they were.
func (u *user) goesOn(name string) {
	u.Helper()
	x := u.client.term.shells.Model.All()[0]
	testza.AssertFalse(u, x.Ended())
	shell := func() string {
		x.Term.SelectAll()
		defer x.Term.ClearSelection()
		return x.Term.SelectedText()
	}
	u.click("terminal", "bash in app of pod "+name)
	before := strings.Count(shell(), "\nalive\n")
	u.types("echo alive")
	u.press("Enter")
	u.until("the shell to answer", func() bool { return strings.Count(shell(), "\nalive\n") > before })
	u.press("Ctrl+Shift+M")
	testza.AssertTrue(u, u.client.yaml.Model.Unsaved())
	testza.AssertTrue(u, strings.HasPrefix(u.yaml(), mine), "what was typed")
}

// breaks shows a tab in the place of the logs, and goes back to the edit.
func (u *user) breaks(view func(*gui.Window) gui.View) *bad {
	b := &bad{view: view}
	u.client.page.open[detail.Logs] = b
	u.client.choose(u.w, detail.Logs)
	return b
}

func inBox(set func(*gui.ContainerCfg)) gui.View {
	cfg := gui.ContainerCfg{ID: "bad:box", Sizing: gui.FillFill, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "A good tab"}, Content: []gui.View{gui.Text(gui.TextCfg{Text: "good"})}}
	set(&cfg)
	return gui.Column(cfg)
}

type inside func(*gui.Window) gui.Layout

func (l inside) GenerateLayout(w *gui.Window) gui.Layout { return l(w) }

func TestAPanicInAViewCostsThatPart(t *testing.T) {
	count := caught.Expect(t)
	u, prod, name := busy(t)
	var broken bool
	panics := func() {
		if broken {
			panic("on purpose")
		}
	}
	for what, view := range map[string]func(*gui.Window) gui.View{
		"the view": func(*gui.Window) gui.View { panics(); return inBox(func(*gui.ContainerCfg) {}) },
		"a view in it": func(*gui.Window) gui.View {
			return inBox(func(cfg *gui.ContainerCfg) {
				cfg.Content = append(cfg.Content, inside(func(w *gui.Window) gui.Layout { panics(); return gui.Layout{} }))
			})
		},
		"the layout": func(*gui.Window) gui.View {
			return inBox(func(cfg *gui.ContainerCfg) { cfg.AmendLayout = func(gui.EventCtx) { panics() } })
		},
		"a canvas": func(*gui.Window) gui.View {
			return inBox(func(cfg *gui.ContainerCfg) {
				cfg.Content = append(cfg.Content, gui.DrawCanvas(gui.DrawCanvasCfg{ID: "bad:canvas", Width: 50, Height: 50, Version: uint64(count()), OnDraw: func(*gui.DrawContext) { panics() }}))
			})
		},
	} {
		t.Log(what)
		broken = true
		before := count()
		u.breaks(view)
		u.sees("group", "Klados failed to show this tab…")
		u.sees("grid", "Pods") // the list beside it, and what is around both
		u.sees("tab", "YAML")
		u.settle()
		caughtThen := count()
		testza.AssertTrue(t, caughtThen > before && caughtThen <= before+3, "%d panics", caughtThen-before)
		for range 5 {
			u.w.InvalidateLayout()
			u.settle()
		}
		testza.AssertEqual(t, caughtThen, count(), "a part that fails is not drawn again")

		broken = false
		u.click("button", "Open it again")
		u.sees("group", "A good tab")
		u.client.choose(u.w, detail.YAML)
		u.goesOn(name)
	}
	u.client.choose(u.w, detail.YAML)
	u.isAt("textarea", "YAML of Pod "+name)
	u.press("Ctrl+S")
	u.sees("text", "Saved at…")
	testza.AssertEqual(t, 1, saves(prod))
}

func TestAPanicInAnEventCostsThatEvent(t *testing.T) {
	count := caught.Expect(t)
	u, _, name := busy(t)
	clicks := 0
	u.breaks(func(*gui.Window) gui.View {
		return inBox(func(cfg *gui.ContainerCfg) {
			cfg.Content = append(cfg.Content,
				look.Button{ID: "bad:click", Label: "Panic", Do: func(*gui.Window) { clicks++; panic("on purpose") }}.View(look.Current()),
				look.Button{ID: "bad:later", Label: "Panic later", Do: func(w *gui.Window) {
					w.QueueCommand(func(*gui.Window) { panic("on purpose") })
					w.QueueCommand(func(*gui.Window) { clicks += 10 })
				}}.View(look.Current()),
				look.Button{ID: "bad:drag", Label: "Panic while dragging", Do: func(w *gui.Window) {
					w.MouseLock(gui.MouseLockCfg{MouseMove: func(gui.EventCtx) { panic("on purpose") }})
				}}.View(look.Current()))
		})
	})
	u.click("button", "Panic")
	u.sees("group", "Klados failed at something in this tab…")
	u.sees("group", "A good tab")
	u.click("button", "Panic")
	testza.AssertEqual(t, 2, clicks)
	testza.AssertEqual(t, 2, count())
	toasts := 0
	for _, h := range u.look() {
		if h.role == "group" && strings.HasPrefix(h.Label, "Klados failed at") {
			toasts++
		}
	}
	testza.AssertEqual(t, 1, toasts, "the same is said once")

	u.click("button", "Panic later")
	u.sees("group", "Klados failed at something. …")
	testza.AssertEqual(t, 12, clicks, "what was queued after it runs")

	u.click("button", "Panic while dragging")
	for range 5 {
		u.point("group", "A good tab")
	}
	testza.AssertEqual(t, 4, count(), "the next move of the mouse does not come to the same")
	u.client.choose(u.w, detail.YAML)
	u.goesOn(name)
}

// What was typed in the very part that fails can be copied, and is in the one that is
// made anew.
func TestAnEditorThatFailsKeepsItsText(t *testing.T) {
	caught.Expect(t)
	u, prod, name := busy(t)
	u.client.yaml.Model.Session.HL = nil
	u.w.InvalidateLayout()
	u.sees("group", "Klados failed to show the YAML…")
	u.click("button", "Copy what you typed")
	testza.AssertTrue(t, strings.HasPrefix(u.desk.clipboard, mine))
	u.click("button", "Open it again")
	u.click("textarea", "YAML of Pod "+name)
	u.press("Ctrl+Home")
	u.types("# and more")
	u.press("Enter")
	testza.AssertTrue(t, strings.HasPrefix(u.yaml(), "# and more\n"+mine), u.yaml()[:40])
	u.press("Ctrl+S")
	u.sees("text", "Saved at…")
	testza.AssertEqual(t, 1, saves(prod))
}

func TestAPanicInAnotherWindowStaysThere(t *testing.T) {
	count := caught.Expect(t)
	u, _, name := busy(t)
	u.client.goBelow(u.w, u.client.logsBelow(u.w, u.client.page.o.Ref))
	u.press("Alt+W")
	p := u.opened()
	tab := u.client.popped[0].t
	logs := tab.tab
	tab.tab = &bad{view: func(*gui.Window) gui.View { panic("on purpose") }}
	p.w.InvalidateLayout()
	p.sees("group", "Klados failed to show this tab…")
	testza.AssertEqual(t, 1, count())
	u.settle()
	u.sees("grid", "Pods")
	tab.tab = logs
	p.click("button", "Put it back into the bottom panel")
	p.shut()
	u.client.goBelow(u.w, u.client.allBelow()[0])
	u.goesOn(name)
}

// Without anything that can be drawn there are still a way to the texts, and one back.
func TestAWindowThatFailsInAll(t *testing.T) {
	caught.Expect(t)
	u, _, name := busy(t)
	sh := u.client.sh
	u.client.sh = nil
	u.w.InvalidateLayout()
	u.sees("group", "Klados cannot draw this window…")
	u.client.sh = sh
	u.click("button", "Copy your YAML of "+name)
	testza.AssertTrue(t, strings.HasPrefix(u.desk.clipboard, mine))
	u.click("button", "Draw it again")
	u.sees("grid", "Pods")
	u.goesOn(name)
}

// What fails on another goroutine for the window is told in it.
func TestAPanicBehindTheWindow(t *testing.T) {
	caught.Expect(t)
	u, _, name := busy(t)
	go func() {
		defer caught.Panic(u.client.ctx, "reading a test", nil)
		panic("on purpose")
	}()
	u.sees("group", "Klados failed at reading a test…")
	u.goesOn(name)
}

func TestAWindowClosesThoughClosingFails(t *testing.T) {
	caught.Expect(t)
	u, _, _ := busy(t)
	u.client.doing = append(u.client.doing, nil) // which quit asks
	gui.DispatchCloseRequest(u.w)
	u.sees("group", "Klados failed at closing…")
	testza.AssertFalse(t, u.w.CloseRequested())
	gui.DispatchCloseRequest(u.w)
	u.until("the window to close", u.w.CloseRequested)
}

// How it looks (NATIVE_SCREENSHOTS).
func TestScreensOfWhatFailed(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for _, theme := range []string{"dark", "light"} {
		for _, width := range []int{1280, 700} {
			t.Run(fmt.Sprint(theme, width), func(t *testing.T) {
				caught.Expect(t)
				u, _, _ := busy(t)
				u.client.setTheme(u.w, theme)
				u.client.resize(width, 800)
				u.client.yaml.Model.Session.HL = nil
				u.client.net.tell(nil, "Klados failed at something in the list", "Open it again", func() {})
				u.w.InvalidateLayout()
				u.sees("group", "Klados failed to show the YAML…")
				u.client.shot(fmt.Sprint("failed-part-", theme, "-", width), 1)

				sh := u.client.sh
				u.client.sh = nil
				u.w.InvalidateLayout()
				u.sees("group", "Klados cannot draw this window…")
				u.client.shot(fmt.Sprint("failed-window-", theme, "-", width), 1)
				u.client.sh = sh
			})
		}
	}
}

// One that fails only beside others, as at the size that it has then, is found all the
// same, and nothing else is given up.
func TestAPartThatFailsAtOneSize(t *testing.T) {
	caught.Expect(t)
	u, _, name := busy(t)
	var most, height float32
	u.breaks(func(*gui.Window) gui.View {
		return inBox(func(cfg *gui.ContainerCfg) {
			cfg.AmendLayout = func(ctx gui.EventCtx) {
				if height = ctx.Layout.Shape.Height; height <= most {
					panic("on purpose")
				}
			}
		})
	})
	u.sees("group", "A good tab")
	most = height
	u.w.InvalidateLayout()
	u.sees("group", "Klados failed to show this tab…")
	u.sees("grid", "Pods")
	u.sees("link", "Connection: …") // of the status bar
	u.misses("group", "Klados cannot draw this window…")
	most = 0
	u.click("button", "Open it again")
	u.sees("group", "A good tab")
	u.client.choose(u.w, detail.YAML)
	u.goesOn(name)
}

// One that fails now and then does not have the window go blank for ever.
func TestAPartThatFailsInTurns(t *testing.T) {
	count := caught.Expect(t)
	u, _, name := busy(t)
	drawn := 0
	u.breaks(func(*gui.Window) gui.View {
		return inBox(func(cfg *gui.ContainerCfg) {
			cfg.AmendLayout = func(gui.EventCtx) {
				if drawn++; drawn%5 == 0 {
					panic("on purpose")
				}
			}
		})
	})
	for range 200 {
		u.w.InvalidateLayout()
		u.settle()
	}
	testza.AssertTrue(t, count() < 20, "%d panics", count())
	u.sees("group", "Klados failed to show this tab…")
	u.sees("grid", "Pods")
	u.client.choose(u.w, detail.YAML)
	u.goesOn(name)
}

// What was typed into a form can be copied while klados fails at showing it, and is in it
// once that is over.
func TestAFormThatFailsKeepsWhatWasEntered(t *testing.T) {
	caught.Expect(t)
	u, _ := templated(t, true, dialogTab)
	u.click("textbox", "Aside")
	u.types("abc")
	shown := u.client.page.open[u.client.page.on].(*panelTab)
	p := shown.p
	shown.p = nil
	u.w.InvalidateLayout()
	u.sees("group", "Klados failed to show this tab…")
	shown.p = p
	u.w.InvalidateLayout()
	u.click("button", "Copy what you typed")
	testza.AssertEqual(t, "Aside: abc", u.desk.clipboard)
	u.click("button", "Open it again")
	u.sees("text", "abc")

	// So can what is in a dialog.
	u.click("button", "Annotate")
	u.isAt("textbox", "Text")
	u.types("hello")
	net := u.client.net
	net.breaks(net.drawn[slices.IndexFunc(net.drawn, func(p *part) bool { return p.name == "this dialog" })])
	u.sees("group", "Klados failed to show this dialog…")
	u.click("button", "Copy what you typed")
	testza.AssertEqual(t, "Text: hello", u.desk.clipboard)
	u.click("button", "Open it again")
	u.sees("text", "hello")
}
