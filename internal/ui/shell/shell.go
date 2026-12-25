// Package shell is the native client's window without its drawing: where the
// user is and was, the list and the object on screen, and what the sidebar,
// the pickers and the status lines say. internal/native/app draws it.
//
// A Shell belongs to the UI goroutine and reads everything from the state (one
// Store.Snapshot at a time) and the backend. What it opens for the active
// context, it opens under the Snapshot's Scope, and drops when there is another
// Scope, so nothing of one cluster is ever shown under the name of another.
package shell

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/events"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/state"
)

const (
	// firstKind is what a cluster opens with that was never looked at.
	firstKind = "core.v1.pods"
	// keptLists is how many lists of the active context stay open, with their
	// filter, selection and place, for the user to come back to.
	keptLists = 3
	// keptPlaces is how far back the user can go.
	keptPlaces = 200
)

// ObjectID names an object of the active context.
type ObjectID struct{ GVR, Namespace, Name string }

// Place is somewhere the user can be. The zero Place is the list of clusters.
type Place struct {
	Context cluster.ContextID
	// GVR is the kind listed.
	GVR string
	// Object is open beside the list, or, if Full, in its place. The zero one
	// is none.
	Object ObjectID
	Full   bool
	// Plugin is shown in the place of all that, the zero one for nothing.
	Plugin PluginPage
	// Page is a page of klados' own there, "" for none. The cluster and its list
	// stay as they are meanwhile.
	Page string
}

// PluginPage is a page of a plugin, with its params as JSON; without a Plugin
// it is the one that manages them.
type PluginPage struct{ Plugin, ID, Params string }

// ManagePlugins is that page. It needs no cluster.
var ManagePlugins = PluginPage{ID: "manage"}

// ClusterOverview is klados' own page of the active context.
var ClusterOverview = PluginPage{Plugin: ui.App, ID: "cluster"}

// OpenPlugin shows a page of a plugin for the active context, or ManagePlugins.
func (s *Shell) OpenPlugin(p PluginPage) {
	if at := s.Place(); at.Context != "" || p == ManagePlugins {
		s.Go(Place{Context: at.Context, GVR: at.GVR, Plugin: p})
	}
}

// The pages.
const (
	Settings = "settings"
	Forwards = "forwards"
)

// Options of a Shell.
type Options struct {
	// Changed runs after something the Shell returns changed, News when only
	// the rows or the status of a List did.
	Changed func()
	News    func(*List)
	// Stay is asked before the user leaves the object on screen: true if they
	// may not want to, because it has something unsaved. Then nothing happens
	// yet, and again tries once more. Nil is never.
	Stay func(again func()) bool
	// Leftovers runs when helper pods of a volume browser were found that the
	// user is to be asked about.
	Leftovers func(*Leftovers)
	// OpenForward runs for a port-forward that is to be opened in the browser, once
	// it listens, and ForwardEnded for one that ended by itself.
	OpenForward, ForwardEnded func(backend.Forward)
	// RowHeight and CompactRowHeight of the lists, by the user's settings.
	RowHeight, CompactRowHeight float32
	// Gutter of the lists (list.Options).
	Gutter float32
	// Columns are those that plugins add to the lists of a kind, nil for none.
	Columns func(gvr string) []panelview.PluginColumn
	// Tab is the tab of the open object that the next run is to open it with, ""
	// for the first one.
	Tab func() string
}

// Shell is the state of the window.
type Shell struct {
	Store   *state.Store
	Sidebar Sidebar

	ctx  context.Context
	b    backend.Backend
	post backend.Post
	opt  Options

	places []Place // the last ones, and those gone back from
	at     int
	left   map[cluster.ContextID]backend.Left
	// returning is how the context on screen was left by the last run, until its
	// list is so again; nil for nothing. began: there is no last run any more.
	returning *backend.Left
	began     bool
	recent    map[cluster.ContextID][]string // namespaces, the last used first

	// Of scope. lists starts with the one shown last.
	scope  context.Context
	lists  []*List
	object *Object
	notice string
	said   string
	// down: the cluster on screen is unreachable.
	down bool
	// visiting is the context that is being connected as the user went there,
	// until there is news of its connection.
	visiting cluster.ContextID
	// looked has the contexts that were looked through for leftovers since they
	// were connected, and leftovers what was found and is still there.
	looked    map[cluster.ContextID]bool
	leftovers []*Leftovers
	exports   []*Exporting
	// forwards are the port-forwards of the contexts that were on screen, and toOpen
	// the IDs of those that the browser is to open. unfollow ends the watch of each.
	forwards map[cluster.ContextID][]backend.Forward
	unfollow map[cluster.ContextID]context.CancelFunc
	toOpen   map[string]bool
}

// New is the state of a window over b, until ctx ends.
func New(ctx context.Context, b backend.Backend, post backend.Post, opt Options) *Shell {
	s := &Shell{
		ctx: ctx, b: b, post: post, opt: opt, places: []Place{{}},
		left: map[cluster.ContextID]backend.Left{}, looked: map[cluster.ContextID]bool{}, recent: map[cluster.ContextID][]string{},
		forwards: map[cluster.ContextID][]backend.Forward{}, unfollow: map[cluster.ContextID]context.CancelFunc{}, toOpen: map[string]bool{},
	}
	maps.Copy(s.recent, b.Saved().Recent)
	maps.Copy(s.left, b.Saved().Left)
	s.Store = state.New(ctx, b, post, func() {
		s.follow()
		opt.Changed()
	})
	s.scope = s.Snapshot().Scope
	return s
}

// Snapshot is the state now.
func (s *Shell) Snapshot() *state.Snapshot { return s.Store.Snapshot() }

// Ready is false until the contexts are known and the one of the last run is on
// screen: too early to draw.
func (s *Shell) Ready() bool {
	snap := s.Snapshot()
	return snap.Loaded && snap.Active == s.Place().Context
}

// CatchUp takes in, before a frame, that the active context is another one, if
// the news of that is still on its way: there is nothing to draw in between.
func (s *Shell) CatchUp() {
	if snap := s.Snapshot(); snap.Loaded && snap.Active != s.Place().Context {
		s.follow()
		s.opt.Changed()
	}
}

// Place is where the user is.
func (s *Shell) Place() Place { return s.places[s.at] }

// Notice is something the user should know about how they came to be here, ""
// for nothing. It ends when they go somewhere.
func (s *Shell) Notice() string { return s.notice }

// stays reports whether the user stays where they are, and not go to p now.
func (s *Shell) stays(p Place, again func()) bool {
	at := s.Place()
	return s.object != nil && s.opt.Stay != nil && (p.Context != at.Context || p.Object != at.Object) && s.opt.Stay(again)
}

// Go goes to p, and remembers where the user was.
func (s *Shell) Go(p Place) {
	s.notice, s.said = "", ""
	p = s.complete(p)
	if p == s.Place() || s.stays(p, func() { s.Go(p) }) {
		return
	}
	s.places = append(s.places[:s.at+1], p)
	if len(s.places) > keptPlaces {
		s.places = s.places[len(s.places)-keptPlaces:]
	}
	s.at = len(s.places) - 1
	s.arrive()
}

// complete fills in the kind of a cluster: the one it was left with, or the
// one on screen now.
func (s *Shell) complete(p Place) Place {
	if p.Context == "" {
		if p.Plugin == ManagePlugins {
			return Place{Plugin: p.Plugin}
		}
		if p.Page == Forwards {
			p.Page = ""
		}
		return Place{Page: p.Page}
	}
	if p.Page != "" {
		p.Object, p.Full = ObjectID{}, false
	}
	if p.GVR == "" {
		p.GVR = cmp.Or(s.left[p.Context].GVR, s.Place().GVR, firstKind)
	}
	p.Full = p.Full && p.Object != ObjectID{}
	return p
}

// replace changes the place the user is in without a step in the history.
func (s *Shell) replace(p Place) {
	if s.stays(p, func() { s.replace(p) }) {
		return
	}
	s.notice = ""
	s.places[s.at] = s.complete(p)
	s.arrive()
}

// leave goes to p, which is the way out of the place the user is in: back, if
// that is where they came from.
func (s *Shell) leave(p Place) {
	if s.at > 0 && s.places[s.at-1] == p {
		s.Back()
		return
	}
	s.Go(p)
}

// CanGoBack and CanGoForward say whether there is a place to go to.
func (s *Shell) CanGoBack() bool    { return s.next(-1) >= 0 }
func (s *Shell) CanGoForward() bool { return s.next(1) >= 0 }

// Back and Forward go through the places the user was in.
func (s *Shell) Back()    { s.step(-1) }
func (s *Shell) Forward() { s.step(1) }

func (s *Shell) step(by int) {
	if to := s.next(by); to >= 0 && !s.stays(s.places[to], func() { s.step(by) }) {
		s.notice, s.at = "", to
		s.arrive()
	}
}

// next is the nearest place in that direction whose context is there, or -1.
func (s *Shell) next(by int) int {
	snap := s.Snapshot()
	for i := s.at + by; i >= 0 && i < len(s.places); i += by {
		p := s.places[i]
		if _, ok := snap.Context(p.Context); (ok || p.Context == "") && p != s.Place() {
			return i
		}
	}
	return -1
}

// Visit connects a context because the user goes to a place in it, in the window
// or in the bottom panel: once, and not one that they disconnected. Nothing else
// is a reason to connect by itself, as it may ask the user for a login. What
// klados shows when it starts was connected when it ended, or stays as it is.
func (s *Shell) Visit(id cluster.ContextID) {
	if kc, ok := s.Snapshot().Context(id); ok && kc.Status == cluster.StatusDisconnected && !kc.ByHand {
		s.visiting = id
		s.Store.Visit(id)
	}
}

// Cancel leaves the context on screen without a connection, and the user where
// they are.
func (s *Shell) Cancel() {
	s.visiting = ""
	s.Store.Cancel(s.Place().Context)
}

// OpenCluster shows a context, with a connection, also one that the user
// disconnected: they chose it by name.
func (s *Shell) OpenCluster(id cluster.ContextID) {
	kc, ok := s.Snapshot().Context(id)
	if !ok {
		return
	}
	if kc.Status == cluster.StatusDisconnected || kc.Status == cluster.StatusError {
		s.Store.Connect(id)
	}
	s.Go(Place{Context: id})
}

// OpenKind lists a kind of the active context.
func (s *Shell) OpenKind(gvr string) {
	if p := s.Place(); p.Context != "" {
		s.Go(Place{Context: p.Context, GVR: gvr})
	}
}

// OpenFiltered lists a kind with a text in its filter box.
func (s *Shell) OpenFiltered(gvr, filter string) {
	s.OpenKind(gvr)
	if l := s.List(); l != nil && l.GVR == gvr {
		l.SetFilter(filter)
		s.opt.Changed()
	}
}

// OpenEvents shows the events of the cluster with that text, all or the warnings.
func (s *Shell) OpenEvents(text string, warnings bool) {
	s.OpenKind(events.GVR)
	if l := s.List(); l != nil && l.Events != nil {
		l.FilterEvents(events.Filter{Text: text, HideNormal: warnings})
	}
}

// OpenObject shows an object of the list on screen: beside it, or as the
// object shown before it was. Going through the rows of a list is one step in
// the history.
func (s *Shell) OpenObject(o ObjectID) {
	p := s.Place()
	if p.Context == "" {
		return
	}
	was := p.Object
	p.Object, p.Page = o, ""
	if p.Plugin != (PluginPage{}) {
		p.Plugin, p.Full = PluginPage{}, true // there is no list beside it
	}
	if was != (ObjectID{}) && was.GVR == p.GVR && o.GVR == p.GVR && !p.Full {
		s.replace(p)
		return
	}
	s.Go(p)
}

// OpenPage shows one of the pages.
func (s *Shell) OpenPage(page string) {
	p := s.Place()
	s.Go(Place{Context: p.Context, GVR: p.GVR, Page: page})
}

// ClosePage goes back to where the user was before it.
func (s *Shell) ClosePage() {
	p := s.Place()
	if s.at > 0 && s.places[s.at-1].Page == "" {
		s.Back()
	} else if p.Page != "" {
		s.Go(Place{Context: p.Context, GVR: p.GVR})
	}
}

// CloseObject goes back to the list.
func (s *Shell) CloseObject() {
	if p := s.Place(); p.Object != (ObjectID{}) {
		s.leave(Place{Context: p.Context, GVR: p.GVR})
	}
}

// SetFull gives the open object the whole page, or puts it beside the list.
func (s *Shell) SetFull(full bool) {
	if p := s.Place(); p.Object != (ObjectID{}) && p.Full != full {
		p.Full = full
		s.replace(p)
	}
}

// arrive makes the state what the place says.
func (s *Shell) arrive() {
	p := s.Place()
	if p.Context != s.Snapshot().Active {
		s.Visit(p.Context)
	}
	s.Store.SetActive(p.Context)
	s.returning, s.began = nil, true
	s.show()
	s.Keep()
	s.opt.Changed()
}

// Keep keeps how the context on screen is now, for the next run.
func (s *Shell) Keep() {
	p := s.Place()
	if p.Context == "" || p.Page != "" || s.returning != nil {
		return
	}
	now := backend.Left{GVR: p.GVR, Full: p.Full, Object: realtime.ObjectRef{GVR: p.Object.GVR, Namespace: p.Object.Namespace, Name: p.Object.Name}}
	if now.Object.GVR != "" && s.opt.Tab != nil {
		now.Tab = s.opt.Tab()
	}
	if l := s.List(); l != nil && l.GVR == p.GVR {
		now.Filter, now.Top = l.place()
	}
	if s.left[p.Context] != now {
		s.left[p.Context] = now
		s.b.SaveLeft(p.Context, now)
	}
}

// comeBack is the place in a context where the last run left it: with the object
// that was open, unless its cluster is not to be connected.
func (s *Shell) comeBack(kc cluster.KubeContext) Place {
	p := Place{Context: kc.ID}
	if left, ok := s.left[kc.ID]; ok && !s.began && kc.Status != cluster.StatusDisconnected {
		s.returning = &left
		p.GVR, p.Full = left.GVR, left.Full
		p.Object = ObjectID{GVR: left.Object.GVR, Namespace: left.Object.Namespace, Name: left.Object.Name}
	}
	return s.complete(p)
}

// follow takes in a change of the state, which may be of the active context:
// it is restored at the start, disconnected, or gone from the kubeconfigs.
func (s *Shell) follow() {
	snap := s.Snapshot()
	if p := s.Place(); snap.Active != p.Context {
		if kc, ok := snap.Context(snap.Active); ok {
			s.places[s.at] = s.comeBack(kc)
		} else {
			// Its places come back with it, so they stay.
			s.places = append(s.places[:s.at+1], Place{})
			s.at++
			if _, ok := snap.Context(p.Context); !ok {
				s.notice = "The cluster you were looking at is not in your kubeconfigs any more."
			}
		}
	}
	s.began = s.began || snap.Loaded
	if kc, ok := snap.Context(s.visiting); !ok || kc.Status != cluster.StatusDisconnected || kc.ByHand {
		s.visiting = ""
	}
	for id, end := range s.unfollow {
		if _, ok := snap.Context(id); !ok {
			end()
			delete(s.unfollow, id)
			delete(s.forwards, id)
		}
	}
	s.show()
	s.lookForLeftovers(snap)
	if kc, _ := s.active(); (kc.Status == cluster.StatusError) != s.down {
		s.down = !s.down
		for _, l := range s.lists {
			s.opt.News(l)
		}
	}
}

// show opens what the place shows, and closes what it does not.
func (s *Shell) show() {
	snap, p := s.Snapshot(), s.Place()
	if snap.Scope != s.scope {
		// Its end ended all of them.
		s.scope, s.lists, s.object = snap.Scope, nil, nil
	}
	if snap.Active == "" || snap.Active != p.Context {
		return
	}
	s.followForwards(p.Context)
	s.Sidebar.forwards = s.Forwards
	if p.Plugin == (PluginPage{}) {
		s.showList(p.GVR, snap)
	}
	if s.object != nil && s.object.ID != p.Object {
		s.object.cancel()
		s.object = nil
	}
	if _, instead := s.Page(); s.object == nil && p.Object != (ObjectID{}) && !instead {
		s.object = s.openObject(p.Object)
	}
}

func (s *Shell) showList(gvr string, snap *state.Snapshot) {
	i := slices.IndexFunc(s.lists, func(l *List) bool { return l.GVR == gvr })
	var l *List
	if i < 0 {
		l = s.openList(gvr, snap)
	} else {
		l = s.lists[i]
		s.lists = slices.Delete(s.lists, i, i+1)
	}
	s.lists = slices.Insert(s.lists, 0, l)
	if len(s.lists) > keptLists {
		s.lists[keptLists].cancel()
		s.lists = s.lists[:keptLists]
	}
	l.setNamespaces(snap.Selected)
}

// List is the one on screen, nil for none.
func (s *Shell) List() *List {
	if p := s.Place(); p.Context == "" || p.Plugin != (PluginPage{}) || len(s.lists) == 0 {
		return nil
	}
	return s.lists[0]
}

// Object is the one that is open, nil for none.
func (s *Shell) Object() *Object {
	if s.Place().Object == (ObjectID{}) {
		return nil
	}
	return s.object
}

// Label is what a kind is called: as in the sidebar, or its Kind.
func (s *Shell) Label(gvr string) string {
	for _, k := range []state.SidebarKind{eventStream, helmReleases} {
		if k.GVR == gvr {
			return k.Label
		}
	}
	snap := s.Snapshot()
	for _, g := range snap.Groups {
		for _, k := range g.Kinds {
			if k.GVR == gvr {
				return k.Label
			}
		}
	}
	return s.KindOf(gvr)
}

// KindOf is the Kind of a GVR ("Pod"), or its resource while that is not known.
func (s *Shell) KindOf(gvr string) string {
	if k, ok := kind(s.Snapshot(), gvr); ok {
		return k.Kind
	}
	for _, d := range resource.BuiltinDescriptors() { // the cluster was not asked yet
		if d.GVR() == gvr && d.Kind != "" {
			return d.Kind
		}
	}
	return gvr[strings.LastIndexByte(gvr, '.')+1:]
}

func kind(snap *state.Snapshot, gvr string) (backend.Kind, bool) {
	if gvr == helm.VirtualGVR {
		return backend.Kind{GVR: gvr, Kind: helm.VirtualKind, Namespaced: true}, true
	}
	i := slices.IndexFunc(snap.Kinds, func(k backend.Kind) bool { return k.GVR == gvr })
	if i < 0 {
		return backend.Kind{}, false
	}
	return snap.Kinds[i], true
}

func (s *Shell) ref(o ObjectID) realtime.ObjectRef {
	return realtime.ObjectRef{Context: string(s.Place().Context), GVR: o.GVR, Namespace: o.Namespace, Name: o.Name}
}
