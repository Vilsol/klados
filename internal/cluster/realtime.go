package cluster

import (
	"slices"
	"strings"
	"sync"

	authv1 "k8s.io/api/authorization/v1"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/source"
)

// VirtualResource describes a GVR that no API server serves (Helm releases,
// port-forwards) to the realtime engine's scope resolution.
type VirtualResource struct {
	Namespaced bool
	// The real GVR whose list permission applies ("core.v1.secrets" for Helm
	// releases); empty when the virtual resource needs none.
	Backing string
}

// RealtimeInfo is the realtime.ClusterInfo over the Manager's caches: the
// discovery result of each context and the permissions fetched on activation.
// It never calls the API server.
type RealtimeInfo struct {
	m       *Manager
	virtual map[string]VirtualResource

	mu      sync.Mutex
	subs    map[int]func(string)
	next    int
	pending map[string]bool
	running bool
}

var _ realtime.ClusterInfo = (*RealtimeInfo)(nil)

// RealtimeInfo builds the ClusterInfo of the realtime engine. Call it once;
// it registers with the Manager.
func (m *Manager) RealtimeInfo(virtual map[string]VirtualResource) *RealtimeInfo {
	ri := &RealtimeInfo{m: m, virtual: virtual, subs: map[int]func(string){}, pending: map[string]bool{}}
	m.OnInfoChange(ri.changed)
	return ri
}

func (ri *RealtimeInfo) resource(context, gvr string) (APIResource, bool) {
	ri.m.mu.RLock()
	defer ri.m.mu.RUnlock()
	for _, r := range ri.m.discoveredResources[context] {
		if r.GVR == gvr {
			return r, true
		}
	}
	return APIResource{}, false
}

// Resources is context's latest discovery result; the caller must not modify
// it.
func (ri *RealtimeInfo) Resources(context string) []APIResource {
	return ri.m.resources(context)
}

func (ri *RealtimeInfo) Namespaced(context, gvr string) (bool, bool) {
	if v, ok := ri.virtual[gvr]; ok {
		return v.Namespaced, true
	}
	r, ok := ri.resource(context, gvr)
	return r.Namespaced, ok
}

// Discovered reports whether a discovery round finished for context and
// read gvr's group/version. Until then, a kind discovery does not list may
// still be served (discovery of a cluster takes a second or two after
// connecting, and a group whose discovery failed is retried). A context the
// Manager does not know at all (not in the kubeconfigs, not connected) has
// nothing left to discover.
func (ri *RealtimeInfo) Discovered(context, gvr string) bool {
	if _, ok := ri.virtual[gvr]; ok {
		return true
	}
	gv, err := source.ParseGVR(gvr)
	if err != nil {
		return true
	}
	ri.m.mu.RLock()
	defer ri.m.mu.RUnlock()
	failed, done := ri.m.discoveryFailed[context]
	if !done {
		return !ri.m.knowsLocked(context)
	}
	return !failed[groupVersionKey(gv.Group, gv.Version)]
}

// ListAccess reads the SelfSubjectRulesReview klados fetches for
// kube-system. That review shows cluster-wide grants too, so a complete
// review that does not allow listing proves the user has no cluster-wide list
// permission (ClusterWideDenied, which spares the Stores a 403); but it says
// nothing about other namespaces, so the answer is never Known. The
// namespaces it names (kube-system when allowed there, and the context's
// default namespace) are where the namespace-only fallback starts.
func (ri *RealtimeInfo) ListAccess(context, gvr string) realtime.ListAccess {
	if v, ok := ri.virtual[gvr]; ok {
		if v.Backing == "" {
			return realtime.ListAccess{Known: true, ClusterWide: true}
		}
		gvr = v.Backing
	}
	ri.m.mu.RLock()
	conn := ri.m.connections[context]
	var perms PermissionSet
	var fetched bool
	var defaultNS string
	if conn != nil {
		perms, fetched, defaultNS = conn.Permissions, conn.permsFetched, conn.Namespace
	}
	ri.m.mu.RUnlock()
	if !fetched || perms.Inferred {
		return realtime.ListAccess{}
	}
	var hint []string
	allowed := allows(perms.Rules, gvr, "list")
	if allowed {
		hint = append(hint, "kube-system")
	}
	if defaultNS != "" && !slices.Contains(hint, defaultNS) {
		hint = append(hint, defaultNS)
	}
	return realtime.ListAccess{Namespaces: hint, ClusterWideDenied: !allowed && !perms.Incomplete}
}

// allows reports whether rules grant verb on every object of gvr.
func allows(rules []authv1.ResourceRule, gvr, verb string) bool {
	gv, err := source.ParseGVR(gvr)
	if err != nil {
		return false
	}
	for _, r := range rules {
		if len(r.ResourceNames) > 0 {
			continue
		}
		if !matches(r.Verbs, verb) || !matches(r.APIGroups, gv.Group) || !matches(r.Resources, gv.Resource) {
			continue
		}
		return true
	}
	return false
}

func matches(list []string, want string) bool {
	for _, v := range list {
		if v == "*" || v == want {
			return true
		}
		if prefix, ok := strings.CutSuffix(v, "/*"); ok && prefix == want {
			return true
		}
	}
	return false
}

func (ri *RealtimeInfo) OnChange(fn func(context string)) func() {
	ri.mu.Lock()
	defer ri.mu.Unlock()
	id := ri.next
	ri.next++
	ri.subs[id] = fn
	var once sync.Once
	return func() {
		once.Do(func() {
			ri.mu.Lock()
			delete(ri.subs, id)
			ri.mu.Unlock()
		})
	}
}

// changed is the Manager's hook. Subscribers run one at a time on a goroutine
// of their own, so the Manager never waits for them.
func (ri *RealtimeInfo) changed(context string) {
	ri.mu.Lock()
	ri.pending[context] = true
	if ri.running {
		ri.mu.Unlock()
		return
	}
	ri.running = true
	ri.mu.Unlock()
	go ri.deliver()
}

func (ri *RealtimeInfo) deliver() {
	for {
		ri.mu.Lock()
		var context string
		for c := range ri.pending {
			context = c
			break
		}
		if context == "" && len(ri.pending) == 0 {
			ri.running = false
			ri.mu.Unlock()
			return
		}
		delete(ri.pending, context)
		subs := make([]func(string), 0, len(ri.subs))
		for _, fn := range ri.subs {
			subs = append(subs, fn)
		}
		ri.mu.Unlock()
		for _, fn := range subs {
			fn(context)
		}
	}
}

// RealtimeConnector is the source.Connector over the Manager's connections.
type RealtimeConnector struct {
	m *Manager

	mu      sync.Mutex
	apis    map[*Connection]map[realtime.SourceKey]*source.RESTAPI
	changed map[string]chan struct{}
}

var _ source.Connector = (*RealtimeConnector)(nil)

// RealtimeConnector builds the Connector of the realtime engine's Sources.
// Call it once; it registers with the Manager.
func (m *Manager) RealtimeConnector() *RealtimeConnector {
	c := &RealtimeConnector{m: m, apis: map[*Connection]map[realtime.SourceKey]*source.RESTAPI{}, changed: map[string]chan struct{}{}}
	m.OnConnect(c.signal)
	m.OnDisconnect(c.signal)
	m.OnRecovery(c.signal)
	return c
}

func (c *RealtimeConnector) API(key realtime.SourceKey) (source.API, error) {
	conn, err := c.m.GetConnection(key.Context)
	if err != nil {
		return nil, source.ErrDisconnected
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	byKey := c.apis[conn]
	if byKey == nil {
		byKey = map[realtime.SourceKey]*source.RESTAPI{}
		c.apis[conn] = byKey
	}
	if api := byKey[key]; api != nil {
		return api, nil
	}
	kind := ""
	for _, r := range c.m.resources(key.Context) {
		if r.GVR == key.GVR {
			kind = r.Kind
			break
		}
	}
	api, err := source.NewRESTAPI(conn.Config, key, kind)
	if err != nil {
		return nil, err
	}
	byKey[key] = api
	return api, nil
}

func (c *RealtimeConnector) Changed(context string) <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := c.changed[context]
	if ch == nil {
		ch = make(chan struct{})
		c.changed[context] = ch
	}
	return ch
}

func (c *RealtimeConnector) signal(context string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ch := c.changed[context]; ch != nil {
		close(ch)
		delete(c.changed, context)
	}
	for conn := range c.apis {
		if conn.Name == context {
			delete(c.apis, conn)
		}
	}
}

// knowsLocked reports whether context is connected or in the loaded
// kubeconfigs. Callers hold mu.
func (m *Manager) knowsLocked(context string) bool {
	if _, ok := m.connections[context]; ok {
		return true
	}
	return slices.ContainsFunc(m.contexts, func(kc KubeContext) bool { return kc.Name == context })
}

func (m *Manager) resources(context string) []APIResource {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.discoveredResources[context]
}
