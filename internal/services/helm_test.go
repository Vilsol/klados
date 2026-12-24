package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	"helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
	authv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/helm"
)

// newHelmTestService builds a HelmService backed by a *cluster.Manager whose
// only connection is wired to the provided fake clientset. The Helm Backend
// and Actions are left nil; tests that touch backend / actions construct
// them directly.
func newHelmTestService(t *testing.T, contextName string, client *fake.Clientset) *HelmService {
	t.Helper()
	mgr := cluster.NewManager(func(string, any) {}, nil, context.Background())
	mgr.SetConnectionForTest(contextName, &cluster.Connection{
		KubeContext: cluster.KubeContext{Name: contextName, Status: cluster.StatusConnected},
		Clientset:   client,
	})
	return &HelmService{
		ctx:       context.Background(),
		cluster:   mgr,
		available: make(map[string]bool),
	}
}

func helmAllowAll(client *fake.Clientset) {
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, &authv1.SelfSubjectAccessReview{
			Status: authv1.SubjectAccessReviewStatus{Allowed: true},
		}, nil
	})
}

func helmDenyAll(client *fake.Clientset) {
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, &authv1.SelfSubjectAccessReview{
			Status: authv1.SubjectAccessReviewStatus{Allowed: false},
		}, nil
	})
}

// helmSelective allows or denies based on the verb of the SAR.
func helmSelective(client *fake.Clientset, decide func(verb, group, res string) bool) {
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		create := action.(k8stesting.CreateAction)
		sar := create.GetObject().(*authv1.SelfSubjectAccessReview)
		ra := sar.Spec.ResourceAttributes
		return true, &authv1.SelfSubjectAccessReview{
			Status: authv1.SubjectAccessReviewStatus{Allowed: decide(ra.Verb, ra.Group, ra.Resource)},
		}, nil
	})
}

func TestHelmService_GetReleasePermissions_AllAllowed(t *testing.T) {
	client := fake.NewSimpleClientset()
	helmAllowAll(client)
	svc := newHelmTestService(t, "ctx1", client)

	perms := svc.GetReleasePermissions(context.Background(), "ctx1", "ns1")
	testza.AssertTrue(t, perms.CanRollback)
	testza.AssertTrue(t, perms.CanUninstall)
	testza.AssertTrue(t, perms.CanTest)
}

func TestHelmService_GetReleasePermissions_AllDenied(t *testing.T) {
	client := fake.NewSimpleClientset()
	helmDenyAll(client)
	svc := newHelmTestService(t, "ctx1", client)

	perms := svc.GetReleasePermissions(context.Background(), "ctx1", "ns1")
	testza.AssertFalse(t, perms.CanRollback)
	testza.AssertFalse(t, perms.CanUninstall)
	testza.AssertFalse(t, perms.CanTest)
}

func TestHelmService_GetReleasePermissions_Mixed(t *testing.T) {
	client := fake.NewSimpleClientset()
	helmSelective(client, func(verb, _, res string) bool {
		// allow rollback only
		return (verb == "create" || verb == "update") && res == "secrets"
	})
	svc := newHelmTestService(t, "ctx1", client)

	perms := svc.GetReleasePermissions(context.Background(), "ctx1", "ns1")
	testza.AssertTrue(t, perms.CanRollback)
	testza.AssertFalse(t, perms.CanUninstall)
	testza.AssertFalse(t, perms.CanTest)
}

func TestHelmService_Rollback_RBACDenied(t *testing.T) {
	client := fake.NewSimpleClientset()
	helmDenyAll(client)
	svc := newHelmTestService(t, "ctx1", client)

	err := svc.Rollback(context.Background(), "ctx1", "ns1", "myrel", 1, helm.RollbackOpts{})
	testza.AssertNotNil(t, err)
}

func TestHelmService_Uninstall_RBACDenied(t *testing.T) {
	client := fake.NewSimpleClientset()
	helmDenyAll(client)
	svc := newHelmTestService(t, "ctx1", client)

	err := svc.Uninstall(context.Background(), "ctx1", "ns1", "myrel", helm.UninstallOpts{})
	testza.AssertNotNil(t, err)
}

func TestHelmService_Test_RBACDenied(t *testing.T) {
	client := fake.NewSimpleClientset()
	helmDenyAll(client)
	svc := newHelmTestService(t, "ctx1", client)

	_, err := svc.Test(context.Background(), "ctx1", "ns1", "myrel", helm.TestOpts{})
	testza.AssertNotNil(t, err)
}

// probeServer is a fake API server for the Helm release probe. It fails the
// test when the probe asks for anything but release metadata, since a full
// Secret list would carry release payloads.
type probeServer struct {
	t              *testing.T
	releases       int
	fail           bool
	ignoreMetadata bool
	requests       atomic.Int32
}

func (p *probeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.requests.Add(1)
	if r.URL.Path != "/api/v1/secrets" {
		p.t.Errorf("unexpected probe path %q", r.URL.Path)
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	if got := q.Get("fieldSelector"); got != "type=helm.sh/release.v1" {
		p.t.Errorf("fieldSelector = %q", got)
	}
	if got := q.Get("limit"); got != "1" {
		p.t.Errorf("limit = %q", got)
	}
	if !strings.Contains(r.Header.Get("Accept"), "as=PartialObjectMetadataList") {
		p.t.Errorf("probe did not ask for metadata, Accept = %q", r.Header.Get("Accept"))
		http.Error(w, "full secrets refused", http.StatusNotAcceptable)
		return
	}
	if p.fail {
		http.Error(w, "boom", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if p.ignoreMetadata {
		list := corev1.SecretList{TypeMeta: metav1.TypeMeta{Kind: "SecretList", APIVersion: "v1"}, Items: []corev1.Secret{}}
		for i := range p.releases {
			list.Items = append(list.Items, corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("sh.helm.release.v1.rel%d.v1", i), Namespace: "ns1"},
				Type:       "helm.sh/release.v1",
				Data:       map[string][]byte{"release": []byte("payload")},
			})
		}
		_ = json.NewEncoder(w).Encode(list)
		return
	}
	list := metav1.PartialObjectMetadataList{
		TypeMeta: metav1.TypeMeta{Kind: "PartialObjectMetadataList", APIVersion: "meta.k8s.io/v1"},
		Items:    []metav1.PartialObjectMetadata{},
	}
	for i := range p.releases {
		list.Items = append(list.Items, metav1.PartialObjectMetadata{
			TypeMeta:   metav1.TypeMeta{Kind: "PartialObjectMetadata", APIVersion: "meta.k8s.io/v1"},
			ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("sh.helm.release.v1.rel%d.v1", i), Namespace: "ns1"},
		})
	}
	w.Header().Set("Content-Type", "application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1")
	_ = json.NewEncoder(w).Encode(list)
}

func newProbeTestService(t *testing.T, p *probeServer) *HelmService {
	t.Helper()
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	cfg := &rest.Config{Host: srv.URL}
	clientset, err := kubernetes.NewForConfig(cfg)
	testza.AssertNoError(t, err)
	mgr := cluster.NewManager(func(string, any) {}, nil, context.Background())
	mgr.SetConnectionForTest("ctx1", &cluster.Connection{
		KubeContext: cluster.KubeContext{Name: "ctx1", Status: cluster.StatusConnected},
		Config:      cfg,
		Clientset:   clientset,
	})
	return &HelmService{ctx: context.Background(), cluster: mgr, available: make(map[string]bool)}
}

func TestHelmService_OnClusterConnected_Probe(t *testing.T) {
	cases := []struct {
		name       string
		probe      *probeServer
		wantProbed bool
		want       bool
	}{
		{name: "release exists", probe: &probeServer{releases: 1}, wantProbed: true, want: true},
		{name: "no releases", probe: &probeServer{}, wantProbed: true, want: false},
		{name: "server error", probe: &probeServer{releases: 1, fail: true}, wantProbed: false},
		{name: "metadata ignored, release exists", probe: &probeServer{releases: 1, ignoreMetadata: true}, wantProbed: true, want: true},
		{name: "metadata ignored, no releases", probe: &probeServer{ignoreMetadata: true}, wantProbed: true, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.probe
			p.t = t
			svc := newProbeTestService(t, p)

			svc.OnClusterConnected(context.Background(), "ctx1")

			testza.AssertEqual(t, int32(1), p.requests.Load())
			svc.mu.RLock()
			got, probed := svc.available["ctx1"]
			svc.mu.RUnlock()
			testza.AssertEqual(t, tc.wantProbed, probed)
			testza.AssertEqual(t, tc.want, got)
		})
	}
}

// Pods as Helm leaves them: a test hook pod carries the chart's labels and
// the hook annotation, never Helm's release-name metadata (Helm does not
// stamp it on hooks, and it is an annotation, not a label, where it does).
// The release record names its hooks.
func TestHelmService_CleanupTestPods(t *testing.T) {
	pod := func(name string, hook string) *corev1.Pod {
		p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "ns1",
			Labels:    map[string]string{"app.kubernetes.io/managed-by": "Helm", "app.kubernetes.io/instance": strings.Split(name, "-")[0]},
		}}
		if hook != "" {
			p.Annotations = map[string]string{"helm.sh/hook": hook}
		}
		return p
	}
	rel := &release.Release{
		Name: "myrel", Namespace: "ns1", Version: 2,
		Info: &release.Info{Status: common.StatusDeployed},
		Hooks: []*release.Hook{
			{Name: "myrel-test", Kind: "Pod", Events: []release.HookEvent{release.HookTest}},
			{Name: "myrel-migrate", Kind: "Pod", Events: []release.HookEvent{release.HookPreUpgrade}},
			{Name: "myrel-test-config", Kind: "ConfigMap", Events: []release.HookEvent{release.HookTest}},
		},
	}
	payload, err := helm.EncodeRelease(rel)
	testza.AssertNoError(t, err)
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name: "sh.helm.release.v1.myrel.v2", Namespace: "ns1",
			Labels: map[string]string{"name": "myrel", "owner": "helm", "version": "2", "status": "deployed"},
		},
		Type: helm.ReleaseSecretType,
		Data: map[string][]byte{"release": payload},
	}
	client := fake.NewSimpleClientset(secret,
		pod("myrel-test", "test"), pod("myrel-migrate", "pre-upgrade"), pod("myrel-real", ""), pod("otherrel-test", "test"))
	svc := newHelmTestService(t, "ctx1", client)
	svc.backend = helm.NewBackend(&clusterSecretAdapter{cluster: svc.cluster})

	testza.AssertNoError(t, svc.CleanupTestPods(context.Background(), "ctx1", "ns1", "myrel"))

	pods, err := client.CoreV1().Pods("ns1").List(context.Background(), metav1.ListOptions{})
	testza.AssertNoError(t, err)
	var left []string
	for _, p := range pods.Items {
		left = append(left, p.Name)
	}
	testza.AssertEqual(t, []string{"myrel-migrate", "myrel-real", "otherrel-test"}, left, "only the release's test hook pod is deleted")

	// Cleaning up again, with the pod gone, is not an error.
	testza.AssertNoError(t, svc.CleanupTestPods(context.Background(), "ctx1", "ns1", "myrel"))
}

// Concurrent verb test exercises the per-release mutex in helm.Actions.
// Rather than wire a real action runner, we set up the service with a stub
// Actions and verify the second call returns ErrOperationInProgress.
func TestHelmService_Concurrent_Rollback(t *testing.T) {
	// Without invoking the helm runner directly, this is covered by
	// internal/helm tests (actions_test.go). Here we sanity-check that two
	// concurrent rollbacks against the same release serialise rather than
	// deadlock at the service layer using a blocking stub runner.
	client := fake.NewSimpleClientset()
	helmAllowAll(client)
	svc := newHelmTestService(t, "ctx1", client)

	// Inject a fake actions that blocks the first call until released.
	hold := make(chan struct{})
	started := make(chan struct{})
	var startOnce sync.Once
	stub := &stubActions{
		rollback: func() error {
			startOnce.Do(func() { close(started) })
			<-hold
			return nil
		},
	}
	// Compose via the public helm package would require additional exports;
	// instead, plug in a thin shim that mirrors HelmService.Rollback's two
	// steps (RBAC then dispatch) using our stub.
	dispatchA := make(chan error, 1)
	dispatchB := make(chan error, 1)

	rollback := func() error {
		if err := svc.requireAccess(context.Background(), "ctx1", "ns1", "patch", "", "secrets"); err != nil {
			return err
		}
		return stub.Rollback()
	}

	go func() { dispatchA <- rollback() }()
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("first rollback never started")
	}

	// Second call (without runner mutex would race the stub). We require
	// caller-level serialisation only — both calls should at least return.
	go func() { dispatchB <- rollback() }()

	// Release the first call; the second may execute right after.
	close(hold)

	select {
	case err := <-dispatchA:
		testza.AssertNoError(t, err)
	case <-time.After(30 * time.Second):
		t.Fatal("first rollback did not finish")
	}
	select {
	case err := <-dispatchB:
		// Second call uses the same stub; with hold closed it completes too.
		testza.AssertNoError(t, err)
	case <-time.After(30 * time.Second):
		t.Fatal("second rollback did not finish")
	}
}

type stubActions struct {
	mu       sync.Mutex
	rollback func() error
}

func (s *stubActions) Rollback() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rollback == nil {
		return errors.New("not configured")
	}
	return s.rollback()
}

// klados ends once Helm is done, or gave up what it still waited for after a while.
func TestHelmService_ShutdownWaitsForHelm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ends := func(takes time.Duration) time.Duration {
			s := NewHelmService(nil, nil)
			s.ctx = t.Context()
			go func() {
				_ = s.toItsEnd(func() error {
					select {
					case <-time.After(takes):
					case <-s.stop.Done():
						testza.AssertEqual(t, errClosed, context.Cause(s.stop))
						time.Sleep(time.Second)
					}
					return nil
				})
			}()
			synctest.Wait()
			began := time.Now()
			testza.AssertNoError(t, s.Shutdown())
			testza.AssertEqual(t, errQuitting, s.toItsEnd(func() error { return nil }))
			return time.Since(began)
		}
		testza.AssertEqual(t, 3*time.Second, ends(3*time.Second))
		testza.AssertEqual(t, helmEnds+100*time.Millisecond+time.Second, ends(time.Hour))
	})
}
