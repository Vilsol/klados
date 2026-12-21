package helm

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"helm.sh/helm/v4/pkg/release/common"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/kubernetes/scheme"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
)

// secretAPI stores the release secrets of one namespace.
type secretAPI struct {
	mu      sync.Mutex
	secrets map[string]corev1.Secret
	created bool
	// afterCreate runs once, in the first read after a revision was created.
	afterCreate func()
	log         []string
}

func (a *secretAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(code int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}
	const base = "/api/v1/namespaces/default/secrets"
	a.mu.Lock()
	if r.URL.Path != "/version" {
		a.log = append(a.log, r.Method+" "+r.URL.Path)
	}
	var hook func()
	if a.created && r.Method == http.MethodGet && r.URL.Path != "/version" {
		hook, a.afterCreate = a.afterCreate, nil
	}
	defer a.mu.Unlock()
	if hook != nil {
		hook()
	}
	name := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, base), "/")
	switch {
	case r.URL.Path == "/version":
		reply(200, map[string]any{"gitVersion": "v1.35.0", "major": "1", "minor": "35"})
	case !strings.HasPrefix(r.URL.Path, base):
		reply(404, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "NotFound", "code": 404})
	case r.Method == http.MethodPost, r.Method == http.MethodPut:
		b, _ := io.ReadAll(r.Body)
		var s corev1.Secret
		if _, _, err := scheme.Codecs.UniversalDeserializer().Decode(b, nil, &s); err != nil {
			reply(400, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "message": err.Error(), "code": 400})
			return
		}
		s.Kind, s.APIVersion = "Secret", "v1"
		a.secrets[s.Name] = s
		a.created = a.created || r.Method == http.MethodPost
		reply(200, s)
	case name == "":
		list := map[string]any{"kind": "SecretList", "apiVersion": "v1", "metadata": map[string]any{}}
		items := []corev1.Secret{}
	next:
		for _, s := range a.secrets {
			for _, want := range strings.Split(r.URL.Query().Get("labelSelector"), ",") {
				if k, v, ok := strings.Cut(want, "="); ok && s.Labels[k] != v {
					continue next
				}
			}
			items = append(items, s)
		}
		list["items"] = items
		reply(200, list)
	default:
		s, ok := a.secrets[name]
		if !ok {
			reply(404, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "NotFound", "code": 404})
			return
		}
		reply(200, s)
	}
}

// The network goes silent in the middle of a rollback, after the new revision
// was stored, and comes back. Helm makes its calls with contexts of its own;
// the rollback goes on where it was, and the release does not stay locked in
// pending-rollback.
func TestRollback_ContinuesAfterAnOutage(t *testing.T) {
	api := &secretAPI{secrets: map[string]corev1.Secret{}}
	for rev, st := range map[int]common.Status{1: common.StatusSuperseded, 2: common.StatusDeployed} {
		s := makeReleaseSecret(t, "app", "default", rev, st, nil, "")
		s.Kind, s.APIVersion = "Secret", "v1"
		s.Labels["status"] = st.String()
		api.secrets[s.Name] = s
	}
	outage := clustertest.Serve(t, api)
	silent := make(chan struct{})
	api.afterCreate = func() { outage.Silence(); close(silent) }
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{token: t0ken}", map[string]string{"prod": outage.URL()}))
	mgr := cluster.NewManager(func(string, any) {}, nil, context.Background())
	mgr.QuickMonitorForTest()
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	defer func() { _ = mgr.DisconnectAll() }()
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(context.Background(), id))

	actions := NewActions(NewClientCache(), func(ctx context.Context, c, ns string) (genericclioptions.RESTClientGetter, error) {
		cfg, loader, err := mgr.ResolvedClient(ctx, c, ns)
		return NewRESTClientGetter(cfg, loader), err
	}, slog.DiscardHandler, nil)
	answered, done := make(chan error, 1), make(chan error, 1)
	go func() {
		answered <- mgr.Serve(context.Background(), cluster.Request{Context: id, Write: "rolling back a Helm release"}, func(ctx context.Context) error {
			err := actions.Rollback(ctx, id, "default", "app", 1, RollbackOpts{Timeout: 5 * time.Minute})
			done <- err
			return err
		})
	}()
	<-silent
	testza.AssertContains(t, (<-answered).Error(), "rolling back a Helm release was already sent and may still take effect")
	select {
	case err := <-done:
		t.Fatalf("the outage ended the rollback: %v", err)
	case <-time.After(time.Second):
	}
	outage.Restore()
	testza.AssertNoError(t, <-done)
	api.mu.Lock()
	defer api.mu.Unlock()
	testza.AssertEqual(t, "deployed", api.secrets["sh.helm.release.v1.app.v3"].Labels["status"])
}
