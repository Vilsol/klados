package helm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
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

// A rollback is under way when the network goes silent for some 15 to 25
// seconds and comes back with every TCP connection intact (a VPN blip). With
// the gate, and without it (the way it was).
func TestReview_HelmRollbackThroughASilence(t *testing.T) {
	if os.Getenv("REVIEW_SLOW") == "" {
		t.Skip("REVIEW_SLOW=1 runs it (under a minute)")
	}
	const n = 4
	type rig struct {
		api    *secretAPI
		outage *clustertest.Outage
		silent chan struct{}
	}
	rigs := map[string]*rig{}
	urls := map[string]string{}
	for _, mode := range []string{"gated", "ungated"} {
		for i := range n {
			r := &rig{api: &secretAPI{secrets: map[string]corev1.Secret{}}, silent: make(chan struct{})}
			for rev, st := range map[int]common.Status{1: common.StatusSuperseded, 2: common.StatusDeployed} {
				s := makeReleaseSecret(t, "app", "default", rev, st, nil, "")
				s.Kind, s.APIVersion = "Secret", "v1"
				s.Labels["status"] = st.String()
				r.api.secrets[s.Name] = s
			}
			r.outage = clustertest.Serve(t, r.api)
			r.api.afterCreate = func() { r.outage.Silence(); close(r.silent) }
			name := fmt.Sprintf("%s-%d", mode, i)
			rigs[name], urls[name] = r, r.outage.URL()
		}
	}
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{token: t0ken}", urls))
	mgr := cluster.NewManager(func(string, any) {}, nil, context.Background())
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	defer func() { _ = mgr.DisconnectAll() }()

	var wg sync.WaitGroup
	var mu sync.Mutex
	got := map[string][]string{}
	for _, kc := range mgr.ListContexts() {
		wg.Go(func() {
			r, id := rigs[kc.Name], string(kc.ID)
			mode, num, _ := strings.Cut(kc.Name, "-")
			if err := mgr.Connect(context.Background(), id); err != nil {
				t.Error(err)
				return
			}
			actions := NewActions(NewClientCache(), func(c, ns string) (genericclioptions.RESTClientGetter, error) {
				cfg, loader, err := mgr.ResolvedClient(c, ns)
				if err == nil && mode == "ungated" {
					cfg.WrapTransport, cfg.RateLimiter = nil, nil
				}
				return NewRESTClientGetter(cfg, loader), err
			}, slog.DiscardHandler, nil)
			done := make(chan error, 1)
			go func() {
				done <- actions.Rollback(context.Background(), id, "default", "app", 1, RollbackOpts{Timeout: 5 * time.Minute})
			}()
			select {
			case <-r.silent:
			case err := <-done:
				t.Errorf("%s: ended before the silence: %v; %v", kc.Name, err, r.api.log)
				return
			case <-time.After(60 * time.Second):
				t.Errorf("%s: never got there", kc.Name)
				return
			}
			time.Sleep(15*time.Second + time.Duration(num[0]-'0')*2500*time.Millisecond)
			r.outage.Restore()
			err := <-done
			r.api.mu.Lock()
			status := r.api.secrets["sh.helm.release.v1.app.v3"].Labels["status"]
			r.api.mu.Unlock()
			mu.Lock()
			got[mode] = append(got[mode], fmt.Sprintf("revision 3 %s, err %v", status, err))
			mu.Unlock()
		})
	}
	wg.Wait()
	for mode, lines := range got {
		for _, l := range lines {
			t.Log(mode+":", l)
			testza.AssertContains(t, l, "revision 3 deployed")
		}
	}
}
