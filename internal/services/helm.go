package services

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	"helm.sh/helm/v4/pkg/release/common"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/metadata"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/resource"
)

// HelmService exposes Helm verbs and lazy detail-tab fetches over Wails RPC.
// It owns the Helm backend, actions wrapper, and per-release SAR-gated calls.
type HelmService struct {
	ctx     context.Context
	cluster *cluster.Manager
	backend *helm.Backend
	actions *helm.Actions
	clients *helm.ClientCache
	descReg *resource.Registry
	engine  *resource.ResourceEngine

	appService  *AppService
	resourceSvc *ResourceService

	mu        sync.RWMutex
	available map[string]bool // contextName -> probe result (helm secrets detected)
}

// NewHelmService constructs the service. Wiring of cluster manager / resource
// registry / engine happens in ServiceStartup via the injected
// AppService + ResourceService (their own ServiceStartup is guaranteed to
// have populated those references by the time ours runs).
func NewHelmService(appSvc *AppService, resSvc *ResourceService) *HelmService {
	return &HelmService{
		appService:  appSvc,
		resourceSvc: resSvc,
		available:   make(map[string]bool),
	}
}

func (s *HelmService) Startup(ctx context.Context) error {
	s.ctx = ctx
	if s.appService == nil {
		return fmt.Errorf("helm service: app service not wired")
	}
	if s.resourceSvc == nil {
		return fmt.Errorf("helm service: resource service not wired")
	}
	s.cluster = s.appService.ClusterManager()
	if s.cluster == nil {
		return fmt.Errorf("helm service: cluster manager not available")
	}

	lister := &clusterSecretAdapter{cluster: s.cluster}
	s.clients = helm.NewClientCache()
	// A reconnect can carry new credentials or another file's definitions.
	s.cluster.OnDisconnect(s.clients.Evict)
	s.backend = helm.NewBackend(s.clients, lister)
	s.actions = helm.NewActions(s.clients, s.getterFor, slog.Default().Handler(), lister)

	s.descReg = s.resourceSvc.Registry()
	s.engine = s.resourceSvc.Engine()

	if s.engine != nil {
		s.engine.RegisterVirtual(helm.VirtualGVR, s.backend)
	}
	return nil
}

func (s *HelmService) Shutdown() error { return nil }

// Backend returns the Helm Backend. Exposed for wiring/tests.
//
//wails:ignore
func (s *HelmService) Backend() *helm.Backend { return s.backend }

// OnClusterConnected is called by ClusterService after a successful connect.
// It probes for the existence of any helm release Secret in the cluster and
// records the result for downstream UI gating. Runs asynchronously.
//
//wails:ignore
func (s *HelmService) OnClusterConnected(ctx context.Context, contextName string) {
	if s.cluster == nil {
		return
	}
	conn, err := s.cluster.GetConnection(contextName)
	if err != nil {
		return
	}
	// Metadata-only: a full list would download a release payload just to
	// learn whether one exists.
	client, err := metadata.NewForConfig(conn.Config)
	if err != nil {
		slox.Debug(s.ctx, "helm: probe failed", "context", contextName, "error", err)
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, err := client.Resource(corev1.SchemeGroupVersion.WithResource("secrets")).List(probeCtx, metav1.ListOptions{
		FieldSelector: "type=" + helm.ReleaseSecretType,
		Limit:         1,
	})
	if err != nil {
		slox.Debug(s.ctx, "helm: probe failed", "context", contextName, "error", err)
		return
	}
	hasReleases := len(list.Items) > 0
	s.mu.Lock()
	s.available[contextName] = hasReleases
	s.mu.Unlock()
	if s.descReg != nil {
		s.descReg.SetAvailable(helm.VirtualGVR, true)
	}
}

// helmName is a release.
type helmName struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// failed are the releases whose latest revision failed. It reads the
// labels of their Secrets, and none of the releases.
func (s *HelmService) failed(ctx context.Context, contextName string) ([]helmName, error) {
	conn, err := s.cluster.GetConnection(contextName)
	if err != nil {
		return nil, err
	}
	client, err := metadata.NewForConfig(conn.Config)
	if err != nil {
		return nil, err
	}
	latest := map[helmName]metav1.PartialObjectMetadata{}
	version := func(o metav1.PartialObjectMetadata) int {
		n, _ := strconv.Atoi(o.Labels["version"])
		return n
	}
	look := func(selector string, wanted bool) error {
		list, err := client.Resource(corev1.SchemeGroupVersion.WithResource("secrets")).List(ctx, metav1.ListOptions{LabelSelector: "owner=helm," + selector, ResourceVersion: "0"})
		if err != nil {
			return err
		}
		for _, o := range list.Items {
			key := helmName{o.Namespace, o.Labels["name"]}
			if was, known := latest[key]; !known && wanted || known && version(o) > version(was) {
				latest[key] = o
			}
		}
		return nil
	}
	if err := look("status="+common.StatusFailed.String(), true); err != nil {
		return nil, err
	}
	// Whether a newer revision did better.
	names := []string{}
	for key := range latest {
		names = append(names, key.Name)
	}
	slices.Sort(names)
	for some := range slices.Chunk(slices.Compact(names), 50) {
		if err := look("name in ("+strings.Join(some, ",")+")", false); err != nil {
			return nil, err
		}
	}
	out := []helmName{}
	for key, o := range latest {
		if o.Labels["status"] == common.StatusFailed.String() {
			out = append(out, key)
		}
	}
	slices.SortFunc(out, func(a, b helmName) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Namespace, b.Namespace))
	})
	return out, nil
}

// HasReleases returns the cached probe result for a context. Returns false if
// the context has not been probed.
//
//wails:ignore
func (s *HelmService) HasReleases(contextName string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.available[contextName]
}

// ---- RPC option types -------------------------------------------------------

type HelmRollbackOpts struct {
	Wait         bool `json:"wait"`
	Timeout      int  `json:"timeout"`
	DisableHooks bool `json:"disableHooks"`
}

type HelmUninstallOpts struct {
	Wait         bool `json:"wait"`
	Timeout      int  `json:"timeout"`
	DisableHooks bool `json:"disableHooks"`
	KeepHistory  bool `json:"keepHistory"`
}

type HelmTestOpts struct {
	Timeout int      `json:"timeout"`
	Filters []string `json:"filters,omitempty"`
	// Stop ends the wait for the tests, nil for never.
	Stop context.Context `json:"-"`
}

type HelmPermissions struct {
	CanRollback    bool `json:"canRollback"`
	CanUninstall   bool `json:"canUninstall"`
	CanTest        bool `json:"canTest"`
	CanForceDelete bool `json:"canForceDelete"`
}

// ---- Verb RPCs --------------------------------------------------------------

// write runs fn, which changes the context's cluster, through
// AppService.Serve.
func (s *HelmService) write(ctx context.Context, ref, action string, fn func(ctx context.Context, id string) error) error {
	return s.appService.Serve(ctx, cluster.Request{Context: ref, Write: action}, fn)
}

// wholeAction is the context of one Helm action: once it was let through, it
// goes on when its cluster turns read-only. Stopped between its steps, it
// would leave the release half changed.
func wholeAction(ctx context.Context) context.Context { return cluster.Writing(ctx, nil) }

// rollbackVerbs are what a rollback does with the release's Secrets: it writes a
// new revision, and then how that and the one before it ended.
var rollbackVerbs = []string{"create", "update"}

func (s *HelmService) Rollback(ctx context.Context, contextName, namespace, releaseName string, revision int, opts HelmRollbackOpts) error {
	return s.write(ctx, contextName, "rolling back a Helm release", func(ctx context.Context, id string) error {
		for _, verb := range rollbackVerbs {
			if err := s.requireAccess(ctx, id, namespace, verb, "", "secrets"); err != nil {
				return err
			}
		}
		return s.actions.Rollback(wholeAction(ctx), id, namespace, releaseName, revision, helm.RollbackOpts{
			Wait:         opts.Wait,
			Timeout:      time.Duration(opts.Timeout) * time.Second,
			DisableHooks: opts.DisableHooks,
		})
	})
}

func (s *HelmService) Uninstall(ctx context.Context, contextName, namespace, releaseName string, opts HelmUninstallOpts) error {
	return s.write(ctx, contextName, "uninstalling a Helm release", func(ctx context.Context, id string) error {
		if err := s.requireAccess(ctx, id, namespace, "delete", "", "secrets"); err != nil {
			return err
		}
		return s.actions.Uninstall(wholeAction(ctx), id, namespace, releaseName, helm.UninstallOpts{
			Wait:         opts.Wait,
			Timeout:      time.Duration(opts.Timeout) * time.Second,
			DisableHooks: opts.DisableHooks,
			KeepHistory:  opts.KeepHistory,
		})
	})
}

func (s *HelmService) Test(ctx context.Context, contextName, namespace, releaseName string, opts HelmTestOpts) (helm.TestResult, error) {
	return Ask(ctx, s.appService, cluster.Request{Context: contextName, Write: "running Helm tests"}, func(ctx context.Context, id string) (helm.TestResult, error) {
		if err := s.requireAccess(ctx, id, namespace, "create", "", "pods"); err != nil {
			return helm.TestResult{}, err
		}
		return s.actions.Test(wholeAction(ctx), id, namespace, releaseName, helm.TestOpts{
			Timeout: time.Duration(opts.Timeout) * time.Second,
			Filters: opts.Filters,
			Stop:    opts.Stop,
		})
	})
}

func (s *HelmService) ForceDeleteReleaseSecret(ctx context.Context, contextName, namespace, releaseName string, revision int) error {
	return s.write(ctx, contextName, "deleting a Helm release secret", func(ctx context.Context, id string) error {
		if err := s.requireAccess(ctx, id, namespace, "delete", "", "secrets"); err != nil {
			return err
		}
		return s.actions.ForceDeleteReleaseSecret(ctx, id, namespace, releaseName, revision)
	})
}

// ---- Lazy detail-tab fetches ------------------------------------------------

func (s *HelmService) GetValues(ctx context.Context, contextName, namespace, releaseName string, computed bool, revision int) (string, error) {
	return s.backend.GetValues(ctx, contextName, namespace, releaseName, computed, revision)
}

func (s *HelmService) GetManifest(ctx context.Context, contextName, namespace, releaseName string, revision int) (string, error) {
	return s.backend.GetManifest(ctx, contextName, namespace, releaseName, revision)
}

func (s *HelmService) GetHistory(ctx context.Context, contextName, namespace, releaseName string) ([]helm.Revision, error) {
	return s.backend.GetHistory(ctx, contextName, namespace, releaseName)
}

func (s *HelmService) GetNotes(ctx context.Context, contextName, namespace, releaseName string, revision int) (string, error) {
	return s.backend.GetNotes(ctx, contextName, namespace, releaseName, revision)
}

func (s *HelmService) GetHooks(ctx context.Context, contextName, namespace, releaseName string, revision int) ([]helm.Hook, error) {
	return s.backend.GetHooks(ctx, contextName, namespace, releaseName, revision)
}

func (s *HelmService) GetOwnedResources(ctx context.Context, contextName, namespace, releaseName string, scanAll bool) ([]helm.OwnedRef, error) {
	getter := &engineResourceGetter{engine: s.engine, cluster: s.cluster, ctx: ctx}
	return s.backend.GetOwnedResources(ctx, contextName, namespace, releaseName, scanAll, getter)
}

func (s *HelmService) DiffRevisions(ctx context.Context, contextName, namespace, releaseName string, from, to int) (helm.RevisionDiff, error) {
	return s.backend.DiffRevisions(ctx, contextName, namespace, releaseName, from, to)
}

// GetReleasePermissions returns the per-verb RBAC allow flags for the
// (context, namespace, release) triple. Errors from individual SAR calls
// degrade gracefully: the specific verb is reported false but no error is
// surfaced to the caller.
func (s *HelmService) GetReleasePermissions(ctx context.Context, contextName, namespace, releaseName string) (HelmPermissions, error) {
	_ = releaseName // reserved for future per-release granularity; currently unused
	check := func(verb, group, res string) bool {
		ok, err := s.cluster.CheckAccess(ctx, contextName, namespace, verb, group, res)
		if err != nil {
			slox.Debug(s.ctx, "helm: SAR check failed", "verb", verb, "group", group, "resource", res, "error", err)
			return false
		}
		return ok
	}
	return HelmPermissions{
		CanRollback:    !slices.ContainsFunc(rollbackVerbs, func(verb string) bool { return !check(verb, "", "secrets") }),
		CanUninstall:   check("delete", "", "secrets"),
		CanTest:        check("create", "", "pods"),
		CanForceDelete: check("delete", "", "secrets"),
	}, nil
}

// CleanupTestPods deletes the test hook pods of the release's latest
// revision. Helm puts no release metadata on hooks, so the release record
// names them; a pod of that name is deleted only if it is a test hook.
func (s *HelmService) CleanupTestPods(ctx context.Context, contextName, namespace, releaseName string) error {
	return s.write(ctx, contextName, "deleting Helm test pods", func(ctx context.Context, id string) error {
		return s.cleanupTestPods(ctx, id, namespace, releaseName)
	})
}

func (s *HelmService) cleanupTestPods(ctx context.Context, contextName, namespace, releaseName string) error {
	conn, err := s.cluster.GetConnection(contextName)
	if err != nil {
		return err
	}
	hooks, err := s.backend.GetHooks(ctx, contextName, namespace, releaseName, 0)
	if err != nil {
		return err
	}
	var firstErr error
	for _, h := range hooks {
		if h.Kind != "Pod" || !slices.ContainsFunc(h.Events, isTestHook) {
			continue
		}
		p, getErr := conn.Clientset.CoreV1().Pods(namespace).Get(ctx, h.Name, metav1.GetOptions{})
		if k8serrors.IsNotFound(getErr) {
			continue
		}
		if getErr != nil {
			if firstErr == nil {
				firstErr = getErr
			}
			continue
		}
		if !isHelmTestPod(p) {
			continue
		}
		if delErr := conn.Clientset.CoreV1().Pods(namespace).Delete(ctx, p.Name, metav1.DeleteOptions{}); delErr != nil && !k8serrors.IsNotFound(delErr) {
			if firstErr == nil {
				firstErr = delErr
			}
		}
	}
	return firstErr
}

// ---- Internal helpers -------------------------------------------------------

func (s *HelmService) requireAccess(ctx context.Context, contextName, namespace, verb, group, resource string) error {
	allowed, err := s.cluster.CheckAccess(ctx, contextName, namespace, verb, group, resource)
	if err != nil {
		return fmt.Errorf("rbac check failed: %w", err)
	}
	if !allowed {
		return fmt.Errorf("denied: %s %s/%s in %s/%s", verb, group, resource, s.cluster.DisplayName(contextName), namespace)
	}
	return nil
}

// getterFor returns a Helm RESTClientGetter over the connection's resolved
// configuration: the same server, credentials, impersonation, exec plugin,
// proxy and TLS settings, and the context's namespace when namespace is
// empty. Helm's calls bring no context of ours, so the configuration carries
// ctx's marks to them (cluster.Manager.ResolvedClient).
func (s *HelmService) getterFor(ctx context.Context, contextName, namespace string) (genericclioptions.RESTClientGetter, error) {
	if s.cluster == nil {
		return nil, fmt.Errorf("helm: cluster manager not configured")
	}
	cfg, loader, err := s.cluster.ResolvedClient(ctx, contextName, namespace)
	if err != nil {
		return nil, err
	}
	return helm.NewRESTClientGetter(cfg, loader), nil
}

// isTestHook reports whether a helm.sh/hook event runs on helm test
// (test-success and test-failure are Helm 2's spellings).
func isTestHook(event string) bool {
	return event == "test" || event == "test-success" || event == "test-failure"
}

func isHelmTestPod(p *corev1.Pod) bool {
	if v, ok := p.Annotations["helm.sh/hook"]; ok && slices.ContainsFunc(splitCSV(v), isTestHook) {
		return true
	}
	return isTestHook(p.Labels["helm.sh/hook"])
}

func splitCSV(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			tok := s[start:i]
			// Trim spaces.
			j := 0
			for j < len(tok) && (tok[j] == ' ' || tok[j] == '\t') {
				j++
			}
			k := len(tok)
			for k > j && (tok[k-1] == ' ' || tok[k-1] == '\t') {
				k--
			}
			if k > j {
				out = append(out, tok[j:k])
			}
			start = i + 1
		}
	}
	return out
}

// ---- Adapters between helm package and cluster.Manager ----------------------

// clusterSecretAdapter satisfies helm's secretLister and secretDeleter
// interfaces on top of cluster.Manager.
type clusterSecretAdapter struct {
	cluster *cluster.Manager
}

func (a *clusterSecretAdapter) ListSecrets(ctx context.Context, contextName, namespace, fieldSelector, labelSelector string) ([]corev1.Secret, string, error) {
	conn, err := a.cluster.GetConnection(contextName)
	if err != nil {
		return nil, "", err
	}
	list, err := conn.Clientset.CoreV1().Secrets(namespace).List(ctx, metav1.ListOptions{
		FieldSelector: fieldSelector,
		LabelSelector: labelSelector,
	})
	if err != nil {
		return nil, "", err
	}
	return list.Items, list.ResourceVersion, nil
}

func (a *clusterSecretAdapter) DeleteSecret(ctx context.Context, contextName, namespace, name string) error {
	conn, err := a.cluster.GetConnection(contextName)
	if err != nil {
		return err
	}
	return conn.Clientset.CoreV1().Secrets(namespace).Delete(ctx, name, metav1.DeleteOptions{})
}

// engineResourceGetter implements helm.resourceGetter on top of the resource
// engine for live existence / label-fallback scans.
type engineResourceGetter struct {
	engine  *resource.ResourceEngine
	cluster *cluster.Manager
	ctx     context.Context
}

func (g *engineResourceGetter) Exists(ctx context.Context, contextName, gvr, namespace, name string) (bool, error) {
	if g.engine == nil {
		return false, nil
	}
	_, err := g.engine.Get(ctx, contextName, gvr, namespace, name)
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (g *engineResourceGetter) ListByLabel(ctx context.Context, contextName, gvr, namespace, labelSelector string) ([]map[string]any, error) {
	conn, err := g.cluster.GetConnection(contextName)
	if err != nil {
		return nil, err
	}
	parsed, err := resource.ParseGVR(gvr)
	if err != nil {
		return nil, err
	}
	list, err := conn.Dynamic.Resource(parsed).Namespace(namespace).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, list.Items[i].Object)
	}
	return out, nil
}

func (g *engineResourceGetter) Kinds(contextName string) []helm.Kind {
	if g.cluster == nil {
		return nil
	}
	resources, err := g.cluster.DiscoverResources(contextName)
	if err != nil && len(resources) == 0 {
		return nil
	}
	if err != nil {
		slox.Warn(g.ctx, "using partial discovery results", "context", contextName, "error", err)
	}
	return kindsOf(resources)
}

func kindsOf(resources []cluster.APIResource) []helm.Kind {
	out := make([]helm.Kind, len(resources))
	for i, r := range resources {
		out[i] = helm.Kind{GVR: r.GVR, Kind: r.Kind, Namespaced: r.Namespaced}
	}
	return out
}
