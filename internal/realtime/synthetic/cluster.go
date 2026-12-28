// Package synthetic is a fake Kubernetes cluster for tests, load tests and
// running the app without a cluster (docs/REALTIME_REDESIGN.md, section
// 14.2). A Cluster generates objects of several kinds at any size from a few
// bytes of state each, changes them at a configurable rate, and serves them
// the way an API server does: paginated lists at a resourceVersion and
// watches that resume from one, with 410 Gone once the history is
// compacted. It is reached in process through a source.Connector, or over
// HTTP through Handler, so the real reflector Source reads it either way.
package synthetic

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	utilrand "k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/apimachinery/pkg/watch"
)

const (
	GVRPods        = "core.v1.pods"
	GVRDeployments = "apps.v1.deployments"
	GVRConfigMaps  = "core.v1.configmaps"
	GVREvents      = "core.v1.events"
	GVRNodes       = "core.v1.nodes"
	GVRNamespaces  = "core.v1.namespaces"
	GVRSecrets     = "core.v1.secrets"
)

type kindInfo struct {
	gvr, group, version, resource, kind, prefix string
	namespaced                                  bool
}

func (k kindInfo) name(i int) string {
	if k.gvr == GVRNamespaces {
		return fmt.Sprintf("ns-%03d", i)
	}
	return fmt.Sprintf("%s-%07d", k.prefix, i)
}

func (k kindInfo) apiVersion() string {
	if k.group == "" {
		return k.version
	}
	return k.group + "/" + k.version
}

const (
	kindPods = iota
	kindDeployments
	kindConfigMaps
	kindEvents
	kindNodes
	kindNamespaces
	kindSecrets
	// The first of the bare kinds (Config.BareKinds).
	kindBare
)

var kinds = []kindInfo{
	kindPods:        {gvr: GVRPods, version: "v1", resource: "pods", kind: "Pod", prefix: "pod", namespaced: true},
	kindDeployments: {gvr: GVRDeployments, group: "apps", version: "v1", resource: "deployments", kind: "Deployment", prefix: "app", namespaced: true},
	kindConfigMaps:  {gvr: GVRConfigMaps, version: "v1", resource: "configmaps", kind: "ConfigMap", prefix: "config", namespaced: true},
	kindEvents:      {gvr: GVREvents, version: "v1", resource: "events", kind: "Event", prefix: "event", namespaced: true},
	kindNodes:       {gvr: GVRNodes, version: "v1", resource: "nodes", kind: "Node", prefix: "node"},
	kindNamespaces:  {gvr: GVRNamespaces, version: "v1", resource: "namespaces", kind: "Namespace"},
	kindSecrets:     {gvr: GVRSecrets, version: "v1", resource: "secrets", kind: "Secret", prefix: "secret", namespaced: true},

	kindBare: bare("", "v1", "resourcequotas", "ResourceQuota", "quota", true),
	bare("", "v1", "limitranges", "LimitRange", "limits", true),
	bare("", "v1", "serviceaccounts", "ServiceAccount", "account", true),
	bare("policy", "v1", "poddisruptionbudgets", "PodDisruptionBudget", "budget", true),
	bare("autoscaling", "v2", "horizontalpodautoscalers", "HorizontalPodAutoscaler", "scaler", true),
	bare("storage.k8s.io", "v1", "storageclasses", "StorageClass", "class", false),
	bare("storage.k8s.io", "v1", "csidrivers", "CSIDriver", "driver", false),
	bare("snapshot.storage.k8s.io", "v1", "volumesnapshotclasses", "VolumeSnapshotClass", "snapclass", false),
	bare("rbac.authorization.k8s.io", "v1", "rolebindings", "RoleBinding", "binding", true),
	bare("rbac.authorization.k8s.io", "v1", "clusterrolebindings", "ClusterRoleBinding", "clusterbinding", false),
	bare("rbac.authorization.k8s.io", "v1", "roles", "Role", "role", true),
	bare("rbac.authorization.k8s.io", "v1", "clusterroles", "ClusterRole", "clusterrole", false),
	bare("networking.k8s.io", "v1", "networkpolicies", "NetworkPolicy", "policy", true),
	bare("networking.k8s.io", "v1", "ingresses", "Ingress", "ingress", true),
	bare("discovery.k8s.io", "v1", "endpointslices", "EndpointSlice", "slice", true),
	bare("apiextensions.k8s.io", "v1", "customresourcedefinitions", "CustomResourceDefinition", "crd", false),
	bare("admissionregistration.k8s.io", "v1", "validatingwebhookconfigurations", "ValidatingWebhookConfiguration", "webhooks", false),
	bare("", "v1", "services", "Service", "svc", true),
	bare("", "v1", "endpoints", "Endpoints", "svc", true),
	bare("example.com", "v1", "widgets", "Widget", "widget", true),
	bare("apps", "v1", "statefulsets", "StatefulSet", "set", true),
	bare("batch", "v1", "cronjobs", "CronJob", "cron", true),
	bare("batch", "v1", "jobs", "Job", "job", true),
	bare("", "v1", "persistentvolumeclaims", "PersistentVolumeClaim", "claim", true),
}

func bare(group, version, resource, kind, prefix string, namespaced bool) kindInfo {
	return kindInfo{gvr: cmp.Or(group, "core") + "." + version + "." + resource, group: group, version: version, resource: resource, kind: kind, prefix: prefix, namespaced: namespaced}
}

func kindOf(gvr string) (int, bool) {
	for i, k := range kinds {
		if k.gvr == gvr {
			return i, true
		}
	}
	return 0, false
}

// Config sizes a Cluster.
type Config struct {
	// Objects per GVR; GVRNamespaces is always Namespaces. A bare kind that
	// is not here has BareKinds.
	Count      map[string]int
	Namespaces int
	// Changes per second across all kinds once Start runs: pod updates and
	// replacements, new and repeated events, deployment updates.
	Churn int
	// Changes kept for watches to resume from; older resourceVersions get
	// 410 Gone.
	History int
	Seed    uint64
	// How Handler's responses travel, to reproduce a slow remote API
	// server: TTFB delays the first byte of every request that needs a fresh
	// read (a list with resourceVersion "" or a WatchList watch; a list at
	// "0" is served from the watch cache at once), BytesPerSecond throttles
	// every response body (0: unthrottled), and Gzip compresses list
	// responses above 128 KB for clients that accept it, as an API server
	// does. LinkBytesPerSecond is one link every response body shares (0:
	// none), so a small request made during a big download waits for its
	// share instead of arriving at once.
	TTFB               time.Duration
	BytesPerSecond     int
	LinkBytesPerSecond int
	Gzip               bool
	// Of Count[GVRSecrets], how many are Helm release Secrets (type
	// helm.sh/release.v1, Helm's labels, one data key release), spread
	// evenly among the others; the others are Opaque and kubernetes.io/tls.
	// HelmPayloadBytes is the length of a release value as served (Helm's
	// base64 of the gzipped release, base64-encoded again by the API),
	// rounded down to a multiple of 16; the release decodes as Helm's.
	HelmSecrets      int
	HelmPayloadBytes int
	// IgnoreMetadata answers metadata requests (as=PartialObjectMetadata)
	// with full objects, as some aggregated API servers do.
	IgnoreMetadata bool
	// FailFull names a resource ("pods") whose full lists and watches over
	// HTTP fail with 500, while its metadata requests and single-object
	// requests work: a metadata-first list's details stay in trouble.
	FailFull string
	// TwinKubeconfig is for the launcher, not the API server: next to the
	// fake cluster's kubeconfig it lists a second one that defines the same
	// context name again and TwinContext, both on a second API server of
	// Twin(), so klados lists two contexts of one name that serve different
	// objects (WriteTwinKubeconfig).
	TwinKubeconfig bool
	// TLS is for the launcher too: it serves over TLS, with a certificate that
	// nobody vouches for, the kubeconfig neither.
	TLS bool
	// HoldFull names a resource whose full lists and watches over HTTP wait
	// until ReleaseFull, while its metadata requests and single-object
	// requests are answered at once: a metadata-first list's details stay
	// loading for as long as a test needs.
	HoldFull string
	// BareKinds is how many objects there are of each kind from kindBare on,
	// which klados has a detail panel for. They are nothing but metadata until
	// a PUT or a merge patch gives them a body. With 0 the cluster does not
	// serve these kinds.
	BareKinds int
	// Metrics serves metrics.k8s.io as metrics-server does: what the pods and
	// nodes use is made up, and changes while there is Churn (see Uses).
	Metrics bool
	// Objects is a file or a folder with objects that are served besides these
	// (package fakecluster/objects).
	Objects string
}

// ParseSpec reads "pods=100000,churn=1000" style specs. Keys: pods,
// deployments, configmaps, events, nodes, namespaces, secrets (Opaque and
// TLS), helm_secrets (Helm release Secrets, in addition to secrets),
// helm_payload_kb (size of a release value, default 70), partial (false:
// ignore metadata requests), fail_full (a resource whose full lists and
// watches fail), hold_full (a resource whose full lists and watches wait for
// ReleaseFull), twin_kubeconfig (true: a second kubeconfig, see
// TwinKubeconfig), tls (true: see TLS), metrics (true: see Metrics), objects (see Objects), bare_kinds (objects of each kind of BareKinds), churn,
// history, ttfb_ms, bytes_per_s, link_bytes_per_s. Kinds not named default to sizes derived from pods;
// Secrets default to none. Lists are gzip-compressed.
func ParseSpec(spec string) (Config, error) {
	cfg := Config{Count: map[string]int{}, Gzip: true}
	gvrs := map[string]string{"pods": GVRPods, "deployments": GVRDeployments, "configmaps": GVRConfigMaps, "events": GVREvents, "nodes": GVRNodes}
	set := map[string]bool{}
	payloadKB := 70
	for part := range strings.SplitSeq(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, val, ok := strings.Cut(part, "=")
		if key == "partial" {
			honour, err := strconv.ParseBool(val)
			if !ok || err != nil {
				return Config{}, fmt.Errorf("fake cluster spec %q: want partial=true or partial=false", part)
			}
			cfg.IgnoreMetadata = !honour
			continue
		}
		if key == "objects" {
			if val == "" {
				return Config{}, fmt.Errorf("fake cluster spec %q: want objects=<file or folder>", part)
			}
			cfg.Objects = val
			continue
		}
		if key == "twin_kubeconfig" {
			twin, err := strconv.ParseBool(val)
			if !ok || err != nil {
				return Config{}, fmt.Errorf("fake cluster spec %q: want twin_kubeconfig=true or twin_kubeconfig=false", part)
			}
			cfg.TwinKubeconfig = twin
			continue
		}
		if key == "tls" {
			on, err := strconv.ParseBool(val)
			if !ok || err != nil {
				return Config{}, fmt.Errorf("fake cluster spec %q: want tls=true or tls=false", part)
			}
			cfg.TLS = on
			continue
		}
		if key == "metrics" {
			on, err := strconv.ParseBool(val)
			if !ok || err != nil {
				return Config{}, fmt.Errorf("fake cluster spec %q: want metrics=true or metrics=false", part)
			}
			cfg.Metrics = on
			continue
		}
		if key == "fail_full" || key == "hold_full" {
			if !ok || !slices.ContainsFunc(kinds[:kindBare], func(k kindInfo) bool { return k.resource == val }) {
				return Config{}, fmt.Errorf("fake cluster spec %q: want %s=<resource>", part, key)
			}
			if key == "fail_full" {
				cfg.FailFull = val
			} else {
				cfg.HoldFull = val
			}
			continue
		}
		n, err := strconv.Atoi(strings.ReplaceAll(val, "_", ""))
		if !ok || err != nil || n < 0 {
			return Config{}, fmt.Errorf("fake cluster spec %q: want key=number", part)
		}
		set[key] = true
		switch key {
		case "namespaces":
			cfg.Namespaces = n
		case "churn":
			cfg.Churn = n
		case "bare_kinds":
			cfg.BareKinds = n
		case "history":
			cfg.History = n
		case "ttfb_ms":
			cfg.TTFB = time.Duration(n) * time.Millisecond
		case "bytes_per_s":
			cfg.BytesPerSecond = n
		case "link_bytes_per_s":
			cfg.LinkBytesPerSecond = n
		case "secrets":
			cfg.Count[GVRSecrets] += n
		case "helm_secrets":
			cfg.Count[GVRSecrets] += n
			cfg.HelmSecrets = n
		case "helm_payload_kb":
			payloadKB = n
		default:
			gvr, ok := gvrs[key]
			if !ok {
				return Config{}, fmt.Errorf("fake cluster spec: unknown key %q", key)
			}
			cfg.Count[gvr] = n
		}
	}
	if !set["pods"] && cfg.Objects == "" {
		return Config{}, errors.New("fake cluster spec: pods=<count> or objects=<file or folder> is required")
	}
	pods := cfg.Count[GVRPods]
	for key, n := range map[string]int{
		"deployments": max(1, pods/20),
		"configmaps":  pods / 10,
		"events":      pods / 10,
		"nodes":       min(5000, max(3, pods/100)),
	} {
		if !set[key] {
			cfg.Count[gvrs[key]] = n
		}
	}
	if !set["namespaces"] {
		cfg.Namespaces = 40
	}
	if cfg.HelmSecrets > 0 {
		cfg.HelmPayloadBytes = payloadKB << 10
	}
	return cfg, nil
}

// Twin is the cluster behind the twin kubeconfig's contexts: this one with
// one pod more, so that the two serve different object sets.
func (c Config) Twin() Config {
	t := c
	t.Count = maps.Clone(c.Count)
	t.Count[GVRPods]++
	t.TwinKubeconfig = false
	return t
}

func (c Config) String() string {
	var parts []string
	for _, k := range kinds[:kindBare] {
		parts = append(parts, fmt.Sprintf("%s=%d", k.resource, c.count(k.gvr)))
	}
	if c.HelmSecrets > 0 {
		parts = append(parts, fmt.Sprintf("helm_secrets=%d,helm_payload_kb=%d", c.HelmSecrets, c.HelmPayloadBytes>>10))
	}
	if c.IgnoreMetadata {
		parts = append(parts, "partial=false")
	}
	if c.FailFull != "" {
		parts = append(parts, "fail_full="+c.FailFull)
	}
	if c.TwinKubeconfig {
		parts = append(parts, "twin_kubeconfig=true")
	}
	if c.TLS {
		parts = append(parts, "tls=true")
	}
	if c.HoldFull != "" {
		parts = append(parts, "hold_full="+c.HoldFull)
	}
	if c.BareKinds > 0 {
		parts = append(parts, fmt.Sprintf("bare_kinds=%d", c.BareKinds))
	}
	if c.Objects != "" {
		parts = append(parts, "objects="+c.Objects)
	}
	parts = append(parts, fmt.Sprintf("churn=%d/s", c.Churn))
	if c.TTFB > 0 {
		parts = append(parts, fmt.Sprintf("ttfb_ms=%d", c.TTFB.Milliseconds()))
	}
	if c.BytesPerSecond > 0 {
		parts = append(parts, fmt.Sprintf("bytes_per_s=%d", c.BytesPerSecond))
	}
	if c.LinkBytesPerSecond > 0 {
		parts = append(parts, fmt.Sprintf("link_bytes_per_s=%d", c.LinkBytesPerSecond))
	}
	return strings.Join(parts, ",")
}

func (c Config) count(gvr string) int {
	if gvr == GVRNamespaces {
		return c.Namespaces
	}
	if n, ok := c.Count[gvr]; ok {
		return n
	}
	if k, ok := kindOf(gvr); ok && k >= kindBare {
		return c.BareKinds
	}
	return 0
}

type entry struct {
	gen, inc uint32
	rv       uint64
	alive    bool
}

// change is one entry of the watch history. A zero typ marks a change no
// watch sees (DeleteUnseen).
type change struct {
	rv  uint64
	typ watch.EventType
	obj object
}

var (
	// ErrDown is what lists and watches fail with while SetDown is on.
	ErrDown    = errors.New("synthetic cluster is down: connection refused")
	errExpired = errors.New("too old resource version")
	errClosed  = errors.New("watch closed by the server")
)

// Cluster is safe for concurrent use.
type Cluster struct {
	cfg        Config
	podsPerApp int

	mu        sync.Mutex
	rv        uint64
	entries   [][]entry
	history   []change
	oldest    uint64
	wake      chan struct{}
	closeGen  int
	down      bool
	forbidden map[int]bool

	rules   atomic.Pointer[Rules] // of Restrict
	changes atomic.Int64
	lists   atomic.Int64
	// uses are those of Uses, by name; measured counts lists of metrics.
	uses     sync.Map
	measured atomic.Int64

	// Random base64 that Secret values are cut from (secrets.go), made at
	// the first Secret.
	noiseOnce sync.Once
	noise     string
	// *counter by request kind (stats.go).
	stats sync.Map
	// Bodies written with PUT, by kind and index (replace).
	replaced map[[2]int]replacedObject
	// made has the index of every object that a POST made, by madeKey, and
	// named what those are called, by kind and index.
	made  map[string]int
	named sync.Map // [2]int to [2]string: namespace, name
	// secretTypes are those of the Secrets among them, by index.
	secretTypes sync.Map
	// Whether named holds anything.
	naming atomic.Bool
	// Whether replaced holds anything, without mu.
	replacing atomic.Bool
	// Closed by ReleaseFull: the end of Config.HoldFull.
	released    chan struct{}
	releaseOnce sync.Once
}

type replacedObject struct {
	rv   uint64
	body []byte
}

func New(cfg Config) *Cluster {
	if cfg.Count == nil {
		cfg.Count = map[string]int{}
	}
	if cfg.Namespaces <= 0 {
		cfg.Namespaces = 1
	}
	if cfg.History <= 0 {
		cfg.History = 1 << 17
	}
	c := &Cluster{
		cfg:        cfg,
		podsPerApp: max(1, cfg.count(GVRPods)/max(1, cfg.count(GVRDeployments))),
		entries:    make([][]entry, len(kinds)),
		history:    make([]change, cfg.History),
		wake:       make(chan struct{}),
		forbidden:  map[int]bool{},
		replaced:   map[[2]int]replacedObject{},
		made:       map[string]int{},
		released:   make(chan struct{}),
	}
	c.rv = 1000
	for k := range kinds {
		n := cfg.count(kinds[k].gvr)
		c.entries[k] = make([]entry, n)
		for i := range c.entries[k] {
			c.rv++
			c.entries[k][i] = entry{rv: c.rv, alive: true}
		}
	}
	c.oldest = c.rv + 1
	return c
}

func (c *Cluster) Config() Config { return c.cfg }

// ReleaseFull lets the requests Config.HoldFull holds, and every later one,
// through.
func (c *Cluster) ReleaseFull() { c.releaseOnce.Do(func() { close(c.released) }) }

// Changes counts the changes made so far.
func (c *Cluster) Changes() int64 { return c.changes.Load() }

// Lists counts the lists started so far (first pages).
func (c *Cluster) Lists() int64 { return c.lists.Load() }

func (c *Cluster) namespace(kind, index int) string {
	if own, ok := c.ownName(kind, index); ok {
		return own[0]
	}
	switch kind {
	case kindEvents:
		index %= max(1, c.cfg.count(GVRPods))
	case kindSecrets:
		// The revisions of a Helm release share its namespace.
		if r, ok := c.helmRelease(index); ok {
			index = r.release
		}
	}
	return kinds[kindNamespaces].name(index % c.cfg.Namespaces)
}

// Namespaces lists the namespace names objects are spread over.
func (c *Cluster) Namespaces() []string {
	out := make([]string, c.cfg.Namespaces)
	for i := range out {
		out[i] = kinds[kindNamespaces].name(i)
	}
	return out
}

// record appends a change; callers hold mu.
func (c *Cluster) record(typ watch.EventType, o object) {
	c.history[c.rv%uint64(len(c.history))] = change{rv: c.rv, typ: typ, obj: o}
	if c.rv >= c.oldest+uint64(len(c.history)) {
		c.oldest = c.rv - uint64(len(c.history)) + 1
	}
	close(c.wake)
	c.wake = make(chan struct{})
	c.changes.Add(1)
}

func (c *Cluster) objectAt(kind, i int) object {
	e := c.entries[kind][i]
	return object{kind: kind, index: i, gen: e.gen, inc: e.inc, rv: e.rv}
}

func (c *Cluster) mutate(gvr string, i int, fn func(k int, e *entry) watch.EventType) error {
	k, ok := kindOf(gvr)
	if !ok || !c.serves(k) {
		return fmt.Errorf("synthetic: unknown kind %s", gvr)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if i < 0 || i > len(c.entries[k]) {
		return fmt.Errorf("synthetic: %s index %d out of range", gvr, i)
	}
	if i == len(c.entries[k]) {
		c.entries[k] = append(c.entries[k], entry{inc: 0})
	}
	e := &c.entries[k][i]
	before := object{kind: k, index: i, gen: e.gen, inc: e.inc}
	c.rv++
	typ := fn(k, e)
	switch typ {
	case "":
		c.record("", object{})
	case watch.Deleted:
		before.rv = c.rv
		c.record(typ, before)
	default:
		e.rv = c.rv
		c.record(typ, object{kind: k, index: i, gen: e.gen, inc: e.inc, rv: c.rv})
	}
	return nil
}

// Update changes object i of gvr (a status change); an absent one is
// created.
func (c *Cluster) Update(gvr string, i int) error {
	return c.mutate(gvr, i, func(_ int, e *entry) watch.EventType {
		if !e.alive {
			e.alive, e.gen = true, 0
			return watch.Added
		}
		e.gen++
		return watch.Modified
	})
}

// replace stores body as object o, as a PUT does: GET by name returns it with
// a new resourceVersion until the object next changes, and watches see a
// change (of the generated object; lists and watches never serve the body).
// A stale resourceVersion is a conflict, as on an API server, and none is no
// condition.
func (c *Cluster) replace(o object, name string, body map[string]any) ([]byte, error) {
	gr := schemaGR(kinds[o.kind].resource)
	meta, _ := body["metadata"].(map[string]any)
	if meta == nil || meta["name"] != name {
		return nil, apierrors.NewBadRequest("metadata.name does not match the request")
	}
	var stored []byte
	stale := false
	err := c.mutate(kinds[o.kind].gvr, o.index, func(_ int, e *entry) watch.EventType {
		if rv, given := meta["resourceVersion"].(string); !e.alive || given && rv != strconv.FormatUint(e.rv, 10) {
			stale = true
			return ""
		}
		meta["uid"] = uid(o.kind, o.index, int(e.inc))
		e.gen++
		meta["resourceVersion"] = strconv.FormatUint(c.rv, 10)
		stored, _ = json.Marshal(body)
		c.replaced[[2]int{o.kind, o.index}] = replacedObject{rv: c.rv, body: stored}
		c.replacing.Store(true)
		return watch.Modified
	})
	switch {
	case err != nil:
		return nil, err
	case stale:
		return nil, apierrors.NewConflict(gr, name, errors.New("the object has been modified; please apply your changes to the latest version and try again"))
	}
	return stored, nil
}

// replacement is the body a PUT stored for o, while o is still that version. One
// that a POST made has no other.
func (c *Cluster) replacement(o object) ([]byte, bool) {
	c.mu.Lock()
	r, ok := c.replaced[[2]int{o.kind, o.index}]
	c.mu.Unlock()
	if !ok || r.rv == o.rv {
		return r.body, ok
	}
	if _, own := c.ownName(o.kind, o.index); !own {
		return nil, false
	}
	var body map[string]any
	_ = json.Unmarshal(r.body, &body)
	body["metadata"].(map[string]any)["resourceVersion"] = strconv.FormatUint(o.rv, 10)
	out, _ := json.Marshal(body)
	return out, true
}

// create adds body as an object of its own, as a POST does. What becomes of it is
// for a PATCH or a PUT to say.
func (c *Cluster) create(kind int, namespace string, body map[string]any, dryRun bool) (map[string]any, error) {
	k := kinds[kind]
	meta, _ := body["metadata"].(map[string]any)
	name, _ := meta["name"].(string)
	if prefix, _ := meta["generateName"].(string); name == "" && prefix != "" {
		name = prefix + utilrand.String(5)
		meta["name"] = name
	}
	switch problems := validation.IsDNS1123Subdomain(name); {
	case name == "":
		return nil, apierrors.NewInvalid(schema.GroupKind{Group: k.group, Kind: k.kind}, "", field.ErrorList{field.Required(field.NewPath("metadata", "name"), "name or generateName is required")})
	case len(problems) > 0 && k.group != "rbac.authorization.k8s.io":
		return nil, apierrors.NewInvalid(schema.GroupKind{Group: k.group, Kind: k.kind}, name, field.ErrorList{field.Invalid(field.NewPath("metadata", "name"), name, problems[0])})
	case meta["resourceVersion"] != nil:
		return nil, errors.New("resourceVersion should not be set on objects to be created")
	}
	// Every API server has the default one, which is not among the generated ones.
	if _, exists := c.get(kindNamespaces, "", namespace); k.namespaced && !exists && namespace != "default" {
		return nil, apierrors.NewNotFound(schemaGR("namespaces"), namespace)
	}
	if _, exists := c.get(kind, namespace, name); exists {
		return nil, apierrors.NewAlreadyExists(schemaGR(kinds[kind].resource), name)
	}
	if dryRun {
		return body, nil
	}
	c.mu.Lock()
	i := len(c.entries[kind])
	c.entries[kind] = append(c.entries[kind], entry{})
	c.made[madeKey(kind, namespace, name)] = i
	c.named.Store([2]int{kind, i}, [2]string{namespace, name})
	if typ, ok := body["type"].(string); ok && kind == kindSecrets {
		c.secretTypes.Store(i, typ)
	}
	c.naming.Store(true)
	c.mu.Unlock()
	err := c.mutate(kinds[kind].gvr, i, func(_ int, e *entry) watch.EventType {
		meta["uid"], meta["resourceVersion"] = uid(kind, i, 0), strconv.FormatUint(c.rv, 10)
		meta["creationTimestamp"] = time.Now().UTC().Format(time.RFC3339)
		if namespace != "" {
			meta["namespace"] = namespace
		}
		stored, _ := json.Marshal(body)
		c.replaced[[2]int{kind, i}] = replacedObject{rv: c.rv, body: stored}
		c.replacing.Store(true)
		e.alive = true
		return watch.Added
	})
	return body, err
}

// ManagersAnnotation of an object says who manages which of its fields, for an
// apply that changes them: {"spec.replicas": "autoscaler"}. The API server here
// knows of no other managers.
const ManagersAnnotation = "klados-fake/managers"

// fieldsOfOthers refuses what an apply made of before if it changes fields of
// others, or has them given up with force.
func fieldsOfOthers(gr schema.GroupResource, name string, before, stored map[string]any, force bool) error {
	notes, _, _ := unstructured.NestedStringMap(before, "metadata", "annotations")
	managers := map[string]string{}
	if json.Unmarshal([]byte(notes[ManagersAnnotation]), &managers) != nil {
		return nil
	}
	conflict := apierrors.NewConflict(gr, name, errors.New("fields are managed by others"))
	for _, path := range slices.Sorted(maps.Keys(managers)) {
		was, _, _ := unstructured.NestedFieldNoCopy(before, strings.Split(path, ".")...)
		is, _, _ := unstructured.NestedFieldNoCopy(stored, strings.Split(path, ".")...)
		if !reflect.DeepEqual(was, is) {
			conflict.ErrStatus.Details.Causes = append(conflict.ErrStatus.Details.Causes, metav1.StatusCause{
				Type: metav1.CauseTypeFieldManagerConflict, Message: fmt.Sprintf("conflict with %q using v1", managers[path]), Field: "." + path,
			})
			delete(managers, path)
		}
	}
	if len(conflict.ErrStatus.Details.Causes) == 0 {
		return nil
	}
	if !force {
		return conflict
	}
	left, err := json.Marshal(managers)
	if err != nil {
		return err
	}
	return unstructured.SetNestedField(stored, string(left), "metadata", "annotations", ManagersAnnotation)
}

// apply is what a server-side apply comes to here, where nobody manages fields but
// by the ManagersAnnotation: a merge patch, or a create.
func (c *Cluster) apply(kind int, namespace, name string, body map[string]any, dryRun, force bool) (stored map[string]any, created bool, err error) {
	o, found := c.get(kind, namespace, name)
	if !found {
		stored, err = c.create(kind, namespace, body, dryRun)
		return stored, true, err
	}
	current, replaced := c.replacement(o)
	if !replaced {
		current = c.render(nil, o, false, nil)
	}
	var before map[string]any
	if err := errors.Join(json.Unmarshal(current, &before), json.Unmarshal(current, &stored)); err != nil {
		return nil, false, err
	}
	mergePatch(stored, body)
	if err := fieldsOfOthers(schemaGR(kinds[kind].resource), name, before, stored, force); err != nil {
		return nil, false, err
	}
	if dryRun || reflect.DeepEqual(before, stored) {
		return stored, false, nil
	}
	kept, err := c.replace(o, name, stored)
	if err != nil {
		return nil, false, err
	}
	stored = nil
	err = json.Unmarshal(kept, &stored)
	return stored, false, err
}

func madeKey(kind int, namespace, name string) string {
	return strconv.Itoa(kind) + "/" + namespace + "/" + name
}

// Delete deletes object i of gvr; watches see it.
func (c *Cluster) Delete(gvr string, i int) error {
	return c.mutate(gvr, i, func(_ int, e *entry) watch.EventType {
		if !e.alive {
			return ""
		}
		e.alive = false
		e.inc++
		return watch.Deleted
	})
}

// DeleteUnseen deletes object i of gvr without any watch seeing it, as if
// the deletion happened while the watch was down and its history is gone.
// Only a relist shows it.
func (c *Cluster) DeleteUnseen(gvr string, i int) error {
	return c.mutate(gvr, i, func(_ int, e *entry) watch.EventType {
		if e.alive {
			e.alive = false
			e.inc++
		}
		return ""
	})
}

// Create creates object i of gvr under its name with a new UID, appending
// when i is the current count.
func (c *Cluster) Create(gvr string, i int) error {
	return c.mutate(gvr, i, func(_ int, e *entry) watch.EventType {
		if e.alive {
			e.gen++
			return watch.Modified
		}
		e.alive, e.gen = true, 0
		return watch.Added
	})
}

// UID is the current UID of object i of gvr.
func (c *Cluster) UID(gvr string, i int) string {
	k, _ := kindOf(gvr)
	c.mu.Lock()
	defer c.mu.Unlock()
	return uid(k, i, int(c.entries[k][i].inc))
}

// Name is the name of object i of gvr; Namespace its namespace.
func (c *Cluster) Name(gvr string, i int) string {
	k, _ := kindOf(gvr)
	return c.name(k, i)
}

// ownName is the namespace and the name of an object that a POST made.
func (c *Cluster) ownName(kind, i int) ([2]string, bool) {
	if !c.naming.Load() {
		return [2]string{}, false
	}
	own, ok := c.named.Load([2]int{kind, i})
	if !ok {
		return [2]string{}, false
	}
	return own.([2]string), true
}

func (c *Cluster) name(kind, i int) string {
	if own, ok := c.ownName(kind, i); ok {
		return own[1]
	}
	if kind == kindSecrets {
		if r, ok := c.helmRelease(i); ok {
			return r.name()
		}
	}
	return kinds[kind].name(i)
}

func (c *Cluster) Namespace(gvr string, i int) string {
	k, _ := kindOf(gvr)
	if !kinds[k].namespaced {
		return ""
	}
	return c.namespace(k, i)
}

// Compact drops the whole watch history and closes every open watch, so
// watches resume with 410 Gone and their reflectors relist.
func (c *Cluster) Compact() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.oldest = c.rv + 1
	c.closeWatchesLocked()
}

// CloseWatches ends every open watch, as an API server does on a timeout;
// they resume from their last resourceVersion.
func (c *Cluster) CloseWatches() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closeWatchesLocked()
}

func (c *Cluster) closeWatchesLocked() {
	c.closeGen++
	close(c.wake)
	c.wake = make(chan struct{})
}

// SetDown makes every list and watch fail as if the API server were
// unreachable, and ends open watches.
func (c *Cluster) SetDown(down bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.down = down
	if down {
		c.closeWatchesLocked()
	}
}

// Forbid makes lists and watches of gvr fail with 403.
func (c *Cluster) Forbid(gvr string, forbidden bool) {
	k, _ := kindOf(gvr)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.forbidden[k] = forbidden
	if forbidden {
		c.closeWatchesLocked()
	}
}

// selector is a parsed field selector, terms ANDed: metadata.name,
// metadata.namespace (but of nodes and namespaces) and fieldKinds, each with =,
// == or !=.
type selector []term

type term struct {
	field, value string
	not          bool
}

// fieldKinds are the kinds that may select on a field label beyond
// metadata.name and metadata.namespace; any other kind refuses it, as a
// real apiserver does with 400 "field label not supported".
var fieldKinds = map[string]int{"spec.nodeName": kindPods, "involvedObject.uid": kindEvents, "involvedObject.name": kindEvents, "type": kindSecrets}

func parseSelector(kind int, s string) (selector, error) {
	if s == "" {
		return nil, nil
	}
	var out selector
	for part := range strings.SplitSeq(s, ",") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return nil, fmt.Errorf("field selector %q not supported", s)
		}
		t := term{value: strings.TrimPrefix(v, "=")}
		t.field, t.not = strings.CutSuffix(k, "!")
		if t.not && strings.HasPrefix(v, "=") {
			return nil, fmt.Errorf("field selector %q not supported", s)
		}
		if k, ok := fieldKinds[t.field]; (!ok || k != kind) && t.field != "metadata.name" && (t.field != "metadata.namespace" || kind == kindNodes || kind == kindNamespaces) {
			return nil, fmt.Errorf("field label not supported: %s", t.field)
		}
		out = append(out, t)
	}
	return out, nil
}

func (c *Cluster) matches(sel selector, kind, i int) bool {
	for _, t := range sel {
		var got string
		switch t.field {
		case "metadata.name":
			got = c.name(kind, i)
		case "metadata.namespace":
			got = c.namespace(kind, i)
		case "spec.nodeName":
			got = kinds[kindNodes].name(i % max(1, c.cfg.count(GVRNodes)))
		case "involvedObject.uid":
			got = uid(kindPods, i%max(1, c.cfg.count(GVRPods)), 0)
		case "involvedObject.name":
			got = kinds[kindPods].name(i % max(1, c.cfg.count(GVRPods)))
		case "type":
			got = c.secretType(i)
		}
		if (got == t.value) == t.not {
			return false
		}
	}
	return true
}

// query is what one list or watch reads.
type query struct {
	kind      int
	namespace string
	sel       selector
	// labels is only honoured over HTTP, where it is checked on the
	// rendered object.
	labels labels.Selector
}

func (c *Cluster) newQuery(gvr, namespace, fieldSelector string) (query, error) {
	k, ok := kindOf(gvr)
	if !ok || !c.serves(k) {
		return query{}, fmt.Errorf("synthetic: unknown kind %s", gvr)
	}
	sel, err := parseSelector(k, fieldSelector)
	if err != nil {
		return query{}, err
	}
	return query{kind: k, namespace: namespace, sel: sel}, nil
}

func (c *Cluster) in(q query, kind, i int) bool {
	if kind != q.kind {
		return false
	}
	if q.namespace != "" && kinds[kind].namespaced && c.namespace(kind, i) != q.namespace {
		return false
	}
	return c.matches(q.sel, kind, i)
}

// errForbidden marks a list or watch of a forbidden kind.
type errForbidden struct{ kind int }

func (e errForbidden) Error() string { return kinds[e.kind].resource + " is forbidden" }

func (c *Cluster) check(q query) error {
	if c.down {
		return ErrDown
	}
	if c.forbidden[q.kind] {
		return errForbidden{q.kind}
	}
	return nil
}

// page lists up to limit (0: all) objects of q from index start; next is -1
// at the end, and rest how many are left then. Every page reports the
// resourceVersion at which it was read.
func (c *Cluster) page(q query, start, limit int) (objs []object, rv uint64, next, rest int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.check(q); err != nil {
		return nil, 0, 0, 0, err
	}
	if start == 0 {
		c.lists.Add(1)
	}
	all := c.entries[q.kind]
	next = -1
	for i := start; i < len(all); i++ {
		if !all[i].alive || !c.in(q, q.kind, i) {
			continue
		}
		if limit > 0 && len(objs) == limit {
			if next < 0 {
				next = i
			}
			rest++
			continue
		}
		objs = append(objs, c.objectAt(q.kind, i))
	}
	return objs, c.rv, next, rest, nil
}

// get returns the object of kind with that name, if it exists.
func (c *Cluster) get(kind int, namespace, name string) (object, bool) {
	c.mu.Lock()
	if i, ok := c.made[madeKey(kind, namespace, name)]; ok {
		defer c.mu.Unlock()
		return c.objectAt(kind, i), c.entries[kind][i].alive
	}
	c.mu.Unlock()
	prefix := kinds[kind].prefix + "-"
	if kind == kindNamespaces {
		prefix = "ns-"
	}
	n, err := strconv.Atoi(strings.TrimPrefix(name, prefix))
	if kind == kindSecrets && err != nil {
		n, err = c.helmIndex(name)
	}
	if err != nil || n < 0 || (!strings.HasPrefix(name, prefix) && kind != kindSecrets) || c.name(kind, n) != name {
		return object{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if n < 0 || n >= len(c.entries[kind]) || !c.entries[kind][n].alive {
		return object{}, false
	}
	if kinds[kind].namespaced && c.namespace(kind, n) != namespace {
		return object{}, false
	}
	return c.objectAt(kind, n), true
}

// stream follows the history of one watch.
type stream struct {
	c      *Cluster
	q      query
	cursor uint64
	gen    int
}

// watch starts a stream after resourceVersion from ("" or "0": now).
func (c *Cluster) watch(q query, from string) (*stream, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.check(q); err != nil {
		return nil, err
	}
	s := &stream{c: c, q: q, cursor: c.rv + 1, gen: c.closeGen}
	if from != "" && from != "0" {
		rv, err := strconv.ParseUint(from, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid resourceVersion %q", from)
		}
		s.cursor = rv + 1
	}
	return s, nil
}

// next blocks for the next change the stream matches. It fails with
// errExpired once the change it needs is no longer in the history, and with
// errClosed when the watch was ended.
func (s *stream) next(ctx context.Context) (watch.EventType, object, error) {
	c := s.c
	for {
		c.mu.Lock()
		if s.gen != c.closeGen || c.down {
			c.mu.Unlock()
			return "", object{}, errClosed
		}
		for s.cursor <= c.rv {
			if s.cursor < c.oldest {
				c.mu.Unlock()
				return "", object{}, errExpired
			}
			ch := c.history[s.cursor%uint64(len(c.history))]
			s.cursor++
			if ch.typ != "" && c.in(s.q, ch.obj.kind, ch.obj.index) {
				c.mu.Unlock()
				return ch.typ, ch.obj, nil
			}
		}
		wake := c.wake
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return "", object{}, ctx.Err()
		case <-wake:
		}
	}
}

// Render appends the JSON of o.
// as the PartialObjectMetadata of a metadata request when meta is set, and
// counts it to ct when that is not nil.
func (c *Cluster) render(b []byte, o object, meta bool, ct *counter) []byte {
	if ct != nil {
		ct.objects.Add(1)
	}
	if c.replacing.Load() {
		if body, ok := c.replacement(o); ok {
			if meta {
				var obj struct {
					Metadata json.RawMessage `json:"metadata"`
				}
				_ = json.Unmarshal(body, &obj)
				body = fmt.Appendf(nil, `{"kind":"PartialObjectMetadata","apiVersion":"meta.k8s.io/v1","metadata":%s}`, obj.Metadata)
			}
			return append(b, body...)
		}
	}
	switch o.kind {
	case kindPods:
		return c.renderPod(b, o, meta)
	case kindDeployments:
		return c.renderDeployment(b, o, meta)
	case kindConfigMaps:
		return c.renderConfigMap(b, o, meta)
	case kindEvents:
		return c.renderEvent(b, o, meta)
	case kindNodes:
		return c.renderNode(b, o, meta)
	case kindSecrets:
		return c.renderSecret(b, o, meta, ct)
	case kindNamespaces:
		return c.renderNamespace(b, o, meta)
	default:
		return c.renderBare(b, o, meta)
	}
}

// Start changes objects at Config.Churn per second until ctx is done.
func (c *Cluster) Start(ctx context.Context) {
	if c.cfg.Churn <= 0 {
		return
	}
	go c.churn(ctx)
}

func (c *Cluster) churn(ctx context.Context) {
	rng := rand.New(rand.NewPCG(c.cfg.Seed, 0x5e7))
	const tick = 10 * time.Millisecond
	t := time.NewTicker(tick)
	defer t.Stop()
	start := time.Now()
	var done int64
	type op struct {
		gvr    string
		weight int
	}
	var ops []op
	for _, o := range []op{{GVRPods, 70}, {GVREvents, 20}, {GVRDeployments, 5}, {GVRConfigMaps, 5}} {
		if c.cfg.count(o.gvr) > 0 {
			ops = append(ops, o)
		}
	}
	if len(ops) == 0 {
		return
	}
	total := 0
	for _, o := range ops {
		total += o.weight
	}
	nextEvent := c.cfg.count(GVREvents)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		due := int64(time.Since(start).Seconds() * float64(c.cfg.Churn))
		for ; done < due; done++ {
			pick := rng.IntN(total)
			var gvr string
			for _, o := range ops {
				if pick < o.weight {
					gvr = o.gvr
					break
				}
				pick -= o.weight
			}
			n := c.cfg.count(gvr)
			i := rng.IntN(n)
			switch {
			case gvr == GVRPods && rng.IntN(14) == 0:
				// A replaced pod: same name, new UID.
				_ = c.Delete(gvr, i)
				_ = c.Create(gvr, i)
			case gvr == GVREvents && rng.IntN(2) == 0:
				// A new event replaces the oldest, keeping the count.
				slot := nextEvent % n
				nextEvent++
				_ = c.Delete(gvr, slot)
				_ = c.Create(gvr, slot)
			default:
				_ = c.Update(gvr, i)
			}
		}
	}
}

// GVRs lists the kinds a Cluster serves, but for the bare ones.
func GVRs() []string {
	out := make([]string, kindBare)
	for i, k := range kinds[:kindBare] {
		out[i] = k.gvr
	}
	return slices.Clip(out)
}
