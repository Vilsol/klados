// Package podshell is the shells the user has open in containers, and the
// Terminal tab of a pod, without their drawing. What a shell wrote is in a
// term.Terminal.
//
// A pod has such a tab on its page and may have one in the bottom panel. Each of
// its shells is in one of them (Tab.Dock).
//
// A shell belongs to the window and not to the tab it was opened in: it runs on
// while another tab, object or cluster is on screen, until it ends, the user
// closes it, or the window is gone. One that has ended stays, with what it wrote
// and why it ended, until the user closes it. Shells.All has all of them.
package podshell

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	utilexec "k8s.io/client-go/util/exec"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/exec"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/pods"
	"github.com/Vilsol/klados/internal/ui/term"
)

// Names are the shells to choose from, as in the web app.
var Names = append([]string{exec.Auto}, exec.Names...)

const (
	// scrollback is how much of a terminal is kept beyond its screen.
	scrollback = 32 << 20
	// aftermath is how long the news of a container that was restarted may
	// take after the end of a shell in it.
	aftermath = 10 * time.Second
)

// Options of Shells.
type Options struct {
	// Changed runs whenever something here has changed, but for what a shell
	// writes: that is Written, on a goroutine of the shell.
	Changed func()
	Written func(*Session)
	// After runs a function on the UI goroutine after a while.
	After func(d time.Duration, fn func())
}

// Shells are those of a window. It belongs to the UI goroutine.
type Shells struct {
	// Name is the shell to open next.
	Name string

	ctx      context.Context
	b        backend.Backend
	opt      Options
	all      []*Session
	contexts []cluster.KubeContext
	// shows counts the calls of Show.
	shows int
}

// New has no shell yet. All that will be opened end with ctx.
func New(ctx context.Context, b backend.Backend, opt Options) *Shells {
	s := &Shells{Name: Names[0], ctx: ctx, b: b, opt: opt}
	b.WatchContexts(ctx, func(contexts []cluster.KubeContext) {
		s.contexts = contexts
		for _, x := range s.all {
			if kc, ok := s.context(x); !x.ended && (!ok || kc.Status == cluster.StatusDisconnected) {
				x.cut = true
				x.end(nil)
			}
		}
		opt.Changed()
	})
	return s
}

// Session is a shell that was opened.
type Session struct {
	In backend.Container
	// command is that of the Tab that opened it.
	command string
	// Asked is the shell that was asked for, and Shell the one that runs, "" while
	// that is not known (exec.Auto).
	Asked, Shell string
	Term         *term.Terminal
	// Docked: it is in the bottom panel, not on the page of its pod.
	Docked bool

	all *Shells
	// nr tells it from others of that name in that container.
	nr      int
	sh      backend.Shell
	ready   chan struct{} // closed once sh is set
	shown   int
	cancel  context.CancelFunc
	unwatch context.CancelFunc

	wrote atomic.Bool
	ended bool
	err   error
	// cut: the connection of the context is gone, by the user's will.
	cut bool

	// pod is as it was seen last, before as it was when the shell was opened.
	pod, before pods.Pod
}

// All are the shells, in the order they were opened.
func (s *Shells) All() []*Session { return s.all }

// Open is how many of them have not ended.
func (s *Shells) Open() int {
	n := 0
	for _, x := range s.all {
		if !x.ended {
			n++
		}
	}
	return n
}

// Show makes a shell the one that the tab of its pod has on screen.
func (s *Shells) Show(x *Session) {
	s.shows++
	x.shown = s.shows
	s.opt.Changed()
}

// Close ends a shell and forgets it.
func (s *Shells) Close(x *Session) {
	x.cancel()
	x.unwatch()
	s.all = slices.DeleteFunc(slices.Clone(s.all), func(y *Session) bool { return x == y })
	s.opt.Changed()
}

func (s *Shells) open(in backend.Container, shell string, pod pods.Pod, docked bool) *Session {
	x := &Session{In: in, Asked: shell, Docked: docked, all: s, ready: make(chan struct{}), pod: pod, before: pod}
	if shell != exec.Auto {
		x.Shell = shell
	}
	x.count()
	x.Term = term.New(term.Options{Cols: 80, Rows: 24, ScrollbackBytes: scrollback, Reply: func(p []byte) { x.sh.Answer(p) }})
	var ctx, watched context.Context
	ctx, x.cancel = context.WithCancel(s.ctx)
	watched, x.unwatch = context.WithCancel(s.ctx)
	x.sh = s.b.OpenShell(ctx, in, shell, x, func(name string) {
		if name != x.Shell {
			x.Shell = name
			x.count()
			s.opt.Changed()
		}
	}, x.end)
	close(x.ready)
	s.b.WatchObject(watched, realtime.ObjectRef{Context: string(in.Context), GVR: "core.v1.pods", Namespace: in.Namespace, Name: in.Pod}, func(o backend.Object) {
		if x.pod.Read(o); x.before.UID == "" {
			x.before = x.pod
		}
		s.opt.Changed()
	})
	s.all = append(slices.Clone(s.all), x)
	s.Show(x)
	return x
}

// count tells it from others of its name in its container.
func (x *Session) count() {
	x.nr = 0
	for taken := true; taken; {
		x.nr++
		taken = slices.ContainsFunc(x.all.all, func(y *Session) bool { return y != x && y.In == x.In && y.Shell == x.Shell && y.nr == x.nr })
	}
}

// Write takes what the program writes, on the shell's goroutine.
func (x *Session) Write(p []byte) (int, error) {
	<-x.ready
	n, err := x.Term.Write(p)
	x.wrote.Store(true)
	x.all.opt.Written(x)
	return n, err
}

func (x *Session) end(err error) {
	x.ended, x.err = true, err
	x.cancel()
	x.all.opt.After(aftermath, x.unwatch)
	x.all.opt.Changed()
}

// Input is what the user types, and Resize the size of their terminal.
func (x *Session) Input(p []byte) { x.sh.Input(p) }

func (x *Session) Resize(cols, rows int) { x.sh.Resize(cols, rows) }

// Ended says whether the shell is over, Missing that it never began because the
// container does not have it.
func (x *Session) Ended() bool { return x.ended }

func (x *Session) Missing() bool {
	_, missing := errors.AsType[*exec.NotFoundError](x.err)
	return missing
}

func (x *Session) code() (int, bool) {
	over, ok := errors.AsType[utilexec.CodeExitError](x.err)
	return over.Code, ok
}

// Title names the shell in its pod, and Where the pod.
func (x *Session) Title() string {
	title := cmp.Or(x.Shell, "shell") + " in " + x.In.Name
	if x.nr > 1 {
		title += ", " + strconv.Itoa(x.nr)
	}
	return title
}

func (x *Session) Where() string {
	where := x.In.Pod
	if kc, ok := x.all.context(x); ok {
		where += ", " + kc.DisplayName
	}
	return where
}

func (s *Shells) context(x *Session) (cluster.KubeContext, bool) {
	i := slices.IndexFunc(s.contexts, func(kc cluster.KubeContext) bool { return kc.ID == x.In.Context })
	if i < 0 {
		return cluster.KubeContext{}, false
	}
	return s.contexts[i], true
}

// Says is what there is to know about the shell, "" while it simply runs.
func (x *Session) Says() (text string, tone list.Tone) {
	if x.ended {
		return x.why()
	}
	if kc, _ := x.all.context(x); kc.Status == cluster.StatusError {
		return "The cluster does not answer. The shell goes on if it is back in time", list.Warn
	}
	if !x.wrote.Load() {
		if x.Shell == "" {
			return "Opening a shell in " + x.In.Name + "…", list.Info
		}
		return "Opening " + x.Title() + "…", list.Info
	}
	return "", list.Info
}

const none = "No shell could be opened: "

// why is the reason of the end.
func (x *Session) why() (string, list.Tone) {
	code, exited := x.code()
	refused, isRefused := errors.AsType[*exec.EndedError](x.err)
	switch {
	case x.cut:
		return "The shell ended with the connection to its cluster", list.Warn
	case isRefused:
		return strings.ToUpper(refused.Reason[:1]) + refused.Reason[1:], list.Warn
	case x.err == nil:
		return "The shell has ended", list.Info
	}
	over := "The shell has ended: "
	if x.Missing() {
		return none + x.err.Error(), list.Bad
	} else if !x.wrote.Load() {
		over = none
	}
	// The end of a container kills what runs in it.
	if !exited || code == 137 {
		if because := x.containerSays(); because != "" {
			return over + because, list.Bad
		}
	}
	switch {
	case errors.Is(x.err, exec.ErrBroken):
		return "The shell broke off: the connection to its cluster was lost", list.Bad
	case exited:
		return "The shell has ended with exit code " + strconv.Itoa(code), list.Info
	case !x.wrote.Load():
		return over + x.refused(), list.Bad
	}
	return "The shell broke off: " + cluster.Cause(x.err), list.Bad
}

// refused is why no shell began.
func (x *Session) refused() string {
	why := cluster.Cause(x.err)
	down, isDown := cluster.Unavailable(x.err)
	switch {
	case isDown && down.Problem.Kind == cluster.ProblemUnreachable: // the banner says why
		return "the cluster does not answer"
	case apierrors.IsForbidden(x.err):
		return "you may not open one in this pod: " + why
	case strings.Contains(why, "container not found ("): // the kubelet's word for one that does not run
		return x.In.Name + " is not running"
	}
	return why
}

// containerSays is what became of the container since the shell was opened, ""
// for nothing.
func (x *Session) containerSays() string {
	now, there := x.pod.Container(x.In.Name)
	was, _ := x.before.Container(x.In.Name)
	switch {
	case x.pod.Gone:
		return "the pod is not there any more"
	case x.pod.UID != x.before.UID:
		return "there is another pod of this name now"
	case there && now.Restarts > was.Restarts:
		text := x.In.Name + " was restarted"
		if last := now.Last.Terminated; last != nil {
			text += ". It had ended with exit code " + strconv.Itoa(int(last.ExitCode))
			if last.Reason != "" && last.Reason != "Error" && last.Reason != "Completed" {
				text += " (" + last.Reason + ")"
			}
		}
		return text
	case there && (now.State.Terminated != nil || now.State.Waiting != nil):
		text, _ := now.Says()
		return text
	}
	return ""
}

// Tab is the Terminal tab of a pod: what to open in it, and what is open.
type Tab struct {
	*Shells
	// Command is what is opened here in place of a shell of the user's choice, ""
	// for none. Only: of the sessions of the pod, those that were opened like
	// that are shown.
	Command   string
	Only      bool
	ref       realtime.ObjectRef
	docked    bool
	pod       pods.Pod
	container string
	// wants: a shell is to be opened, asking: whether that is allowed is not known yet.
	wants, asking bool
	ctx           context.Context
}

// Tab is the one on the page of a pod, which it follows until ctx ends.
func (s *Shells) Tab(ctx context.Context, ref realtime.ObjectRef) *Tab {
	return s.tab(ctx, &Tab{Shells: s, ref: ref})
}

// Docked is the one in the bottom panel.
func (s *Shells) Docked(ctx context.Context, ref realtime.ObjectRef) *Tab {
	return s.tab(ctx, &Tab{Shells: s, ref: ref, docked: true})
}

// Dock moves the shells of the page to the bottom panel. The one that was on
// screen is so there.
func (t *Tab) Dock() {
	on := t.Shown()
	for _, x := range t.Sessions() {
		x.Docked = true
	}
	if on != nil {
		t.Show(on)
	}
}

func (s *Shells) tab(ctx context.Context, t *Tab) *Tab {
	t.ctx = ctx
	s.b.WatchObject(ctx, t.ref, func(o backend.Object) {
		if !t.pod.Read(o) {
			return
		}
		if _, ok := t.pod.Container(t.container); !ok && len(t.pod.Containers) > 0 {
			t.container = t.pod.Default
		}
		s.opt.Changed()
	})
	return t
}

// Containers are those of the pod, and Container the one to open a shell in, ""
// until the pod is known.
func (t *Tab) Containers() []pods.Container { return t.pod.Containers }
func (t *Tab) Container() string            { return t.container }
func (t *Tab) Ref() realtime.ObjectRef      { return t.ref }

func (t *Tab) Choose(container string) {
	t.container = container
	t.opt.Changed()
}

// Want is for a user who asked for a shell in a container, "" for any. If there is one it
// is shown, and else it is to be opened once Due says so; but not beside one that runs in
// the other tab of the pod, to which this one leads.
func (t *Tab) Want(container string) {
	if container != "" {
		t.Choose(container)
	}
	there := func(x *Session) bool { return container == "" || !x.ended && x.In.Name == container }
	if x := t.Shown(); x != nil && there(x) {
		return
	}
	if i := slices.IndexFunc(t.Sessions(), there); i >= 0 {
		t.Show(t.Sessions()[i])
		return
	}
	if t.wants || slices.ContainsFunc(t.Elsewhere(), func(x *Session) bool { return !x.ended && there(x) }) {
		return
	}
	t.wants, t.asking = true, true
	t.b.AskRefused(t.ctx, cluster.ContextID(t.ref.Context), "exec", t.ref.GVR, services.ObjectName{Namespace: t.ref.Namespace, Name: t.ref.Name}, func(string) {
		t.asking = false
		t.opt.Changed()
	})
}

// Wanted says whether a shell is to be opened, and Due whether it can be: the container
// runs, and whether the user may is known. Drop is for when they may not.
func (t *Tab) Wanted() bool { return t.wants }
func (t *Tab) Due() bool    { return t.wants && !t.asking && t.Waits() == "" }
func (t *Tab) Drop()        { t.wants = false }

// Gone says whether there is no such pod.
func (t *Tab) Gone() bool { return t.pod.Gone }

// Waits says why the container has no process to be beside, "" if it has one.
func (t *Tab) Waits() string {
	if t.pod.Gone {
		return "The pod is not there any more"
	}
	if t.container == "" {
		return "Reading the pod…"
	}
	c, _ := t.pod.Container(t.container)
	text, _ := c.Says()
	return text
}

// Next is what Begin opens in the container; BeginWith opens another one.
func (t *Tab) Next() string { return cmp.Or(t.Command, t.Name) }

func (t *Tab) Begin() *Session { return t.BeginWith(t.Next()) }

func (t *Tab) BeginWith(shell string) *Session {
	t.wants = false
	x := t.open(backend.Container{Context: cluster.ContextID(t.ref.Context), Namespace: t.ref.Namespace, Pod: t.ref.Name, Name: t.container}, shell, t.pod, t.docked)
	x.command = t.Command
	return x
}

// Sessions are the shells of the pod that are in this tab, Elsewhere those in its
// other one, and Shown the one on screen, nil for none.
func (t *Tab) Sessions() []*Session  { return t.in(t.docked) }
func (t *Tab) Elsewhere() []*Session { return t.in(!t.docked) }

func (t *Tab) in(docked bool) []*Session {
	var out []*Session
	for _, x := range t.all {
		if x.Docked == docked && string(x.In.Context) == t.ref.Context && x.In.Namespace == t.ref.Namespace && x.In.Pod == t.ref.Name && (!t.Only || x.command == t.Command) {
			out = append(out, x)
		}
	}
	return out
}

func (t *Tab) Shown() *Session {
	var last *Session
	for _, x := range t.Sessions() {
		if last == nil || x.shown > last.shown {
			last = x
		}
	}
	return last
}
