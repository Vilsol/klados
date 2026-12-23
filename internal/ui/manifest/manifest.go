// Package manifest is how a user sends objects to a cluster that they wrote
// down, without the drawing: a Draft is a text with any number of them, which is
// applied, or one that begins as a template and is created. The text is checked
// as it is typed: its syntax, and against the kinds, their schemas and the
// namespaces of the cluster. Then the cluster is asked what each object would
// change (a dry run, which changes nothing), the user is shown that and asked,
// and the objects go out one after another, each at most once.
//
// The text holds what the objects hold, the values of Secrets too. It is not
// for logs, and is gone with the Draft.
package manifest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/schema"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// Stage of a Draft.
type Stage int

const (
	// Writing: the user changes the text.
	Writing Stage = iota
	// Trying: the cluster is asked what each object would change.
	Trying
	// Asking: the Items say so, and the user is asked.
	Asking
	// Sending: they are on their way.
	Sending
	// Done: the Items say what became of them.
	Done
)

// State of an Item.
type State int

const (
	// Waiting: the cluster was not asked yet.
	Waiting State = iota
	// Ready to be sent.
	Ready
	// Barred: it is not sent, and Err says why.
	Barred
	// Underway to the cluster.
	Underway
	// Created, Changed and Same are what became of it. Same: nothing did.
	Created
	Changed
	Same
	// Failed: the cluster refused it, as Err says.
	Failed
	// Unsure: it was sent, and the answer did not come.
	Unsure
	// Unsent: it was not its turn yet when that ended.
	Unsent
)

// atOnce is how many objects are tried at a time.
const atOnce = 4

// Item is an object of the text.
type Item struct {
	Kind, Namespace, Name, GVR string
	// Line where it begins, from 1.
	Line  int
	State State
	Err   error
	// Trial is what it would change, unless its Untried says why the cluster was
	// not asked.
	Trial backend.Trial

	object map[string]any
	doc    *yamledit.Doc
	asked  bool
}

// Title names the object: "Deployment shop/web".
func (i *Item) Title() string {
	name := i.Name
	if i.Namespace != "" {
		name = i.Namespace + "/" + name
	}
	return strings.TrimSpace(i.Kind + " " + name)
}

// Options of a Draft.
type Options struct {
	Backend backend.Backend
	Post    backend.Post
	// Window is the ctx of the window: what was sent goes on without the Draft.
	Window  context.Context
	Context cluster.ContextID
	// Namespace is that of the objects that say none.
	Namespace string
	// Create objects of Kind, from a template. Otherwise objects are applied.
	Create bool
	Kind   backend.Kind
	// Locked is why nothing can be sent, "" if it can.
	Locked func() string
	// Changed runs whenever something may be another one, Recheck when the
	// Linter would now find something else.
	Changed, Recheck func()
	// Made runs when all that was sent has been done.
	Made func(items []*Item)
}

// Draft is the text and what becomes of it. It belongs to the UI goroutine, and
// ends with the ctx it was opened with.
type Draft struct {
	Session *editor.Session
	Stage   Stage
	Items   []*Item
	// Force takes over the fields that others manage. Without it the objects with
	// a conflict are left out.
	Force bool
	// Trouble is why what was asked for last, a check say, did not come to its end,
	// "" if it did.
	Trouble string
	// Templates are those of the kind, nil while they load, and Template the one
	// that was used last.
	Templates []resource.Template
	Template  int

	opt    Options
	ctx    context.Context
	known  atomic.Pointer[known]
	wanted map[string]bool // the schemas that were asked for
	given  string          // the text as it was before the user typed
	trial  context.Context
	end    context.CancelFunc // of trial
	busy   int
	// waits: a check begins once it is known what the cluster serves.
	waits   bool
	stopped bool
}

// Open begins one, until ctx ends.
func Open(ctx context.Context, opt Options) *Draft {
	d := &Draft{Session: editor.NewSession(""), ctx: ctx, opt: opt, wanted: map[string]bool{}}
	d.known.Store(&known{namespace: opt.Namespace, create: opt.Create})
	d.Session.SetLinter(d.lint)
	b := opt.Backend
	b.WatchKinds(ctx, opt.Context, func(kinds []backend.Kind) {
		d.learn(func(k *known) { k.kinds = byName(kinds) })
	})
	b.WatchNamespaces(ctx, opt.Context, func(ns backend.Namespaces) {
		d.learn(func(k *known) { k.namespaces = namesIn(ns) })
	})
	if opt.Create {
		b.Templates(ctx, opt.Context, opt.Kind, func(got []resource.Template, err error) {
			if err != nil {
				d.Trouble = "There is no template: " + yamledit.Reason(err)
			} else {
				d.Templates = got
				if d.Template = -1; !d.Unsent() {
					d.Use(0)
				}
			}
			opt.Changed()
		})
	}
	return d
}

// learn has the checks go by something new.
func (d *Draft) learn(what func(*known)) {
	k := *d.known.Load()
	what(&k)
	d.known.Store(&k)
	if d.waits && k.kinds != nil {
		d.begin()
	}
	d.opt.Recheck()
	d.opt.Changed()
}

// Create reports whether objects are created, and not applied.
func (d *Draft) Create() bool { return d.opt.Create }

// Kind is the one of Options.
func (d *Draft) Kind() backend.Kind { return d.opt.Kind }

func (d *Draft) text() string { return d.Session.Doc.Text().String() }

// Use begins with a template. Undo brings back what was there.
func (d *Draft) Use(template int) {
	d.Template = template
	d.Put(filled(d.Templates[template].Content, d.opt.Kind, d.opt.Namespace))
}

// Put replaces the text by one that nobody typed: that of a file. Undo brings
// back what was there.
func (d *Draft) Put(text string) {
	d.given = strings.ReplaceAll(text, "\r\n", "\n")
	d.Session.Rebase(d.given)
	d.Session.Doc.SetCursor(0, false)
}

// Unsent reports whether something that was typed would be lost with the Draft.
func (d *Draft) Unsent() bool {
	if d.Stage == Done && !slices.ContainsFunc(d.Items, func(i *Item) bool { return i.State != Created && i.State != Changed && i.State != Same }) {
		return false
	}
	text := d.text()
	return d.Stage == Sending || text != d.given && strings.TrimSpace(text) != ""
}

// Unready is why the text cannot be checked now, "" if it can.
func (d *Draft) Unready() string {
	if strings.TrimSpace(d.text()) == "" {
		return "there is nothing in it yet"
	}
	return ""
}

// Check asks the cluster what each object would change. A text that cannot be
// read is not asked about: the Session has the problem.
func (d *Draft) Check() {
	if d.Stage != Writing || d.Unready() != "" {
		return
	}
	d.Stage, d.Items, d.Force, d.Trouble, d.Session.Refused = Trying, nil, false, "", nil
	d.trial, d.end = context.WithCancel(d.ctx)
	if d.waits = d.known.Load().kinds == nil; !d.waits {
		d.begin()
	}
	d.opt.Changed()
}

func (d *Draft) begin() {
	d.waits = false
	ctx, text, k := d.trial, d.text(), d.known.Load()
	go func() {
		docs, err := yamledit.ParseAll(text)
		items, _ := k.items(docs)
		for _, item := range items {
			if item.Trial.Untried != "" {
				item.Trial.Lines, _ = yamledit.Whole(item.object)
			}
		}
		d.opt.Post(func() {
			if ctx.Err() == nil {
				d.read(items, err)
			}
		})
	}()
}

func (d *Draft) read(items []*Item, err error) {
	defer d.opt.Changed()
	if err == nil && len(items) == 0 {
		err = &yamledit.Error{Text: "there is no object in it"}
	}
	if err != nil {
		d.Back()
		d.Trouble = "This cannot be read: " + editor.Brief(err.Error())
		return
	}
	d.Items = items
	d.try()
}

// try asks about the next ones, and then the user.
func (d *Draft) try() {
	for _, item := range d.Items {
		if item.State != Waiting || item.asked {
			continue
		}
		if item.Trial.Untried != "" {
			item.State = Ready
			continue
		}
		if d.busy == atOnce {
			break
		}
		item.asked = true
		d.busy++
		ctx := d.trial
		d.opt.Backend.Try(ctx, d.opt.Context, item.manifest(d.opt.Create), func(t backend.Trial, err error) {
			d.busy--
			if down(err) {
				d.Back()
				d.Trouble = "The cluster could not be asked: " + err.Error()
				d.opt.Changed()
				return
			}
			if item.Trial, item.State = t, Ready; err != nil {
				item.State, item.Err = Barred, item.doc.Locate(err)
			}
			d.try()
			d.opt.Changed()
		})
	}
	if d.busy == 0 {
		d.Stage = Asking
	}
}

func (i *Item) manifest(create bool) backend.Manifest {
	return backend.Manifest{GVR: i.GVR, Object: i.object, Create: create}
}

func down(err error) bool {
	_, is := errors.AsType[*cluster.UnavailableError](err)
	return is
}

// Tried is how many Items the cluster was asked about, or are not to be.
func (d *Draft) Tried() (n int) {
	for _, item := range d.Items {
		if item.State != Waiting {
			n++
		}
	}
	return n
}

// Back goes back to the text, with what is wrong with it.
func (d *Draft) Back() {
	if d.Stage == Sending {
		return
	}
	if d.end != nil {
		d.end()
	}
	r := d.Session.Doc.Text()
	d.Session.Refused = nil
	for _, item := range d.Items {
		if refused, is := errors.AsType[*yamledit.Refused](item.Err); is {
			for _, at := range refused.At {
				d.Session.Refused = append(d.Session.Refused, editor.LineProblem(r, at.Line, at.Text))
			}
		}
	}
	d.Stage, d.Items, d.Trouble, d.busy, d.waits = Writing, nil, "", 0, false
	d.opt.Changed()
}

// Untried is how many of the Items to be sent the cluster was not asked about.
func (d *Draft) Untried() (n int) {
	for _, item := range d.Sendable() {
		if item.Trial.Untried != "" {
			n++
		}
	}
	return n
}

// Conflicts are the fields of others that the Items would change.
func (d *Draft) Conflicts() (n int) {
	for _, item := range d.Items {
		n += len(item.Trial.Conflicts)
	}
	return n
}

// Sendable are the Items that Send sends.
func (d *Draft) Sendable() (out []*Item) {
	for _, item := range d.Items {
		if item.State == Ready && (d.Force || len(item.Trial.Conflicts) == 0) {
			out = append(out, item)
		}
	}
	return out
}

// Locked is why nothing can be sent, "" if it can.
func (d *Draft) Locked() string { return d.opt.Locked() }

// Send sends them, one after another.
func (d *Draft) Send() {
	items := d.Sendable()
	if d.Stage != Asking || len(items) == 0 || d.Locked() != "" {
		return
	}
	for _, item := range d.Items {
		if item.State == Ready && !slices.Contains(items, item) {
			item.State, item.Err = Barred, errors.New("it has fields that others manage")
		}
	}
	d.Stage, d.stopped = Sending, false
	d.send(items)
	d.opt.Changed()
}

// Stop sends no more than what is on its way.
func (d *Draft) Stop() { d.stopped = true }

func (d *Draft) send(items []*Item) {
	if len(items) == 0 || d.stopped {
		for _, item := range items {
			item.State = Unsent
		}
		d.Stage = Done
		return
	}
	item := items[0]
	item.State = Underway
	// Only what the user was told of is taken over.
	force := len(item.Trial.Conflicts) > 0
	d.opt.Backend.Send(d.opt.Window, d.opt.Context, item.manifest(d.opt.Create), force, func(k backend.Kept, err error) {
		_, unsure := errors.AsType[*cluster.UncertainWriteError](err)
		switch {
		case err == nil && !item.Trial.Exists:
			item.State = Created
		case err == nil && k.ResourceVersion == item.Trial.ResourceVersion:
			item.State = Same
		case err == nil:
			item.State = Changed
		case unsure:
			item.State = Unsure
		case down(err), errors.Is(err, services.ErrReadOnly):
			item.State, d.stopped = Unsent, true
		default:
			item.State = Failed
		}
		if err != nil {
			item.Err = item.doc.Locate(err)
		} else {
			item.Name = k.Name // the cluster may have made one up
		}
		d.send(items[1:])
		if d.Stage == Done && !d.Unsent() && d.opt.Made != nil {
			d.opt.Made(d.Items)
		}
		d.opt.Changed()
	})
}

// Summary says what the Items come to: "2 new, 1 changed, 3 as they are".
func (d *Draft) Summary() string {
	count := map[string]int{}
	order := []string{"new", "created", "changed", "as they are", "unchanged", "not tried", "with fields of others", "refused", "failed", "uncertain", "not sent"}
	for _, item := range d.Items {
		count[item.word()]++
	}
	var out []string
	for _, word := range order {
		if n := count[word]; n > 0 {
			out = append(out, fmt.Sprint(n, " ", word))
		}
	}
	return strings.Join(out, ", ")
}

func (i *Item) word() string {
	switch i.State {
	case Ready:
		switch {
		case i.Trial.Untried != "":
			return "not tried"
		case !i.Trial.Exists:
			return "new"
		case len(i.Trial.Conflicts) > 0:
			return "with fields of others"
		case i.Trial.Lines == nil:
			return "as they are"
		}
		return "changed"
	case Barred:
		return "refused"
	case Created:
		return "created"
	case Changed:
		return "changed"
	case Same:
		return "unchanged"
	case Unsure:
		return "uncertain"
	case Failed:
		return "failed"
	case Unsent:
		return "not sent"
	}
	return ""
}

// Says is what there is to say about the Item now.
func (i *Item) Says() string {
	switch i.State {
	case Waiting:
		return "waiting"
	case Underway:
		return "on its way"
	case Ready:
		switch {
		case i.Trial.Untried != "" && i.Trial.Exists:
			return "not tried, and there is one already: " + i.Trial.Untried
		case i.Trial.Untried != "":
			return "not tried: " + i.Trial.Untried
		case !i.Trial.Exists:
			return "would be created"
		case len(i.Trial.Conflicts) > 0:
			return "would change what others manage: " + i.Others()
		case i.Trial.Lines == nil:
			return "stays as it is"
		}
		return "would be changed"
	case Barred:
		return "is left out: " + yamledit.Reason(i.Err)
	case Created:
		return "created"
	case Changed:
		return "changed"
	case Same:
		return "was so already"
	case Failed:
		return "failed: " + yamledit.Reason(i.Err)
	case Unsure:
		return "it is not known whether it took effect: " + yamledit.Reason(i.Err)
	}
	if i.Err != nil {
		return "not sent: " + yamledit.Reason(i.Err)
	}
	return "not sent"
}

// Others names the fields that it would take over by who manages them:
// "hpa: spec.replicas".
func (i *Item) Others() string {
	const most = 6
	all := i.Trial.Conflicts
	var out []string
	for n, c := range all {
		if n == most {
			out = append(out, fmt.Sprintf("and %d more", len(all)-most))
			break
		}
		if n > 0 && all[n-1].Manager == c.Manager {
			out[len(out)-1] += ", " + c.Field
		} else {
			out = append(out, c.Manager+": "+c.Field)
		}
	}
	return strings.Join(out, "; ")
}

// Help is the completion and the hover of the text.
func (d *Draft) Help() editor.Completer {
	return &schema.Completer{For: d.schemaOf}
}

// schemaOf is the schema of a kind, nil until it is there.
func (d *Draft) schemaOf(apiVersion, kind string) *schema.Schema {
	k := d.known.Load()
	of, ok := k.kinds[named{apiVersion, kind}]
	if !ok {
		return nil
	}
	if s := k.schemas[of.GVR]; s != nil || d.wanted[of.GVR] {
		return s
	}
	d.wanted[of.GVR] = true
	d.opt.Backend.Schema(d.ctx, d.opt.Context, of, func(got map[string]any, err error) {
		if err != nil {
			delete(d.wanted, of.GVR) // for whoever needs it next
		} else if s := schema.OfKind(got); s != nil {
			d.learn(func(k *known) { k.schemas = with(k.schemas, of.GVR, s) })
		}
	})
	return nil
}
