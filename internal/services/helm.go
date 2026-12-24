package services

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	"helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/metadata"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/resource"
)

// HelmService does the actions of Helm for the page of a release
// (pluginaction_helm.go), and has its list.
type HelmService struct {
	ctx     context.Context
	cluster *cluster.Manager
	backend *helm.Backend
	actions *helm.Actions
	descReg *resource.Registry
	engine  *resource.ResourceEngine

	appService  *AppService
	resourceSvc *ResourceService

	mu        sync.RWMutex
	available map[string]bool // contextName -> probe result (helm secrets detected)

	// ends is for the rollbacks and uninstalls in progress, begun under mu unless
	// quitting; stop ends what they wait for.
	ends     sync.WaitGroup
	quitting bool
	stop     context.Context
	stopWait context.CancelCauseFunc
}

// NewHelmService constructs the service. Wiring of cluster manager / resource
// registry / engine happens in ServiceStartup via the injected
// AppService + ResourceService (their own ServiceStartup is guaranteed to
// have populated those references by the time ours runs).
func NewHelmService(appSvc *AppService, resSvc *ResourceService) *HelmService {
	s := &HelmService{
		appService:  appSvc,
		resourceSvc: resSvc,
		available:   make(map[string]bool),
	}
	s.stop, s.stopWait = context.WithCancelCause(context.Background())
	return s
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
	s.backend = helm.NewBackend(lister)
	s.actions = helm.NewActions(s.getterFor, slog.Default().Handler())

	s.descReg = s.resourceSvc.Registry()
	s.engine = s.resourceSvc.Engine()

	if s.engine != nil {
		s.engine.RegisterVirtual(helm.VirtualGVR, s.backend)
	}
	return nil
}

const (
	// helmEnds is how long klados waits at its end for a rollback or an uninstall, and
	// helmStops how long after it told them to wait for nothing any more. With what
	// else ends, this fits into the 30 s that Kubernetes gives a pod.
	helmEnds  = 10 * time.Second
	helmStops = 5 * time.Second
)

var (
	errClosed = errors.New("klados was closed before Helm was done")
	errCutOff = errors.New("the connection to the cluster was closed before Helm was done")
)

// Shutdown lets Helm finish what it is in the middle of, and has it give up what it
// still waits for then, so that the release says that it failed.
func (s *HelmService) Shutdown() error {
	s.mu.Lock()
	s.quitting = true
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		s.ends.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-time.After(100 * time.Millisecond):
	}
	slox.Info(s.ctx, "waiting for Helm to finish", "at_most", helmEnds+helmStops)
	select {
	case <-done:
		return nil
	case <-time.After(helmEnds):
	}
	s.stopWait(errClosed)
	select {
	case <-done:
	case <-time.After(helmStops):
		slox.Warn(s.ctx, "klados ends in the middle of an action of Helm: its release stays as it is, pending or uninstalling")
	}
	return nil
}

// waitsFor ends with what Helm needs to see the end of an action on a context: klados,
// and the connection, on which Helm would go on asking in vain.
func (s *HelmService) waitsFor(id string) (stop context.Context, done func()) {
	stop, cancel := context.WithCancelCause(s.stop)
	forget := func() bool { return true }
	if conn, err := s.cluster.GetConnection(id); err == nil {
		forget = context.AfterFunc(conn.Context(), func() { cancel(errCutOff) })
	}
	return stop, func() { forget(); cancel(nil) }
}

// toItsEnd runs an action that klados does not end in the middle of.
func (s *HelmService) toItsEnd(action func() error) error {
	s.mu.Lock()
	if s.quitting {
		s.mu.Unlock()
		return errQuitting
	}
	s.ends.Add(1)
	s.mu.Unlock()
	defer s.ends.Done()
	return action()
}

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

type HelmPermissions struct {
	CanRollback  bool
	CanUninstall bool
	CanTest      bool
}

// ---- Actions ----------------------------------------------------------------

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

func (s *HelmService) Rollback(ctx context.Context, contextName, namespace, releaseName string, revision int, opts helm.RollbackOpts) error {
	return s.write(ctx, contextName, "rolling back a Helm release", func(ctx context.Context, id string) error {
		for _, verb := range rollbackVerbs {
			if err := s.requireAccess(ctx, id, namespace, verb, "", "secrets"); err != nil {
				return err
			}
		}
		// Helm refuses the whole rollback when it may not delete old revisions.
		opts.Prune, _ = s.cluster.CheckAccess(ctx, id, namespace, "delete", "", "secrets")
		var done func()
		opts.Stop, done = s.waitsFor(id)
		defer done()
		return s.toItsEnd(func() error {
			return s.actions.Rollback(wholeAction(ctx), id, namespace, releaseName, revision, opts)
		})
	})
}

// uninstallVerb is what an uninstall does with the release's Secrets. Helm says
// nothing when it cannot write there that the release is gone.
func uninstallVerb(keepHistory bool) string {
	if keepHistory {
		return "update"
	}
	return "delete"
}

func (s *HelmService) Uninstall(ctx context.Context, contextName, namespace, releaseName string, opts helm.UninstallOpts) error {
	return s.write(ctx, contextName, "uninstalling a Helm release", func(ctx context.Context, id string) error {
		if err := s.requireAccess(ctx, id, namespace, uninstallVerb(opts.KeepHistory), "", "secrets"); err != nil {
			return err
		}
		var done func()
		opts.Stop, done = s.waitsFor(id)
		defer done()
		return s.toItsEnd(func() error { return s.actions.Uninstall(wholeAction(ctx), id, namespace, releaseName, opts) })
	})
}

func (s *HelmService) Test(ctx context.Context, contextName, namespace, releaseName string, opts helm.TestOpts) (helm.TestResult, error) {
	return Ask(ctx, s.appService, cluster.Request{Context: contextName, Write: "running Helm tests"}, func(ctx context.Context, id string) (helm.TestResult, error) {
		if err := s.requireAccess(ctx, id, namespace, "create", "", "pods"); err != nil {
			return helm.TestResult{}, err
		}
		return s.actions.Test(wholeAction(ctx), id, namespace, releaseName, opts)
	})
}

// GetReleasePermissions returns the per-verb RBAC allow flags for the
// (context, namespace) pair. Errors from individual SAR calls
// degrade gracefully: the specific verb is reported false but no error is
// surfaced to the caller.
func (s *HelmService) GetReleasePermissions(ctx context.Context, contextName, namespace string) HelmPermissions {
	check := func(verb, group, res string) bool {
		ok, err := s.cluster.CheckAccess(ctx, contextName, namespace, verb, group, res)
		if err != nil {
			slox.Debug(s.ctx, "helm: SAR check failed", "verb", verb, "group", group, "resource", res, "error", err)
			return false
		}
		return ok
	}
	return HelmPermissions{
		CanRollback:  !slices.ContainsFunc(rollbackVerbs, func(verb string) bool { return !check(verb, "", "secrets") }),
		CanUninstall: check("delete", "", "secrets"),
		CanTest:      check("create", "", "pods"),
	}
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
	revs, _, err := s.backend.Revisions(ctx, contextName, namespace, releaseName, 0)
	if err != nil || len(revs) == 0 {
		return err
	}
	var firstErr error
	for _, h := range helm.HooksOf(revs[0], release.HookTest) {
		if h.Kind != "Pod" {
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

// clusterSecretAdapter satisfies helm's secretLister on top of cluster.Manager.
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

// helmObjects reads the objects of a release (helm.Getter).
type helmObjects struct {
	engine  *resource.ResourceEngine
	cluster *cluster.Manager
}

var errNotServed = errors.New("the cluster does not serve this kind")

func (g helmObjects) Get(ctx context.Context, contextName, gvr, namespace, name string) (map[string]any, error) {
	obj, err := g.engine.Get(ctx, contextName, gvr, namespace, name)
	switch {
	case k8serrors.IsNotFound(err) && g.serves(contextName, gvr):
		return nil, nil
	case k8serrors.IsNotFound(err):
		return nil, errNotServed
	}
	return obj, err
}

func (g helmObjects) serves(contextName, gvr string) bool {
	return slices.ContainsFunc(g.Kinds(contextName), func(k helm.Kind) bool { return k.GVR == gvr })
}

func (g helmObjects) ListByLabel(ctx context.Context, contextName, gvr, namespace, labelSelector string) ([]map[string]any, error) {
	if !g.serves(contextName, gvr) {
		return nil, nil
	}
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

func (g helmObjects) Kinds(contextName string) []helm.Kind {
	resources := g.cluster.KnownResources(contextName)
	if resources == nil {
		resources, _ = g.cluster.DiscoverResources(contextName) // some of them, with an error
	}
	out := make([]helm.Kind, len(resources))
	for i, r := range resources {
		out[i] = helm.Kind{GVR: r.GVR, Kind: r.Kind, Namespaced: r.Namespaced}
	}
	return out
}
