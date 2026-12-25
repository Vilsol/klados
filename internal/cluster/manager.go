package cluster

import (
	"context"
	"errors"
	"fmt"
	"github.com/sasha-s/go-deadlock"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/visible"
	"github.com/Vilsol/slox"
	corev1 "k8s.io/api/core/v1"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	_ "k8s.io/client-go/plugin/pkg/client/auth"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/client-go/util/flowcontrol"
)

type ConnectionStatus int

const (
	StatusDisconnected ConnectionStatus = iota
	StatusConnecting
	StatusConnected
	StatusError
)

func (s ConnectionStatus) String() string {
	switch s {
	case StatusDisconnected:
		return "disconnected"
	case StatusConnecting:
		return "connecting"
	case StatusConnected:
		return "connected"
	case StatusError:
		return "error"
	default:
		return "unknown"
	}
}

type KubeContext struct {
	ID   ContextID `json:"id"`
	Name string    `json:"name"`
	// DisplayName is what klados calls it: what the settings do, or else Name,
	// followed by what tells it from another one that is called the same
	// (nameContextsLocked).
	DisplayName string `json:"displayName"`
	// SourceLabel is the shortest end of SourcePath that tells it apart from
	// the other files defining Name; empty unless the name collides.
	SourceLabel string           `json:"sourceLabel,omitempty"`
	Cluster     string           `json:"cluster"`
	User        string           `json:"user"`
	Namespace   string           `json:"namespace"`
	Status      ConnectionStatus `json:"status"`
	// Problem is what is wrong with the connection, nil when nothing is. A
	// connected context can have one: a cluster that answers 401 is there.
	Problem       *Problem `json:"problem,omitempty"`
	ServerVersion string   `json:"serverVersion"`
	Provider      string   `json:"provider"`
	SourcePath    string   `json:"sourcePath"`
	IsDefault     bool     `json:"isDefault"`
	// Set when the cluster or user is defined in another file than the
	// context (a split kubeconfig).
	ClusterSourcePath string `json:"clusterSourcePath,omitempty"`
	UserSourcePath    string `json:"userSourcePath,omitempty"`
	// ForForwards: klados connected it when it started, for its port-forwards
	// alone, and nobody has opened it yet. Set by services.ClusterService.
	ForForwards bool `json:"forForwards,omitempty"`
	// ByHand: the user disconnected it, and it stays so until they connect it or
	// klados ends. Set by services.ClusterService.
	ByHand bool `json:"byHand,omitempty"`
	// Unverified: nobody checks the certificate of its API server, by whose word;
	// empty when it is checked.
	Unverified Unverified `json:"unverified,omitempty"`
}

// nameDot is between what a context is called and what tells it from another.
const nameDot = " · "

// Renamed: the settings call it something else than its kubeconfig does.
func (kc KubeContext) Renamed() bool {
	name := visible.Name(kc.Name)
	return name != "" && name != kc.DisplayName && !strings.HasPrefix(kc.DisplayName, name+nameDot)
}

func detectProvider(clusterName, serverVersion string) string {
	switch {
	case strings.HasPrefix(clusterName, "gke_"):
		return "GKE"
	case strings.HasPrefix(clusterName, "arn:aws:eks"):
		return "EKS"
	case strings.Contains(clusterName, "minikube"):
		return "minikube"
	case strings.Contains(clusterName, "kind-"):
		return "kind"
	case strings.Contains(serverVersion, "k3s"):
		return "k3s"
	default:
		return ""
	}
}

type Connection struct {
	KubeContext
	Config            *rest.Config
	Clientset         kubernetes.Interface
	Dynamic           dynamic.Interface
	Discovery         discovery.DiscoveryInterface
	MetricsCapability metrics.MetricsCapability
	// metricsRun numbers the detections and settings of MetricsCapability;
	// the latest to start wins.
	metricsRun   int
	metricsKnown bool
	Permissions  PermissionSet
	cancel       context.CancelFunc
	connCtx      context.Context
	// entry is what the connection was resolved from; nil in-cluster.
	entry *contextEntry
	// Set while activated.
	monitorCtx    context.Context
	monitorCancel context.CancelFunc
	activated     bool
	permsFetched  bool
	rights        rights
	// discovered: a discovery round finished on it. All that the last one without
	// an error goes by was asked for after discoveredAt.
	discovered   bool
	discoveredAt time.Time
	// link is the gate its calls pass (link.go); nil in tests that build a
	// Connection themselves.
	link    *link
	monitor *monitor
	// WebSocketFirst: a shell or a port-forward tries SPDY after a WebSocket and not
	// before it, as SPDY did not get through (podstream).
	WebSocketFirst atomic.Bool
	// SPDYBroke is when SPDY failed in a way that may have been an accident, in Unix
	// nanoseconds; -1 if it did so again later, and 0 if it works or is refused.
	SPDYBroke atomic.Int64
}

// Context returns the connection-scoped context, cancelled on Disconnect.
// Anything whose lifetime should not outlive the connection (watches, streams)
// must derive from it.
func (c *Connection) Context() context.Context {
	return c.connCtx
}

// contextHook receives a context's id.
type contextHook func(id ContextID)

type Manager struct {
	mu deadlock.RWMutex
	// statusMu orders the status events of a context with the changes they
	// report. It is taken before mu, never while holding it.
	statusMu    deadlock.Mutex
	timing      monitorTiming
	connections map[ContextID]*Connection
	contexts    []KubeContext
	// entries in load order; byName holds the first entry of each name.
	entries   []*contextEntry
	byID      map[ContextID]*contextEntry
	byName    map[string]*contextEntry
	inCluster bool
	// known is what the last load remembered (assignContextIDs); memory
	// persists it when set.
	known  []KnownContext
	memory ContextMemory
	saveMu deadlock.Mutex
	// namesMu is held from reading the names in the settings until the contexts
	// have them, so that the newest stay. It is taken before mu.
	namesMu deadlock.Mutex
	issues  KubeconfigIssues
	// order is every source of the last load, in load order.
	order []listedSource
	// afterDial, when set (tests), runs between a dial and its check.
	afterDial           func()
	emitEvent           func(string, any)
	config              *config.Config
	ctx                 context.Context
	discoveredResources map[ContextID][]APIResource
	// A context is in discoveryFailed once a discovery round finished for
	// it, with the group/versions ("core.v1", "metrics.k8s.io.v1beta1")
	// that round could not read; kinds of other group/versions that
	// discovery does not list are not served.
	discoveryFailed map[ContextID]map[string]bool
	discovering     map[*Connection]*discoveryRun
	kinds           kindsTiming
	connecting      map[ContextID]*connectCall
	onConnect       []contextHook
	onDisconnect    []contextHook
	onRecovery      []contextHook
	onInfoChange    []contextHook
	onLoad          []func()
	qps             float32
	burst           int
	readsOnly       bool
	// reloadMu serializes reloadAfterFileChange (kubeconfig_watch.go) —
	// separate from mu because it's held across slow reconnect callbacks.
	reloadMu deadlock.Mutex
	// interrupted has the contexts whose connection a load took out, with the
	// entry it was made from. reloadLocked connects them again once they are
	// defined by the same files; Connect and Disconnect settle it before.
	interrupted map[ContextID]*contextEntry
	// skipTLS has the contexts that klados' settings exempt from TLS verification.
	skipTLS map[string]bool
}

func NewManager(emitEvent func(string, any), cfg *config.Config, ctx context.Context) *Manager {
	return &Manager{
		connections:         make(map[ContextID]*Connection),
		byID:                map[ContextID]*contextEntry{},
		byName:              map[string]*contextEntry{},
		emitEvent:           emitEvent,
		config:              cfg,
		ctx:                 ctx,
		discoveredResources: map[ContextID][]APIResource{},
		discoveryFailed:     map[ContextID]map[string]bool{},
		discovering:         map[*Connection]*discoveryRun{},
		kinds:               kindsTiming{debounce: 2 * time.Second, pause: 5 * time.Second},
		timing:              defaultMonitorTiming,
		connecting:          map[ContextID]*connectCall{},
		interrupted:         map[ContextID]*contextEntry{},
		qps:                 DefaultQPS,
		burst:               DefaultBurst,
	}
}

// SetContextMemory makes ids survive restarts and moved files: what mem
// returns seeds the next load, and every load that changes it saves it. Call
// it before the first LoadKubeconfigs.
func (m *Manager) SetContextMemory(mem ContextMemory) {
	known := mem.LoadKnownContexts()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.memory = mem
	m.known = known
}

// ForgetSource retires what is remembered of the contexts of the kubeconfig
// at path, so that they are not re-homed into another file; their ids stay
// reserved while state is stored under them. For a path the user removes; a
// file that merely disappears keeps its contexts re-homeable.
func (m *Manager) ForgetSource(path string) {
	src := canonicalSource(path)
	m.mu.Lock()
	m.known = slices.Clone(m.known)
	for i := range m.known {
		if m.known[i].Source == src {
			m.known[i].Retired = true
		}
	}
	maps.DeleteFunc(m.interrupted, func(_ ContextID, e *contextEntry) bool { return e.canonical == src })
	m.mu.Unlock()
	m.saveKnown()
}

// SourceContexts lists the loaded contexts whose file is the one path leads
// to, however it was listed.
func (m *Manager) SourceContexts(path string) []ContextID {
	src := canonicalSource(path)
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []ContextID
	for _, e := range m.entries {
		if e.canonical == src {
			out = append(out, e.id)
		}
	}
	return out
}

// KubeconfigListed reports whether the file path leads to is loaded from the
// default paths or extraPaths, under any path.
func KubeconfigListed(path string, extraPaths []string) bool {
	src := canonicalSource(path)
	return slices.ContainsFunc(kubeconfigSources(extraPaths), func(s kubeconfigSource) bool { return s.canonical == src })
}

// prometheusURL is the Prometheus URL configured for the context.
func (m *Manager) prometheusURL(id ContextID) string {
	if m.config == nil {
		return ""
	}
	if mc := m.config.ResolveForCluster(string(id)).Metrics; mc != nil {
		return mc.PrometheusURL
	}
	return ""
}

// Blockers lists the failed sources (FailedSource) that come before the
// first loaded file defining name in load order: any of them may define the
// name too, and so may be the context the name meant before context ids. For
// a name no loaded file defines, every failed source. A failed source after
// the first definer cannot have owned the name: before ids, a name meant the
// first context of that name in load order.
func (m *Manager) Blockers(name string) []FailedSource {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.isInClusterLocked(ContextID(name)) {
		return nil
	}
	var out []FailedSource
	first := m.byName[name]
	for _, s := range m.order {
		if first != nil && s.canonical == first.canonical {
			break
		}
		if s.failed != nil {
			out = append(out, *s.failed)
		}
	}
	return out
}

// HoldRecord is, for a name whose state is parked as held, the context
// the state belongs to and what keeps that in doubt, by the list as it is
// now: the name's context in the first listed file known to define it (a
// file that loaded by what it defines, a file that failed by the id
// memory), and the failed files before that one the memory knows nothing
// of, any of which may define the name (canonical paths). A failed file
// the memory knows without the name did not define it. id is empty when
// no file is known to define the name.
func (m *Manager) HoldRecord(name string) (id ContextID, doubt []string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, s := range m.order {
		if s.failed == nil {
			for _, e := range m.entries {
				if e.canonical == s.canonical && e.name == name {
					return e.id, doubt
				}
			}
			continue
		}
		known := false
		for _, k := range m.known {
			if k.Source != s.canonical {
				continue
			}
			known = true
			if k.Name == name && !k.Retired {
				return k.ID, doubt
			}
		}
		if !known {
			doubt = append(doubt, s.canonical)
		}
	}
	return "", doubt
}

// SourceLoaded reports whether the file canonical names is listed and
// loaded, and whether it defines a context called name.
func (m *Manager) SourceLoaded(canonical, name string) (loaded, defines bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, s := range m.order {
		if s.canonical == canonical && s.failed == nil {
			loaded = true
		}
	}
	for _, e := range m.entries {
		if e.canonical == canonical && e.name == name {
			defines = true
		}
	}
	return loaded, loaded && defines
}

// SourceListed reports whether the file canonical names is listed.
func (m *Manager) SourceListed(canonical string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.ContainsFunc(m.order, func(s listedSource) bool { return s.canonical == canonical })
}

// SourceOf is the canonical path of the file context id comes from: a
// loaded context's, else the id memory's.
func (m *Manager) SourceOf(id ContextID) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if e := m.byID[id]; e != nil {
		return e.canonical, true
	}
	for _, k := range m.known {
		if k.ID == id {
			return k.Source, true
		}
	}
	return "", false
}

// SameSource reports whether path leads to the file canonical names.
func SameSource(path, canonical string) bool {
	return canonicalSource(path) == canonical
}

// Remembers reports whether id is one the Manager remembers, loaded or not.
func (m *Manager) Remembers(id ContextID) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.ContainsFunc(m.known, func(k KnownContext) bool { return k.ID == id })
}

func (m *Manager) saveKnown() {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	m.mu.RLock()
	mem, known := m.memory, slices.Clone(m.known)
	m.mu.RUnlock()
	if mem == nil {
		return
	}
	if err := mem.SaveKnownContexts(known); err != nil {
		slox.Warn(m.ctx, "saving known kubeconfig contexts failed", "error", err)
	}
}

func (m *Manager) isInClusterLocked(id ContextID) bool {
	return m.inCluster && id == InClusterContextName
}

// OnLoad registers fn to run after every kubeconfig load, the first and
// every reload.
func (m *Manager) OnLoad(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onLoad = append(m.onLoad, fn)
}

// Resolve reports whether ref is the id of a loaded or connected context.
// Names resolve nowhere: a context name is not a reference.
func (m *Manager) Resolve(ref string) (ContextID, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id := ContextID(ref)
	return id, m.knowsIDLocked(id)
}

// ResolveName finds the loaded context a name stands for. For an ambiguous
// name the id is the first context in load order, the one the name meant
// before ids.
func (m *Manager) ResolveName(name string) (ContextID, NameMatch) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	first := m.byName[name]
	if first == nil {
		if m.isInClusterLocked(ContextID(name)) {
			return ContextID(name), NameUnique
		}
		return "", NameUnknown
	}
	for _, e := range m.entries {
		if e.name == name && e != first {
			return first.id, NameAmbiguous
		}
	}
	return first.id, NameUnique
}

// LookupContext returns a loaded context by id.
func (m *Manager) LookupContext(id ContextID) (KubeContext, bool) {
	for _, kc := range m.ListContexts() {
		if kc.ID == id {
			return kc, true
		}
	}
	return KubeContext{}, false
}

// Client-side rate limits of each connection, shared by all of its clients.
// client-go's defaults (5 QPS, burst 10) throttle a page that starts several
// list watches at once (section 5.5 of docs/REALTIME_REDESIGN.md); API
// Priority and Fairness still protects the server. Watches pass the limiter
// only when they open.
const (
	DefaultQPS   = 50
	DefaultBurst = 100
)

// SetRateLimits changes the limits of connections made from now on.
func (m *Manager) SetRateLimits(qps float32, burst int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.qps, m.burst = qps, burst
}

// RefuseWrites makes the gate of every connection made from now on refuse
// what is not a read (WriteRefusedError), whoever sends it: services, Helm,
// a plugin, a clean-up. Access reviews, which are POSTs that change nothing,
// pass, and so do dry runs (DryRuns). Call it before the first Connect; there is no way back.
func (m *Manager) RefuseWrites() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.readsOnly = true
}

// OnInfoChange registers fn to run after a context's discovery result or
// permissions change, and after it disconnects. fn receives the context's id.
func (m *Manager) OnInfoChange(fn func(id string)) {
	m.addHook(&m.onInfoChange, idHook(fn))
}

func (m *Manager) infoChanged(id ContextID) {
	m.mu.RLock()
	hooks := slices.Clone(m.onInfoChange)
	m.mu.RUnlock()
	m.runHooks(hooks, id)
}

func idHook(fn func(string)) contextHook {
	return func(id ContextID) { fn(string(id)) }
}

func (m *Manager) addHook(hooks *[]contextHook, fn contextHook) {
	m.mu.Lock()
	defer m.mu.Unlock()
	*hooks = append(*hooks, fn)
}

type connectCall struct {
	done chan struct{}
	err  error
}

// OnConnect registers fn to run synchronously after Connect creates a new
// connection. It does not run when Connect finds the context already connected.
// Like every public hook, fn receives the context's id.
func (m *Manager) OnConnect(fn func(id string)) {
	m.addHook(&m.onConnect, idHook(fn))
}

// OnDisconnect registers fn to run synchronously whenever a context is
// disconnected (explicit disconnect, re-import replacement).
func (m *Manager) OnDisconnect(fn func(id string)) {
	m.addHook(&m.onDisconnect, idHook(fn))
}

// OnRecovery registers fn to run whenever a connected cluster whose calls
// were refused (unreachable, or without credentials) takes calls again,
// whether or not it is the one on screen.
func (m *Manager) OnRecovery(fn func(id string)) {
	m.addHook(&m.onRecovery, idHook(fn))
}

func (m *Manager) runHooks(hooks []contextHook, id ContextID) {
	for _, fn := range hooks {
		func() {
			defer caught.Panic(m.ctx, "going on after an outage", nil)
			fn(id)
		}()
	}
}

// LoadKubeconfigs loads every kubeconfig file on its own (see
// kubeconfig_sources.go) and gives each context its id (context_id.go). A
// file that cannot be read never hides the others: it is reported by Issues.
// The error result is always nil and stays for callers.
func (m *Manager) LoadKubeconfigs(extraPaths []string) error {
	m.load(extraPaths)
	return nil
}

// droppedConnection is a connection a load took out, and why.
type droppedConnection struct {
	id     ContextID
	conn   *Connection
	reason string
}

// load is LoadKubeconfigs. A connected context that can no longer use what it
// connected with leaves m.connections in the same critical section that puts
// the new contexts in place, so that no lookup between the two reaches it:
// its id is gone, it cannot resolve its cluster or user, or it takes its
// context, cluster or user from another file. It returns the ids of the contexts whose
// definitions changed in their same files, which a caller reconnects, and
// those that are again what an earlier load disconnected.
func (m *Manager) load(extraPaths []string) (changed, restored []string) {
	entries, errs, state := loadContextEntries(m.ctx, extraPaths)
	for _, e := range errs {
		slox.Warn(m.ctx, "kubeconfig not usable", "path", e.Path, "context", e.Context, "error", e.Error)
	}
	inputs := make([]idInput, len(entries))
	for i, e := range entries {
		inputs[i] = idInput{source: e.canonical, name: e.name, server: e.server(), user: e.context().AuthInfo}
	}

	m.mu.RLock()
	mem := m.memory
	m.mu.RUnlock()
	hasState := func(ContextID) bool { return true }
	if mem != nil {
		stored := mem.StoredIDs()
		hasState = func(id ContextID) bool { return stored[id] }
	}

	m.namesMu.Lock()
	chosen := m.chosenNames()
	m.mu.Lock()
	ids, known, rehomed := assignContextIDs(inputs, state.loaded, state.broken, m.known, hasState, deriveContextID)
	knownChanged := !sameKnown(known, m.known)
	m.known = known
	// An empty file is failed only as a rewrite in progress: while contexts
	// of it are remembered (kept as emptied, assignContextIDs), or when the
	// last load found it missing or broken (a file created by truncating and
	// writing). A file that is just empty, like a touched ~/.kube/config, is
	// not.
	wasFailed := map[string]bool{}
	for _, s := range m.order {
		if s.failed != nil && !s.failed.Empty {
			wasFailed[s.canonical] = true
		}
	}
	for i, s := range state.order {
		if s.empty != nil && (wasFailed[s.canonical] || slices.ContainsFunc(m.known, func(k KnownContext) bool { return k.Source == s.canonical && !k.Retired })) {
			state.order[i].failed = s.empty
		}
	}
	m.order = state.order

	old := m.entries
	m.entries = entries
	m.byID = make(map[ContextID]*contextEntry, len(entries))
	m.byName = make(map[string]*contextEntry, len(entries))
	m.issues = KubeconfigIssues{Errors: errs}
	collide := map[string][]int{}
	for i, e := range entries {
		e.id = ids[i]
		m.byID[e.id] = e
		if _, ok := m.byName[e.name]; !ok {
			m.byName[e.name] = e
		}
		collide[e.name] = append(collide[e.name], i)
	}
	labels := make([]string, len(entries))
	for _, idx := range collide {
		if len(idx) < 2 {
			continue
		}
		paths := make([]string, len(idx))
		for j, i := range idx {
			paths[j] = entries[i].source
		}
		for j, label := range sourceLabels(paths) {
			labels[idx[j]] = label
		}
	}

	m.contexts = make([]KubeContext, 0, len(entries)+1)
	for i, e := range entries {
		kctx := e.context()
		ns := kctx.Namespace
		if ns == "" {
			ns = "default"
		}
		kc := KubeContext{
			ID:          e.id,
			Name:        e.name,
			SourceLabel: labels[i],
			Cluster:     kctx.Cluster,
			User:        kctx.AuthInfo,
			Namespace:   ns,
			Status:      StatusDisconnected,
			SourcePath:  e.source,
			IsDefault:   e.isDefault,
		}
		if e.clusterSource != e.source {
			kc.ClusterSourcePath = e.clusterSource
		}
		if e.userSource != "" && e.userSource != e.source {
			kc.UserSourcePath = e.userSource
		}
		m.contexts = append(m.contexts, kc)
	}

	m.inCluster = inClusterAvailable() && m.byName[InClusterContextName] == nil
	if m.inCluster {
		m.contexts = append(m.contexts, KubeContext{
			ID:        InClusterContextName,
			Name:      InClusterContextName,
			Cluster:   InClusterContextName,
			User:      "serviceaccount",
			Namespace: inClusterNamespace(),
			Status:    StatusDisconnected,
		})
	}
	m.nameContextsLocked(chosen)
	for id, was := range m.interrupted {
		if e := m.byID[id]; e != nil && e.invalid == "" && e.sameFiles(was) {
			restored = append(restored, string(id))
		}
	}
	var dropped []droppedConnection
	for _, prev := range old {
		e, ok := m.byID[prev.id]
		var reason string
		switch {
		case !ok:
			reason = "no longer defined"
		case e.invalid != "":
			reason = e.invalid
		case !e.sameFiles(prev):
			reason = "now defined by another file"
		case e.hash() != prev.hash() && !slices.Contains(restored, string(prev.id)):
			changed = append(changed, string(prev.id))
		}
		if conn := m.connections[prev.id]; conn != nil && reason != "" {
			delete(m.connections, prev.id)
			m.interrupted[prev.id] = prev
			dropped = append(dropped, droppedConnection{prev.id, conn, reason})
		}
	}
	for i := range m.contexts {
		if conn, ok := m.connections[m.contexts[i].ID]; ok {
			m.contexts[i].Status, m.contexts[i].Problem = conn.Status, conn.Problem
		}
	}
	var gone []ContextID
	for id := range m.discoveredResources {
		if !m.knowsIDLocked(id) {
			gone = append(gone, id)
			delete(m.discoveredResources, id)
			delete(m.discoveryFailed, id)
		}
	}
	onLoad := slices.Clone(m.onLoad)
	m.mu.Unlock()
	m.namesMu.Unlock()

	for i, from := range rehomed {
		slox.Info(m.ctx, "kubeconfig context keeps its id after its file moved", "context", entries[i].name, "id", entries[i].id, "path", entries[i].source, "from", from)
	}
	if knownChanged {
		m.saveKnown()
	}
	slox.Info(m.ctx, "loaded kubeconfigs", "contexts", len(m.contexts))
	for _, d := range dropped {
		slox.Info(m.ctx, "disconnecting context after kubeconfig change", "context", d.conn.Name, "id", d.id, "reason", d.reason)
		m.closeConnection(d.id, d.conn)
	}
	for _, id := range gone {
		m.infoChanged(id)
	}
	for _, fn := range onLoad {
		fn()
	}
	return changed, restored
}

// InClusterContextName is the synthetic context exposed when the server runs
// inside a Kubernetes pod with a mounted ServiceAccount; it is its id too.
const InClusterContextName = "in-cluster"

func inClusterAvailable() bool {
	if os.Getenv("KUBERNETES_SERVICE_HOST") == "" {
		return false
	}
	_, err := os.Stat("/var/run/secrets/kubernetes.io/serviceaccount/token")
	return err == nil
}

func inClusterNamespace() string {
	data, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
	if err != nil {
		return "default"
	}
	if ns := strings.TrimSpace(string(data)); ns != "" {
		return ns
	}
	return "default"
}

// ListContexts returns every loaded context in load order: sources in
// precedence order, each file's contexts by name. Contexts of different files
// may share a name; ID tells them apart.
func (m *Manager) ListContexts() []KubeContext {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]KubeContext, len(m.contexts))
	copy(out, m.contexts)

	for i := range out {
		out[i].Unverified = m.unverifiedLocked(out[i].ID)
		if conn, ok := m.connections[out[i].ID]; ok {
			out[i].Status, out[i].Problem = conn.Status, conn.Problem
			out[i].ServerVersion = conn.ServerVersion
			out[i].Provider = conn.Provider
		} else if m.connecting[out[i].ID] != nil {
			out[i].Status = StatusConnecting
		}
	}

	return out
}

// Connect gives the context a connection and does not wait for the cluster:
// it fails only when the kubeconfig entry cannot be used. The connection
// starts out connecting; its monitor finds out within seconds whether the
// cluster is there and keeps the status current until Disconnect, so a
// cluster that is down stays connected-to and recovers by itself. For a
// context that has a connection, Connect only asks its monitor to try again
// now.
//
// It is single-flight per context: concurrent callers for a context that is
// being connected wait for that attempt and share its result. Like every
// method taking a context reference, it takes a context id.
func (m *Manager) Connect(ctx context.Context, contextRef string) error {
	m.mu.Lock()
	id := ContextID(contextRef)
	if conn, ok := m.connections[id]; ok {
		m.mu.Unlock()
		conn.link.retry(true)
		return nil
	}
	if call, ok := m.connecting[id]; ok {
		m.mu.Unlock()
		select {
		case <-call.done:
			return call.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	call := &connectCall{done: make(chan struct{})}
	m.connecting[id] = call
	m.mu.Unlock()
	defer close(call.done)
	m.emitStatus(id, StatusConnecting)

	// A kubeconfig reload or a change of the settings while dialling can replace
	// what the connection was made from; it is made again.
	conn, err := m.dial(ctx, id)
	if m.afterDial != nil {
		m.afterDial()
	}
	m.mu.Lock()
	for attempt := 1; err == nil && !m.dialedCurrentLocked(id, conn); attempt++ {
		m.mu.Unlock()
		conn.cancel()
		if attempt == 3 {
			conn, err = nil, fmt.Errorf("the kubeconfig of %q kept changing while connecting", m.DisplayName(contextRef))
		} else {
			conn, err = m.dial(ctx, id)
		}
		m.mu.Lock()
	}
	delete(m.connecting, id)
	if err != nil {
		m.mu.Unlock()
		m.emitStatus(id, StatusError)
		call.err = err
		return err
	}
	m.connections[id] = conn
	delete(m.interrupted, id)
	hooks := slices.Clone(m.onConnect)
	m.mu.Unlock()

	go conn.monitor.run(conn.connCtx)
	m.runHooks(hooks, id)
	m.infoChanged(id)

	return nil
}

// setLinkState makes st the state of conn, tells who cares about the change,
// and is the only place a connection's status changes. A connection that was
// disconnected or replaced meanwhile has no state to report.
func (m *Manager) setLinkState(conn *Connection, st linkState) {
	m.statusMu.Lock()
	m.mu.Lock()
	if m.connections[conn.ID] != conn {
		m.mu.Unlock()
		m.statusMu.Unlock()
		return
	}
	// Under mu, so that a Disconnect that takes conn out after this closes
	// the link after this.
	began := time.Now()
	prev, changed, recovered := conn.link.set(st)
	if !changed && !recovered {
		m.mu.Unlock()
		m.statusMu.Unlock()
		return
	}
	conn.Status, conn.Problem = st.status, st.problem
	hooks := slices.Clone(m.onRecovery)
	m.mu.Unlock()

	if !prev.problem.equal(st.problem) {
		m.emitTopic(conn.ID, "status:%s:problem", st.problem)
	}
	if prev.status != st.status {
		m.emitTopic(conn.ID, "status:%s:connection", st.status.String())
	}
	m.statusMu.Unlock()

	args := []any{"context", conn.Name, "id", conn.ID, "status", st.status}
	switch p := st.problem; {
	case !changed:
	case p != nil:
		slox.Warn(m.ctx, "cluster status changed", append(args, "problem", p.Kind, "cause", p.Message)...)
	default:
		slox.Info(m.ctx, "cluster status changed", args...)
	}
	if recovered {
		// Not only what asks again by itself: watches that looked up may be
		// half-open after the outage.
		go m.runHooks(hooks, conn.ID)
		if conn.rights.forget() {
			m.rightsChanged(conn.ID) // the login may be another
		}
		m.refresh(conn, began)
	}
}

// setServerVersion stores what the cluster's /version said.
func (m *Manager) setServerVersion(conn *Connection, version string) {
	provider := detectProvider(conn.Cluster, version)
	m.mu.Lock()
	changed := m.connections[conn.ID] == conn && (conn.ServerVersion != version || conn.Provider != provider)
	if changed {
		conn.ServerVersion, conn.Provider = version, provider
	}
	m.mu.Unlock()
	if changed {
		m.emitTopic(conn.ID, "metadata:%s:cluster", map[string]string{"serverVersion": version, "provider": provider})
	}
}

// current reports whether conn is still its context's connection: what an
// old one finds out late must not reach the one that replaced it.
func (m *Manager) current(conn *Connection) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.connections[conn.ID] == conn
}

// ConnectionState is the status of the context's connection and what is
// wrong with it.
func (m *Manager) ConnectionState(contextRef string) (ConnectionStatus, *Problem) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if conn, ok := m.connectionLocked(contextRef); ok {
		return conn.Status, conn.Problem
	}
	if m.connecting[ContextID(contextRef)] != nil {
		return StatusConnecting, nil
	}
	return StatusDisconnected, nil
}

// dialedCurrentLocked reports whether conn was made from what id is now.
func (m *Manager) dialedCurrentLocked(id ContextID, conn *Connection) bool {
	if conn.Unverified != m.unverifiedLocked(id) {
		return false
	}
	if conn.entry == nil {
		return m.isInClusterLocked(id)
	}
	e := m.byID[id]
	return e != nil && e.sameFiles(conn.entry) && e.hash() == conn.entry.hash()
}

func (m *Manager) dial(ctx context.Context, id ContextID) (*Connection, error) {
	m.mu.Lock()
	inCluster := m.isInClusterLocked(id)
	var rawCtx *clientcmdapi.Context
	// The entry is captured under the lock; a concurrent reload (kubeconfig
	// watch) replaces m.entries but never mutates an entry.
	var entry *contextEntry
	name := string(id)
	if inCluster {
		rawCtx = &clientcmdapi.Context{
			Cluster:   InClusterContextName,
			AuthInfo:  "serviceaccount",
			Namespace: inClusterNamespace(),
		}
	} else {
		entry = m.byID[id]
		if entry == nil {
			m.mu.Unlock()
			return nil, fmt.Errorf("context %q not found", id)
		}
		name = entry.name
		rawCtx = entry.context()
	}
	label := m.displayNameLocked(string(id))
	qps, burst, readsOnly := m.qps, m.burst, m.readsOnly
	unverified := m.unverifiedLocked(id)
	m.mu.Unlock()

	var restCfg *rest.Config
	var err error
	if inCluster {
		restCfg, err = rest.InClusterConfig()
	} else {
		restCfg, err = entry.restConfig()
	}
	if err != nil {
		return nil, fmt.Errorf("building rest config for %q: %w", label, err)
	}

	restCfg.WarningHandler = FilteredWarningHandler
	if restCfg.QPS == 0 {
		restCfg.QPS = qps
	}
	if restCfg.Burst == 0 {
		restCfg.Burst = burst
	}
	if unverified == UnverifiedBySettings {
		restCfg.TLSClientConfig.Insecure = true
		restCfg.TLSClientConfig.CAFile = ""
		restCfg.TLSClientConfig.CAData = nil
	}

	ns := rawCtx.Namespace
	if ns == "" {
		ns = "default"
	}
	conn, err := newConnection(ctx, restCfg, m.timing, KubeContext{
		ID:        id,
		Name:      name,
		Cluster:   rawCtx.Cluster,
		User:      rawCtx.AuthInfo,
		Namespace: ns,

		Unverified: unverified,
	}, func() string { return m.DisplayName(string(id)) })
	if err != nil {
		return nil, fmt.Errorf("connecting to %q: %w", label, err)
	}
	conn.entry = entry
	conn.link.readsOnly = readsOnly
	conn.link.forbidden = func() {
		if conn.rights.refused() {
			m.rightsChanged(conn.ID)
		}
	}
	conn.monitor.report = func(st linkState) { m.setLinkState(conn, st) }
	conn.monitor.reportVersion = func(v string) { m.setServerVersion(conn, v) }
	return conn, nil
}

// newConnection puts the gate (link.go) into restCfg, which must be the
// connection's own, and builds the connection's clients and monitor on it.
// The monitor does not run yet. name is the context's display name.
func newConnection(ctx context.Context, restCfg *rest.Config, t monitorTiming, kc KubeContext, name func() string) (_ *Connection, err error) {
	connCtx, cancel := context.WithCancel(ctx)
	defer func() {
		if err != nil {
			cancel()
		}
	}()
	limiter := restCfg.RateLimiter
	switch {
	case limiter != nil:
	case restCfg.QPS > 0:
		limiter = flowcontrol.NewTokenBucketRateLimiter(restCfg.QPS, restCfg.Burst)
	default:
		limiter = flowcontrol.NewFakeAlwaysRateLimiter()
	}
	link := newLink(kc.ID, name, connCtx, t)
	if u, _, err := rest.DefaultServerUrlFor(restCfg); err == nil {
		link.server, link.base = u.String(), strings.TrimSuffix(u.EscapedPath(), "/")
	}
	bare := rest.CopyConfig(restCfg)
	link.build = func() (*pool, error) { return newPool(connCtx, bare) }
	first, err := link.build()
	if err != nil {
		return nil, fmt.Errorf("creating transport: %w", err)
	}
	link.pools[first] = struct{}{}
	link.pool = first
	restCfg.RateLimiter = &linkLimiter{RateLimiter: limiter, link: link, plugin: restCfg.ExecProvider != nil}
	restCfg.Wrap(link.transportWrapper)

	kc.Status = StatusConnecting
	conn := &Connection{KubeContext: kc, Config: restCfg, cancel: cancel, connCtx: connCtx, link: link}
	if conn.Clientset, err = kubernetes.NewForConfig(restCfg); err != nil {
		return nil, fmt.Errorf("creating clientset: %w", err)
	}
	if conn.Dynamic, err = dynamic.NewForConfig(restCfg); err != nil {
		return nil, fmt.Errorf("creating dynamic client: %w", err)
	}
	if conn.Discovery, err = discovery.NewDiscoveryClientForConfig(conn.markedConfig(FailFast)); err != nil {
		return nil, fmt.Errorf("creating discovery client: %w", err)
	}
	if conn.monitor, err = newMonitor(conn, t); err != nil {
		return nil, fmt.Errorf("creating probe client: %w", err)
	}
	return conn, nil
}

// connectionLocked returns the connection of the context with id ref.
func (m *Manager) connectionLocked(ref string) (*Connection, bool) {
	conn, ok := m.connections[ContextID(ref)]
	return conn, ok
}

// Activate gathers what the views of the cluster on screen need: its
// permissions, metrics sources and resources, now and after every recovery,
// and its component health and CRD changes while activated. (Whether the
// cluster is there is watched for every connection; see Connect.) Idempotent:
// for an activated connection it only has the monitor try again now if the
// cluster is not usable. A login that failed is not asked for again by that:
// it may open a browser, or want a key touched, each time.
func (m *Manager) Activate(ctx context.Context, contextRef string) error {
	m.mu.Lock()
	conn, ok := m.connectionLocked(contextRef)
	if !ok {
		name := m.displayNameLocked(contextRef)
		m.mu.Unlock()
		return fmt.Errorf("not connected to %q", name)
	}
	refused := conn.link != nil && conn.Status == StatusError && (conn.Problem == nil || conn.Problem.Kind != ProblemCredentials)
	if conn.activated {
		m.mu.Unlock()
		if refused {
			conn.link.retry(false)
		}
		return nil
	}
	// What klados asks for by itself is asked again after a recovery.
	monitorCtx, cancel := context.WithCancel(FailFast(conn.connCtx))
	conn.monitorCtx, conn.monitorCancel = monitorCtx, cancel
	conn.activated = true
	m.mu.Unlock()

	if refused {
		conn.link.retry(false)
	}
	m.refresh(conn, time.Time{})
	go caught.Loop(monitorCtx, "checking the health of a cluster", func() { m.startHealthPoller(monitorCtx, conn) })
	go caught.Loop(monitorCtx, "following what a cluster serves", func() { m.watchKinds(monitorCtx, conn, crdGVR) })
	go caught.Loop(monitorCtx, "following what a cluster serves", func() { m.watchKinds(monitorCtx, conn, apiServiceGVR) })

	slox.Info(m.ctx, "cluster monitoring activated", "context", conn.Name, "id", conn.ID)
	return nil
}

// refresh fetches what an activated connection knows about its cluster
// again; each part waits for the cluster to take calls. since is that of
// emitDiscovery.
func (m *Manager) refresh(conn *Connection, since time.Time) {
	m.mu.RLock()
	ctx := conn.monitorCtx
	active := conn.activated && m.connections[conn.ID] == conn
	m.mu.RUnlock()
	if !active {
		return
	}
	go m.emitDiscovery(ctx, conn, since)
	go m.fetchAndStorePermissions(ctx, conn)
	go m.detectMetrics(ctx, conn)
}

// detectMetrics finds the cluster's metric sources. A detection started
// later, a source set meanwhile (SetMetricsCapability) or a Prometheus URL
// saved meanwhile is newer than what it found, which it then drops: saving a
// URL detects by itself.
func (m *Manager) detectMetrics(ctx context.Context, conn *Connection) {
	defer caught.Panic(m.ctx, "looking for the metrics of a cluster", nil)
	if conn.link.awaitReady(ctx) != nil {
		return
	}
	m.mu.Lock()
	conn.metricsRun++
	run := conn.metricsRun
	m.mu.Unlock()
	url := m.prometheusURL(conn.ID)
	cap := metrics.Detect(ctx, conn.Clientset, conn.Discovery, conn.Dynamic, conn.Config, url)
	if ctx.Err() != nil || !conn.link.ready() {
		// Cut short: it found nothing out. A recovery runs it again.
		return
	}
	if m.prometheusURL(conn.ID) != url {
		return
	}
	m.mu.Lock()
	latest := m.connections[conn.ID] == conn && conn.metricsRun == run
	if latest {
		conn.MetricsCapability, conn.metricsKnown = cap, true
	}
	m.mu.Unlock()
	if !latest {
		return
	}
	slox.Debug(m.ctx, "metrics detection complete", "context", conn.Name, "id", conn.ID, "hasMetricsServer", cap.HasMetricsServer, "hasPrometheus", cap.HasPrometheus, "prometheusURL", metrics.RedactURL(cap.PrometheusURL))
	m.emitTopic(conn.ID, "metrics:%s:capabilities", cap)
}

// Deactivate undoes Activate and keeps the connection, whose status stays
// current. Idempotent.
func (m *Manager) Deactivate(contextRef string) {
	m.mu.Lock()
	conn, ok := m.connectionLocked(contextRef)
	if !ok || !conn.activated {
		m.mu.Unlock()
		return
	}
	cancel := conn.monitorCancel
	conn.monitorCtx, conn.monitorCancel = nil, nil
	conn.activated = false
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	slox.Info(m.ctx, "cluster monitoring deactivated", "context", conn.Name, "id", conn.ID)
	// Another browser on this klados may still show it, and activates it again.
	m.emitTopic(conn.ID, "cluster:%s:deactivated", nil)
}

// IsActivated reports whether monitoring is running for the given context.
func (m *Manager) IsActivated(contextRef string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if conn, ok := m.connectionLocked(contextRef); ok {
		return conn.activated
	}
	return false
}

// discoverLoop retries discover until it fully succeeds or ctx is cancelled,
// with capped exponential backoff. Partial results (err != nil, len > 0) are
// emitted every round so the UI has something during an outage; a clean
// success emits (even if empty) and ends the loop, and so does again, instead
// of the next try.
func discoverLoop(ctx context.Context, again <-chan struct{}, backoff, maxBackoff time.Duration, discover func() ([]APIResource, error), emit func([]APIResource)) {
	for {
		resources, err := discover()
		if err == nil {
			emit(resources)
			return
		}
		if len(resources) > 0 {
			emit(resources)
		}
		select {
		case <-ctx.Done():
			return
		case <-again:
			return
		case <-time.After(backoff):
		}
		if backoff < maxBackoff {
			backoff *= 2
		}
	}
}

// discoveryRun is the discovery under way on a connection.
type discoveryRun struct {
	ctx context.Context
	// All that the round under way goes by is asked for after asked; zero while it
	// waits for the cluster to take calls. resting: it failed, and the next one is
	// some time away.
	asked   time.Time
	resting bool
	// first is closed when the first round is over, or the run without one.
	first chan struct{}
	// next is the context of a trigger that arrived meanwhile, nil for none.
	next context.Context
	// again holds something while there is a next one: a run that waits to
	// retry, for as long as an API group is down, gives way to it.
	again chan struct{}
}

func newDiscoveryRun(ctx context.Context) *discoveryRun {
	return &discoveryRun{ctx: ctx, first: make(chan struct{}), again: make(chan struct{}, 1)}
}

// answered lets go of who waits for the first round. Under Manager.mu.
func (r *discoveryRun) answered() {
	select {
	case <-r.first:
	default:
		close(r.first)
	}
}

// emitDiscovery discovers the resources of conn's cluster and publishes
// them, once the cluster takes calls, until it succeeds or ctx ends.
//
// Activate, a recovery, a changed CRD and a list of the cluster all trigger
// it, at a start several at once, and on a large cluster it is expensive: what
// was asked for after since is good enough for the trigger, and with a zero
// since whatever is under way. No trigger is lost: for any other that arrives
// during a run the run starts over with the trigger's ctx.
func (m *Manager) emitDiscovery(ctx context.Context, conn *Connection, since time.Time) {
	m.mu.Lock()
	if run := m.discovering[conn]; run != nil {
		if run.ctx.Err() != nil || run.resting || !run.asked.IsZero() && run.asked.Before(since) {
			run.next = ctx
			select {
			case run.again <- struct{}{}:
			default:
			}
		}
		m.mu.Unlock()
		return
	}
	if !since.IsZero() && !conn.discoveredAt.Before(since) {
		m.mu.Unlock()
		return
	}
	run := newDiscoveryRun(ctx)
	m.discovering[conn] = run
	m.mu.Unlock()

	for run.ctx != nil {
		func() {
			defer caught.Panic(run.ctx, "finding out what a cluster serves", nil)
			m.discover(run.ctx, conn, run)
		}()
		m.mu.Lock()
		run.ctx, run.next = run.next, nil
		select {
		case <-run.again:
		default:
		}
		if run.ctx == nil {
			delete(m.discovering, conn)
			run.answered() // it may have ended before it asked anything
		}
		m.mu.Unlock()
	}
}

// needDiscovery discovers the resources of a connected context that nobody has
// activated: a list of it (a plugin's, one whose page was there before the
// connection) waits for them.
func (m *Manager) needDiscovery(id ContextID) {
	m.mu.RLock()
	conn := m.connections[id]
	_, done := m.discoveryFailed[id]
	needed := conn != nil && conn.link != nil && !done && m.discovering[conn] == nil
	m.mu.RUnlock()
	if needed {
		go m.emitDiscovery(FailFast(conn.connCtx), conn, time.Time{})
	}
}

func (m *Manager) discover(ctx context.Context, conn *Connection, run *discoveryRun) {
	// The CRDs, which are large, are asked for once: a change of one begins a
	// new run.
	var crds map[string]CRDMetadata
	discoverLoop(ctx, run.again, 2*time.Second, time.Minute,
		func() ([]APIResource, error) {
			m.beginRound(run, time.Time{}, crds == nil)
			if err := conn.link.awaitReady(ctx); err != nil {
				return nil, err
			}
			m.beginRound(run, time.Now(), crds == nil)
			res, err := m.discoverResources(conn, &crds)
			m.endRound(run, conn, err)
			if err != nil && ctx.Err() == nil {
				slox.Warn(m.ctx, "resource discovery incomplete, will retry", "id", conn.ID, "error", err)
			}
			return res, err
		},
		func(res []APIResource) {
			if m.current(conn) {
				m.emitTopic(conn.ID, "discovery:%s:resources", res)
			}
		})
}

// beginRound notes when a round of run asks. With the CRDs of an earlier round
// it goes by what was asked for then.
func (m *Manager) beginRound(run *discoveryRun, asked time.Time, whole bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	run.resting = false
	if whole {
		run.asked = asked
	}
}

func (m *Manager) endRound(run *discoveryRun, conn *Connection, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if run.resting = err != nil; err == nil {
		conn.discoveredAt = run.asked
	}
	run.answered()
}

func (m *Manager) Disconnect(contextRef string) error {
	m.mu.Lock()
	id := ContextID(contextRef)
	delete(m.interrupted, id)
	conn, ok := m.connections[id]
	if !ok {
		m.mu.Unlock()
		return nil
	}
	delete(m.connections, id)
	m.mu.Unlock()
	m.closeConnection(id, conn)
	return nil
}

// closeConnection ends a connection already taken out of m.connections: its
// monitoring, its calls, then the disconnect hooks and events.
func (m *Manager) closeConnection(id ContextID, conn *Connection) {
	m.mu.Lock()
	monitorCancel := conn.monitorCancel
	conn.monitorCtx, conn.monitorCancel = nil, nil
	conn.activated = false
	problem := conn.Problem
	hooks := slices.Clone(m.onDisconnect)
	m.mu.Unlock()

	if monitorCancel != nil {
		monitorCancel()
	}
	slox.Info(m.ctx, "cluster disconnecting", "context", conn.Name, "id", id)
	conn.link.close()
	if conn.cancel != nil {
		conn.cancel()
	}
	m.runHooks(hooks, id)
	m.infoChanged(id)

	m.statusMu.Lock()
	defer m.statusMu.Unlock()
	m.mu.RLock()
	replaced := m.connections[id] != nil || m.connecting[id] != nil
	m.mu.RUnlock()
	if replaced {
		return
	}
	if problem != nil {
		m.emitTopic(id, "status:%s:problem", nil)
	}
	m.emitTopic(id, "status:%s:connection", StatusDisconnected.String())
}

// Issues returns the kubeconfig files and contexts the last load could not
// use.
func (m *Manager) Issues() KubeconfigIssues {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return KubeconfigIssues{
		Errors: append([]SourceError{}, m.issues.Errors...),
	}
}

// ServerURL is the API server the context connects to, from its own file.
func (m *Manager) ServerURL(contextRef string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if e := m.byID[ContextID(contextRef)]; e != nil {
		return e.server()
	}
	return ""
}

// GetConnection returns the context's connection. For a context that cannot
// connect because its cluster or user does not resolve, the error is an
// *UnusableContextError saying why.
func (m *Manager) GetConnection(contextRef string) (*Connection, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	id := ContextID(contextRef)
	conn, ok := m.connections[id]
	if !ok {
		if e := m.byID[id]; e != nil && e.invalid != "" {
			return nil, e.unusable()
		}
		return nil, fmt.Errorf("not connected to %q", m.displayNameLocked(contextRef))
	}
	return conn, nil
}

// ResolvedClient returns what a connected context's connection was built
// from, for libraries that build their own clients (Helm): a copy of the
// connection's rest.Config, and a kubeconfig loader over the same cluster and
// user definitions whose namespace is namespace, or the context's own when
// empty. Nothing is read from kubeconfig files again. The configuration
// carries ctx's marks (FailFast, ThroughOutages, Writing, a Request's write) to the
// calls of a library that brings its own contexts, so take one per operation.
func (m *Manager) ResolvedClient(ctx context.Context, contextRef, namespace string) (*rest.Config, clientcmd.ClientConfig, error) {
	conn, err := m.GetConnection(contextRef)
	if err != nil {
		return nil, nil, err
	}
	if namespace == "" {
		namespace = conn.Namespace
	}
	overrides := &clientcmd.ConfigOverrides{Context: clientcmdapi.Context{Namespace: namespace}}
	var loader clientcmd.ClientConfig
	if conn.entry != nil {
		loader = conn.entry.clientConfig(overrides)
	} else {
		loader = clientcmd.NewNonInteractiveClientConfig(*clientcmdapi.NewConfig(), conn.Name, overrides, nil)
	}
	return conn.markedConfig(mannerOf(ctx).mark), loader, nil
}

func (m *Manager) GetMetricsCapability(contextRef string) metrics.MetricsCapability {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if conn, ok := m.connectionLocked(contextRef); ok {
		return conn.MetricsCapability
	}
	return metrics.MetricsCapability{}
}

func (m *Manager) SetMetricsCapability(contextRef string, cap metrics.MetricsCapability) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if conn, ok := m.connectionLocked(contextRef); ok {
		conn.MetricsCapability, conn.metricsKnown = cap, true
		conn.metricsRun++
	}
}

// MetricsKnown says whether the metric sources of the context were looked for:
// before that GetMetricsCapability has none.
func (m *Manager) MetricsKnown(contextRef string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	conn, ok := m.connectionLocked(contextRef)
	return ok && conn.metricsKnown
}

func (m *Manager) ListNamespaces(ctx context.Context, contextName string) ([]string, error) {
	conn, err := m.GetConnection(contextName)
	if err != nil {
		return nil, err
	}

	nsList, err := conn.Clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("listing namespaces for %q: %w", m.DisplayName(contextName), err)
	}

	names := make([]string, len(nsList.Items))
	for i, ns := range nsList.Items {
		names[i] = ns.Name
	}
	return names, nil
}

func (m *Manager) CreateNamespace(ctx context.Context, contextName, name string) error {
	conn, err := m.GetConnection(contextName)
	if err != nil {
		return err
	}
	_, err = conn.Clientset.CoreV1().Namespaces().Create(ctx,
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}},
		metav1.CreateOptions{})
	if err == nil {
		slox.Info(m.ctx, "namespace created", "context", contextName, "namespace", name)
	}
	return err
}

func (m *Manager) DeleteNamespace(ctx context.Context, contextName, name string) error {
	conn, err := m.GetConnection(contextName)
	if err != nil {
		return err
	}
	err = conn.Clientset.CoreV1().Namespaces().Delete(ctx, name, metav1.DeleteOptions{})
	if err == nil {
		slox.Info(m.ctx, "namespace deleted", "context", contextName, "namespace", name)
	}
	return err
}

// APIResource describes a discoverable resource on the cluster, including
// optional metadata useful for rendering (printer columns, subresources,
// scale subresource paths for CRDs).
type APIResource struct {
	GVR            string                    `json:"gvr"`
	Kind           string                    `json:"kind"`
	Namespaced     bool                      `json:"namespaced"`
	Subresources   ResourceSubresources      `json:"subresources"`
	PrinterColumns []AdditionalPrinterColumn `json:"printerColumns,omitempty"`
	ScaleSpec      *ScaleSubresourceSpec     `json:"scaleSpec,omitempty"`
	// Unlisted: there is no list of the kind, as of a TokenReview.
	Unlisted bool `json:"unlisted,omitempty"`
}

// ResourceSubresources captures which well-known subresources are supported.
type ResourceSubresources struct {
	Scale  bool `json:"scale"`
	Status bool `json:"status"`
}

// AdditionalPrinterColumn mirrors the CRD printer column definition used by
// kubectl's column rendering.
type AdditionalPrinterColumn struct {
	Name        string `json:"name"`
	Type        string `json:"type"` // "string" | "integer" | "number" | "boolean" | "date"
	Format      string `json:"format,omitempty"`
	Description string `json:"description,omitempty"`
	Priority    int32  `json:"priority"` // 0 = visible by default
	JSONPath    string `json:"jsonPath"`
}

// ScaleSubresourceSpec captures the paths the CRD declared for its scale
// subresource. Defaults are "spec.replicas" / "status.replicas".
type ScaleSubresourceSpec struct {
	SpecReplicasPath   string `json:"specReplicasPath"`
	StatusReplicasPath string `json:"statusReplicasPath"`
}

func (m *Manager) DiscoverResources(contextName string) ([]APIResource, error) {
	conn, err := m.GetConnection(contextName)
	if err != nil {
		return nil, err
	}
	return m.discoverResources(conn, new(map[string]CRDMetadata))
}

// Resources is DiscoverResources, but for a context that is activated, whose
// resources are kept current, what was discovered last, and for one whose first
// discovery is under way what that comes to.
func (m *Manager) Resources(contextRef string) ([]APIResource, error) {
	var first chan struct{}
	m.mu.RLock()
	conn := m.connections[ContextID(contextRef)]
	if run := m.discovering[conn]; run != nil && !conn.discovered {
		first = run.first
	}
	m.mu.RUnlock()
	if first != nil && conn.link.admit(FailFast(conn.connCtx)) == nil {
		select {
		case <-first:
		case <-conn.connCtx.Done():
		}
	}
	m.mu.RLock()
	current := conn != nil && (conn.activated || first != nil) && conn.discovered
	known := m.discoveredResources[ContextID(contextRef)]
	m.mu.RUnlock()
	if current {
		return known, nil
	}
	return m.DiscoverResources(contextRef)
}

// discoverResources asks for the CRDs' metadata only while *crds is nil.
func (m *Manager) discoverResources(conn *Connection, crds *map[string]CRDMetadata) ([]APIResource, error) {
	groups, lists, err := conn.Discovery.ServerGroupsAndResources()
	if err != nil && len(lists) == 0 {
		return nil, err
	}
	// err may be non-nil with partial lists (some API groups down). Fall
	// through and return the partial set WITH the error so callers can both
	// use it and know to retry.

	var primary []APIResource
	for _, list := range preferredResources(groups, lists) {
		subs := DetectSubresources(list)
		gv, gvErr := parseGroupVersion(list.GroupVersion)
		if gvErr != nil {
			slox.Warn(m.ctx, "discovery: invalid group/version", "gv", list.GroupVersion, "err", gvErr)
			continue
		}
		for _, r := range list.APIResources {
			if strings.Contains(r.Name, "/") {
				continue
			}
			primary = append(primary, APIResource{
				GVR:          formatGVR(gv.group, gv.version, r.Name),
				Kind:         r.Kind,
				Namespaced:   r.Namespaced,
				Subresources: subs[r.Name],
				Unlisted:     len(r.Verbs) > 0 && !slices.Contains(r.Verbs, "list"),
			})
		}
	}

	failed, finished := discoveryFailures(err)
	if *crds == nil {
		var crdErr error
		if *crds, crdErr = m.fetchCRDMetadata(conn); crdErr != nil {
			err = errors.Join(err, crdErr)
		}
	}
	for i := range primary {
		if md, ok := (*crds)[primary[i].GVR]; ok {
			primary[i].PrinterColumns = md.PrinterColumns
			primary[i].ScaleSpec = md.ScaleSpec
		}
	}

	m.mu.Lock()
	if conn.discovered {
		primary = keepKnown(primary, m.discoveredResources[conn.ID], failed, *crds == nil)
	}
	if m.connections[conn.ID] != conn {
		m.mu.Unlock()
		return primary, err
	}
	if m.discoveredResources == nil {
		m.discoveredResources = map[ContextID][]APIResource{}
	}
	m.discoveredResources[conn.ID] = primary
	if finished {
		conn.discovered = true
		if m.discoveryFailed == nil {
			m.discoveryFailed = map[ContextID]map[string]bool{}
		}
		m.discoveryFailed[conn.ID] = failed
	}
	m.mu.Unlock()
	m.infoChanged(conn.ID)

	return primary, err
}

// keepKnown completes what a round found with what the one before it knew: the
// resources of the groups that could not be read, and the CRDs' metadata if
// that could not be.
func keepKnown(found, known []APIResource, failed map[string]bool, noCRDs bool) []APIResource {
	at := make(map[string]int, len(found))
	for i, r := range found {
		at[r.GVR] = i
	}
	for _, r := range known {
		if i, ok := at[r.GVR]; !ok {
			if gv := r.GVR[:strings.LastIndex(r.GVR, ".")]; failed[gv] {
				found = append(found, r)
			}
		} else if noCRDs {
			found[i].PrinterColumns, found[i].ScaleSpec = r.PrinterColumns, r.ScaleSpec
		}
	}
	return found
}

// discoveryFailures reads the group/versions a discovery round could not
// read from its error; ok is false when the error does not say which (the
// round then does not count as finished).
func discoveryFailures(err error) (map[string]bool, bool) {
	failed := map[string]bool{}
	if err == nil {
		return failed, true
	}
	var groups *discovery.ErrGroupDiscoveryFailed
	if !errors.As(err, &groups) {
		return nil, false
	}
	for gv := range groups.Groups {
		failed[groupVersionKey(gv.Group, gv.Version)] = true
	}
	return failed, true
}

// groupVersionKey is the group/version prefix of a dot-separated GVR.
func groupVersionKey(group, version string) string {
	if group == "" {
		group = "core"
	}
	return group + "." + version
}

// KnownResources are those of the last discovery of a cluster, nil before it.
func (m *Manager) KnownResources(contextRef string) []APIResource { return m.resources(contextRef) }

// HasScaleSubresource returns true when the given GVR declared a scale
// subresource during the most recent discovery pass for this context. Returns
// false when discovery hasn't run, the context is unknown, or the resource
// lacks scale.
func (m *Manager) HasScaleSubresource(contextRef, gvr string) bool {
	return m.subresources(contextRef, gvr).Scale
}

// HasStatusSubresource is HasScaleSubresource for the status.
func (m *Manager) HasStatusSubresource(contextRef, gvr string) bool {
	return m.subresources(contextRef, gvr).Status
}

func (m *Manager) subresources(contextRef, gvr string) ResourceSubresources {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, r := range m.discoveredResources[ContextID(contextRef)] {
		if r.GVR == gvr {
			return r.Subresources
		}
	}
	return ResourceSubresources{}
}

// ClusterScoped reports whether the context's cluster has gvr as a kind without
// namespaces; false when discovery has not found it.
func (m *Manager) ClusterScoped(contextRef, gvr string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, r := range m.discoveredResources[ContextID(contextRef)] {
		if r.GVR == gvr {
			return !r.Namespaced
		}
	}
	return false
}

type groupVersion struct{ group, version string }

func parseGroupVersion(gv string) (groupVersion, error) {
	parts := strings.SplitN(gv, "/", 2)
	if len(parts) == 1 {
		if parts[0] == "" {
			return groupVersion{}, fmt.Errorf("empty group/version %q", gv)
		}
		return groupVersion{group: "core", version: parts[0]}, nil
	}
	if parts[0] == "" || parts[1] == "" {
		return groupVersion{}, fmt.Errorf("empty group or version in %q", gv)
	}
	return groupVersion{group: parts[0], version: parts[1]}, nil
}

// fetchCRDMetadata returns nil with an error, but for a user who may not list
// CRDs, or a cluster without them, empty.
func (m *Manager) fetchCRDMetadata(conn *Connection) (map[string]CRDMetadata, error) {
	if conn.Dynamic == nil {
		return map[string]CRDMetadata{}, nil
	}
	list, err := conn.Dynamic.Resource(crdGVR).List(conn.connCtx, metav1.ListOptions{})
	if err != nil {
		if k8serrors.IsForbidden(err) || k8serrors.IsNotFound(err) {
			slox.Debug(m.ctx, "discovery: CRD list unavailable, skipping printer columns", "err", err)
			return map[string]CRDMetadata{}, nil
		}
		return nil, fmt.Errorf("listing CRDs: %w", err)
	}

	crds := make([]apiextv1.CustomResourceDefinition, 0, len(list.Items))
	for i := range list.Items {
		var crd apiextv1.CustomResourceDefinition
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(list.Items[i].Object, &crd); err != nil {
			slox.Debug(m.ctx, "discovery: CRD convert failed", "err", err)
			continue
		}
		crds = append(crds, crd)
	}
	return ExtractCRDMetadata(crds), nil
}

func (m *Manager) DisconnectAll() error {
	m.mu.RLock()
	ids := make([]ContextID, 0, len(m.connections))
	for id := range m.connections {
		ids = append(ids, id)
	}
	m.mu.RUnlock()

	for _, id := range ids {
		if err := m.Disconnect(string(id)); err != nil {
			return err
		}
	}
	return nil
}

// emitStatus reports a step of Connect; setLinkState and closeConnection
// report the rest.
func (m *Manager) emitStatus(id ContextID, status ConnectionStatus) {
	m.statusMu.Lock()
	defer m.statusMu.Unlock()
	m.emitTopic(id, "status:%s:connection", status.String())
	slox.Info(m.ctx, "cluster status changed", "id", id, "status", status)
}

// emitTopic publishes a per-context event under the context's id. topic has
// one %s for the context.
func (m *Manager) emitTopic(id ContextID, topic string, payload any) {
	if m.emitEvent == nil {
		return
	}
	m.emitEvent(fmt.Sprintf(topic, id), payload)
}

// NameOf is the kubeconfig name of the context with id ref; ref itself when
// no loaded context has it.
func (m *Manager) NameOf(ref string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if e := m.byID[ContextID(ref)]; e != nil {
		return e.name
	}
	return ref
}

// chosenNames is what the settings call contexts.
func (m *Manager) chosenNames() map[ContextID]string {
	chosen := map[ContextID]string{}
	if m.config == nil {
		return chosen
	}
	m.config.Read(func(c *config.Config) {
		for id, cp := range c.Clusters {
			if cp != nil && cp.DisplayName != nil {
				chosen[ContextID(id)] = visible.Name(strings.TrimSpace(*cp.DisplayName))
			}
		}
	})
	return chosen
}

// nameContextsLocked sets every DisplayName. What the settings call a context is
// followed by the name that it has in its kubeconfig when that alone could mean
// another one too, and a name that the settings gave to another by its file.
func (m *Manager) nameContextsLocked(chosen map[ContextID]string) {
	own := make([]string, len(m.contexts))
	called := map[string]int{}
	for i, kc := range m.contexts {
		own[i] = visible.Name(kc.Name)
		names := map[string]bool{own[i]: true}
		if kc.SourceLabel != "" {
			own[i] += nameDot + visible.Name(kc.SourceLabel)
			names[own[i]] = true
		}
		if as := chosen[kc.ID]; as != "" {
			names[as] = true
		}
		for name := range names {
			called[name]++
		}
	}
	for i := range m.contexts {
		kc := &m.contexts[i]
		as, name := chosen[kc.ID], visible.Name(kc.Name)
		switch {
		case as != "" && as != name && called[as] > 1:
			kc.DisplayName = as + nameDot + own[i]
		case as != "" && as != name:
			kc.DisplayName = as
		case kc.SourceLabel == "" && called[name] > 1 && kc.SourcePath != "":
			kc.DisplayName = name + nameDot + visible.Name(filepath.Base(kc.SourcePath))
		default:
			kc.DisplayName = own[i]
		}
	}
}

// RefreshNames names the contexts as the settings do now.
func (m *Manager) RefreshNames() {
	m.namesMu.Lock()
	chosen := m.chosenNames()
	m.mu.Lock()
	before := slices.Clone(m.contexts)
	m.nameContextsLocked(chosen)
	same := slices.EqualFunc(before, m.contexts, func(a, b KubeContext) bool { return a.DisplayName == b.DisplayName })
	m.mu.Unlock()
	m.namesMu.Unlock()
	if !same {
		m.emitEvent("kubeconfigs:updated", m.ListContexts())
	}
}

// DisplayName names the context with id ref in messages a user reads: its
// KubeContext.DisplayName, or, for a connection whose kubeconfig entry
// is gone, its name; ref itself when neither knows it.
func (m *Manager) DisplayName(ref string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.displayNameLocked(ref)
}

func (m *Manager) displayNameLocked(ref string) string {
	for _, kc := range m.contexts {
		if kc.ID == ContextID(ref) {
			return kc.DisplayName
		}
	}
	if conn := m.connections[ContextID(ref)]; conn != nil && conn.Name != "" {
		return visible.Name(conn.Name)
	}
	return ref
}

// startHealthPoller publishes what the overview shows of the cluster's
// components. Whether the cluster is there at all is the monitor's to find
// out: while it is not, the poller waits.
func (m *Manager) startHealthPoller(ctx context.Context, conn *Connection) {
	for conn.link.awaitReady(ctx) == nil {
		// CheckHealth makes 4 sequential API calls; bound the whole batch.
		hctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		health := CheckHealth(hctx, conn)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if conn.link.ready() {
			m.emitTopic(conn.ID, "cluster:%s:health", health)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}

func (m *Manager) fetchAndStorePermissions(ctx context.Context, conn *Connection) {
	defer caught.Panic(m.ctx, "reading what the user may do", nil)
	if conn.link.awaitReady(ctx) != nil {
		return
	}
	perms := FetchPermissions(ctx, conn.Clientset, rulesNamespace)
	if ctx.Err() != nil || perms.Inferred && !conn.link.ready() {
		// Cut short: it says nothing. A recovery runs it again.
		return
	}
	m.mu.Lock()
	current, first, others := m.connections[conn.ID] == conn, !conn.permsFetched, !reflect.DeepEqual(conn.Permissions, perms)
	if current {
		conn.Permissions = perms
		conn.permsFetched = true
	}
	m.mu.Unlock()
	if !current {
		return
	}
	if !first && others {
		conn.rights.forget()
	}
	if !perms.Inferred {
		conn.rights.learn(rightsQuestion{Namespace: rulesNamespace}, rightsAnswer{at: time.Now(), rules: perms})
	}
	if first || others {
		m.rightsChanged(conn.ID) // what is on screen may be of the connection before
	}
	m.infoChanged(conn.ID)
}
