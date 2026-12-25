package podlogs

import (
	"context"
	"time"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/logview"
)

// Backend is what a View needs of a backend.Backend, whose rules hold here too. Of
// a List only Status and Window are asked.
type Backend interface {
	WatchContexts(ctx context.Context, fn func([]cluster.KubeContext))
	WatchObject(ctx context.Context, ref realtime.ObjectRef, fn func(backend.Object))
	OpenList(ctx context.Context, id cluster.ContextID, gvr string, q backend.Query, changed func()) backend.List
	ReadLog(ctx context.Context, pod logs.Pod, page logs.PageOptions, fn func(logs.Page, error))
	FollowLog(ctx context.Context, pod logs.Pod, opts logs.LogOptions, fn func(logs.Batch), ended func(error))
	Refused(id cluster.ContextID, action, gvr string, objects ...services.ObjectName) string
}

// Log is where the lines of a View go. Each says of its lines what logview.Store does.
type Log interface {
	Append(lines []logview.Line)
	// Prepend and Merge return how many of the lines there was room for.
	Prepend(lines []logview.Line) int
	Merge(lines []logview.Line) int
	Clear()
	// Hide shows no lines of these origins.
	Hide(from map[int]bool)
	AddOrigin(o logview.Origin) int
	SetOrigin(from int, o logview.Origin)

	Len() int
	Bytes() int
	Full() bool
	// First is the time of the first line, zero for none.
	First() time.Time
}

// viewed is the Log of a window of this process.
type viewed struct{ *logview.View }

func (l viewed) Append(lines []logview.Line) {
	for _, line := range lines {
		l.S.Append(line)
	}
	l.Sync()
}

func (l viewed) Prepend(lines []logview.Line) int {
	defer l.Sync()
	return l.S.Prepend(lines)
}

func (l viewed) Clear() {
	l.S.Clear()
	l.Hide(nil)
	l.ToEnd()
}

func (l viewed) Len() int   { return l.S.Len() }
func (l viewed) Bytes() int { return l.S.Bytes() }
func (l viewed) Full() bool { return l.S.Full() }

func (l viewed) First() time.Time {
	first, _ := l.S.Range()
	line, _ := l.S.Line(first)
	return line.Time
}

// Held is what a Log has of a container: a View that is opened with it goes on
// from there.
type Held struct {
	Pod       string    `json:"pod"`
	UID       string    `json:"uid"`
	Container string    `json:"container"`
	First     logs.Mark `json:"first"`
	Last      logs.Mark `json:"last"`
	Lines     int       `json:"lines"`
	// More: there are older ones. Gone: the pod is not there any more, and the Log
	// says so.
	More bool `json:"more"`
	Gone bool `json:"gone"`
}

// Source is a container whose lines have the origin From.
type Source struct {
	From int  `json:"from"`
	Held Held `json:"held"`
}

// Sources are the containers that are read, or were.
func (v *View) Sources() []Source {
	out := make([]Source, len(v.sources))
	for i, s := range v.sources {
		out[i] = Source{s.origin, Held{
			Pod: s.m.ref.Name, UID: s.m.pod.UID, Container: s.name,
			First: s.first, Last: s.last, Lines: s.lines, More: s.more, Gone: s.m.pod.Gone,
		}}
	}
	return out
}

// resume has a source go on behind what the Log has of it, if that is of this pod.
func (v *View) resume(s *source) {
	for _, h := range v.opt.Held {
		if h.Pod != s.m.ref.Name || h.Container != s.name || h.Lines == 0 {
			continue
		}
		if h.UID != s.m.pod.UID {
			s.whole = true
			if !s.m.other {
				s.m.other = true
				v.remark(v.called(s.m), anotherPod)
			}
			return
		}
		s.first, s.last, s.lines, s.more = h.First, h.Last, h.Lines, h.More
	}
}
