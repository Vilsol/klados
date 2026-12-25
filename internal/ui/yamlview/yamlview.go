// Package yamlview is the YAML of one object as a user sees and edits it,
// without the drawing: read from the cluster, all values in it, and compared
// with the object's watch, so that it can say that there is a newer version. It
// never replaces the text by itself: the user asks for that (Refresh, and while
// they edit Rebase and Take), and keeps their place.
//
// An edit is made from one version of the object, and saved as that one: when
// there is a newer one by then, the cluster refuses the save, and the user is
// asked what to do. What they typed stays, whatever becomes of the object, the
// cluster or a save, until they give it up (Cancel, or the end of the ctx: ask
// Unsaved first).
//
// The text holds what the object holds, the values of Secrets too. It is not
// for logs.
package yamlview

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/schema"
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
	opt     Options

	managed bool
	reading context.CancelFunc // nil while no read is under way
	came    bool               // the watch has it since the read began
	err     error              // of the last read
	read    backend.YAML       // without its Text
	readAt  time.Time
	object  backend.Object // the last of the watch
	// unwatched: the watch is in a state in which it hears of no changes, or
	// was, and is not back yet.
	unwatched bool
	// cut: the context has no connection that works.
	cut bool

	edit *edit // nil while the text is only read
	// begin: the edit starts with what is being read.
	begin bool
	// saved: what there is was read by saving it.
	saved bool

	schema atomic.Pointer[schema.Schema] // nil until it is there
	asked  bool                          // for it
}

// Options of a View.
type Options struct {
	// Changed runs whenever something the View returns has changed, Recheck when the
	// Linter would now find something else.
	Changed, Recheck func()
	// Kind of the object, "Pod", whose schema completes, explains and checks the
	// text. "" for none.
	Kind string
	// Locked is why the object cannot be changed, "" if it can. Without it, it
	// cannot.
	Locked func() string
	// Window is the ctx of the window: a save goes on when the View ends. Late
	// is then given what became of it, nil for saved.
	Window context.Context
	Late   func(error)
}

// Open reads the object and follows it, until ctx ends.
func Open(ctx context.Context, b backend.Backend, ref realtime.ObjectRef, opt Options) *View {
	v := &View{ctx: ctx, backend: b, ref: ref, opt: opt}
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
			v.catchUp()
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
	v.reading, v.came = cancel, false
	v.backend.ReadYAML(ctx, v.ref, v.managed, func(y backend.YAML, err error) {
		cancel()
		v.reading, v.err = nil, err
		switch {
		case err != nil && v.came:
			v.load() // what was in its way may be over
		case err != nil:
			v.begin = false
		case v.edit != nil:
			v.readAt = time.Now()
			v.edit.found(y, v.text())
			v.catchUp()
		default:
			v.show(y)
			v.saved = false
			if v.begin && v.Locked() == "" {
				v.start()
			}
			v.begin = false
		}
		v.changed()
	})
}

// show makes y the text.
func (v *View) show(y backend.YAML) {
	v.readAt = time.Now()
	if v.Session == nil {
		v.Session = editor.NewSession(y.Text)
		v.Session.Doc.Observe(v.typed)
	} else {
		v.Session.Reload(y.Text)
	}
	v.read = y
	v.read.Text = ""
}

// Anew makes everything that is over the text from the start, but for an edit: it
// can go on, without what undo had.
func (v *View) Anew() {
	if v.Session == nil {
		return
	}
	v.Session = editor.NewSession(v.text())
	v.Session.Doc.Observe(v.typed)
	if v.edit != nil {
		v.edit.steps = nil
		v.Session.SetLinter(v.lint)
	}
}

func (v *View) changed() { v.opt.Changed() }

func (v *View) text() string { return v.Session.Doc.Text().String() }

func (v *View) follow(o backend.Object) {
	was := v.there()
	v.object = o
	switch o.Status.State {
	case realtime.StateLive:
		v.unwatched = false
	case realtime.StateForbidden, realtime.StateUnsupported, realtime.StateTooLarge, realtime.StateInvalidQuery, realtime.StateError:
		v.unwatched = true
	}
	v.came = v.came || v.there() && !was
	if v.err != nil && v.reading == nil && v.there() && (!was || unreachable(v.err) || apierrors.IsNotFound(v.err)) {
		// What was in the way of the read is over.
		if v.err = nil; v.Session == nil {
			v.load()
		}
	}
	v.catchUp()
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

// SetManagedFields shows or hides metadata.managedFields. While the text is
// edited they stay as they are.
func (v *View) SetManagedFields(show bool) {
	if v.managed != show && v.edit == nil {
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
func (v *View) Problem() Problem { return problemOf(v.err, v.ref.Name, v.down()) }

func problemOf(err error, name string, down bool) Problem {
	switch {
	case err == nil:
		return Problem{}
	case down:
		return Problem{"Cluster unreachable", cluster.Cause(err) + ". The object is read once the cluster answers."}
	case apierrors.IsNotFound(err):
		return Problem{"Not found", name + " is not in the cluster."}
	}
	return Problem{"Could not read " + name, cluster.Cause(err)}
}

// Notice says how good the text is.
func (v *View) Notice() Notice {
	at := v.readAt.Format("15:04:05")
	switch {
	case v.Session == nil:
		return Notice{}
	case v.edit != nil:
		return v.editNotice(at)
	case v.down():
		return Notice{Warn, "Cluster unreachable. Read at " + at}
	case v.gone():
		return Notice{Bad, "Deleted from the cluster. Read at " + at}
	case v.err != nil:
		return Notice{Bad, "Could not read it again: " + cluster.Cause(v.err)}
	case v.outdated(v.read) && v.object.Record.UID != v.read.UID:
		return Notice{Info, "Deleted and created again since it was read at " + at}
	case v.outdated(v.read):
		return Notice{Info, "Changed since it was read at " + at}
	case v.unwatched:
		return Notice{Quiet, "Read at " + at + ". Changes are not watched"}
	case v.saved:
		return Notice{Quiet, "Saved at " + at}
	}
	return Notice{Quiet, "Read at " + at}
}

// gone reports whether the object is not in the cluster.
func (v *View) gone() bool {
	return apierrors.IsNotFound(v.err) || v.err == nil && v.object.Record == nil && v.object.Status.State == realtime.StateLive
}

// outdated reports whether the watch has a later version than y.
func (v *View) outdated(y backend.YAML) bool {
	return v.object.Record != nil && later(v.object.Record.ResourceVersion, y.ResourceVersion)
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
