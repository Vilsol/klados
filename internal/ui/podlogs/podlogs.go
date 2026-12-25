// Package podlogs is the Logs tab of a pod, or of all pods that a workload or a
// selector finds, without its drawing: which containers are read, what is read of
// them, and what to say about it. The lines are in a logview.View, those of several
// containers in the order of their times.
//
// Of each container the last lines are read first, and then it is followed from
// there. Whatever ends that (an outage, a connection that broke, a container that
// was restarted), it goes on behind the last line, so that none is missing and
// none is there twice; where the cluster does not have that line any more, a note
// in the log says so. Older lines are read when the user comes to the first one.
package podlogs

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/logview"
	"github.com/Vilsol/klados/internal/ui/pods"
	"github.com/Vilsol/klados/internal/ui/term"
)

const anotherPod = "From here on it is another pod of this name"

const (
	// firstLines is how many lines are read at first, and at least how many when the
	// user wants older ones: of several containers together, but leastLines of
	// each.
	firstLines, leastLines = 1000, 100
	// soon is the wait before a log that broke off is read again, twice as long
	// each time up to later.
	soon, later = time.Second, 30 * time.Second
	// patience is how long the first lines of some containers wait for those of
	// the others, to come all at once.
	patience = 2 * time.Second
	// mostStreams is how many containers are followed at once, each with streamHold
	// bytes at most on their way when there are several.
	mostStreams, streamHold = 100, 64 << 10
)

// Options of a View.
type Options struct {
	// Container to begin with, "" for the first one; All has it begin with all of
	// the pod. Of a set, "" is all of them. Previous as SetPrevious says.
	Container string
	All       bool
	Previous  bool
	// Changed runs whenever something here or in Log has changed.
	Changed func()
	// Post is that of the backend. After runs a function there after a while.
	Post  backend.Post
	After func(d time.Duration, fn func())
	// Limits of what is kept; the zero ones are logview.DefaultLimits.
	Limits logview.Limits
	// Lines is how many are read of each container at first, 0 for so many as fit
	// their number. Once: what is written after that is not read.
	Lines int
	Once  bool
	// Log takes the lines instead of View.Log. In notes for it pods have their
	// names, not letters. Held is what it has of a View that ended.
	Log  Log
	Held []Held
}

// View is the log of one pod, or of several. It belongs to the UI goroutine, and
// ends with the ctx it was opened with.
type View struct {
	Log *logview.View // nil with Options.Log

	log Log
	ctx context.Context
	b   Backend
	opt Options

	// set finds the pods, nil for a view of the one pod.
	set  *set
	pods []*member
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
	// late: the first lines that are there wait for no others any more.
	late    bool
	missing bool  // older lines are there that had no room
	noOlder error // why the last ones that were wanted could not be read
}

// member is a pod whose log is read.
type member struct {
	ref   logs.Pod
	pod   pods.Pod
	known bool
	// Of a set: what the watch said last, and the letters that stand for it.
	rec  *realtime.Record
	mark string
	ink  term.Color
	// other: the log says that this is another pod than the one of Options.Held.
	other bool
	// sources are those of View.sources that are its own.
	sources []*source
}

// source is a container that is read.
type source struct {
	m      *member
	name   string
	origin int // of its lines in Log
	state  state
	// run is the ctx of all that is read of it, and stop ends that.
	run  context.Context
	stop context.CancelFunc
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
	// opening: its first lines are being read, paging: older ones. begins and older
	// are what was read, until it is put with that of the others.
	opening, paging bool
	begins, older   *part
}

type state int

const (
	idle   state = iota // nothing was read yet
	busy                // it is being read
	ended               // its log came to an end
	broken              // it broke off, or could not be opened: err
)

// Open reads the log of a pod, and follows it until ctx ends.
func Open(ctx context.Context, b Backend, ref realtime.ObjectRef, opt Options) *View {
	v := open(ctx, b, opt)
	m := &member{ref: logs.Pod{Context: ref.Context, Namespace: ref.Namespace, Name: ref.Name}}
	v.pods = []*member{m}
	b.WatchObject(ctx, ref, func(o backend.Object) {
		was := m.pod.UID
		if !m.pod.Read(o) {
			return
		}
		if m.pod.UID != was && was != "" && !v.previous {
			v.replaced(m)
		}
		if !m.known && !m.pod.Gone {
			m.known = true
			if _, ok := m.pod.Container(v.container); !ok && len(m.pod.Containers) > 0 {
				v.container = m.pod.Containers[0].Name
			}
			v.restart()
			return
		}
		v.tend()
	})
	v.watchContext(ref.Context)
	return v
}

func open(ctx context.Context, b Backend, opt Options) *View {
	if opt.Limits == (logview.Limits{}) {
		opt.Limits = logview.DefaultLimits
	}
	v := &View{ctx: ctx, b: b, opt: opt, log: opt.Log, all: opt.All, container: opt.Container, previous: opt.Previous, stop: func() {}}
	if v.log == nil {
		v.Log = logview.NewView(logview.NewStore(opt.Limits), opt.Post, opt.Changed)
		v.log = viewed{v.Log}
	}
	return v
}

func (v *View) watchContext(id string) {
	v.b.WatchContexts(v.ctx, func(contexts []cluster.KubeContext) {
		i := slices.IndexFunc(contexts, func(c cluster.KubeContext) bool { return string(c.ID) == id })
		switch {
		case i < 0 || contexts[i].Status == cluster.StatusError || contexts[i].Status == cluster.StatusDisconnected:
			v.cut = true
		case contexts[i].Status == cluster.StatusConnected:
			v.cut = false
		}
		v.tend()
	})
}

// Containers are those of the one pod, or the names that those of the set have.
func (v *View) Containers() (out []pods.Container) {
	for _, m := range v.pods {
		for _, c := range m.pod.Containers {
			if !slices.ContainsFunc(out, func(o pods.Container) bool { return o.Name == c.Name }) {
				out = append(out, c)
			}
		}
	}
	return out
}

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
		if c, ok := s.m.pod.Container(s.name); ok && s.state == broken && !v.off(s) {
			s.tries = 0
			v.begin(s, c)
		}
	}
	v.opt.Changed()
}

// restart reads the log that is wanted now, from its last lines on.
func (v *View) restart() {
	begins := v.run == nil
	v.stop()
	v.run, v.stop = context.WithCancel(v.ctx)
	if !begins {
		v.log.Clear()
		v.opt.Held = nil
	}
	v.sources, v.late, v.missing, v.noOlder = nil, false, false, nil
	for _, m := range v.pods {
		m.sources = nil
	}
	run := v.run
	v.opt.After(patience, func() {
		if run.Err() == nil {
			v.late = true
			v.place()
			v.opt.Changed()
		}
	})
	v.tend()
}

// replaced goes on with another pod of the same name: what was read stays.
func (v *View) replaced(m *member) {
	for _, s := range m.sources {
		v.end(s)
		*s = source{m: m, name: s.name, origin: s.origin, whole: true}
	}
	if v.log.Len() > 0 {
		v.remark(v.called(m), anotherPod)
	}
}

// end stops reading a container, for now.
func (v *View) end(s *source) {
	if s.stop != nil {
		s.stop()
	}
	s.run, s.opening, s.paging, s.begins, s.older = nil, false, false, nil, nil
	if s.state == busy {
		s.state, s.err = broken, nil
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
	for _, s := range v.sources {
		v.end(s)
	}
}

// off says whether a container is not to be read.
func (v *View) off(s *source) bool {
	if v.set != nil {
		return v.set.off[s.m.ref.Name] || v.set.offContainers[s.name] || v.container != "" && v.container != s.name
	}
	return !v.all && s.name != v.container
}

// mixed says whether the lines are of more than one container.
func (v *View) mixed() bool { return v.set != nil || v.all }

// tend begins to read what can be read by now.
func (v *View) tend() {
	defer v.opt.Changed()
	if v.run == nil || v.cut || v.resting {
		return
	}
	for _, m := range v.pods {
		for _, c := range m.pod.Containers {
			s := &source{m: m, name: c.Name}
			if !slices.ContainsFunc(m.sources, func(o *source) bool { return o.name == c.Name }) && !v.off(s) {
				s.origin = v.log.AddOrigin(logview.Origin{})
				v.resume(s)
				v.sources, m.sources = append(v.sources, s), append(m.sources, s)
			}
		}
	}
	v.label()
	for _, s := range v.sources {
		c, ok := s.m.pod.Container(s.name)
		if !ok || s.state == busy || s.m.pod.Gone || v.off(s) {
			continue
		}
		switch {
		case v.previous:
			if s.state == idle && c.Last.Terminated != nil || s.state == broken && !hopeless(s.err) {
				v.begin(s, c)
			}
		case s.state == idle && c.Started(), s.state == broken && !hopeless(s.err):
			v.begin(s, c)
		case s.state == ended && c.Restarts > s.restarts:
			v.begin(s, c)
		}
	}
	v.place()
}

// reading is how many containers are read now.
func (v *View) reading() (n int) {
	for _, s := range v.sources {
		if s.state == busy {
			n++
		}
	}
	return n
}

// begin reads a container that nothing was read of so far, or goes on with it, if
// there is a stream left for it.
func (v *View) begin(s *source, c pods.Container) {
	switch none := s.lines == 0 && s.last.Lines == 0; {
	case s.state != busy && v.reading() >= mostStreams:
	case (v.previous || v.opt.Once) && !none:
		s.state = ended
	case v.previous || v.opt.Once || none && !s.whole && (v.mixed() || v.log.Len() == 0):
		v.open(s, c)
	default:
		v.read(s, c)
	}
}

// hopeless: asking again gives the same answer, until the user or somebody else
// did something about it.
func hopeless(err error) bool {
	return apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsNotFound(err)
}

// under is the ctx of all that is read of a container.
func (v *View) under(s *source) context.Context {
	if s.run == nil {
		s.run, s.stop = context.WithCancel(v.run)
	}
	return s.run
}

// share is what each of the containers has of something for all.
func (v *View) share(of int) int {
	if v.set == nil {
		return of
	}
	return of / max(len(v.sources), 1)
}

// open reads the last lines of a container.
func (v *View) open(s *source, c pods.Container) {
	s.state, s.restarts, s.opening = busy, c.Restarts, true
	page := logs.PageOptions{Container: s.name, Previous: v.previous, Lines: cmp.Or(v.opt.Lines, max(v.share(firstLines), leastLines)), Bytes: v.share(v.opt.Limits.Bytes)}
	v.b.ReadLog(v.under(s), s.m.ref, page, func(page logs.Page, err error) {
		s.opening = false
		if err != nil {
			v.broke(s, err)
		} else {
			s.begins = &part{s: s, lines: page.Lines, more: page.More}
		}
		v.place()
		v.opt.Changed()
	})
}

// place shows the first lines of the containers once those of all are there, and
// goes on from there.
func (v *View) place() {
	if !v.late && slices.ContainsFunc(v.sources, func(s *source) bool { return s.opening }) {
		return
	}
	var parts []*part
	for _, s := range v.sources {
		if s.begins != nil {
			parts = append(parts, s.begins)
			s.begins = nil
		}
	}
	if len(parts) == 0 {
		return
	}
	v.prepend(parts, true)
	for _, p := range parts {
		v.opened(p.s)
	}
}

// opened goes on after the first lines.
func (v *View) opened(s *source) {
	c, ok := s.m.pod.Container(s.name)
	if v.previous || v.opt.Once || (ok && c.State.Running == nil && c.Restarts == s.restarts) {
		s.state = ended
		return
	}
	v.read(s, c)
}

func (v *View) hold() int {
	if v.mixed() {
		return streamHold
	}
	return 0
}

// read follows a container, behind the last line that there is of it.
func (v *View) read(s *source, c pods.Container) {
	opts := logs.LogOptions{Container: s.name, Hold: v.hold()}
	switch {
	case s.last.Lines > 0:
		mark := s.last
		opts.After = &mark
	case s.lines > 0:
		opts.TailLines = new(int64) // without times there is no telling which are new
	case !s.whole && v.log.Len() > 0:
		opts.TailLines = new(int64(firstLines))
	}
	s.state, s.restarts = busy, c.Restarts
	ctx, stop := context.WithCancel(v.under(s))
	v.b.FollowLog(ctx, s.m.ref, opts, func(b logs.Batch) {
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
			if now, _ := s.m.pod.Container(s.name); now.Restarts > s.restarts {
				v.read(s, now)
			} else if now.State.Running != nil {
				// Its log goes on elsewhere, or it has ended and the watch does
				// not know yet.
				v.again(s)
			}
			v.tend() // others may have waited for the stream
		}
		v.opt.Changed()
	})
}

// mend reads on in the log of the container before the last restart: the last
// line that is here is not in that of the one that runs, which is read then.
func (v *View) mend(s *source) {
	mark := s.last
	lost := false
	v.b.FollowLog(v.under(s), s.m.ref, logs.LogOptions{Container: s.name, Previous: true, After: &mark, Hold: v.hold()}, func(b logs.Batch) {
		if b.Gap {
			lost = true
			v.remarkOn(s, "Lines may be missing here: the log was rotated, or the container restarted")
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
			v.remarkOn(s, "Lines may be missing here: the log was rotated")
		case !lost || mark != s.last:
			v.remarkOn(s, "The container was restarted")
		}
		s.told = true
		c, _ := s.m.pod.Container(s.name)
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
		if run.Err() != nil || s.state != state || v.cut || v.resting || s.m.pod.Gone || v.off(s) {
			return
		}
		if c, ok := s.m.pod.Container(s.name); ok && (v.previous || s.state == broken || c.State.Running != nil) {
			v.begin(s, c)
		}
		v.opt.Changed()
	})
}

// remarkOn puts a note on a container into the log.
func (v *View) remarkOn(s *source, text string) {
	whose := s.name
	if !v.all {
		whose = ""
	}
	if v.set != nil {
		whose = v.called(s.m) + " " + s.name
	}
	v.remark(whose, text)
}

func (v *View) remark(whose, text string) {
	if whose != "" {
		text = whose + ": " + text
	}
	v.log.Append([]logview.Line{{Text: []byte("── " + text + " ──"), Note: true}})
}

func (v *View) append(s *source, lines []logs.Line) {
	out := make([]logview.Line, len(lines))
	for i, l := range lines {
		if s.lines == 0 {
			s.first = logs.Mark{Time: l.Time}
		}
		if s.lines++; s.first.Lines == s.lines-1 && l.Time.Equal(s.first.Time) {
			s.first.Lines++
		}
		s.last.Pass(l)
		out[i] = logview.Line{From: s.origin, Time: l.Time, Text: l.Text}
	}
	if v.mixed() {
		v.log.Merge(out)
		return
	}
	v.log.Append(out)
}

// part is what was read of one container, to go before what is there.
type part struct {
	s     *source
	lines []logs.Line
	more  bool
	err   error
}

// prepend puts older lines of several containers among those that are there, by
// time. Of a container that has more, nobody knows what it wrote before its first
// line here; what others wrote before that is left for the next time. So it is with
// the first lines of one that comes later than the others.
func (v *View) prepend(parts []*part, begin bool) {
	var from time.Time
	for _, p := range parts {
		if p.more && len(p.lines) > 0 && p.lines[0].Time.After(from) {
			from = p.lines[0].Time
		}
	}
	if begin && slices.ContainsFunc(v.sources, func(s *source) bool { return s.more }) {
		if first := v.log.First(); first.After(from) {
			from = first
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
		for i < len(p.lines) && v.mixed() && p.lines[i].Time.Before(from) {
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
		out[i] = logview.Line{From: l.s.origin, Time: l.Time, Text: l.Text}
	}
	if v.mixed() {
		v.missing = v.log.Merge(out) < len(out) || v.missing
		return
	}
	v.missing = v.log.Prepend(out) < len(out) || v.missing
}

// Older says whether there are lines before the first one that can be read, and
// whether they are being read.
func (v *View) Older() (there, reading bool) {
	for _, s := range v.sources {
		there = there || s.more && !v.off(s) && !s.m.pod.Gone
		reading = reading || s.paging
	}
	return there && !v.cut && !v.missing && !v.log.Full(), reading
}

// Missing says whether older lines were read for which there was no room.
func (v *View) Missing() bool { return v.missing }

// OlderErr is why older lines could not be read the last time.
func (v *View) OlderErr() error { return v.noOlder }

// Ended says whether all that is read came to its end. A container that is started
// again may go on.
func (v *View) Ended() bool {
	return len(v.sources) > 0 && !slices.ContainsFunc(v.sources, func(s *source) bool { return s.state != ended && !s.m.pod.Gone && !v.off(s) })
}

// LoadOlder reads some of them, or all.
func (v *View) LoadOlder(all bool) {
	opening := slices.ContainsFunc(v.sources, func(s *source) bool { return s.opening })
	if there, reading := v.Older(); !there || reading || opening {
		return
	}
	v.noOlder = nil
	for _, s := range v.sources {
		s.paging = s.more && !v.off(s) && !s.m.pod.Gone
	}
	for _, s := range v.sources {
		if !s.paging {
			continue
		}
		page := logs.PageOptions{
			Container: s.name, Previous: v.previous, Before: s.first, Held: s.lines,
			Lines: max(v.share(firstLines), leastLines, s.lines), Bytes: max(v.share(v.opt.Limits.Bytes-v.log.Bytes()), 1),
		}
		if all {
			page.Lines = 0
		}
		v.b.ReadLog(v.under(s), s.m.ref, page, func(page logs.Page, err error) {
			if s.paging = false; err != nil {
				v.noOlder = err
				s.more = !errors.As(err, new(*apierrors.StatusError)) // a cluster that answered so does so again
			}
			s.older = &part{s: s, lines: page.Lines, more: page.More, err: err}
			if _, reading := v.Older(); !reading {
				v.placeOlder()
			}
			v.opt.Changed()
		})
	}
	v.opt.Changed()
}

func (v *View) placeOlder() {
	var parts []*part
	for _, s := range v.sources {
		if s.older != nil {
			parts = append(parts, s.older)
			s.older = nil
		}
	}
	v.prepend(parts, false)
}

// Whole is what of the cluster's logs is shown here, all of each and not only what
// was read, and a name for a file with it.
func (v *View) Whole() (of []logs.Whole, name string) {
	if v.set != nil {
		_, name, _ = strings.Cut(v.set.what, " ")
	} else if name = v.pods[0].ref.Name; !v.all {
		name += "-" + v.container
	}
	for _, s := range v.sources {
		if v.off(s) {
			continue
		}
		prefix := ""
		if v.set != nil {
			prefix = "[" + s.m.ref.Name + "/" + s.name + "] "
		} else if v.all && len(v.sources) > 1 {
			prefix = "[" + s.name + "] "
		}
		of = append(of, logs.Whole{Pod: s.m.ref, Container: s.name, Previous: v.previous, Prefix: prefix})
	}
	if v.previous {
		name += "-previous"
	}
	return of, cmp.Or(name, "pods") + ".log"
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

// forbidden is said of a container whose log the cluster did not give: as every button
// says it, if the user has no right to it.
func (v *View) forbidden(s *source, whose string) Notice {
	ref := s.m.ref
	why := v.b.Refused(cluster.ContextID(ref.Context), "logs", podsGVR, services.ObjectName{Namespace: ref.Namespace, Name: ref.Name})
	return Notice{Tone: Bad, Text: cmp.Or(why, "You may not read the logs of "+whose+": "+cluster.Cause(s.err)), Retry: true}
}

// Notice says how good the log is, and, while it has no line, why.
func (v *View) Notice() Notice {
	if v.set != nil {
		return v.noticeOfSet()
	}
	empty, pod := v.log.Len() == 0, &v.pods[0].pod
	switch {
	case pod.Gone:
		if empty {
			return Notice{Tone: Bad, Text: "The pod is not there any more, and its log is gone with it"}
		}
		return Notice{Tone: Bad, Text: "The pod is not there any more. This is what was read of its log"}
	case v.cut:
		return Notice{Tone: Bad, Text: "The cluster does not answer. The log goes on when it is back"}
	case !v.pods[0].known:
		return Notice{Text: "Reading the pod…"}
	}
	var out Notice
	worse := func(n Notice) {
		if out.Text == "" || n.Tone > out.Tone {
			out = n
		}
	}
	reading := slices.ContainsFunc(v.sources, func(s *source) bool { return s.opening })
	for _, s := range v.sources {
		c, ok := pod.Container(s.name)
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
			worse(v.forbidden(s, "this pod"))
		case s.state == broken && hopeless(s.err):
			worse(Notice{Tone: Bad, Text: "The log of " + s.name + " cannot be read: " + cluster.Cause(s.err), Retry: true})
		case s.state == broken && s.err != nil && !apierrors.IsBadRequest(s.err):
			worse(Notice{Tone: Warn, Text: "The log of " + s.name + " broke off, and is read again soon: " + cluster.Cause(s.err), Retry: true})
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
