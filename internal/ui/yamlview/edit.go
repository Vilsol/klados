package yamlview

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/schema"
	"github.com/Vilsol/klados/internal/ui/editor/text"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// edit is a text that the user changes.
type edit struct {
	// base is the version that the text was made from, and is saved as.
	base backend.YAML
	// newest is the last version read since, base while there is none, and
	// fields what is different in it.
	newest backend.YAML
	fields []string
	// has: newest has all that the user changed.
	has bool

	saving bool
	sent   string // the text being saved
	err    error  // of the last save, until the next one
	// steps are the changes of base, which undoing takes back.
	steps []step
	// clashes is how many changes of the cluster the last Rebase left out.
	clashes int
}

type step struct {
	before, after text.Rope
	from, to      backend.YAML
}

// Editing reports whether the text can be changed, and Saving whether it is on
// its way to the cluster.
func (v *View) Editing() bool { return v.edit != nil }
func (v *View) Saving() bool  { return v.edit != nil && v.edit.saving }

// Locked is why the text cannot be changed, "" if it can.
func (v *View) Locked() string {
	switch {
	case v.opt.Locked == nil:
		return "it can only be read here"
	case v.opt.Locked() != "":
		return v.opt.Locked()
	case v.gone():
		return "it was deleted from the cluster"
	}
	return ""
}

// Blocked is why the text cannot be saved now, "" if it can.
func (v *View) Blocked() string {
	if why := v.Locked(); why != "" || !v.cut {
		return why
	}
	return "the cluster is unreachable"
}

// Edit lets the user change the text, once the newest version is there.
func (v *View) Edit() {
	if v.edit != nil || v.Session == nil || v.Locked() != "" {
		return
	}
	if v.outdated(v.read) && !v.down() {
		v.begin = true
		v.Refresh()
		return
	}
	v.start()
	v.changed()
}

func (v *View) start() {
	v.begin = false
	base := v.read
	base.Text = v.text()
	v.edit = &edit{base: base, newest: base}
	v.Session.SetLinter(v.lint)
	v.wantSchema()
	v.Session.Doc.Begin() // an undo ends here
}

// Cancel gives up what was typed, and shows the newest version.
func (v *View) Cancel() {
	if v.edit != nil {
		v.finish(v.edit.newest)
		v.changed()
	}
}

func (v *View) finish(y backend.YAML) {
	v.edit = nil
	v.Session.SetLinter(nil)
	v.Session.Refused = nil
	at := v.readAt
	v.show(y)
	v.readAt = at
}

// Unsaved reports whether something that was typed would be lost with the View.
func (v *View) Unsaved() bool {
	e := v.edit
	return e != nil && !e.has && v.text() != e.base.Text
}

// typed sees every change of the text.
func (v *View) typed(old, now text.Rope, _ editor.Change) {
	e := v.edit
	if e == nil {
		return
	}
	e.has, e.clashes = false, 0
	for _, s := range e.steps {
		switch {
		case old.Same(s.after) && now.Same(s.before):
			e.base = s.from
		case old.Same(s.before) && now.Same(s.after):
			e.base = s.to
		default:
			continue
		}
		e.compare(now.String())
	}
}

// found takes in what the cluster has now.
func (e *edit) found(y backend.YAML, mine string) {
	if _, uncertain := errors.AsType[*cluster.UncertainWriteError](e.err); uncertain && !e.saving {
		if e.err = nil; y.ResourceVersion == e.base.ResourceVersion {
			e.err = errors.New("the cluster did not get it. Save again")
		}
	}
	e.newest = y
	e.compare(mine)
}

func (e *edit) compare(mine string) {
	e.fields = yamledit.Fields(e.base.Text, e.newest.Text)
	if e.has = false; e.newer() && mine != e.base.Text {
		merged, _ := yamledit.Merge(e.base.Text, e.newest.Text, mine)
		e.has = merged == e.newest.Text
	}
}

func (e *edit) newer() bool { return e.newest.ResourceVersion != e.base.ResourceVersion }

// catchUp reads the object if the cluster has a version that an edit does not
// know, or may have.
func (v *View) catchUp() {
	e := v.edit
	if e == nil || v.reading != nil || v.cut {
		return
	}
	_, uncertain := errors.AsType[*cluster.UncertainWriteError](e.err)
	if v.outdated(e.newest) || uncertain && v.there() {
		v.load()
	}
}

// Newer reports whether the object changed in the cluster since the version
// that the text was made from, so that it cannot be saved: first Rebase or
// Take. It is false when all that was typed is in the cluster (Has).
func (v *View) Newer() bool { return v.edit != nil && v.edit.newer() && !v.edit.has }

// Has reports whether the newest version has all that was typed: a save took
// effect whose answer was lost, or somebody made the same change.
func (v *View) Has() bool { return v.edit != nil && v.edit.has }

// Rebase puts what was typed on top of the newest version. Where both changed
// the same lines, it stays as typed.
func (v *View) Rebase() {
	if e := v.edit; e != nil && !e.saving {
		merged, clashes := yamledit.Merge(e.base.Text, e.newest.Text, v.text())
		v.move(merged)
		e.clashes = clashes
		v.changed()
	}
}

// Take replaces what was typed by the newest version. Undo brings it back.
func (v *View) Take() {
	if e := v.edit; e != nil && !e.saving {
		v.move(e.newest.Text)
		v.changed()
	}
}

// move makes to the text, and newest what it is made from.
func (v *View) move(to string) {
	e := v.edit
	before := v.Session.Doc.Text()
	v.Session.Rebase(to)
	e.steps = append(e.steps, step{before, v.Session.Doc.Text(), e.base, e.newest})
	e.base, e.fields, e.has, e.err = e.newest, nil, false, nil
	v.Session.Refused = nil
}

// Theirs is what changed in the cluster since the version that the text was
// made from, and Mine what the user changed in it.
func (v *View) Theirs() []yamledit.Line {
	return yamledit.Compare(v.edit.base.Text, v.edit.newest.Text, false)
}

func (v *View) Mine() []yamledit.Line { return yamledit.Compare(v.edit.base.Text, v.text(), false) }

// Save sends the text to the cluster, one at a time, and ends the edit when it
// is there. The user can go on typing meanwhile: that is an edit of what was
// saved. With nothing typed, nothing is sent.
func (v *View) Save() {
	e := v.edit
	if e == nil || e.saving || v.Blocked() != "" {
		return
	}
	mine := v.text()
	if mine == e.base.Text {
		v.Cancel()
		return
	}
	e.saving, e.err, e.sent = true, nil, mine
	v.Session.Refused = nil
	v.backend.SaveYAML(v.opt.Window, v.ref, e.base, mine, v.managed, func(saved backend.YAML, err error) {
		e.saving = false
		if v.ctx.Err() != nil || v.edit != e {
			v.opt.Late(err)
			return
		}
		if err != nil {
			v.refused(err)
		} else {
			v.stored(saved)
		}
		v.changed()
	})
	v.changed()
}

func (v *View) stored(saved backend.YAML) {
	e, mine := v.edit, v.text()
	if mine == e.sent {
		v.finish(saved)
		v.readAt, v.saved = time.Now(), true
		return
	}
	e.newest = saved
	merged, _ := yamledit.Merge(e.sent, saved.Text, mine)
	v.move(merged)
	v.catchUp()
}

func (v *View) refused(err error) {
	e := v.edit
	e.err = err
	r := v.Session.Doc.Text()
	if at, is := errors.AsType[*yamledit.Error](err); is {
		v.Session.Refused = []editor.Diagnostic{editor.LineProblem(r, at.Line, at.Text)}
	} else if refused, is := errors.AsType[*yamledit.Refused](err); is {
		for _, at := range refused.At {
			v.Session.Refused = append(v.Session.Refused, editor.LineProblem(r, at.Line, at.Text))
		}
	}
	if apierrors.IsConflict(err) && !e.newer() {
		v.load()
	}
	v.catchUp()
}

// lint is the Linter of an edit.
func (v *View) lint(t string) ([]editor.Diagnostic, error) {
	docs, wrong := yamledit.CheckOne(t)
	return schema.Validate(text.New(t), docs, wrong, func(string, string) *schema.Schema { return v.schema.Load() }), nil
}

// wantSchema has the schema of the kind read, unless it is or is being read.
func (v *View) wantSchema() {
	if v.asked || v.opt.Kind == "" {
		return
	}
	v.asked = true
	v.backend.Schema(v.ctx, cluster.ContextID(v.ref.Context), backend.Kind{GVR: v.ref.GVR, Kind: v.opt.Kind}, func(got map[string]any, err error) {
		if err != nil {
			v.asked = false // whoever needs it next asks again
		} else if s := schema.OfKind(got); s != nil {
			v.schema.Store(s)
			v.opt.Recheck()
		}
	})
}

// Help is the completion and the hover of the text.
func (v *View) Help() editor.Completer {
	return &schema.Completer{For: func(string, string) *schema.Schema {
		v.wantSchema()
		return v.schema.Load()
	}}
}

// named is how many fields a Notice names.
const named = 4

func (v *View) editNotice(at string) Notice {
	e := v.edit
	_, uncertain := errors.AsType[*cluster.UncertainWriteError](e.err)
	before := ""
	if apierrors.IsConflict(e.err) {
		before = "Not saved. "
	}
	switch {
	case e.saving:
		return Notice{Quiet, "Saving…"}
	case uncertain:
		return Notice{Warn, "It is not known whether this was saved: " + yamledit.Reason(e.err) + ". What you typed stays here"}
	case v.down():
		return Notice{Warn, "Cluster unreachable. What you typed stays here, and can be saved once it answers"}
	case v.gone():
		return Notice{Bad, "Deleted from the cluster while you edited it. What you typed stays here"}
	case e.has:
		return Notice{Info, "The cluster has all that you changed"}
	case e.newer() && e.newest.UID != e.base.UID:
		return Notice{Warn, before + "Deleted and created again while you edited it"}
	case e.newer() && len(e.fields) == 0:
		return Notice{Warn, before + "Changed in the cluster while you edited it, but nothing that you see"}
	case e.newer():
		what := strings.Join(e.fields[:min(named, len(e.fields))], ", ")
		if more := len(e.fields) - named; more > 0 {
			what += fmt.Sprintf(" and %d more", more)
		}
		return Notice{Warn, before + "Changed in the cluster while you edited it: " + what}
	case before != "" && v.reading != nil:
		return Notice{Warn, "Not saved. It changed in the cluster: reading what"}
	case e.err != nil:
		return Notice{Bad, "Not saved: " + yamledit.Reason(e.err)}
	case v.Locked() != "":
		return Notice{Warn, "It cannot be saved: " + v.Locked()}
	case e.clashes > 0:
		return Notice{Warn, fmt.Sprintf("On top of the version of %s now. Where both changed the same lines (%d), yours stay: look through your changes", at, e.clashes)}
	case len(e.steps) > 0 && slices.ContainsFunc(e.steps, func(s step) bool { return s.to == e.base }):
		return Notice{Quiet, "On top of the version of " + at + " now"}
	}
	return Notice{Quiet, "Editing the version of " + at}
}
