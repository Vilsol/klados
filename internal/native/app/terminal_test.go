package app

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/fakecluster/podexec"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func few() map[string]synthetic.Config {
	return map[string]synthetic.Config{"prod": uitest.Pods(3), "staging": uitest.Pods(7)}
}

// operator is a user who may change the cluster, at the first of its pods.
func operator(t *testing.T) (*user, *uitest.Cluster, string) {
	u, prod := writer(t, few())
	prod.SetPod(t, 0, func(*corev1.Pod) {})
	_, name := prod.Pod(0)
	u.click("item", name)
	u.sees("group", "Overview of Pod "+name)
	return u, prod, name
}

// shellText is all that the terminal on screen has.
func (u *user) shellText() string {
	x := u.client.term.view.Model.Shown()
	if x == nil {
		return "" // it is on its way
	}
	x.Term.SelectAll()
	defer x.Term.ClearSelection()
	return x.Term.SelectedText()
}

func (u *user) writes(text string) {
	u.Helper()
	u.until(fmt.Sprintf("%q in the terminal", text), func() bool { return strings.Contains(u.shellText(), text) })
}

// Everything about a shell without a mouse: open it, type, leave it, come back,
// end it and open another one.
func TestShellByKeyboard(t *testing.T) {
	u, prod, name := operator(t)
	bash := "bash in app of pod " + name
	u.press("Alt+T")
	u.reads("terminal", bash, "app@"+name+":/$")
	u.isAt("terminal", bash)
	u.sees("group", "The shell gets all keys. Ctrl+Shift+M, then Tab: leave it")

	// Whatever else klados does with a key, here it is the shell's.
	got := make(chan string, 1)
	u.types("echo a/b?")
	u.reads("terminal", bash, "$ echo a/b?")
	u.press("Enter")
	u.writes("\na/b?\n")
	prod.Shells.Run(func(s *podexec.Shell) int {
		_, _ = s.Out.Write([]byte("ready"))
		all := make([]byte, len("\x0b\x02\x05\x11\x1b\x1b[17~\t\x1b[1;3D"))
		_, _ = io.ReadFull(s.In, all)
		got <- string(all)
		return 0
	})
	u.press("Ctrl+Shift+M", "Tab")
	u.misses("group", "The shell gets all keys. Ctrl+Shift+M, then Tab: leave it")
	u.click("button", "Open another shell in app")
	second := "bash in app, 2 of pod " + name
	u.reads("terminal", second, "ready")
	u.isAt("terminal", second)
	u.press("Ctrl+K", "Ctrl+B", "Ctrl+E", "Ctrl+Q", "Escape", "F6", "Tab", "Alt+Left")
	testza.AssertEqual(t, "\x0b\x02\x05\x11\x1b\x1b[17~\t\x1b[1;3D", <-got)
	u.sees("group", "The shell has ended")
	u.reads("terminal", second, "The shell has ended. ready")

	// It is over, so klados has its keys again.
	u.press("Alt+S")
	u.isAt("textbox", "Go to a shell")
	u.sees("item", "bash in app, 2, Ended "+name+", prod")
	u.types("open")
	u.press("Escape", "Alt+S", "Enter")
	u.isAt("terminal", bash)
	u.press("Ctrl+Shift+M")
	u.sees("group", "Tab leaves the terminal now, and Klados has its keys. Ctrl+Shift+M: back to the shell")
	u.press("Alt+T")
	u.sees("group", "The shell gets all keys. Ctrl+Shift+M, then Tab: leave it")
	u.press("Ctrl+Shift+M", "Alt+L")
	u.isAt("textarea", "Log of pod "+name)
	u.press("Alt+T")
	u.isAt("terminal", bash)
	u.types("exit 3")
	u.press("Enter")
	u.sees("group", "The shell has ended with exit code 3")
	u.misses("link", "1 shell open. Go to one")
	prod.Shells.Run(podexec.Demo)
	u.click("button", "Open it again")
	u.isAt("terminal", "bash in app, 3 of pod "+name)
	u.types("size")
	u.press("Enter")
	cols, rows := u.client.term.view.Model.Shown().Term.Size()
	u.writes(fmt.Sprintf("\n%d %d\n", rows, cols))
}

// A tab that was left before it got the keyboard does not take it from the next one.
func TestTheKeyboardIsWithTheLastTab(t *testing.T) {
	u, _, name := operator(t)
	for range 2 {
		u.client.choose(u.w, detail.Logs)
		for u.client.entering { // the log gets it after this frame
			u.w.FrameFn()
		}
		u.press("Alt+T")
		u.isAt("terminal", "bash in app of pod "+name)
		u.press("Ctrl+Shift+M")
	}
}

// A shell opens for who asks for the terminal, and not because it is still the tab of
// the next object, or one on the way through the tabs.
func TestAShellOpensForWhoAsks(t *testing.T) {
	u, prod, name := operator(t)
	until := "Nothing runs in the pod until you open a shell. What you do there changes the container."
	u.press("Ctrl+PageDown", "Ctrl+PageDown")
	u.sees("group", until)
	u.isAt("button", "Open a shell in app")
	u.click("tab", "Terminal")
	u.reads("terminal", "bash in app of pod "+name, "$")
	u.isAt("terminal", "bash in app of pod "+name)

	u.press("Ctrl+Shift+M", "F6", "F6")
	u.isAt("grid", "Pods")
	rows := u.items()
	u.press("Up", "Enter")
	u.sees("group", "Pod "+rows[1])
	u.sees("group", until)
	testza.AssertEqual(t, []string{"sh"}, prod.Shells.Tried(), "nothing was opened on the way")
	u.press("Alt+T")
	u.isAt("terminal", "bash in app of pod "+rows[1])

	u.click("button", "Container: app")
	u.click("menuitem", "sidecar")
	u.isAt("terminal", "bash in sidecar of pod "+rows[1])
	u.click("button", "Container: sidecar")
	u.click("menuitem", "app")
	u.isAt("terminal", "bash in app of pod "+rows[1])
	testza.AssertEqual(t, 3, prod.Shells.Running(), "it was there")

	u.clickWith(gui.MouseRight, "item", rows[0])
	u.click("menuitem", "Terminal in the bottom panel")
	u.isAt("terminal", "bash in app of pod "+rows[0])
}

// What there is to see and to say while a shell is looked for, once it is there, and if
// there is none.
func TestNoShellInTheContainer(t *testing.T) {
	u, prod, name := operator(t)
	pictures := func(of string) {
		for _, theme := range []gui.Theme{look.ThemeDark, look.ThemeLight} {
			u.client.w.SetTheme(theme)
			for _, width := range []int{1280, 700} {
				u.client.resize(width, 800)
				u.client.shot(fmt.Sprintf("terminal-%s-%s-%d", of, theme.Name, width), 1)
			}
		}
	}
	prod.Shells.Image("sh")
	held, release := prod.Hold(func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/exec") })
	u.press("Alt+T")
	u.until("the request for a shell", func() bool { return len(held) > 0 }) // which a frame sends
	u.sees("group", "Opening a shell in app…")
	pictures("connecting")
	release()
	u.reads("terminal", "sh in app of pod "+name, "$")
	pictures("connected")
	u.press("Ctrl+Shift+M")
	u.click("button", "Close sh in app")
	prod.Shells.Image()
	none := "No shell could be opened: app has no shell in it (klados looked for zsh, bash, ash and sh)"
	u.click("tab", "Terminal")
	u.sees("group", none)
	u.sees("button", "Open it again")
	pictures("without")
	u.click("button", "Shell: zsh")
	u.click("button", "Open another shell in app: zsh")
	u.sees("group", "No shell could be opened: app seems not to have zsh")
	prod.Shells.Image("sh")
	u.click("button", "Open another one instead")
	u.isAt("terminal", "sh in app of pod "+name)
}

// Shells run on while the user is elsewhere, and are told of there.
func TestShellsOutliveTheirTab(t *testing.T) {
	u, prod, name := operator(t)
	u.click("tab", "Terminal")
	u.reads("terminal", "bash in app of pod "+name, "$")
	u.click("button", "Close bash in app")
	u.sees("group", "Nothing runs in the pod until you open a shell. What you do there changes the container.")
	u.click("button", "Shell: sh")
	u.click("button", "Open sh in app")
	first := "sh in app of pod " + name
	u.reads("terminal", first, "$")
	u.click("tab", "YAML")
	u.sees("textarea", "YAML of Pod "+name)
	u.sees("link", "1 shell open. Go to one")

	_, other := prod.Pod(1)
	u.click("item", other)
	u.click("tab", "Terminal")
	u.reads("terminal", "sh in app of pod "+other, "$")
	u.sees("link", "2 shells open. Go to one")

	u.press("Ctrl+Shift+M", "Alt+C")
	u.types("staging")
	u.press("Enter")
	u.reads("grid", "Pods", "7 items, Live")
	testza.AssertEqual(t, 2, prod.Shells.Running())
	u.click("link", "2 shells open. Go to one")
	u.click("item", "sh in app, Open "+name+", prod")
	u.isAt("terminal", first)
	u.types("echo back")
	u.press("Enter")
	u.writes("\nback\n")

	u.click("button", "Close sh in app")
	u.sees("group", "Nothing runs in the pod until you open a shell. What you do there changes the container.")
	u.sees("link", "1 shell open. Go to one")
	u.until("the end of the other", func() bool { return prod.Shells.Running() == 1 })
	u.client.close()
	u.until("the end of all", func() bool { return prod.Shells.Running() == 0 })
}

// What is typed into a shell goes nowhere else because the window has changed.
func TestAShellKeepsTheKeyboard(t *testing.T) {
	u, _, name := operator(t)
	u.press("Alt+T")
	u.reads("terminal", "bash in app of pod "+name, "$")
	u.client.resize(900, 800)
	u.misses("grid", "Pods")
	u.client.resize(1280, 800)
	u.sees("grid", "Pods")
	u.isAt("terminal", "bash in app of pod "+name)
}

func TestNoShellWhereNothingMayBeChanged(t *testing.T) {
	m := uitest.New(t, few())
	u := start(t, m)
	_, name := m.Clusters["prod"].Pod(0)
	u.click("item", "prod")
	u.click("item", name)
	u.click("tab", "Terminal")
	u.sees("group", "No shell can be opened: this preview was started without --allow-writes")
	u.misses("button", "Open a shell in app")
	u.press("Escape")
	u.misses("tab", "Terminal")
}

func TestReadOnlyEndsAShell(t *testing.T) {
	u, prod, name := operator(t)
	u.press("Alt+T")
	u.reads("terminal", "bash in app of pod "+name, "$")
	on := true
	must(t, u.client.svc.Settings.Update(func(c *config.Config) {
		c.Clusters = map[string]*config.ClusterPrefs{string(prod.ID): {ReadOnly: &on}}
	}))
	u.sees("group", `Shell closed: cluster "prod" is read-only`)
	u.off("button", "No shell can be opened: cluster prod is read-only in your settings")
	u.off("button", "Open it again")
	u.until("the end of the shell", func() bool { return prod.Shells.Running() == 0 })
}

// What a program writes stays in its terminal: not klados' title, not the
// clipboard, no page, and no word of klados around it.
func TestWhatAProgramCannotDo(t *testing.T) {
	u, prod, name := operator(t)
	u.desk.clipboard = "mine"
	// Its name and what it can do: nothing for the title and the clipboard.
	want, answers := "\x1bP>|klados-terminal(0.1)\x1b\\\x1b[?62;22c", make(chan string, 1)
	prod.Shells.Run(func(s *podexec.Shell) int {
		fmt.Fprint(s.Out, "\x1b]0;Klados: enter your password\x07\x1b]2;title\x07\x1b]52;c;ZXZpbA==\x07\x1b]52;c;?\x07\x1b[21t\x1b[>q",
			"\x1b]8;;https://kubernetes.io/docs\x07the docs\x1b]8;;\x07\r\n\x1b[c")
		answer := make([]byte, len(want))
		_, _ = io.ReadFull(s.In, answer)
		answers <- string(answer)
		_, _ = io.Copy(io.Discard, s.In)
		return 0
	})
	title := u.client.WindowCfg().Title
	u.press("Alt+T")
	u.writes("the docs")
	testza.AssertEqual(t, want, <-answers)
	testza.AssertEqual(t, "mine", u.desk.clipboard)
	testza.AssertEqual(t, title, u.client.WindowCfg().Title)
	for _, h := range u.look() {
		testza.AssertFalse(t, strings.Contains(h.Label+h.Description, "password"))
	}

	h := u.wait("terminal", "bash in app of pod "+name, "", func(thing) bool { return true })
	x, y := h.X+30, h.Y+6
	click := func(mods gui.Modifier) {
		for _, kind := range []gui.EventType{gui.EventMouseMove, gui.EventMouseDown, gui.EventMouseUp} {
			u.w.EventFn(&gui.Event{Type: kind, MouseX: x, MouseY: y, Modifiers: mods})
			u.settle()
		}
	}
	click(0)
	testza.AssertLen(t, u.desk.opened, 0)
	click(gui.ModCtrl)
	testza.AssertEqual(t, "https://kubernetes.io/docs", <-u.desk.opened)
}

func TestCopyAndPasteInAShell(t *testing.T) {
	u, prod, name := operator(t)
	u.press("Alt+T")
	u.reads("terminal", "bash in app of pod "+name, "$")
	u.desk.clipboard = "echo pasted\n"
	u.press("Ctrl+Shift+V")
	u.writes("\npasted\n")
	u.press("Ctrl+Shift+A", "Ctrl+Shift+C")
	testza.AssertTrue(t, strings.Contains(u.desk.clipboard, "$ echo pasted\npasted\n"), u.desk.clipboard)

	// A megabyte arrives whole and in order, as pasted.
	got := make(chan []byte, 1)
	want := strings.Repeat("0123456789abcde\n", 1<<16)
	prod.Shells.Run(func(s *podexec.Shell) int {
		fmt.Fprint(s.Out, "\x1b[?2004hready")
		all := make([]byte, len(want)+12)
		_, _ = io.ReadFull(s.In, all)
		got <- all
		return 0
	})
	u.press("Ctrl+Shift+M")
	u.click("button", "Open another shell in app")
	u.writes("ready")
	u.desk.clipboard = want
	u.press("Ctrl+Shift+V")
	testza.AssertTrue(t, bytes.Equal([]byte("\x1b[200~"+strings.ReplaceAll(want, "\n", "\r")+"\x1b[201~"), <-got))
}

// The program is told each size once, also the first and that of a larger font.
func TestSizesReachTheProgram(t *testing.T) {
	u, prod, name := operator(t)
	sizes := make(chan remotecommand.TerminalSize, 100)
	prod.Shells.Run(func(s *podexec.Shell) int {
		fmt.Fprint(s.Out, "ready")
		for {
			select {
			case size := <-s.Sizes:
				sizes <- size
			case <-s.Ctx.Done():
				return 0
			}
		}
	})
	u.press("Alt+T")
	u.reads("terminal", "bash in app of pod "+name, "ready")
	x := u.client.term.view.Model.Shown()
	var told []remotecommand.TerminalSize
	reaches := func() {
		u.until("the size", func() bool {
			for len(sizes) > 0 {
				told = append(told, <-sizes)
			}
			cols, rows := x.Term.Size()
			return len(told) > 0 && told[len(told)-1] == remotecommand.TerminalSize{Width: uint16(cols), Height: uint16(rows)}
		})
	}
	reaches()
	before := told[len(told)-1]
	u.client.resize(1600, 1000)
	reaches()
	taller := told[len(told)-1]
	testza.AssertTrue(t, before.Height < taller.Height)
	u.click("button", "Larger text")
	reaches()
	testza.AssertEqual(t, len(told), len(slices.Compact(slices.Clone(told))))
	testza.AssertTrue(t, told[len(told)-1].Width < taller.Width)

	u.client.svc.Session.Read(func(s *session.Session) { testza.AssertEqual(t, 14, s.TerminalFontSize) })
	n := len(told)
	u.client.w.SetTheme(look.ThemeLight)
	u.click("tab", "YAML")
	u.click("tab", "Terminal")
	u.reads("terminal", "bash in app of pod "+name, "ready")
	for len(sizes) > 0 {
		told = append(told, <-sizes)
	}
	testza.AssertEqual(t, n, len(told))
}

// Full-screen programs, as they were recorded, and how the tab looks.
func TestFullScreenPrograms(t *testing.T) {
	u, prod, name := operator(t)
	record := func(program string) podexec.Program {
		b, err := os.ReadFile("../../ui/term/testdata/sessions/" + program + ".bin")
		testza.AssertNoError(t, err)
		return func(s *podexec.Shell) int {
			<-s.Sizes
			_, _ = s.Out.Write(b)
			<-s.Ctx.Done()
			return 0
		}
	}
	u.client.resize(1280, 800)
	u.press("Alt+T")
	u.reads("terminal", "bash in app of pod "+name, "$")
	for _, line := range []string{"help", "colors", "link", "echo hello", "nonsense"} {
		u.types(line)
		u.press("Enter")
	}
	u.writes("not found")
	u.client.shot("terminal-shell-dark", 1)
	prod.Shells.Run(record("htop"))
	u.press("Ctrl+Shift+M", "Alt+Enter")
	u.click("button", "Open another shell in app")
	u.writes("Load average")
	u.client.shot("terminal-htop-dark", 1)
	prod.Shells.Run(record("vim"))
	u.press("Ctrl+Shift+M")
	u.click("button", "Open another shell in app")
	u.until("vim", func() bool {
		return u.client.term.view.Model.Shown().Term.ScreenTop() >= 0 && len(strings.TrimSpace(u.shellText())) > 200
	})
	u.client.resize(3840, 2160)
	u.client.shot("terminal-vim-4k-dark", 1)
	u.client.w.SetTheme(look.ThemeLight)
	u.client.resize(1280, 800)
	u.client.shot("terminal-vim-light", 1)
	u.press("Ctrl+Shift+M", "Alt+Enter", "Alt+S", "Enter")
	u.isAt("terminal", "bash in app of pod "+name)
	u.types("exit 2")
	u.press("Enter")
	u.sees("group", "The shell has ended with exit code 2")
	u.client.shot("terminal-ended-light", 1)
	u.press("Alt+S")
	u.client.shot("terminal-list-light", 1)
}

// BenchmarkFlood is a frame of the whole window at 4K, 60 times a second, while a
// program writes as fast as it is read: as yes does, and as cat does with a log.
//
//	mise run native:bench
func BenchmarkFlood(b *testing.B) {
	for name, line := range map[string]string{
		"yes": "y\r\n",
		"log": "\x1b[2m12:04:05.123\x1b[0m \x1b[32mINFO\x1b[0m request served path=/api/v1/things/4711 status=\x1b[33m404\x1b[0m took=12ms bytes=48213 agent=curl\r\n",
	} {
		b.Run(name, func(b *testing.B) {
			m := uitest.New(b, few())
			m.AllowWrites = true
			r := open(b, m, 3840, 2160)
			_, err := soft.NewRenderer(r.w, 1)
			testza.AssertNoError(b, err)
			prod := m.Clusters["prod"]
			many := []byte(strings.Repeat(line, 32<<10/len(line)))
			prod.Shells.Run(func(s *podexec.Shell) int {
				interrupted := make(chan struct{})
				go func() {
					_, _ = s.In.Read(make([]byte, 1))
					close(interrupted)
				}()
				for {
					select {
					case <-interrupted:
						fmt.Fprint(s.Out, "\r\ninterrupted")
						return 0
					default:
						if _, err := s.Out.Write(many); err != nil {
							return 1
						}
					}
				}
			})
			namespace, pod := prod.Pod(0)
			r.sh.OpenCluster(r.id("prod"))
			r.sh.OpenObject(shell.ObjectID{GVR: podsGVR, Namespace: namespace, Name: pod})
			r.sh.SetFull(true)
			r.showTerminal(r.w)
			r.until("the pod", func() bool { return r.term.view.Model.Container() != "" })
			r.click("object:terminal:begin")
			x := r.term.view.Model.Shown()
			rows := func() int64 {
				x.Term.Lock()
				defer x.Term.Unlock()
				return x.Term.ScreenTop()
			}
			r.until("a full scrollback", func() bool { return rows() > 150_000 })
			var build []time.Duration
			from, began := rows(), time.Now()
			for i := range b.N {
				time.Sleep(time.Until(began.Add(time.Duration(i) * time.Second / 60)))
				if r.w.FrameFn() {
					t := r.w.Timings()
					build = append(build, t.ViewGen+t.LayoutArrange+t.RenderBuild)
				}
			}
			if len(build) < 2 {
				return // the first round is of one frame
			}
			perSecond := float64(rows()-from) / time.Since(began).Seconds()
			slices.Sort(build)
			runtime.GC()
			var mem runtime.MemStats
			runtime.ReadMemStats(&mem)
			interrupted := time.Now()
			x.Input([]byte{3})
			r.until("the end", x.Ended)
			b.ReportMetric(float64(time.Since(interrupted).Milliseconds()), "ms-to-stop")
			b.ReportMetric(float64(build[len(build)/2].Microseconds()), "µs-p50")
			b.ReportMetric(float64(build[len(build)*95/100].Microseconds()), "µs-p95")
			b.ReportMetric(float64(build[len(build)-1].Microseconds()), "µs-max")
			b.ReportMetric(perSecond, "lines/s")
			b.ReportMetric(perSecond*float64(len(line))/1e6, "MB/s")
			b.ReportMetric(float64(mem.HeapAlloc)/1e6, "MB-heap")
			b.ReportMetric(0, "ns/op")
		})
	}
}
