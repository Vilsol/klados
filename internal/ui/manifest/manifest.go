// Package manifest is how a user sends objects to a cluster that they wrote
// down, without the drawing: a Draft is a text with any number of them, which is
// applied, or one that begins as a template and is created. The text is checked
// as it is typed: its syntax, and against the kinds, their schemas and the
// namespaces of the cluster. Then the cluster is asked what each object would
// change (a dry run, which changes nothing), the user is shown that and asked,
// and the objects go out one after another, each at most once: namespaces and
// definitions of kinds before what needs them. What becomes of fields that others
// manage is for the user to say, object by object (Choice).
//
// The web app has the same Drafts, over a websocket (internal/server/manifest.go).
//
// The text holds what the objects hold, the values of Secrets too. It is not
// for logs, and is gone with the Draft. What a Draft says of its Items is without
// those values, until the user asks for them, Secret by Secret (secret.go).
package manifest

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/schema"
	"github.com/Vilsol/klados/internal/ui/yamledit"
	"github.com/Vilsol/klados/internal/visible"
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

const (
	// atOnce is how many objects are tried at a time.
	atOnce = 4
	// A new kind is served a moment after its definition was made.
	kindWait, kindPoll = 30 * time.Second, 250 * time.Millisecond
)

// Backend is what a Draft needs of a backend.Backend.
type Backend interface {
	Server(id cluster.ContextID) string
	WatchKinds(ctx context.Context, id cluster.ContextID, fn func([]backend.Kind))
	FindKinds(ctx context.Context, id cluster.ContextID, names []backend.KindName, fn func(map[backend.KindName]backend.Found, error))
	WatchNamespaces(ctx context.Context, id cluster.ContextID, fn func(backend.Namespaces))
	Templates(ctx context.Context, id cluster.ContextID, kind backend.Kind, fn func([]resource.Template, error))
	Schema(ctx context.Context, id cluster.ContextID, kind backend.Kind, fn func(map[string]any, error))
	Try(ctx context.Context, id cluster.ContextID, m backend.Manifest, fn func(backend.Trial, error))
	Send(ctx context.Context, id cluster.ContextID, m backend.Manifest, ticket string, fn func(backend.Kept, error))
}

// Item is an object of the text.
type Item struct {
	// ID is its place in the order in which they are sent.
	ID                         int
	Kind, Namespace, Name, GVR string
	// Line where it begins, from 1.
	Line  int
	State State
	// Err is why it was not taken, without what may quote a value of a Secret.
	Err error
	// Trial is what it would change as it is sent now, unless its Untried says why
	// the cluster was not asked.
	Trial backend.Trial
	// Choice is about the Fields. Again: the user was asked before, and something
	// changed since. Left are fields that an answer to that left out.
	Choice Choice
	Again  bool
	Left   []string

	object map[string]any
	doc    *yamledit.Doc
	// filled: the text says no namespace, and it has that of the Options.
	filled bool
	// unnamed: the cluster makes up its name.
	unnamed bool
	// definition is the one of its kind, if the text brings that.
	definition *Item
	// sends is the object as the user has it now, and all with the Fields, of which
	// whole is the Trial.
	sends, all map[string]any
	whole      backend.Trial
	end        context.CancelFunc // of the trial that is on its way, nil for none
	// refused is why the cluster did not take it, if the user is to be asked.
	refused *services.OthersError
	// reveals: the user asked for the values of the Secret.
	reveals bool
}

// Title names the object: "Deployment shop/web".
func (i *Item) Title() string {
	name := i.Name
	if i.Namespace != "" {
		name = i.Namespace + "/" + name
	}
	return visible.Name(strings.TrimSpace(i.Kind + " " + name))
}

// Told is what a user hears of it once it was created and is not in sight.
func (i *Item) Told() string { return "Created " + i.Title() }

// LineOfTrouble is that of what is wrong with it, or else where it begins.
func (i *Item) LineOfTrouble() int {
	if at, is := errors.AsType[*yamledit.Error](i.Err); is && at.Line > 0 {
		return at.Line
	}
	if refused, is := errors.AsType[*yamledit.Refused](i.Err); is && len(refused.At) > 0 {
		return refused.At[0].Line
	}
	return i.Line
}

// Options of a Draft.
type Options struct {
	Backend Backend
	Post    backend.Post
	// Window is the ctx of the window: what was sent goes on without the Draft.
	Window  context.Context
	Context cluster.ContextID
	// Cluster is what the user calls it.
	Cluster string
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
	// Made runs once the object to be created was, if it was the only one: it is to be
	// opened.
	Made func(item *Item)
}

// Draft is the text and what becomes of it. It belongs to the UI goroutine, and
// ends with the ctx it was opened with.
type Draft struct {
	Session *editor.Session
	Stage   Stage
	// Items are in the order in which they are sent, but for those that need a look:
	// they come first while the user is asked, and when it is done.
	Items []*Item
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
	asked  map[backend.KindName]bool
	given  string // the text as it was before the user typed
	trial  context.Context
	end    context.CancelFunc // of trial
	// waits: a check begins once it is known what the cluster serves, and its namespaces.
	waits bool
	// server is the address of the cluster that is asked.
	server  string
	stopped bool
}

// Open begins one, until ctx ends.
func Open(ctx context.Context, opt Options) *Draft {
	d := &Draft{Session: editor.NewSession(""), ctx: ctx, opt: opt, wanted: map[string]bool{}, asked: map[backend.KindName]bool{}}
	d.known.Store(&known{namespace: opt.Namespace, create: opt.Create})
	d.Session.SetLinter(d.Lint)
	b := opt.Backend
	b.WatchKinds(ctx, opt.Context, func(kinds []backend.Kind) {
		d.learn(func(k *known) { k.kinds, k.found = byName(kinds), nil })
	})
	b.WatchNamespaces(ctx, opt.Context, func(ns backend.Namespaces) {
		d.learn(func(k *known) {
			k.namespaces = namesIn(ns)
			switch ns.Status.State {
			case realtime.StateUnspecified, realtime.StateSyncing, realtime.StateRelisting:
			default:
				k.looked = true
			}
		})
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
	d.begin()
	d.opt.Recheck()
	d.opt.Changed()
}

// find asks the cluster about kinds.
func (d *Draft) find(names []backend.KindName) {
	k := d.known.Load()
	names = slices.DeleteFunc(names, func(name backend.KindName) bool {
		_, is := k.kind(name)
		return is || d.asked[name]
	})
	if len(names) == 0 {
		if len(d.asked) == 0 {
			d.begin()
		}
		return
	}
	for _, name := range names {
		d.asked[name] = true
	}
	d.opt.Backend.FindKinds(d.ctx, d.opt.Context, names, func(found map[backend.KindName]backend.Found, err error) {
		for _, name := range names {
			delete(d.asked, name)
		}
		if err != nil {
			d.unanswered(err)
			return
		}
		d.learn(func(k *known) {
			k.found = maps.Clone(k.found)
			if k.found == nil {
				k.found = map[backend.KindName]backend.Found{}
			}
			maps.Copy(k.found, found)
		})
	})
}

// unanswered ends a check that waits for what the cluster did not say.
func (d *Draft) unanswered(err error) {
	if d.waits {
		d.Back()
		d.Trouble = "The cluster could not be asked: " + cluster.Cause(err)
		d.opt.Changed()
	}
}

// Create reports whether objects are created, and not applied.
func (d *Draft) Create() bool { return d.opt.Create }

// Kind is the one of Options.
func (d *Draft) Kind() backend.Kind { return d.opt.Kind }

func (d *Draft) text() string { return d.Session.Doc.Text().String() }

// Use begins with a template. Undo brings back what was there.
func (d *Draft) Use(template int) {
	d.Template = template
	d.Put(Filled(d.Templates[template].Content, d.opt.Kind, d.opt.Namespace))
}

// Put replaces the text by one that nobody typed: that of a file. Undo brings
// back what was there.
func (d *Draft) Put(text string) {
	d.given = strings.ReplaceAll(text, "\r\n", "\n")
	d.Session.Rebase(d.given)
	d.Session.Doc.SetCursor(0, false)
}

// Complete reports whether all of the Items were sent and taken.
func (d *Draft) Complete() bool {
	return d.Stage == Done && !slices.ContainsFunc(d.Items, func(i *Item) bool { return i.State != Created && i.State != Changed && i.State != Same })
}

// Unsent reports whether something that was typed would be lost with the Draft.
func (d *Draft) Unsent() bool {
	if d.Complete() {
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
	d.Stage, d.Items, d.Trouble, d.Session.Refused = Trying, nil, "", nil
	d.trial, d.end = context.WithCancel(d.ctx)
	d.waits, d.server = true, d.opt.Backend.Server(d.opt.Context)
	if k := d.known.Load(); k.kinds == nil || !k.looked { // which may take a moment, or never come
		namespace := backend.KindName{APIVersion: "v1", Kind: "Namespace"}
		d.opt.Backend.FindKinds(d.trial, d.opt.Context, []backend.KindName{namespace}, func(found map[backend.KindName]backend.Found, err error) {
			if err = cmp.Or(err, found[namespace].Err); err != nil {
				d.unanswered(err)
			}
		})
	}
	d.begin()
	d.opt.Changed()
}

// begin goes on with a check that waits, if it is known what the cluster has.
func (d *Draft) begin() {
	ctx, k := d.trial, d.known.Load()
	if !d.waits || k.kinds == nil || !k.looked {
		return
	}
	d.waits = false
	text := d.text()
	go func() {
		var unasked []backend.KindName
		items, err := caught.Do(ctx, "reading a manifest", func() ([]*Item, error) {
			docs, err := yamledit.ParseAll(text)
			unasked = k.unasked(docs)
			items, _ := k.items(docs)
			for _, item := range items {
				if item.Trial.Untried != "" {
					item.State = Ready
					item.Trial.Lines, item.Trial.Values, _ = yamledit.Whole(item.object)
				}
			}
			return items, err
		})
		d.opt.Post(func() {
			switch {
			case ctx.Err() != nil:
			case err == nil && len(unasked) > 0:
				d.waits = true
				d.find(unasked)
			default:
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
	busy := d.count(func(i *Item) bool { return i.end != nil })
	for _, item := range d.Items {
		if item.State != Waiting || item.end != nil || busy == atOnce {
			continue
		}
		if d.ask(item); item.end != nil {
			busy++
		}
	}
	if d.Stage == Trying && d.Waits() == 0 {
		d.Stage = Asking
		d.arrange((*Item).trouble)
	}
}

// arrange sorts the Items by a rank, and by their turn.
func (d *Draft) arrange(rank func(*Item) int) {
	slices.SortFunc(d.Items, func(a, b *Item) int { return cmp.Or(rank(a)-rank(b), a.ID-b.ID) })
}

func (i *Item) trouble() int {
	switch {
	case i.State == Barred, i.State == Failed, i.State == Unsure:
		return 0
	case i.State == Unsent, i.LeftOut():
		return 1
	}
	return 2
}

func down(err error) bool {
	_, is := errors.AsType[*cluster.UnavailableError](err)
	return is
}

// Tried is how many Items the cluster was asked about, or are not to be.
func (d *Draft) Tried() int { return len(d.Items) - d.Waits() }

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
	d.Stage, d.Items, d.Trouble, d.waits = Writing, nil, "", false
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

// Sendable are the Items that Send sends.
func (d *Draft) Sendable() (out []*Item) {
	for _, item := range d.Items {
		if item.State == Ready && !item.LeftOut() {
			out = append(out, item)
		}
	}
	return out
}

// Locked is why nothing can be sent, "" if it can.
func (d *Draft) Locked() string {
	if why := d.opt.Locked(); why != "" || d.Stage == Writing || d.opt.Backend.Server(d.opt.Context) == d.server {
		return why
	}
	return "the kubeconfig has another address for " + d.opt.Cluster + " since it was asked"
}

// Send sends them, one after another.
func (d *Draft) Send() {
	if d.Stage != Asking || len(d.Sendable()) == 0 || d.Waits() > 0 || d.Locked() != "" {
		return
	}
	d.Stage, d.stopped = Sending, false
	d.arrange(func(*Item) int { return 0 })
	d.send(d.Sendable())
	d.opt.Changed()
}

// Stop sends no more than what is on its way.
func (d *Draft) Stop() { d.stopped = true }

func (d *Draft) send(items []*Item) {
	if len(items) > 0 && !d.stopped {
		if why := d.Locked(); why != "" {
			items[0].Err, d.stopped = errors.New(why), true
		}
	}
	if len(items) == 0 || d.stopped {
		for _, item := range items {
			item.State = Unsent
		}
		d.Stage = Done
		d.arrange((*Item).trouble)
		if !d.stopped {
			d.askAgain()
		}
		return
	}
	item := items[0]
	item.State = Underway
	if of := item.definition; of != nil {
		if of.State != Created && of.State != Changed && of.State != Same {
			item.State, item.Err = Unsent, errors.New("the definition of its kind was not applied")
			d.send(items[1:])
			return
		}
		d.await(items, time.Now().Add(kindWait))
		return
	}
	d.opt.Backend.Send(d.opt.Window, d.opt.Context, item.manifest(d.opt.Create), item.Trial.Ticket, func(k backend.Kept, err error) {
		_, unsure := errors.AsType[*cluster.UncertainWriteError](err)
		others, asks := errors.AsType[*services.OthersError](err)
		switch {
		case err == nil && !item.Trial.Exists:
			item.State = Created
		case err == nil && k.ResourceVersion == item.Trial.ResourceVersion:
			item.State = Same
		case err == nil:
			item.State = Changed
		case asks:
			item.State, item.refused, err = Unsent, others, errors.New(visible.Name(others.Error()))
		case unsure:
			item.State = Unsure
		case down(err), errors.Is(err, services.ErrReadOnly):
			item.State, d.stopped = Unsent, true
		default:
			item.State = Failed
		}
		if err != nil {
			item.fails(err)
		} else {
			item.Name = k.Name // the cluster may have made one up
		}
		d.goOn(items[1:])
	})
}

func (d *Draft) goOn(items []*Item) {
	d.send(items)
	if d.Create() && d.Complete() && len(d.Items) == 1 {
		d.opt.Made(d.Items[0])
	}
	d.opt.Changed()
}

// await sends the items once the kind of the first one, whose definition was sent, is
// served.
func (d *Draft) await(items []*Item, until time.Time) {
	item, name := items[0], nameOf(items[0].object)
	d.opt.Backend.FindKinds(d.opt.Window, d.opt.Context, []backend.KindName{name}, func(found map[backend.KindName]backend.Found, err error) {
		switch {
		case found[name].GVR != "" || d.stopped:
			item.definition = nil
			d.goOn(items)
		case down(err):
			item.Err, d.stopped = err, true
			d.goOn(items)
		case time.Now().After(until):
			item.State, item.Err = Unsent, errors.New("the cluster does not serve its kind yet, whose definition was applied")
			d.goOn(items[1:])
		default:
			time.AfterFunc(kindPoll, func() { d.opt.Post(func() { d.await(items, until) }) })
		}
	})
}

// Summary says what the Items come to: "2 new, 1 changed, 3 as they are".
func (d *Draft) Summary() string {
	count := map[string]int{}
	order := []string{"new", "created", "changed", "as they are", "unchanged", "not tried", "left out", "refused", "failed", "uncertain", "not sent"}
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
		case i.LeftOut():
			return "left out"
		case i.Trial.Untried != "":
			return "not tried"
		case !i.Trial.Exists:
			return "new"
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
func (i *Item) Says() string { return i.says(i.Err) }

func (i *Item) says(err error) string {
	switch i.State {
	case Waiting:
		return "waiting"
	case Underway:
		return "on its way"
	case Ready:
		out := "would be changed"
		switch {
		case i.LeftOut():
			return "is left out, as it would change what others manage: " + visible.Name(services.Others(i.Fields()))
		case i.Trial.Untried != "" && i.Trial.Exists:
			out = "not tried, and there is one already: " + i.Trial.Untried
		case i.Trial.Untried != "":
			out = "not tried: " + i.Trial.Untried
		case !i.Trial.Exists:
			out = "would be created"
		case i.Trial.Lines == nil:
			out = "stays as it is"
		}
		return out + i.how()
	case Barred:
		return "is left out: " + yamledit.Reason(err)
	case Created:
		return "created"
	case Changed:
		return "changed" + i.how()
	case Same:
		return "was so already" + i.how()
	case Failed:
		return "failed: " + yamledit.Reason(err)
	case Unsure:
		return "it is not known whether it took effect: " + yamledit.Reason(err)
	}
	if err != nil {
		return "not sent: " + yamledit.Reason(err)
	}
	return "not sent"
}

// Help is the completion and the hover of the text.
func (d *Draft) Help() editor.Completer {
	return &schema.Completer{For: d.schemaOf}
}

// Learning reports whether the cluster is still to say something of the kinds that Help
// needs. Changed runs when it did, or did not answer.
func (d *Draft) Learning() bool {
	k := d.known.Load()
	for gvr := range d.wanted {
		if _, said := k.schemas[gvr]; !said {
			return true
		}
	}
	return k.kinds == nil
}

// schemaOf is the schema of a kind, nil until it is there. What an object to be created
// does not say of its kind is that of Options.
func (d *Draft) schemaOf(apiVersion, kind string) *schema.Schema {
	k := d.known.Load()
	of, _ := k.kind(backend.KindName{APIVersion: apiVersion, Kind: kind})
	if own := d.opt.Kind; own.GVR != "" && (apiVersion == "" || apiVersion == apiVersionOf(own.GVR)) && (kind == "" || kind == own.Kind) {
		of.Kind = own
	}
	if of.GVR == "" {
		return nil
	}
	if s := k.schemas[of.GVR]; s != nil || d.wanted[of.GVR] {
		return s
	}
	d.wanted[of.GVR] = true
	d.opt.Backend.Schema(d.ctx, d.opt.Context, of.Kind, func(got map[string]any, err error) {
		if err == nil {
			d.learn(func(k *known) { k.schemas = with(k.schemas, of.GVR, schema.OfKind(got)) })
			return
		}
		delete(d.wanted, of.GVR) // for whoever needs it next
		k := *d.known.Load()
		k.schemas = with(k.schemas, of.GVR, nil)
		d.known.Store(&k)
		d.opt.Changed()
	})
	return nil
}
