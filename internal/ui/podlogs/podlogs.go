// Package podlogs is the Logs tab of a pod without its drawing: which
// containers are read, what is read of them, and what to say about it. The lines
// are in a logview.View.
//
// Of each container the last lines are read first, and then it is followed from
// there. Whatever ends that (an outage, a connection that broke, a container that
// was restarted), it goes on behind the last line, so that none is missing and
// none is there twice; where the cluster does not have that line any more, a note
// in the log says so. Older lines are read when the user comes to the first one.
package podlogs

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/logview"
	"github.com/Vilsol/klados/internal/ui/pods"
)

const (
	// firstLines is how many lines of a container are read at first, and at
	// least how many when the user wants older ones.
	firstLines = 1000
	// soon is the wait before a log that broke off is read again, twice as long
	// each time up to later.
	soon, later = time.Second, 30 * time.Second
)

// Options of a View.
type Options struct {
	// Container to begin with, "" for the first one.
	Container string
	// Changed runs whenever something here or in Log has changed.
	Changed func()
	// Post is that of the backend. After runs a function there after a while.
	Post  backend.Post
	After func(d time.Duration, fn func())
	// Limits of what is kept; the zero ones are logview.DefaultLimits.
	Limits logview.Limits
}

// View is the log of one pod. It belongs to the UI goroutine, and ends with the
// ctx it was opened with.
type View struct {
	Log *logview.View

	ctx context.Context
	b   backend.Backend
	ref logs.Pod
	opt Options

	pod   pods.Pod
	known bool
	// cut: the context has no connection that works.
	cut bool

	all       bool
	container string
	previous  bool

	resting bool // nobody looks

	// Of the log that is read now.
	run     context.Context
	stop    context.CancelFunc
	sources []*source
	// opening is how many sources have not given their first lines yet, and
	// first has those of the others.
	opening int
	first   []*part
	older   bool // older lines are being read
	missing bool // some are there that had no room
}

// source is a container that is read.
type source struct {
	name  string
	state state
	// restarts is the count when it was last begun to be read.
	restarts int32
	// whole: it is read from the start of its log, not from its last lines.
	whole bool
	// first and last are the places of the lines that are held, and lines how
	// many those are.
	first, last logs.Mark
	lines       int
	more        bool  // there are older ones
	err         error // why it is broken
	tries       int
	// told: the log says already that it goes on elsewhere from here.
	told bool
}

type state int

const (
	idle   state = iota // nothing was read yet
	busy                // it is being read
	ended               // its log came to an end
	broken              // it broke off, or could not be opened: err
)

// Open reads the log, and follows it until ctx ends.
func Open(ctx context.Context, b backend.Backend, ref realtime.ObjectRef, opt Options) *View {
	if opt.Limits == (logview.Limits{}) {
		opt.Limits = logview.DefaultLimits
	}
	v := &View{ctx: ctx, b: b, ref: logs.Pod{Context: ref.Context, Namespace: ref.Namespace, Name: ref.Name}, opt: opt, container: opt.Container, stop: func() {}}
	v.Log = logview.NewView(logview.NewStore(opt.Limits), opt.Post, opt.Changed)
	b.WatchObject(ctx, ref, func(o backend.Object) {
		was := v.pod.UID
		if !v.pod.Read(o) {
			return
		}
		if v.pod.UID != was && was != "" && !v.previous {
			v.replaced()
		}
		if !v.known && !v.pod.Gone {
			v.known = true
			if _, ok := v.pod.Container(v.container); !ok && len(v.pod.Containers) > 0 {
				v.container = v.pod.Containers[0].Name
			}
			v.restart()
			return
		}
		v.tend()
	})
	b.WatchContexts(ctx, func(contexts []cluster.KubeContext) {
		i := slices.IndexFunc(contexts, func(c cluster.KubeContext) bool { return string(c.ID) == ref.Context })
		switch {
		case i < 0 || contexts[i].Status == cluster.StatusError || contexts[i].Status == cluster.StatusDisconnected:
			v.cut = true
		case contexts[i].Status == cluster.StatusConnected:
			v.cut = false
		}
		v.tend()
	})
	return v
}

// Containers are those of the pod.
func (v *View) Containers() []pods.Container { return v.pod.Containers }

// Container is the one that is shown, false for all of them.
func (v *View) Container() (string, bool) { return v.container, !v.all }

// Show shows the log of a container.
func (v *View) Show(container string) {
	if v.all || v.container != container {
		v.all, v.container = false, container
		v.restart()
	}
}

// ShowAll shows the logs of all containers, by time.
func (v *View) ShowAll() {
	if !v.all {
		v.all = true
		v.restart()
	}
}

// Previous says whether the containers before the last restart are shown.
func (v *View) Previous() bool { return v.previous }

func (v *View) SetPrevious(on bool) {
	if v.previous != on {
		v.previous = on
		v.restart()
	}
}

// Retry reads again now what could not be read.
func (v *View) Retry() {
	for _, s := range v.sources {
		if c, ok := v.pod.Container(s.name); ok && s.state == broken {
			s.tries = 0
			if v.previous {
				v.open(s, c)
			} else {
				v.begin(s, c)
			}
		}
	}
	v.opt.Changed()
}

// restart reads the log that is wanted now, from its last lines on.
func (v *View) restart() {
	v.stop()
	v.run, v.stop = context.WithCancel(v.ctx)
	v.Log.S.Clear()
	v.Log.ToEnd()
	v.sources, v.first, v.opening, v.older, v.missing = nil, nil, 0, false, false
	v.tend()
}

// replaced goes on with another pod of the same name: what was read stays.
func (v *View) replaced() {
	v.stop()
	v.run, v.stop = context.WithCancel(v.ctx)
	v.first, v.opening, v.older = nil, 0, false
	for _, s := range v.sources {
		*s = source{name: s.name, whole: true}
	}
	if v.Log.S.Len() > 0 {
		v.remark(nil, "From here on it is another pod of this name")
	}
}

// Rest stops reading for as long as nobody looks; after that it goes on behind
// the last line.
func (v *View) Rest(on bool) {
	if on == v.resting {
		return
	}
	if v.resting = on; !on {
		v.tend()
		return
	}
	v.stop()
	v.run, v.stop = context.WithCancel(v.ctx)
	v.first, v.opening, v.older = nil, 0, false
	for _, s := range v.sources {
		if s.state == busy {
			s.state, s.err = broken, nil
		}
	}
}

// tend begins to read what can be read by now.
func (v *View) tend() {
	defer v.opt.Changed()
	if !v.known || v.cut || v.pod.Gone || v.resting {
		return
	}
	for _, c := range v.pod.Containers {
		if (v.all || c.Name == v.container) && !slices.ContainsFunc(v.sources, func(s *source) bool { return s.name == c.Name }) {
			v.sources = append(v.sources, &source{name: c.Name})
		}
	}
	for _, s := range v.sources {
		c, ok := v.pod.Container(s.name)
		if !ok || s.state == busy {
			continue
		}
		switch {
		case v.previous:
			if s.state == idle && c.Last.Terminated != nil || s.state == broken && !hopeless(s.err) {
				v.open(s, c)
			}
		case s.state == idle && c.Started(), s.state == broken && !hopeless(s.err):
			v.begin(s, c)
		case s.state == ended && c.Restarts > s.restarts:
			v.read(s, c)
		}
	}
}

// begin reads a container that nothing was read of so far, or goes on with it.
func (v *View) begin(s *source, c pods.Container) {
	if s.lines == 0 && s.last.Lines == 0 && v.Log.S.Len() == 0 {
		v.open(s, c)
	} else {
		v.read(s, c)
	}
}

// hopeless: asking again gives the same answer, until the user or somebody else
// did something about it.
func hopeless(err error) bool {
	return apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsNotFound(err)
}

// open reads the last lines of a container.
func (v *View) open(s *source, c pods.Container) {
	s.state, s.restarts = busy, c.Restarts
	v.opening++
	v.b.ReadLog(v.run, v.ref, logs.PageOptions{Container: s.name, Previous: v.previous, Lines: firstLines, Bytes: v.opt.Limits.Bytes}, func(page logs.Page, err error) {
		v.opening--
		if err != nil {
			v.broke(s, err)
		}
		v.first = append(v.first, &part{s: s, lines: page.Lines, more: page.More, err: err})
		if v.opening == 0 {
			first := v.first
			v.first = nil
			v.prepend(first)
			for _, p := range first {
				if p.err == nil {
					v.opened(p.s)
				}
			}
		}
		v.opt.Changed()
	})
}

// opened goes on after the first lines.
func (v *View) opened(s *source) {
	c, ok := v.pod.Container(s.name)
	if v.previous || (ok && c.State.Running == nil && c.Restarts == s.restarts) {
		s.state = ended
		return
	}
	v.read(s, c)
}

// read follows a container, behind the last line that there is of it.
func (v *View) read(s *source, c pods.Container) {
	opts := logs.LogOptions{Container: s.name}
	switch {
	case s.last.Lines > 0:
		mark := s.last
		opts.After = &mark
	case s.lines > 0:
		opts.TailLines = new(int64) // without times there is no telling which are new
	case !s.whole && v.Log.S.Len() > 0:
		opts.TailLines = new(int64(firstLines))
	}
	s.state, s.restarts = busy, c.Restarts
	ctx, stop := context.WithCancel(v.run)
	v.b.FollowLog(ctx, v.ref, opts, func(b logs.Batch) {
		if b.Gap && !s.told {
			stop()
			v.mend(s)
			return
		}
		s.told, s.tries, s.err = false, 0, nil
		v.append(s, b.Lines)
		v.opt.Changed()
	}, func(err error) {
		stop()
		if err != nil {
			v.broke(s, err)
		} else {
			s.state, s.err = ended, nil
			if now, _ := v.pod.Container(s.name); now.Restarts > s.restarts {
				v.read(s, now)
			} else if now.State.Running != nil {
				// Its log goes on elsewhere, or it has ended and the watch does
				// not know yet.
				v.again(s)
			}
		}
		v.opt.Changed()
	})
}

// mend reads on in the log of the container before the last restart: the last
// line that is here is not in that of the one that runs, which is read then.
func (v *View) mend(s *source) {
	mark := s.last
	lost := false
	v.b.FollowLog(v.run, v.ref, logs.LogOptions{Container: s.name, Previous: true, After: &mark}, func(b logs.Batch) {
		if b.Gap {
			lost = true
			v.remark(s, "Lines may be missing here: the log was rotated, or the container restarted")
		}
		v.append(s, b.Lines)
		v.opt.Changed()
	}, func(err error) {
		none := apierrors.IsBadRequest(err) || apierrors.IsNotFound(err)
		if err != nil && !none {
			v.broke(s, err)
			return
		}
		switch {
		case none:
			v.remark(s, "Lines may be missing here: the log was rotated")
		case !lost || mark != s.last:
			v.remark(s, "The container was restarted")
		}
		s.told = true
		c, _ := v.pod.Container(s.name)
		v.read(s, c)
		v.opt.Changed()
	})
}

// broke has a container's log read again after a while, if that may help.
func (v *View) broke(s *source, err error) {
	s.state, s.err = broken, err
	// A container that has not started is asked for once it has.
	if !hopeless(err) && !apierrors.IsBadRequest(err) {
		v.again(s)
	}
}

func (v *View) again(s *source) {
	run, state := v.run, s.state
	wait := min(soon<<min(s.tries, 10), later)
	s.tries++
	v.opt.After(wait, func() {
		if run.Err() != nil || s.state != state || v.cut || v.pod.Gone {
			return
		}
		if c, ok := v.pod.Container(s.name); ok && v.previous {
			v.open(s, c)
		} else if ok && (s.state == broken || c.State.Running != nil) {
			v.begin(s, c)
		}
		v.opt.Changed()
	})
}

// remark puts a note into the log, on a container or on all.
func (v *View) remark(s *source, text string) {
	if v.all && s != nil {
		text = s.name + ": " + text
	}
	v.Log.S.Append(logview.Line{Text: []byte("── " + text + " ──"), Note: true})
	v.Log.Sync()
}

func (v *View) prefix(s *source) string {
	if v.all && len(v.pod.Containers) > 1 {
		return "[" + s.name + "] "
	}
	return ""
}

func (v *View) append(s *source, lines []logs.Line) {
	prefix := v.prefix(s)
	for _, l := range lines {
		if s.lines == 0 {
			s.first = logs.Mark{Time: l.Time}
		}
		if s.lines++; s.first.Lines == s.lines-1 && l.Time.Equal(s.first.Time) {
			s.first.Lines++
		}
		s.last.Pass(l)
		v.Log.S.Append(logview.Line{Prefix: prefix, Time: l.Time, Text: l.Text})
	}
	v.Log.Sync()
}

// part is what was read of one container, to go before what is there.
type part struct {
	s     *source
	lines []logs.Line
	more  bool
	err   error
}

// prepend puts older lines of several containers before those that are there, by
// time. Of a container that has more, nobody knows what it wrote before its first
// line here; what others wrote before that is left for the next time.
func (v *View) prepend(parts []*part) {
	var from time.Time
	for _, p := range parts {
		if p.more && len(p.lines) > 0 && p.lines[0].Time.After(from) {
			from = p.lines[0].Time
		}
	}
	type line struct {
		logs.Line
		s  *source
		at time.Time
	}
	var all []line
	for _, p := range parts {
		if p.err != nil {
			continue
		}
		if p.s.last.Lines == 0 {
			for _, l := range p.lines {
				p.s.last.Pass(l)
			}
		} else if p.s.lines == 0 {
			// All its first lines were left out; it is followed behind them.
			p.lines = slices.DeleteFunc(p.lines, func(l logs.Line) bool { return l.Time.After(p.s.last.Time) })
		}
		i := 0
		for i < len(p.lines) && len(parts) > 1 && p.lines[i].Time.Before(from) {
			i++
		}
		p.s.more = p.more || i > 0
		lines := p.lines[i:]
		if len(lines) == 0 {
			continue
		}
		same := 0
		for same < len(lines) && lines[same].Time.Equal(lines[0].Time) {
			same++
		}
		if same == len(lines) && lines[0].Time.Equal(p.s.first.Time) {
			same += p.s.first.Lines
		}
		p.s.first = logs.Mark{Time: lines[0].Time, Lines: same}
		p.s.lines += len(lines)
		at := lines[0].Time
		for _, l := range lines {
			if !l.Time.IsZero() {
				at = l.Time
			}
			all = append(all, line{l, p.s, at})
		}
	}
	if len(parts) > 1 {
		slices.SortStableFunc(all, func(a, b line) int { return a.at.Compare(b.at) })
	}
	out := make([]logview.Line, len(all))
	for i, l := range all {
		out[i] = logview.Line{Prefix: v.prefix(l.s), Time: l.Time, Text: l.Text}
	}
	v.missing = v.Log.S.Prepend(out) < len(out) || v.missing
	v.Log.Sync()
}

// Older says whether there are lines before the first one that can be read, and
// whether they are being read.
func (v *View) Older() (there, reading bool) {
	there = !v.cut && !v.missing && !v.Log.S.Full() && slices.ContainsFunc(v.sources, func(s *source) bool { return s.more })
	return there, v.older
}

// Missing says whether older lines were read for which there was no room.
func (v *View) Missing() bool { return v.missing }

// LoadOlder reads some of them, or all.
func (v *View) LoadOlder(all bool) {
	if there, reading := v.Older(); !there || reading || v.opening > 0 {
		return
	}
	v.older = true
	var parts []*part
	left := 0
	for _, s := range v.sources {
		if s.more {
			left++
		}
	}
	for _, s := range v.sources {
		if !s.more {
			continue
		}
		page := logs.PageOptions{
			Container: s.name, Previous: v.previous, Before: s.first, Held: s.lines,
			Lines: max(firstLines, s.lines), Bytes: max(v.opt.Limits.Bytes-v.Log.S.Bytes(), 1),
		}
		if all {
			page.Lines = 0
		}
		v.b.ReadLog(v.run, v.ref, page, func(page logs.Page, err error) {
			if left--; err != nil {
				s.more = !errors.As(err, new(*apierrors.StatusError)) // a cluster that answered so does so again
			}
			parts = append(parts, &part{s: s, lines: page.Lines, more: page.More, err: err})
			if left == 0 {
				v.older = false
				v.prepend(parts)
			}
			v.opt.Changed()
		})
	}
	v.opt.Changed()
}

// Tone of a Notice.
type Tone int

const (
	Quiet Tone = iota
	Warn
	Bad
)

// Notice is what there is to say about the log.
type Notice struct {
	Tone Tone
	Text string
	// Retry: reading it again may help.
	Retry bool
}

// Notice says how good the log is, and, while it has no line, why.
func (v *View) Notice() Notice {
	empty := v.Log.S.Len() == 0
	switch {
	case v.pod.Gone:
		if empty {
			return Notice{Tone: Bad, Text: "The pod is not there any more, and its log is gone with it"}
		}
		return Notice{Tone: Bad, Text: "The pod is not there any more. This is what was read of its log"}
	case v.cut:
		return Notice{Tone: Bad, Text: "The cluster does not answer. The log goes on when it is back"}
	case !v.known:
		return Notice{Text: "Reading the pod…"}
	}
	var out Notice
	worse := func(n Notice) {
		if out.Text == "" || n.Tone > out.Tone {
			out = n
		}
	}
	reading := v.opening > 0
	for _, s := range v.sources {
		c, ok := v.pod.Container(s.name)
		says, bad := c.Says()
		tone := Quiet
		if bad {
			tone = Warn
		}
		switch {
		case !ok:
			worse(Notice{Tone: Warn, Text: "The pod has no container " + s.name + " any more"})
		case v.previous && c.Last.Terminated == nil:
			if !v.all || empty {
				worse(Notice{Text: s.name + " was not restarted: there is no log of before"})
			}
		case s.state == broken && apierrors.IsForbidden(s.err):
			worse(Notice{Tone: Bad, Text: "You may not read the logs of this pod: " + s.err.Error(), Retry: true})
		case s.state == broken && hopeless(s.err):
			worse(Notice{Tone: Bad, Text: "The log of " + s.name + " cannot be read: " + s.err.Error(), Retry: true})
		case s.state == broken && !apierrors.IsBadRequest(s.err):
			worse(Notice{Tone: Warn, Text: "The log of " + s.name + " broke off, and is read again soon: " + s.err.Error(), Retry: true})
		case v.previous:
			what := "The log of " + s.name + " before its last restart"
			if empty && !reading {
				what = s.name + " had written nothing before its last restart"
			}
			if !v.all || empty {
				worse(Notice{Text: what + ". It had ended with exit code " + strconv.Itoa(int(c.Last.Terminated.ExitCode))})
			}
		case says != "":
			worse(Notice{Tone: tone, Text: says})
		case empty && !reading:
			worse(Notice{Text: s.name + " has written nothing yet"})
		}
	}
	if empty && reading && out.Tone == Quiet {
		return Notice{Text: "Reading the log…"}
	}
	return out
}
