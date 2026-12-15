package cluster

import (
	"context"
	"errors"
	"fmt"
	"github.com/sasha-s/go-deadlock"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/slox"
	corev1 "k8s.io/api/core/v1"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	_ "k8s.io/client-go/plugin/pkg/client/auth"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/client-go/util/flowcontrol"
	metricsClientset "k8s.io/metrics/pkg/client/clientset/versioned"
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
	// DisplayName is Name, followed by " · " and SourceLabel when another
	// loaded context has the same name.
	DisplayName string `json:"displayName"`
	// SourceLabel is the shortest end of SourcePath that tells it apart from
	// the other files defining Name; empty unless the name collides.
	SourceLabel   string           `json:"sourceLabel,omitempty"`
	Cluster       string           `json:"cluster"`
	User          string           `json:"user"`
	Namespace     string           `json:"namespace"`
	Status        ConnectionStatus `json:"status"`
	ServerVersion string           `json:"serverVersion"`
	Provider      string           `json:"provider"`
	SourcePath    string           `json:"sourcePath"`
	IsDefault     bool             `json:"isDefault"`
	// Set when the cluster or user is defined in another file than the
	// context (a split kubeconfig).
	ClusterSourcePath string `json:"clusterSourcePath,omitempty"`
	UserSourcePath    string `json:"userSourcePath,omitempty"`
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
	Permissions       PermissionSet
	cancel            context.CancelFunc
	connCtx           context.Context
	// entry is what the connection was resolved from; nil in-cluster.
	entry *contextEntry
	// key is the transitional name the connection is announced under to
	// name-keyed callers (contextKey).
	key           string
	monitorCancel context.CancelFunc
	activated     bool
	permsFetched  bool
}

// Context returns the connection-scoped context, cancelled on Disconnect.
// Anything whose lifetime should not outlive the connection (watches, streams)
// must derive from it.
func (c *Connection) Context() context.Context {
	return c.connCtx
}

// contextHook receives a context's id and its transitional key (contextKey).
type contextHook func(id ContextID, key string)

type Manager struct {
	mu          deadlock.RWMutex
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
	issues KubeconfigIssues
	// order is every source of the last load, in load order.
	order []listedSource
	// held says which context names still key their state by name
	// (SetHeldNames).
	held func(name string) bool
	// stateMu: WriteState and ChangeHeldState.
	stateMu deadlock.RWMutex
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
	discoveryFailed   map[ContextID]map[string]bool
	discoveryInFlight map[ContextID]bool
	connecting        map[ContextID]*connectCall
	onConnect         []contextHook
	onDisconnect      []contextHook
	onRecovery        []contextHook
	onInfoChange      []contextHook
	onLoad            []func()
	qps               float32
	burst             int
	// reloadMu serializes reloadAfterFileChange (kubeconfig_watch.go) —
	// separate from mu because it's held across slow reconnect callbacks.
	reloadMu deadlock.Mutex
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
		discoveryInFlight:   map[ContextID]bool{},
		connecting:          map[ContextID]*connectCall{},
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

// prometheusURL is the Prometheus URL configured for the context, read
// under its state key (a held name's while it is held).
func (m *Manager) prometheusURL(id ContextID) string {
	if m.config == nil {
		return ""
	}
	key := m.StateKey(string(id))
	var url string
	m.config.Read(func(c *config.Config) {
		if mc, ok := c.Metrics[key]; ok && mc != nil {
			url = mc.PrometheusURL
		}
	})
	return url
}

// WriteState runs write, a write of per-context state keyed by StateKey,
// so that it never interleaves with a change of what is held
// (ChangeHeldState): the key it computes is still the key when it writes.
func (m *Manager) WriteState(write func() error) error {
	m.stateMu.RLock()
	defer m.stateMu.RUnlock()
	return write()
}

// ChangeHeldState runs change, which moves held state and changes what
// SetHeldNames reports, with no WriteState in between.
func (m *Manager) ChangeHeldState(change func()) {
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	change()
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

// SetHeldNames tells the Manager which context names still key their stored
// state by name, as before context ids (a migration that could not tell
// which context a name meant): StateKey gives the name, not the id, for the
// context such a name resolves to. held must not take locks; call before the
// first LoadKubeconfigs.
func (m *Manager) SetHeldNames(held func(name string) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.held = held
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

// resolveLocked turns a context reference into an id: a loaded or connected
// id as it is, else (transitional) the context a name resolves to. An
// unknown reference comes back as it is, so that lookups report it missing.
func (m *Manager) resolveLocked(ref string) ContextID {
	id := ContextID(ref)
	if m.byID[id] != nil || m.connections[id] != nil || m.isInClusterLocked(id) {
		return id
	}
	if e := m.byName[ref]; e != nil {
		return e.id
	}
	return id
}

func (m *Manager) isInClusterLocked(id ContextID) bool {
	return m.inCluster && id == InClusterContextName
}

// contextKey is the transitional string name-keyed callers know a context
// by: its name while the name resolves to it, else its id. The name-keyed
// event topic aliases carry it. The last identity task makes it the id.
func (m *Manager) contextKeyLocked(id ContextID) string {
	if e := m.byID[id]; e != nil && m.byName[e.name] == e {
		return e.name
	}
	return string(id)
}

// StateKey is the key a context's stored state (config.json, session.json)
// is under: the id ref resolves to, or the context's name while that name is
// held (SetHeldNames) and resolves to it; else ref as it is. Transitional,
// for callers that still receive names (identity task 4 resolves at the
// handler).
func (m *Manager) StateKey(ref string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id := m.resolveLocked(ref)
	if key := m.contextKeyLocked(id); key != string(id) && m.held != nil && m.held(key) {
		return key
	}
	return string(id)
}

// ContextKey is the transitional key (contextKeyLocked) of the context with
// this id, for name-keyed callers of id-keyed state; anything that is not a
// loaded context's id comes back as it is. Removed with the name-keyed
// frontend (identity tasks 6 and 9).
func (m *Manager) ContextKey(id string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.contextKeyLocked(ContextID(id))
}

// OnLoad registers fn to run after every kubeconfig load, the first and
// every reload.
func (m *Manager) OnLoad(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onLoad = append(m.onLoad, fn)
}

// Resolve turns a context reference (an id, or transitionally a name) into
// the id of a loaded or connected context; false when there is none.
func (m *Manager) Resolve(ref string) (ContextID, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id := m.resolveLocked(ref)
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

// OnInfoChange registers fn to run after a context's discovery result or
// permissions change, and after it disconnects. fn receives the context's id.
func (m *Manager) OnInfoChange(fn func(id string)) {
	m.addHook(&m.onInfoChange, idHook(fn))
}

func (m *Manager) infoChanged(id ContextID, key string) {
	m.mu.RLock()
	hooks := slices.Clone(m.onInfoChange)
	m.mu.RUnlock()
	m.runHooks(hooks, id, key)
}

func idHook(fn func(string)) contextHook {
	return func(id ContextID, _ string) { fn(string(id)) }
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

// OnRecovery registers fn to run whenever a connection transitions from error
// back to connected.
func (m *Manager) OnRecovery(fn func(id string)) {
	m.addHook(&m.onRecovery, idHook(fn))
}

func (m *Manager) runHooks(hooks []contextHook, id ContextID, key string) {
	for _, fn := range hooks {
		fn(id, key)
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
// its id is gone, it cannot resolve its cluster or user, it takes its
// context, cluster or user from another file, or (transitional) its name now
// resolves to another context. It returns the ids of the contexts whose
// definitions changed in their same files, which a caller reconnects.
func (m *Manager) load(extraPaths []string) []string {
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
	m.issues = KubeconfigIssues{Errors: errs, Shadowed: []ShadowedContext{}}
	collide := map[string][]int{}
	for i, e := range entries {
		e.id = ids[i]
		m.byID[e.id] = e
		if first, ok := m.byName[e.name]; ok {
			m.issues.Shadowed = append(m.issues.Shadowed, ShadowedContext{Name: e.name, SourcePath: e.source, HiddenBy: first.source})
		} else {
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
			DisplayName: e.name,
			SourceLabel: labels[i],
			Cluster:     kctx.Cluster,
			User:        kctx.AuthInfo,
			Namespace:   ns,
			Status:      StatusDisconnected,
			SourcePath:  e.source,
			IsDefault:   e.isDefault,
		}
		if labels[i] != "" {
			kc.DisplayName = e.name + " · " + labels[i]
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
			ID:          InClusterContextName,
			Name:        InClusterContextName,
			DisplayName: InClusterContextName,
			Cluster:     InClusterContextName,
			User:        "serviceaccount",
			Namespace:   inClusterNamespace(),
			Status:      StatusDisconnected,
		})
	}
	var dropped []droppedConnection
	var changed []string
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
		case e.hash() != prev.hash():
			changed = append(changed, string(prev.id))
		}
		if conn := m.connections[prev.id]; conn != nil && reason != "" {
			delete(m.connections, prev.id)
			dropped = append(dropped, droppedConnection{prev.id, conn, reason})
		}
	}
	// Transitional: a connection announced under its name (contextKey) is
	// dropped when the name now resolves to another context, so that
	// name-keyed callers and topics never mix two contexts.
	for id, conn := range m.connections {
		if conn.entry != nil && m.byID[id] != nil && conn.key != m.contextKeyLocked(id) {
			delete(m.connections, id)
			dropped = append(dropped, droppedConnection{id, conn, "its name now resolves to another file's context"})
		}
	}
	for i := range m.contexts {
		if conn, ok := m.connections[m.contexts[i].ID]; ok {
			m.contexts[i].Status = conn.Status
		}
	}
	shadowed := m.issues.Shadowed
	onLoad := slices.Clone(m.onLoad)
	m.mu.Unlock()

	for _, sh := range shadowed {
		slox.Info(m.ctx, "kubeconfig context name also used by an earlier file", "context", sh.Name, "path", sh.SourcePath, "nameResolvesTo", sh.HiddenBy)
	}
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
	for _, fn := range onLoad {
		fn()
	}
	return changed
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
		if conn, ok := m.connections[out[i].ID]; ok {
			out[i].Status = conn.Status
			out[i].ServerVersion = conn.ServerVersion
			out[i].Provider = conn.Provider
		}
	}

	return out
}

// NameKeyedContexts is ListContexts without the contexts whose name resolves
// to an earlier one: what callers that still key by name can address.
// Transitional.
func (m *Manager) NameKeyedContexts() []KubeContext {
	out := m.ListContexts()
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.DeleteFunc(out, func(kc KubeContext) bool {
		e := m.byID[kc.ID]
		return e != nil && m.byName[e.name] != e
	})
}

// Connect is single-flight per context: concurrent callers for a context that
// is being connected wait for that attempt and share its result. Like every
// method taking a context reference, it accepts an id or, transitionally, a
// name (resolveLocked).
func (m *Manager) Connect(ctx context.Context, contextRef string) error {
	m.mu.Lock()
	id := m.resolveLocked(contextRef)
	if _, ok := m.connections[id]; ok {
		m.mu.Unlock()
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

	// A kubeconfig reload while dialling can replace what the connection was
	// made from, or the key it is announced under; it is made again.
	conn, err := m.dial(ctx, id)
	if m.afterDial != nil {
		m.afterDial()
	}
	m.mu.Lock()
	for attempt := 1; err == nil && !m.dialedCurrentLocked(id, conn); attempt++ {
		m.mu.Unlock()
		conn.cancel()
		if attempt == 3 {
			conn, err = nil, fmt.Errorf("the kubeconfig of %q kept changing while connecting", contextRef)
		} else {
			conn, err = m.dial(ctx, id)
		}
		m.mu.Lock()
	}
	delete(m.connecting, id)
	if err != nil {
		m.mu.Unlock()
		call.err = err
		return err
	}
	m.connections[id] = conn
	hooks := slices.Clone(m.onConnect)
	m.mu.Unlock()

	m.emitStatus(id, conn.key, StatusConnected)
	m.runHooks(hooks, id, conn.key)

	return nil
}

// dialedCurrentLocked reports whether conn was made from what id is now and
// is announced under its current key.
func (m *Manager) dialedCurrentLocked(id ContextID, conn *Connection) bool {
	if conn.key != m.contextKeyLocked(id) {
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
	key := m.contextKeyLocked(id)
	qps, burst := m.qps, m.burst
	m.mu.Unlock()

	m.emitStatus(id, key, StatusConnecting)

	var restCfg *rest.Config
	var err error
	if inCluster {
		restCfg, err = rest.InClusterConfig()
	} else {
		restCfg, err = entry.restConfig()
	}
	if err != nil {
		m.emitStatus(id, key, StatusError)
		return nil, fmt.Errorf("building rest config for %q: %w", name, err)
	}

	restCfg.WarningHandler = FilteredWarningHandler
	if restCfg.QPS == 0 {
		restCfg.QPS = qps
	}
	if restCfg.Burst == 0 {
		restCfg.Burst = burst
	}
	if restCfg.RateLimiter == nil && restCfg.QPS > 0 {
		restCfg.RateLimiter = flowcontrol.NewTokenBucketRateLimiter(restCfg.QPS, restCfg.Burst)
	}

	var insecure bool
	if m.config != nil {
		m.config.Read(func(c *config.Config) { insecure = c.InsecureSkipTLSVerify })
	}
	if insecure {
		restCfg.TLSClientConfig.Insecure = true
		restCfg.TLSClientConfig.CAFile = ""
		restCfg.TLSClientConfig.CAData = nil
	}

	clientset, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		m.emitStatus(id, key, StatusError)
		return nil, fmt.Errorf("creating clientset for %q: %w", name, err)
	}

	dynClient, err := dynamic.NewForConfig(restCfg)
	if err != nil {
		m.emitStatus(id, key, StatusError)
		return nil, fmt.Errorf("creating dynamic client for %q: %w", name, err)
	}

	disc, err := discovery.NewDiscoveryClientForConfig(restCfg)
	if err != nil {
		m.emitStatus(id, key, StatusError)
		return nil, fmt.Errorf("creating discovery client for %q: %w", name, err)
	}

	connCtx, cancel := context.WithCancel(ctx)

	ns := rawCtx.Namespace
	if ns == "" {
		ns = "default"
	}

	conn := &Connection{
		KubeContext: KubeContext{
			ID:        id,
			Name:      name,
			Cluster:   rawCtx.Cluster,
			User:      rawCtx.AuthInfo,
			Namespace: ns,
			Status:    StatusConnected,
		},
		Config:    restCfg,
		Clientset: clientset,
		Dynamic:   dynClient,
		Discovery: disc,
		cancel:    cancel,
		connCtx:   connCtx,
		entry:     entry,
		key:       key,
	}

	return conn, nil
}

// connectionLocked returns the connection a reference resolves to.
func (m *Manager) connectionLocked(ref string) (*Connection, bool) {
	conn, ok := m.connections[m.resolveLocked(ref)]
	return conn, ok
}

// Activate starts monitoring and runs one-shot bootstrap (permissions, server
// version, metrics capability detection, resource discovery). Idempotent — a
// second call on an already-activated connection is a no-op.
func (m *Manager) Activate(ctx context.Context, contextRef string) error {
	m.mu.Lock()
	conn, ok := m.connectionLocked(contextRef)
	if !ok {
		name := m.nameOfLocked(contextRef)
		m.mu.Unlock()
		return fmt.Errorf("not connected to %q", name)
	}
	if conn.activated {
		m.mu.Unlock()
		return nil
	}
	monitorCtx, cancel := context.WithCancel(conn.connCtx)
	conn.monitorCancel = cancel
	conn.activated = true
	m.mu.Unlock()

	id, key := conn.ID, conn.key
	go m.healthMonitor(monitorCtx, conn)
	go m.fetchAndStorePermissions(monitorCtx, conn)
	go m.startHealthPoller(monitorCtx, conn)
	go m.emitDiscovery(monitorCtx, id, key)
	go m.watchCRDs(monitorCtx, conn)
	go func() {
		sv, err := conn.Clientset.Discovery().ServerVersion()
		if err != nil {
			slox.Warn(m.ctx, "server version fetch failed", "context", conn.Name, "id", id, "error", err)
			return
		}
		provider := detectProvider(conn.Cluster, sv.GitVersion)
		m.mu.Lock()
		if c, ok := m.connections[id]; ok {
			c.ServerVersion = sv.GitVersion
			c.Provider = provider
		}
		m.mu.Unlock()
		m.emitTopic(id, key, "metadata:%s:cluster", map[string]string{
			"serverVersion": sv.GitVersion,
			"provider":      provider,
		})
	}()
	go func() {
		mc, err := metricsClientset.NewForConfig(conn.Config)
		if err != nil {
			slox.Warn(m.ctx, "metrics client creation failed", "context", conn.Name, "id", id, "error", err)
			return
		}
		slox.Debug(m.ctx, "detecting metrics sources", "context", conn.Name, "id", id)
		msProvider := metrics.NewMetricsServerProvider(mc.MetricsV1beta1(), conn.Discovery)
		cap := metrics.MetricsCapability{
			HasMetricsServer: msProvider.Available(),
		}
		slox.Debug(m.ctx, "metrics-server detection result", "context", conn.Name, "id", id, "available", cap.HasMetricsServer)

		manualURL := m.prometheusURL(id)
		if promURL, found := metrics.DetectPrometheus(m.ctx, conn.Clientset, conn.Discovery, conn.Dynamic, conn.Config, manualURL); found {
			cap.HasPrometheus = true
			cap.PrometheusURL = promURL
		}
		slox.Debug(m.ctx, "metrics detection complete", "context", conn.Name, "id", id, "hasMetricsServer", cap.HasMetricsServer, "hasPrometheus", cap.HasPrometheus, "prometheusURL", cap.PrometheusURL)

		m.mu.Lock()
		if c, ok := m.connections[id]; ok {
			c.MetricsCapability = cap
		}
		m.mu.Unlock()
		m.emitTopic(id, key, "metrics:%s:capabilities", cap)
	}()

	slox.Info(m.ctx, "cluster monitoring activated", "context", conn.Name, "id", id)
	return nil
}

// Deactivate stops monitoring but keeps the connection alive. Idempotent.
// The cached Status is preserved (not reset) — last observed reality is more
// useful than a stale "connected" lie.
func (m *Manager) Deactivate(contextRef string) {
	m.mu.Lock()
	conn, ok := m.connectionLocked(contextRef)
	if !ok || !conn.activated {
		m.mu.Unlock()
		return
	}
	cancel := conn.monitorCancel
	conn.monitorCancel = nil
	conn.activated = false
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	slox.Info(m.ctx, "cluster monitoring deactivated", "context", conn.Name, "id", conn.ID)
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
// success emits (even if empty) and ends the loop.
func discoverLoop(ctx context.Context, backoff, maxBackoff time.Duration, discover func() ([]APIResource, error), emit func([]APIResource)) {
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
		case <-time.After(backoff):
		}
		if backoff < maxBackoff {
			backoff *= 2
		}
	}
}

func (m *Manager) emitDiscovery(ctx context.Context, id ContextID, key string) {
	// Singleflight per context: Activate, health recovery and CRD-change
	// debounce can all trigger discovery — one retry loop is enough.
	m.mu.Lock()
	if m.discoveryInFlight[id] {
		m.mu.Unlock()
		return
	}
	if m.discoveryInFlight == nil {
		m.discoveryInFlight = map[ContextID]bool{}
	}
	m.discoveryInFlight[id] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.discoveryInFlight, id)
		m.mu.Unlock()
	}()

	discoverLoop(ctx, 2*time.Second, time.Minute,
		func() ([]APIResource, error) {
			res, err := m.DiscoverResources(string(id))
			if err != nil {
				slox.Warn(m.ctx, "resource discovery incomplete, will retry", "id", id, "error", err)
			}
			return res, err
		},
		func(res []APIResource) {
			m.emitTopic(id, key, "discovery:%s:resources", res)
		})
}

func (m *Manager) Disconnect(contextRef string) error {
	m.mu.Lock()
	id := m.resolveLocked(contextRef)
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
// monitoring, its context, then the disconnect hooks and events.
func (m *Manager) closeConnection(id ContextID, conn *Connection) {
	m.mu.Lock()
	monitorCancel := conn.monitorCancel
	conn.monitorCancel = nil
	conn.activated = false
	hooks := slices.Clone(m.onDisconnect)
	m.mu.Unlock()

	if monitorCancel != nil {
		monitorCancel()
	}
	slox.Info(m.ctx, "cluster disconnecting", "context", conn.Name, "id", id)
	if conn.cancel != nil {
		conn.cancel()
	}
	m.runHooks(hooks, id, conn.key)
	m.infoChanged(id, conn.key)
	m.emitStatus(id, conn.key, StatusDisconnected)
}

// Issues returns the kubeconfig files and contexts the last load could not
// use, and the contexts whose name resolves to an earlier file's context.
func (m *Manager) Issues() KubeconfigIssues {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return KubeconfigIssues{
		Errors:   append([]SourceError{}, m.issues.Errors...),
		Shadowed: append([]ShadowedContext{}, m.issues.Shadowed...),
	}
}

// ServerURL is the API server the context connects to, from its own file.
func (m *Manager) ServerURL(contextRef string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if e := m.byID[m.resolveLocked(contextRef)]; e != nil {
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

	id := m.resolveLocked(contextRef)
	conn, ok := m.connections[id]
	if !ok {
		if e := m.byID[id]; e != nil && e.invalid != "" {
			return nil, e.unusable()
		}
		return nil, fmt.Errorf("not connected to %q", m.nameOfLocked(contextRef))
	}
	return conn, nil
}

// ResolvedClient returns what a connected context's connection was built
// from, for libraries that build their own clients (Helm): a copy of the
// connection's rest.Config, and a kubeconfig loader over the same cluster and
// user definitions whose namespace is namespace, or the context's own when
// empty. Nothing is read from kubeconfig files again.
func (m *Manager) ResolvedClient(contextRef, namespace string) (*rest.Config, clientcmd.ClientConfig, error) {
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
	return rest.CopyConfig(conn.Config), loader, nil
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
		conn.MetricsCapability = cap
	}
}

func (m *Manager) ListNamespaces(ctx context.Context, contextName string) ([]string, error) {
	conn, err := m.GetConnection(contextName)
	if err != nil {
		return nil, err
	}

	nsList, err := conn.Clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("listing namespaces for %q: %w", contextName, err)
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

	lists, err := conn.Discovery.ServerPreferredResources()
	if err != nil && len(lists) == 0 {
		return nil, err
	}
	// err may be non-nil with partial lists (some API groups down). Fall
	// through and return the partial set WITH the error so callers can both
	// use it and know to retry.

	var primary []APIResource
	for _, list := range lists {
		if list == nil {
			continue
		}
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
			})
		}
	}

	crdMeta := m.fetchCRDMetadata(conn)
	for i := range primary {
		if md, ok := crdMeta[primary[i].GVR]; ok {
			primary[i].PrinterColumns = md.PrinterColumns
			primary[i].ScaleSpec = md.ScaleSpec
		}
	}

	m.mu.Lock()
	if m.discoveredResources == nil {
		m.discoveredResources = map[ContextID][]APIResource{}
	}
	m.discoveredResources[conn.ID] = primary
	if failed, ok := discoveryFailures(err); ok {
		if m.discoveryFailed == nil {
			m.discoveryFailed = map[ContextID]map[string]bool{}
		}
		m.discoveryFailed[conn.ID] = failed
	}
	m.mu.Unlock()
	m.infoChanged(conn.ID, conn.key)

	return primary, err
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

// HasScaleSubresource returns true when the given GVR declared a scale
// subresource during the most recent discovery pass for this context. Returns
// false when discovery hasn't run, the context is unknown, or the resource
// lacks scale.
func (m *Manager) HasScaleSubresource(contextRef, gvr string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, r := range m.discoveredResources[m.resolveLocked(contextRef)] {
		if r.GVR == gvr {
			return r.Subresources.Scale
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

func (m *Manager) fetchCRDMetadata(conn *Connection) map[string]CRDMetadata {
	if conn.Dynamic == nil {
		return map[string]CRDMetadata{}
	}
	crdGVR := schema.GroupVersionResource{
		Group:    "apiextensions.k8s.io",
		Version:  "v1",
		Resource: "customresourcedefinitions",
	}
	list, err := conn.Dynamic.Resource(crdGVR).List(m.ctx, metav1.ListOptions{})
	if err != nil {
		slox.Debug(m.ctx, "discovery: CRD list unavailable, skipping printer columns", "err", err)
		return map[string]CRDMetadata{}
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
	return ExtractCRDMetadata(crds)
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

// healthProbeTimeout bounds a single /healthz probe. A var so tests can
// shorten it. Without a deadline, a half-open TCP connection after laptop
// sleep wedges the health monitor loop permanently.
var healthProbeTimeout = 10 * time.Second

func probeHealthz(ctx context.Context, conn *Connection) ([]byte, error) {
	probeCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	defer cancel()
	return conn.Clientset.Discovery().RESTClient().Get().AbsPath("/healthz").Do(probeCtx).Raw()
}

func (m *Manager) healthMonitor(ctx context.Context, conn *Connection) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			body, err := probeHealthz(ctx, conn)
			if err != nil {
				slox.Warn(m.ctx, "health check failed", "context", conn.Name, "id", conn.ID, "error", err)
				m.mu.Lock()
				if c, ok := m.connections[conn.ID]; ok {
					c.Status = StatusError
				}
				m.mu.Unlock()
				m.emitStatus(conn.ID, conn.key, StatusError)
			} else if strings.TrimSpace(string(body)) == "ok" {
				m.mu.Lock()
				if c, ok := m.connections[conn.ID]; ok && c.Status != StatusConnected {
					c.Status = StatusConnected
					m.mu.Unlock()
					m.emitStatus(conn.ID, conn.key, StatusConnected)
					// Connection recovered from an error — re-run discovery so
					// CRDs (and any other resources) added or missed during the
					// outage are picked up.
					go m.emitDiscovery(ctx, conn.ID, conn.key)

					m.mu.RLock()
					recoveryHooks := slices.Clone(m.onRecovery)
					m.mu.RUnlock()
					go m.runHooks(recoveryHooks, conn.ID, conn.key)
				} else {
					m.mu.Unlock()
				}
			}
		}
	}
}

func (m *Manager) emitStatus(id ContextID, key string, status ConnectionStatus) {
	m.emitTopic(id, key, "status:%s:connection", status.String())
	slox.Info(m.ctx, "cluster status changed", "id", id, "key", key, "status", status)
}

// emitTopic publishes a per-context event under the context's id and, when it
// differs, under its transitional key (contextKey), so that subscribers by
// name and by id both receive it. topic has one %s for the context.
func (m *Manager) emitTopic(id ContextID, key, topic string, payload any) {
	if m.emitEvent == nil {
		return
	}
	m.emitEvent(fmt.Sprintf(topic, id), payload)
	if key != "" && key != string(id) {
		m.emitEvent(fmt.Sprintf(topic, key), payload)
	}
}

// TopicKeys are the strings a per-context event about the context ref
// resolves to goes out under, as the Manager's own (emitTopic): its id and,
// while it differs, its transitional key. ref itself for an unknown context.
func (m *Manager) TopicKeys(ref string) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id := m.resolveLocked(ref)
	if key := m.contextKeyLocked(id); key != string(id) {
		return []string{string(id), key}
	}
	return []string{string(id)}
}

// NameOf is the kubeconfig name of the context ref resolves to, for messages
// a user reads; ref itself when no loaded context has it.
func (m *Manager) NameOf(ref string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.nameOfLocked(ref)
}

func (m *Manager) nameOfLocked(ref string) string {
	if e := m.byID[m.resolveLocked(ref)]; e != nil {
		return e.name
	}
	return ref
}

func (m *Manager) startHealthPoller(ctx context.Context, conn *Connection) {
	check := func() {
		// CheckHealth makes 5 sequential API calls; bound the whole batch so a
		// dead socket surfaces as an error instead of wedging the poller.
		hctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		m.emitTopic(conn.ID, conn.key, "cluster:%s:health", CheckHealth(hctx, conn))
	}
	check()

	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check()
		}
	}
}

func (m *Manager) fetchAndStorePermissions(ctx context.Context, conn *Connection) {
	perms := FetchPermissions(ctx, conn.Clientset)
	m.mu.Lock()
	if c, ok := m.connections[conn.ID]; ok {
		c.Permissions = perms
		c.permsFetched = true
	}
	m.mu.Unlock()
	m.emitTopic(conn.ID, conn.key, "cluster:%s:permissions", perms)
	m.infoChanged(conn.ID, conn.key)
}
