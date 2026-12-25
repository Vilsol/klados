package yamlview

import (
	"bytes"
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/json"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// Drift compares the configuration that an object was last applied with with
// what is there, and follows the object. It belongs to the UI goroutine, and
// ends with the ctx it was opened with.
type Drift struct {
	// Lines are the comparison, nil if there is no difference.
	Lines []yamledit.Line

	ctx     context.Context
	backend backend.Backend
	ref     realtime.ObjectRef
	changed func()

	reading    bool
	came       bool // the watch has it since the read began
	err        error
	has        bool
	read       backend.Drift
	object     backend.Object
	seen       []byte // the watched object that the last read was for
	all, whole bool
	reveals    bool
}

// OpenDrift reads the object and follows it, until ctx ends. changed runs
// whenever something may be another one.
func OpenDrift(ctx context.Context, b backend.Backend, ref realtime.ObjectRef, changed func()) *Drift {
	d := &Drift{ctx: ctx, backend: b, ref: ref, changed: changed}
	d.Refresh()
	b.WatchObject(ctx, ref, func(o backend.Object) {
		was := d.there()
		d.object = o
		d.catchUp(!was)
		changed()
	})
	return d
}

// Ref is the object.
func (d *Drift) Ref() realtime.ObjectRef { return d.ref }

// Refresh reads the object again.
func (d *Drift) Refresh() {
	if d.reading {
		return
	}
	d.reading, d.came = true, false
	if r := d.object.Record; r != nil {
		d.seen = r.Object.JSON()
	}
	d.backend.ReadDrift(d.ctx, d.ref, func(read backend.Drift, err error) {
		if d.reading, d.err = false, err; err == nil {
			d.reveals = d.reveals && read.ResourceVersion == d.read.ResourceVersion
			d.read, d.has = read, true
			d.compare()
			d.catchUp(false)
		} else if d.came {
			d.Refresh() // what was in its way may be over
		}
		d.changed()
	})
}

// there reports whether the watch has the object as it is now.
func (d *Drift) there() bool {
	return d.object.Record != nil && d.object.Status.State == realtime.StateLive
}

// catchUp reads the object if the watch has it otherwise than it was read, or
// has it again (back) after a read that failed.
func (d *Drift) catchUp(back bool) {
	r := d.object.Record
	if d.reading {
		d.came = d.came || back && d.there()
	}
	if d.reading || !d.there() {
		return
	}
	if d.err != nil {
		if back || unreachable(d.err) || apierrors.IsNotFound(d.err) {
			d.Refresh()
		}
		return
	}
	if later(r.ResourceVersion, d.read.ResourceVersion) && (r.UID != d.read.UID || !sameSettings(d.seen, r.Object.JSON())) {
		d.Refresh()
	}
}

// sameSettings reports whether two versions of an object are the same but for
// what the cluster writes about it, which some objects have all the time. A
// field whose value the watch hides may be another one.
func sameSettings(a, b []byte) bool {
	settings := func(data []byte) []byte {
		o := map[string]any{}
		if json.Unmarshal(data, &o) != nil {
			return nil
		}
		u := unstructured.Unstructured{Object: o}
		if gvk := u.GroupVersionKind(); gvk.Group == "" && (gvk.Kind == "Secret" || gvk.Kind == "ConfigMap") {
			return nil
		}
		delete(o, "status")
		for _, field := range []string{"resourceVersion", "generation", "managedFields"} {
			unstructured.RemoveNestedField(o, "metadata", field)
		}
		out, _ := json.Marshal(o)
		return out
	}
	x := settings(a)
	return x != nil && bytes.Equal(x, settings(b))
}

func (d *Drift) compare() {
	read := d.read
	if d.reveals {
		read = *d.read.Values
	}
	now := read.Now
	if d.all {
		now = read.All
	}
	d.Lines = yamledit.Compare(read.Applied, now, d.whole)
}

// Hides reports whether the object is a Secret with values, and Reveals whether the Lines
// have them, as the user asked for: until they hide them, or the Secret changes.
func (d *Drift) Hides() bool   { return d.read.Values != nil }
func (d *Drift) Reveals() bool { return d.reveals }

// Reveal shows the values or hides them.
func (d *Drift) Reveal(on bool) {
	d.reveals = on && d.Hides()
	d.compare()
	d.changed()
}

// Body is what there is to show: Text once it was read. Problem says why it was
// not.
func (d *Drift) Body() Body {
	switch {
	case d.has:
		return Text
	case d.err != nil && !d.reading:
		return Failed
	}
	return Loading
}

// Problem says why there is nothing to compare.
func (d *Drift) Problem() Problem { return problemOf(d.err, d.ref.Name, unreachable(d.err)) }

// Applied reports whether there is a configuration to compare with.
func (d *Drift) Applied() bool { return d.read.Applied != "" }

// Unset counts the fields that the configuration does not set. All reports
// whether they are among the Lines, which they are not at first.
func (d *Drift) Unset() int { return d.read.Unset }
func (d *Drift) All() bool  { return d.all }

// SetAll shows them or not.
func (d *Drift) SetAll(on bool) {
	d.all = on
	d.compare()
	d.changed()
}

// Whole reports whether the Lines have also all that is the same, which they
// have not at first. SetWhole changes that.
func (d *Drift) Whole() bool { return d.whole }

func (d *Drift) SetWhole(on bool) {
	d.whole = on
	d.compare()
	d.changed()
}
