package shell

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/visible"
)

const (
	// typedOver is how many objects can be deleted without typing the count,
	// tickedOver how many can be changed otherwise without a tick. Both are the
	// web app's (delete-impact.ts, bulk.ts).
	typedOver  = 10
	tickedOver = 5000
	// samples is how many of the objects are named.
	samples = 5
)

// Op is something that can be done to objects of a kind.
type Op struct {
	Do    services.BulkOp
	Label string
}

var restarts = []string{"apps.v1.deployments", "apps.v1.statefulsets", "apps.v1.daemonsets"}
var scales = restarts[:2]

// Ops are what a kind allows, deleting last.
func Ops(gvr string) []Op {
	var out []Op
	if slices.Contains(restarts, gvr) {
		out = append(out, Op{services.BulkRestart, "Restart"})
	}
	if slices.Contains(scales, gvr) {
		out = append(out, Op{services.BulkScale, "Scale"})
	}
	return append(out, Op{services.BulkLabel, "Labels"}, Op{services.BulkAnnotate, "Annotations"}, Op{services.BulkDelete, "Delete"})
}

// ReadOnly is why nothing can be done to the objects of the cluster on screen,
// "" if it can.
func (s *Shell) ReadOnly() string { return s.readOnly(s.Place().Context) }

func (s *Shell) readOnly(id cluster.ContextID) string {
	switch {
	case !s.b.AllowsWrites():
		return "this preview was started without --allow-writes"
	case s.b.ReadOnly(id):
		kc, _ := s.Snapshot().Context(id)
		return "cluster " + kc.DisplayName + " is read-only in your settings"
	}
	return ""
}

// Locked is why nothing can be done to objects of a kind there, "" if it can.
func (s *Shell) Locked(gvr string) string { return s.LockedIn(s.Place().Context, gvr) }

// LockedIn is Locked for another cluster.
func (s *Shell) LockedIn(id cluster.ContextID, gvr string) string {
	if why := s.readOnly(id); why != "" {
		return why
	}
	if gvr == helm.VirtualGVR {
		return "a Helm release is rolled back and uninstalled on its own page"
	}
	return ""
}

// AllowsWrites says whether the client was started to change clusters.
func (s *Shell) AllowsWrites() bool { return s.b.AllowsWrites() }

// Said is what became of the last thing the user did, "" for nothing. It ends
// when they go somewhere.
func (s *Shell) Said() string { return s.said }

// Say has the window say so.
func (s *Shell) Say(what string) {
	s.said = what
	s.opt.Changed()
}

// Chosen are the objects of the list that a key or a button is about: the
// picked ones or, without any, the selected one.
func (l *List) Chosen() []realtime.ObjectKey {
	if l.Table.PickedCount() > 0 {
		return l.Table.Picks()
	}
	if key, ok := l.Table.SelectedInList(); ok {
		return []realtime.ObjectKey{key}
	}
	return nil
}

// ChosenWith are those that something done to one row is about: all picked
// ones if it is one of them.
func (l *List) ChosenWith(row realtime.ObjectKey) []realtime.ObjectKey {
	if l.Table.IsPicked(row.UID) {
		return l.Table.Picks()
	}
	return []realtime.ObjectKey{row}
}

// ReadYAML reads an object of the cluster on screen for fn, or says why not.
func (s *Shell) ReadYAML(id ObjectID, fn func(string)) {
	s.b.ReadYAML(s.scope, s.ref(id), false, func(y backend.YAML, err error) {
		if err != nil {
			s.Say("The YAML of " + id.Name + " could not be read: " + cluster.Cause(err))
			return
		}
		fn(y.Text)
	})
}

// Change is something to be done to objects, from the question to what became
// of it. The objects are those that were chosen when it was asked, by their
// UIDs, whatever happens to the list. Its cluster stays the one it was asked
// about.
type Change struct {
	Op      services.BulkOp
	Objects []realtime.ObjectKey
	// Cluster is what the user calls it.
	Cluster string

	// What the user chose. Of Pairs and Remove an empty key is none.
	Propagation metav1.DeletionPropagation
	Force       bool
	Replicas    string
	Pairs       [][2]string
	Remove      string
	Typed       string
	Understood  bool

	// Results are of the objects that something became of so far.
	Results           []services.BulkResult
	Running, Finished bool
	// Err is why nothing was begun.
	Err error

	// Asked about on the page of an object (Shell.Act).
	act act
	// Revisions are those to roll back to, the newest first, which is the one
	// that is there; Revision is the one the user chose.
	Revisions []services.RolloutRevision
	Revision  int64
	// Size is the new one of a volume, Now what it has.
	Size, Now string

	s         *Shell
	id        cluster.ContextID
	gvr       string
	names     []services.ObjectName // of Objects, once they were asked for
	table     *list.Table           // nil on the page of an object
	object    *Object               // nil in a list
	goes      []services.Dependents
	goesErr   error
	asking    bool
	wrong     string // why it cannot be done
	endAsking context.CancelFunc
	stop      func()
}

// Ask is the question whether to do op to objects of the list on screen.
func (s *Shell) Ask(op services.BulkOp, objects []realtime.ObjectKey) *Change {
	l := s.List()
	if l == nil || len(objects) == 0 || s.Locked(l.GVR) != "" {
		return nil
	}
	c, ctx := s.change(op, l.GVR, objects)
	c.table = l.Table
	c.ask(ctx)
	return c
}

// change is one that nothing was asked for yet. The context is that of the
// question.
func (s *Shell) change(op services.BulkOp, gvr string, objects []realtime.ObjectKey) (*Change, context.Context) {
	id := s.Place().Context
	kc, _ := s.Snapshot().Context(id)
	ctx, cancel := context.WithCancel(s.ctx)
	return &Change{
		Op: op, Objects: objects, Cluster: kc.DisplayName, Propagation: metav1.DeletePropagationBackground, Pairs: make([][2]string, 1),
		s: s, id: id, gvr: gvr, endAsking: cancel, stop: func() {},
	}, ctx
}

// ask finds out what the question needs.
func (c *Change) ask(ctx context.Context) {
	answered := func() {
		c.asking = false
		c.s.opt.Changed()
	}
	switch c.Op {
	case services.BulkDelete:
		c.asking = true
		c.s.b.Dependents(ctx, c.id, c.gvr, c.targets(), func(goes []services.Dependents, err error) {
			c.goes, c.goesErr = goes, err
			answered()
		})
	case services.BulkRollback:
		c.asking = true
		c.s.b.Revisions(ctx, c.object.Ref, func(all []services.RolloutRevision, err error) {
			c.setRevisions(all, err)
			answered()
		})
	case services.BulkScale:
		if c.object != nil {
			c.Replicas = bodyOf(c.object).replicas()
			c.Now = c.Replicas
		}
	case services.BulkExpand:
		b := bodyOf(c.object)
		c.Now = cmp.Or(b.Status.Capacity.Storage, b.Spec.Resources.Requests.Storage)
		if b.Spec.StorageClassName == "" {
			return
		}
		c.asking = true
		class := realtime.ObjectRef{Context: string(c.id), GVR: storageClasses, Name: b.Spec.StorageClassName}
		c.s.b.ReadYAML(ctx, class, false, func(y backend.YAML, err error) {
			// One that cannot be read may allow it: the cluster says.
			if err == nil && !allowsExpansion(y.Text) {
				c.wrong = "This StorageClass does not allow volume expansion"
			}
			answered()
		})
	}
}

func (c *Change) targets() []services.BulkTarget {
	out := make([]services.BulkTarget, len(c.Objects))
	for i, k := range c.Objects {
		out[i] = services.BulkTarget{UID: k.UID, Namespace: k.Namespace, Name: k.Name}
	}
	return out
}

// Title says what is asked.
func (c *Change) Title() string {
	words := map[services.BulkOp][2]string{
		services.BulkDelete:   {"Delete ", "Delete resources"},
		services.BulkLabel:    {"Edit labels of ", "Edit labels"},
		services.BulkAnnotate: {"Edit annotations of ", "Edit annotations"},
		services.BulkScale:    {"Scale ", "Scale"},
		services.BulkRestart:  {"Restart ", "Restart"},
		services.BulkRollback: {"Rollback "}, services.BulkCordon: {"Cordon "}, services.BulkTrigger: {"Trigger "}, services.BulkSuspend: {"Suspend "}, services.BulkExpand: {"Expand PVC "},
	}[c.Op]
	if len(c.Objects) == 1 {
		return cmp.Or(c.act.title, words[0]) + visible.Name(c.Objects[0].Name)
	}
	return words[1] + " in " + c.Cluster
}

// Verb is on the button that does it.
func (c *Change) Verb() string {
	if c.act.verb != "" {
		return c.act.verb
	}
	switch c.Op {
	case services.BulkDelete:
		return "Delete"
	case services.BulkScale:
		return "Scale"
	case services.BulkRestart:
		return "Restart"
	}
	return "Apply"
}

// About says what it is about.
func (c *Change) About() string {
	if len(c.Objects) > 1 {
		return list.Count(len(c.Objects)) + " objects, exactly as selected now. Objects replaced by a same-named one before this runs are left alone."
	}
	what := nameOf(c.Objects[0]) + " in cluster " + c.Cluster + "."
	if c.act.says != "" {
		return c.s.KindOf(c.gvr) + " " + what + " " + c.act.says
	}
	switch c.Op {
	case services.BulkDelete:
		return "Deletes " + what + " This cannot be undone."
	case services.BulkRestart:
		return "Replaces the pods of " + what
	}
	return c.s.KindOf(c.gvr) + " " + what
}

func nameOf(k realtime.ObjectKey) string {
	if k.Namespace == "" {
		return visible.Name(k.Name)
	}
	return visible.Name(k.Namespace + "/" + k.Name)
}

// Sample names the first of many objects.
func (c *Change) Sample() []string {
	if len(c.Objects) == 1 {
		return nil
	}
	var out []string
	for _, k := range c.Objects[:min(samples, len(c.Objects))] {
		out = append(out, nameOf(k))
	}
	if more := len(c.Objects) - samples; more > 0 {
		out = append(out, "… and "+list.Count(more)+" more")
	}
	return out
}

// takes has what deleting an object of these kinds takes with it, for one, by
// its name, and for many. The words are the web app's (delete-impact.ts).
var takes = map[string]struct {
	one  func(name string) string
	many string
}{
	"core.v1.namespaces": {func(name string) string {
		return "Deletes namespace " + name + " and everything in it: every workload, Pod, Service, Secret, ConfigMap, PersistentVolumeClaim and custom resource."
	}, "Deletes these namespaces and everything in them."},
	"core.v1.nodes": {func(name string) string {
		return "Removes node " + name + " from the cluster. Its pods are deleted and their controllers reschedule them elsewhere; the machine keeps running."
	}, "Removes these nodes from the cluster; their pods are deleted."},
	"apiextensions.k8s.io.v1.customresourcedefinitions": {func(name string) string {
		return "Deletes the " + name + " resource type and every object of that kind in every namespace."
	}, "Deletes these resource types and every object of each kind in every namespace."},
	"core.v1.persistentvolumes": {func(name string) string {
		return "Deletes PersistentVolume " + name + ". Under a Delete reclaim policy the storage behind it, and its data, are deleted too."
	}, "Deletes these PersistentVolumes; under a Delete reclaim policy their storage and data go too."},
}

// Warning is what the user must know before they delete that much, "" for an
// ordinary change.
func (c *Change) Warning() string {
	if c.Expected() == "" {
		return ""
	}
	take := takes[c.gvr]
	if len(c.Objects) == 1 {
		return take.one(c.Objects[0].Name)
	}
	return strings.TrimSpace(fmt.Sprintf("%s Deletes %s objects in cluster %s. This cannot be undone.", take.many, list.Count(len(c.Objects)), c.Cluster))
}

// Expected is what the user has to type before they delete that much: the
// name, or the count; "" for nothing.
func (c *Change) Expected() string {
	_, special := takes[c.gvr]
	switch n := len(c.Objects); {
	case c.Op != services.BulkDelete || (!special && n <= typedOver):
		return ""
	case n == 1:
		return c.Objects[0].Name
	default:
		return strconv.Itoa(n)
	}
}

// ToTick is what the user has to tick before they change that many, "" for
// nothing.
func (c *Change) ToTick() string {
	if c.Op == services.BulkDelete || len(c.Objects) <= tickedOver {
		return ""
	}
	return "I understand this acts on " + list.Count(len(c.Objects)) + " objects"
}

// Owns says whether objects of this kind may own others, so that Propagation
// is a question.
func (c *Change) Owns() bool {
	gvr, _ := realtime.ParseGVR(c.gvr)
	group := gvr.Group
	switch {
	case c.Op != services.BulkDelete, c.act.says != "": // that says what becomes of them
		return false
	case group == "apps", group == "batch", c.gvr == "core.v1.replicationcontrollers":
		return true
	}
	return group != "" && group != "policy" && group != "autoscaling" && !strings.HasSuffix(group, ".k8s.io")
}

// Goes says what else is deleted, as far as that is known; busy while it is
// being found out.
func (c *Change) Goes() (text string, busy bool) {
	switch {
	case c.Op == services.BulkRollback && c.asking:
		return "Reading the history…", true
	case c.Op == services.BulkExpand && c.asking:
		return "Checking storage class…", true
	case c.Op != services.BulkDelete:
		return "", false
	case c.asking:
		return "Finding out what goes with it…", true
	}
	if c.goesErr != nil {
		return "What goes with it could not be found out: " + c.goesErr.Error(), false
	}
	var kinds []string
	for _, d := range c.goes {
		count := list.Count(d.Count)
		if d.More {
			count = "more than " + count
		}
		label := c.s.Label(d.GVR)
		if d.Count == 1 && !d.More {
			label = c.s.KindOf(d.GVR)
		}
		kinds = append(kinds, count+" "+label)
	}
	if len(kinds) == 0 {
		return "", false
	}
	verb := "Goes with it: "
	if c.Propagation == metav1.DeletePropagationOrphan && (c.Owns() || c.act.says != "") {
		verb = "Stays behind: "
	}
	return verb + strings.Join(kinds, ", "), false
}

// CanRun says whether nothing is missing.
func (c *Change) CanRun() bool {
	if c.Running || c.Finished || c.Wrong() != "" || strings.TrimSpace(c.Typed) != c.Expected() || (c.ToTick() != "" && !c.Understood) {
		return false
	}
	set, remove := c.pairs()
	_, err := c.replicas()
	switch c.Op {
	case services.BulkLabel, services.BulkAnnotate:
		return len(set)+len(remove) > 0
	case services.BulkScale:
		return err == nil
	case services.BulkRollback:
		return !c.asking && c.Revision != 0
	case services.BulkExpand:
		return !c.asking && strings.TrimSpace(c.Size) != ""
	}
	return true
}

func (c *Change) replicas() (int64, error) {
	n, err := strconv.ParseUint(strings.TrimSpace(c.Replicas), 10, 31)
	return int64(n), err
}

func (c *Change) pairs() (set map[string]string, remove []string) {
	set = map[string]string{}
	for _, p := range c.Pairs {
		if key := strings.TrimSpace(p[0]); key != "" {
			set[key] = p[1]
		}
	}
	for key := range strings.SplitSeq(c.Remove, ",") {
		if key = strings.TrimSpace(key); key != "" {
			remove = append(remove, key)
		}
	}
	return set, remove
}

// Run does it, once.
func (c *Change) Run() {
	if !c.CanRun() {
		return
	}
	c.endAsking()
	c.Running = true
	req := services.BulkRequest{Context: string(c.id), GVR: c.gvr, Targets: c.targets()}
	switch c.Op {
	case services.BulkDelete:
		req.Propagation, req.Force = c.Propagation, c.Force
	case services.BulkScale:
		n, _ := c.replicas()
		req.Replicas = &n
	case services.BulkLabel, services.BulkAnnotate:
		req.Set, req.Remove = c.pairs()
	case services.BulkRollback:
		req.Revision = c.Revision
	case services.BulkExpand:
		req.Size = strings.TrimSpace(c.Size)
	}
	// Under the ctx of the window: it goes on, and is told, wherever the user is.
	c.stop = c.s.b.Change(c.s.ctx, c.Op, req, func(so []services.BulkResult) {
		c.Results = so
		c.s.opt.Changed()
	}, func(all []services.BulkResult, err error) {
		c.Results, c.Err, c.Running, c.Finished = all, err, false, true
		if c.table != nil {
			c.table.Unpick()
		}
		c.s.Say(c.Outcome())
	})
}

// Stop begins with no more of the objects. What became of each is told as
// ever.
func (c *Change) Stop() { c.stop() }

// Close is for a question that is not on screen any more.
func (c *Change) Close() { c.endAsking() }

// Clean: it is finished and nothing went wrong.
func (c *Change) Clean() bool { return c.Finished && c.Err == nil && len(c.Problems()) == 0 }

// counts is how many objects each thing became of, in words.
func (c *Change) counts(always bool) []string {
	n := map[string]int{}
	for _, r := range c.Results {
		n[fate(r)]++
	}
	var out []string
	for _, f := range []string{"done", "already gone", "replaced", "refused", "uncertain", "failed", "not begun"} {
		if n[f] > 0 || (always && f == "done") {
			out = append(out, list.Count(n[f])+" "+f)
		}
	}
	return out
}

// Progress is how far it is.
func (c *Change) Progress() string {
	return fmt.Sprintf("%s of %s  ·  %s", list.Count(len(c.Results)), list.Count(len(c.Objects)), strings.Join(c.counts(true), "  ·  "))
}

// Doing says what is being done.
func (c *Change) Doing() string {
	what := map[services.BulkOp]string{
		services.BulkDelete: "Deleting ", services.BulkLabel: "Changing the labels of ", services.BulkAnnotate: "Changing the annotations of ",
		services.BulkScale: "Scaling ", services.BulkRestart: "Restarting ", services.BulkPause: "Pausing the rollout of ", services.BulkResume: "Resuming the rollout of ",
		services.BulkRollback: "Rolling back ", services.BulkCordon: "Cordoning ", services.BulkUncordon: "Uncordoning ", services.BulkExpand: "Expanding ",
		services.BulkTrigger: "Triggering ", services.BulkSuspend: "Suspending ", services.BulkUnsuspend: "Resuming ",
	}[c.Op]
	if len(c.Objects) == 1 {
		what += visible.Name(c.Objects[0].Name)
	} else {
		what += list.Count(len(c.Objects)) + " objects"
	}
	return what + " in " + c.Cluster
}

// Outcome is what became of it all in a line.
func (c *Change) Outcome() string {
	what := c.Doing() + ": "
	if c.Err != nil {
		return what + c.Err.Error()
	}
	return what + strings.Join(c.counts(false), ", ")
}

// Problem is what went wrong with some of the objects.
type Problem struct{ Objects, Text string }

// fate is what became of an object in a word or two.
func fate(r services.BulkResult) string {
	switch r.Status {
	case services.BulkOK:
		return "done"
	case services.BulkGone:
		return "already gone"
	case services.BulkReplaced:
		return "replaced"
	}
	if _, ok := errors.AsType[*cluster.UncertainWriteError](r.Err); ok {
		return "uncertain"
	}
	if _, ok := errors.AsType[*cluster.UnavailableError](r.Err); ok || errors.Is(r.Err, services.ErrReadOnly) {
		return "refused"
	}
	if errors.Is(r.Err, context.Canceled) {
		return "not begun"
	}
	return "failed"
}

// Problems are the objects that it was not done to, or not for certain, those
// with the same reason together.
func (c *Change) Problems() []Problem {
	var out []Problem
	names := map[string][]string{}
	for _, r := range c.Results {
		text := r.Error
		switch fate(r) {
		case "done", "already gone":
			continue
		case "replaced":
			text = "replaced since selection, not touched"
			if c.object != nil {
				text = "another object has taken its name, which was not touched"
			}
		case "not begun":
			text = "not begun"
		}
		if names[text] == nil {
			out = append(out, Problem{Text: text})
		}
		names[text] = append(names[text], nameOf(realtime.ObjectKey{Namespace: r.Namespace, Name: r.Name}))
	}
	for i, p := range out {
		n := names[p.Text]
		out[i].Objects = strings.Join(n[:min(samples, len(n))], ", ")
		if more := len(n) - samples; more > 0 {
			out[i].Objects += " and " + list.Count(more) + " more"
		}
	}
	return out
}
