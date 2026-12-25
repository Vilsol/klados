package detail

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/usage"
)

const (
	gvrEvents = "core.v1.events"
	gvrPods   = "core.v1.pods"
	// most is how many events or children a block holds, as in the web app.
	most = 500
	// chain is how many owners are looked up, one from the other.
	chain = 5
)

// Reads is what host blocks ask of the backend.
type Reads interface {
	WatchObject(ctx context.Context, ref realtime.ObjectRef, fn func(backend.Object))
	OpenList(ctx context.Context, id cluster.ContextID, gvr string, q backend.Query, changed func()) backend.List
	ReadPart(ctx context.Context, ref realtime.ObjectRef, path string, fn func(backend.Part, error))
	usage.Reads
}

// Code is the block that shows an object, or a part of it, as text.
const Code = "code"

// Site is where a panel stands: its host blocks read that context and no other,
// a model cannot name one.
type Site struct {
	Reads Reads
	// Object is the panel's own.
	Object realtime.ObjectRef
	// Plugin is whose panel it is, and Access what its manifest declares; nil
	// for klados' own panels, which show what the user may see.
	Plugin string
	Access *plugin.PermissionSet
	// Served finds the kind that a reference names.
	Served func(apiVersion, kind string) (backend.Kind, bool)
	// Down says that the cluster is known to be unreachable.
	Down func() bool
}

// Allowed is the object that a host block may show, or why it may show none.
// The loader checked the template against the manifest; this holds the model to
// the same rules again (PLUGIN_UI.md 4.7).
func (s *Site) Allowed(block string, ref *model.Ref) (to realtime.ObjectRef, own bool, refused string) {
	if s == nil || s.Object.Context == "" {
		return to, false, "this place shows no cluster"
	}
	if ref == nil || ref.Gvr == nil || *ref.Gvr == "" || ref.Name == "" {
		return to, false, "it names no object"
	}
	if ref.Served != nil && !*ref.Served {
		return to, false, "this cluster does not serve " + *ref.Gvr
	}
	to = realtime.ObjectRef{Context: s.Object.Context, GVR: *ref.Gvr, Name: ref.Name}
	if ref.Namespace != nil {
		to.Namespace = *ref.Namespace
	}
	own = to == s.Object
	gvr, verbs := gvrEvents, []string{"list", "watch"}
	switch {
	case block == Logs || block == Terminal: // of the panel's own pod, too
		if refused = s.Pods(block); refused == "" && to.GVR != gvrPods {
			refused = to.GVR + " is not a pod"
		}
		return to, own, refused
	case own:
		return to, true, ""
	case block == Events:
	case block == Code || block == YAML:
		gvr, verbs = to.GVR, []string{"get"}
	default:
		return to, false, fmt.Sprintf("a %s block shows only the panel's own object", block)
	}
	return to, false, s.denies(gvr, verbs...)
}

// View says why a table over a view of that kind may show nothing, "" if it may
// be opened: with the panel's cluster, whatever the model says.
func (s *Site) View(gvr string) (refused string) {
	switch {
	case s == nil || s.Object.Context == "":
		return "this place shows no cluster"
	case gvr == "":
		return "it names no kind"
	}
	return s.denies(gvr, "list", "watch")
}

func (s *Site) denies(gvr string, verbs ...string) string {
	for _, verb := range verbs {
		if s.Access != nil && !s.Access.AllowsResource(gvr, verb) {
			return fmt.Sprintf("plugin %q is not permitted to %s %s", s.Plugin, verb, gvr)
		}
	}
	return ""
}

// Pods is why a block with the logs or the shells of pods shows none, "" if it
// may.
func (s *Site) Pods(block string) string {
	switch {
	case s == nil || s.Object.Context == "":
		return "this place shows no cluster"
	case s.Access != nil && block == Logs && !s.Access.AllowsLogs():
		return fmt.Sprintf("plugin %q is not permitted to read logs", s.Plugin)
	case s.Access != nil && block == Terminal && !s.Access.AllowsExec():
		return fmt.Sprintf("plugin %q is not permitted to open shells", s.Plugin)
	}
	return ""
}

// Edits is why the objects of a kind cannot be edited here, "" if they can.
func (s *Site) Edits(gvr string) string { return s.denies(gvr, "update") }

// Owner is an object that owns the one before it. Its GVR is "" if the cluster
// does not serve its kind.
type Owner struct {
	Kind string
	Ref  realtime.ObjectRef
}

// Group is the owned objects of one kind.
type Group struct {
	GVR   string
	Rows  []realtime.ObjectKey
	Total int
	Rest  Rest
}

// Host is what a host block shows: the object, followed by name, and what
// there is around it. It keeps what it has when it is stopped, when the cluster
// goes away and when the object does.
type Host struct {
	Object Followed
	Meta   Meta
	Owners []Owner
	Events []Event
	// EventsRest says how good Events is, and Total how many there are.
	EventsRest Rest
	Total      int
	Related    []Group

	site    *Site
	block   string
	to      realtime.ObjectRef
	changed func()

	ctx    context.Context
	stop   context.CancelFunc
	around context.CancelFunc // ends the lists of uid
	uid    string
	of     string               // the uid that Events and Related are of, also when stopped
	up     []context.CancelFunc // of Owners, those that are watched
	known  map[string]*Event
	// ask is what a list of the events of many objects asks for, instead of
	// following to, and asked that list.
	ask   *backend.Query
	asked backend.List
}

// OpenEvents follows the events of a context that q finds, until ctx ends or Stop.
func (s *Site) OpenEvents(ctx context.Context, q backend.Query, changed func()) *Host {
	h := &Host{site: s, block: Events, to: realtime.ObjectRef{Context: s.Object.Context}, changed: changed, ask: &q}
	h.Start(ctx)
	return h
}

// Ask has a Host of OpenEvents look for others. What there is stays until there is
// an answer.
func (h *Host) Ask(q backend.Query) {
	if reflect.DeepEqual(*h.ask, q) {
		return
	}
	if h.ask = &q; h.Running() {
		h.asked.SetQuery(q)
	}
}

// Open follows to for a block of that type until ctx ends or Stop. changed
// runs when there is something new to draw.
func (s *Site) Open(ctx context.Context, block string, to realtime.ObjectRef, changed func()) *Host {
	h := &Host{site: s, block: block, to: to, changed: changed}
	h.Start(ctx)
	return h
}

// Start goes on after Stop.
func (h *Host) Start(ctx context.Context) {
	if h.Running() || ctx.Err() != nil {
		return
	}
	h.ctx, h.stop = context.WithCancel(ctx)
	if h.ask != nil {
		h.asked = h.follow(h.ctx, gvrEvents, *h.ask, h.readEvents)
		return
	}
	h.site.Reads.WatchObject(h.ctx, h.to, func(o backend.Object) {
		h.Object.See(o)
		if o.Record != nil {
			h.see(o.Record)
		}
		h.changed()
	})
}

// ReadPart reads what is at a path of the object as it is in the cluster: a
// watch lacks what is large (backend.Backend.WatchObject).
func (h *Host) ReadPart(ctx context.Context, path string, fn func(backend.Part, error)) {
	h.site.Reads.ReadPart(ctx, h.to, path, fn)
}

// Running says whether it follows the object.
func (h *Host) Running() bool { return h.ctx != nil && h.ctx.Err() == nil }

// Stop reads nothing more: nobody looks.
func (h *Host) Stop() {
	if h.stop != nil {
		h.stop()
		h.uid, h.up = "", nil
	}
}

// To is the object, and Name its name.
func (h *Host) To() realtime.ObjectRef { return h.to }
func (h *Host) Name() string           { return h.to.Name }

// Block is the type of the block.
func (h *Host) Block() string { return h.block }

// State is that of the object.
func (h *Host) State() (Phase, string) { return h.Object.State(h.Down()) }

// Down says that the cluster is known to be unreachable.
func (h *Host) Down() bool { return h.site.Down != nil && h.site.Down() }

func (h *Host) see(rec *realtime.Record) {
	switch h.block {
	case Code, YAML, Logs, Terminal:
		return
	}
	if h.block != Events {
		h.Meta = MetaOf(rec)
		h.own(h.ctx, 0, rec.Namespace, h.Meta.Owners)
	}
	if rec.UID == h.uid {
		return
	}
	// The lists are of this very object: another one of the name has its own.
	if h.around != nil {
		h.around()
	}
	h.uid = rec.UID
	if h.of != rec.UID {
		h.of, h.Events, h.EventsRest, h.Total, h.Related = rec.UID, nil, Rest{}, 0, nil
	}
	ctx, cancel := context.WithCancel(h.ctx)
	h.around = cancel
	switch h.block {
	case Events:
		h.follow(ctx, gvrEvents, backend.Query{FieldSelector: "involvedObject.uid=" + rec.UID}, h.readEvents)
	case Related:
		for i, gvr := range Children[h.to.GVR] {
			if i == len(h.Related) {
				h.Related = append(h.Related, Group{GVR: gvr})
			}
			q := backend.Query{Filter: realtime.Filter{Terms: []realtime.FilterTerm{{Field: realtime.FilterOwnerUID, Value: rec.UID}}}}
			h.follow(ctx, gvr, q, func(l backend.List) { h.readGroup(i, l) })
		}
	}
}

// follow opens a list in the namespace of the object, and has read take it in
// whenever it changed.
func (h *Host) follow(ctx context.Context, gvr string, q backend.Query, read func(backend.List)) backend.List {
	if h.to.Namespace != "" {
		q.Namespaces = []string{h.to.Namespace}
	}
	var l backend.List
	l = h.site.Reads.OpenList(ctx, cluster.ContextID(h.to.Context), gvr, q, func() {
		read(l)
		h.changed()
	})
	return l
}

func (h *Host) readGroup(i int, l backend.List) {
	rows, total, _ := l.Keys(0, most)
	rest := restOf(l.Status())
	if !rest.Known && len(rows) == 0 {
		h.Related[i].Rest = rest
		return // what there was stays until there is an answer
	}
	h.Related[i] = Group{GVR: h.Related[i].GVR, Rows: rows, Total: total, Rest: rest}
}

// own takes in the owners that the object at that place of the chain names, and
// goes on from the one that controls it.
func (h *Host) own(ctx context.Context, at int, namespace string, refs []OwnerRef) {
	cut := func() {
		for _, cancel := range h.up[min(at, len(h.up)):] {
			cancel()
		}
		h.up = h.up[:min(at, len(h.up))]
	}
	if len(refs) == 0 || at == chain {
		cut()
		h.Owners = h.Owners[:min(at, len(h.Owners))]
		return
	}
	ref := refs[max(slices.IndexFunc(refs, func(r OwnerRef) bool { return r.Controller }), 0)]
	next := Owner{Kind: ref.Kind, Ref: realtime.ObjectRef{Context: h.to.Context, Name: ref.Name}}
	kind, served := h.site.Served(ref.APIVersion, ref.Kind)
	if served {
		if next.Ref.GVR = kind.GVR; kind.Namespaced {
			next.Ref.Namespace = namespace
		}
	}
	same := at < len(h.Owners) && h.Owners[at] == next
	if same && at < len(h.up) {
		return
	}
	cut()
	if !same {
		h.Owners = append(h.Owners[:min(at, len(h.Owners))], next)
	}
	if !served {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	h.up = append(h.up, cancel)
	h.site.Reads.WatchObject(ctx, next.Ref, func(o backend.Object) {
		if o.Record != nil {
			h.own(ctx, at+1, o.Record.Namespace, MetaOf(o.Record).Owners)
			h.changed()
		}
	})
}

// Children are the kinds whose objects one of the kind owns directly. Others
// are not looked for: that would be a search of the whole cluster.
var Children = map[string][]string{
	"apps.v1.deployments":  {"apps.v1.replicasets"},
	"apps.v1.replicasets":  {"core.v1.pods"},
	"apps.v1.statefulsets": {"core.v1.pods", "apps.v1.controllerrevisions"},
	"apps.v1.daemonsets":   {"core.v1.pods", "apps.v1.controllerrevisions"},
	"batch.v1.cronjobs":    {"batch.v1.jobs"},
	"batch.v1.jobs":        {"core.v1.pods"},
	"core.v1.services":     {"discovery.k8s.io.v1.endpointslices"},
}

// Rest is how good a list in a block is.
type Rest struct {
	// Known: there was an answer.
	Known bool
	// Blocked: there will be none until something changes. Unserved: that is so as the
	// cluster does not serve the kind.
	Blocked, Unserved bool
	// Label and Message say what is wrong, "" for nothing.
	Label, Message string
}

func restOf(st realtime.Status) Rest {
	r := Rest{Message: st.Message}
	say := func(label, message string) {
		if r.Label = label; r.Message == "" || st.State == realtime.StateDisconnected {
			r.Message = message
		}
	}
	switch st.State {
	case realtime.StateLive, realtime.StatePolling, realtime.StatePartial:
		return Rest{Known: true}
	case realtime.StateRelisting:
		r.Known = true
		say("Relisting…", "Reading the list from the cluster again")
	case realtime.StateDisconnected:
		say("Cluster disconnected", "Showing the last known rows")
	case realtime.StateError:
		say("Error", "The cluster returned an error; retrying")
	case realtime.StateForbidden:
		r.Blocked = true
		say("Forbidden", "You are not allowed to list these objects")
	case realtime.StateUnsupported:
		r.Blocked, r.Unserved = true, true
		say("Unsupported", "The cluster does not serve this kind")
	case realtime.StateTooLarge:
		r.Blocked = true
		say("Too large", "Too many objects to keep")
	case realtime.StateInvalidQuery:
		r.Blocked = true
		say("Error", "This list cannot be shown")
	default:
		return Rest{}
	}
	return r
}

// Now is the list's state, or that nothing comes while the cluster is down.
func (r Rest) Now(down bool) Rest {
	if down && !r.Blocked {
		return Rest{Known: r.Known, Label: "Cluster unreachable", Message: "Showing the last known rows"}
	}
	return r
}

type node = map[string]any

// Panel is the model of a page that is one host block on the object itself.
func Panel(block string, ref realtime.ObjectRef) []byte {
	out, _ := json.Marshal(node{"model": "model/1.0", "slot": "detailTab", "template": block, "blocks": []node{{"t": block, "k": block, "for": node{"gvr": ref.GVR, "namespace": ref.Namespace, "name": ref.Name}}}})
	return out
}

func section(k, title string, blocks ...node) node {
	return node{"t": "section", "k": k, "title": title, "collapsible": false, "blocks": blocks}
}

func text(s string) node { return node{"t": "text", "text": s, "copy": s} }
