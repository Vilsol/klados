// Package yamlview is the YAML of one object as a reader sees it, without the
// drawing: read from the cluster, all values in it, and compared with the
// object's watch, so that it can say that there is a newer version. It never
// replaces the text by itself: the reader asks for that (Refresh), and keeps
// their place.
//
// The text holds what the object holds, the values of Secrets too. It is not
// for logs.
package yamlview

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/editor"
)

// Body is what the view is made of.
type Body int

const (
	// Loading: nothing was read yet.
	Loading Body = iota
	// Failed: nothing was read yet, and Problem says why.
	Failed
	// Text: Session has the YAML, and Notice says how good it is.
	Text
)

// Tone of a Notice.
type Tone int

const (
	// Quiet: nothing to do about it.
	Quiet Tone = iota
	// Info: there is something newer.
	Info
	// Warn: it is not known whether there is.
	Warn
	// Bad: it is not there any more, or could not be read again.
	Bad
)

// Notice is what there is to say about the text, in a line.
type Notice struct {
	Tone Tone
	Text string
}

// Problem is what to show when there is no text.
type Problem struct{ Title, Text string }

// View is the YAML of one object. It belongs to the UI goroutine, and ends
// with the ctx it was opened with.
type View struct {
	// Session is the text with the reader's place in it; nil unless Body is
	// Text. It stays the same one when the object is read again.
	Session *editor.Session

	ctx     context.Context
	backend backend.Backend
	ref     realtime.ObjectRef
	changed func()

	managed bool
	reading context.CancelFunc // nil while no read is under way
	err     error              // of the last read
	read    backend.YAML       // without its Text
	readAt  time.Time
	object  backend.Object // the last of the watch
	// unwatched: the watch is in a state in which it hears of no changes, or
	// was, and is not back yet.
	unwatched bool
	// cut: the context has no connection that works.
	cut bool
}

// Open reads the object and follows it, until ctx ends. changed runs whenever
// something the View returns has changed.
func Open(ctx context.Context, b backend.Backend, ref realtime.ObjectRef, changed func()) *View {
	v := &View{ctx: ctx, backend: b, ref: ref, changed: changed}
	v.load()
	b.WatchObject(ctx, ref, v.follow)
	b.WatchContexts(ctx, func(contexts []cluster.KubeContext) {
		i := slices.IndexFunc(contexts, func(c cluster.KubeContext) bool { return string(c.ID) == ref.Context })
		cut := i < 0 || contexts[i].Status == cluster.StatusError || contexts[i].Status == cluster.StatusDisconnected
		if i >= 0 && contexts[i].Status == cluster.StatusConnecting {
			cut = v.cut // it only tries again
		}
		if cut != v.cut {
			v.cut = cut
			v.changed()
		}
	})
	return v
}

// Ref is the object.
func (v *View) Ref() realtime.ObjectRef { return v.ref }

func (v *View) load() {
	if v.reading != nil {
		v.reading()
	}
	ctx, cancel := context.WithCancel(v.ctx)
	v.reading = cancel
	v.backend.ReadYAML(ctx, v.ref, v.managed, func(y backend.YAML, err error) {
		cancel()
		v.reading, v.err = nil, err
		if err == nil {
			v.readAt = time.Now()
			if v.Session == nil {
				v.Session = editor.NewSession(y.Text)
			} else {
				v.Session.Reload(y.Text)
			}
			v.read = y
			v.read.Text = ""
		}
		v.changed()
	})
}

func (v *View) follow(o backend.Object) {
	was := v.there()
	v.object = o
	switch o.Status.State {
	case realtime.StateLive:
		v.unwatched = false
	case realtime.StateForbidden, realtime.StateUnsupported, realtime.StateTooLarge, realtime.StateInvalidQuery, realtime.StateError:
		v.unwatched = true
	}
	if v.err != nil && v.reading == nil && v.there() && (!was || unreachable(v.err) || apierrors.IsNotFound(v.err)) {
		// What was in the way of the read is over.
		if v.err = nil; v.Session == nil {
			v.load()
		}
	}
	v.changed()
}

// there reports whether the watch has the object as it is now.
func (v *View) there() bool {
	return v.object.Record != nil && v.object.Status.State == realtime.StateLive
}

// Refresh reads the object again.
func (v *View) Refresh() {
	v.load()
	v.changed()
}

// Reading reports whether a read is under way.
func (v *View) Reading() bool { return v.reading != nil }

// ManagedFields reports whether metadata.managedFields is shown, which it is
// not at first. SetManagedFields reads the object again.
func (v *View) ManagedFields() bool { return v.managed }

// SetManagedFields shows or hides metadata.managedFields.
func (v *View) SetManagedFields(show bool) {
	if v.managed != show {
		v.managed = show
		v.Refresh()
	}
}

// Body is what there is to show.
func (v *View) Body() Body {
	switch {
	case v.Session != nil:
		return Text
	case v.err != nil && v.reading == nil:
		return Failed
	}
	return Loading
}

// Problem says why there is no text.
func (v *View) Problem() Problem {
	switch {
	case v.err == nil:
		return Problem{}
	case v.down():
		return Problem{"Cluster unreachable", v.err.Error() + ". The object is read once the cluster answers."}
	case apierrors.IsNotFound(v.err):
		return Problem{"Not found", v.ref.Name + " is not in the cluster."}
	}
	return Problem{"Could not read " + v.ref.Name, v.err.Error()}
}

// Notice says how good the text is.
func (v *View) Notice() Notice {
	at := v.readAt.Format("15:04:05")
	rec, state := v.object.Record, v.object.Status.State
	newer := rec != nil && later(rec.ResourceVersion, v.read.ResourceVersion)
	switch {
	case v.Session == nil:
		return Notice{}
	case v.down():
		return Notice{Warn, "Cluster unreachable. Read at " + at}
	case apierrors.IsNotFound(v.err), v.err == nil && rec == nil && state == realtime.StateLive:
		return Notice{Bad, "Deleted from the cluster. Read at " + at}
	case v.err != nil:
		return Notice{Bad, "Could not read it again: " + v.err.Error()}
	case newer && rec.UID != v.read.UID:
		return Notice{Info, "Deleted and created again since it was read at " + at}
	case newer:
		return Notice{Info, "Changed since it was read at " + at}
	case v.unwatched:
		return Notice{Quiet, "Read at " + at + ". Changes are not watched"}
	}
	return Notice{Quiet, "Read at " + at}
}

// down reports whether the cluster does not answer, as the last read or the
// state of the connection has it.
func (v *View) down() bool { return v.cut || unreachable(v.err) }

func unreachable(err error) bool {
	_, is := errors.AsType[*cluster.UnavailableError](err)
	return is
}

// later reports whether resource version a came after b. The watch is behind
// at times, and then has an older version than the one read. Versions that are
// no numbers have no order.
func later(a, b string) bool {
	x, errA := strconv.ParseUint(a, 10, 64)
	y, errB := strconv.ParseUint(b, 10, 64)
	if errA != nil || errB != nil {
		return a != b
	}
	return x > y
}
