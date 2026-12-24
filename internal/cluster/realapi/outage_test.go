//go:build realapi && linux

package realapi_test

import (
	"context"
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/realapi"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
)

func (a *app) make(name string) {
	a.t.Helper()
	_, err := a.kube.CoreV1().ConfigMaps("default").Create(a.ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name}}, metav1.CreateOptions{})
	must(a.t, err)
}

// create makes a ConfigMap through klados.
func (a *app) create(name string) (map[string]any, error) {
	return a.Resource.CreateResource(a.id, "core.v1.configmaps", "default", map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": name}})
}

// read gets a ConfigMap as the frontends ask for one.
func (a *app) read(name string) (map[string]any, error) {
	return services.Ask(a.ctx, a.App, cluster.Request{Context: a.id}, func(ctx context.Context, id string) (map[string]any, error) {
		return a.Resource.For(ctx).GetResourceRaw(id, "core.v1.configmaps", "default", name)
	})
}

// open starts klados on an API server of the test's own, with a list open.
func open(t *testing.T) (*app, realtime.View) {
	t.Helper()
	api, err := realapi.New(t.TempDir())
	must(t, err)
	must(t, api.Start(context.Background()))
	t.Cleanup(api.Stop)
	a := klados(t, api, realapi.Admin)
	a.awaitDiscovery()
	v := a.view(realtime.Query{Scope: realtime.Scope{GVR: "core.v1.configmaps", Namespaces: []string{"default"}}})
	a.eventually("the list", func() bool { return v.Status().State == realtime.StateLive })
	return a, v
}

func (a *app) shown(v realtime.View, name string) {
	a.t.Helper()
	start := time.Now()
	a.eventually(name+" in the list", func() bool { return rows(v)[name] != nil && v.Status().State == realtime.StateLive })
	a.t.Logf("%s shown after %s", name, time.Since(start).Round(time.Millisecond))
}

// Without etcd the API server answers from its cache what it can, and klados
// shows what it has. It goes on with etcd, also with one that knows nothing of
// before.
func TestEtcdGoes(t *testing.T) {
	a, v := open(t)
	a.make("before")
	a.shown(v, "before")
	a.api.StopEtcd()
	start := time.Now()
	_, err := a.create("without-etcd")
	t.Logf("a write without etcd failed after %s: %v", time.Since(start).Round(time.Second), err)
	testza.AssertNotNil(t, err)
	testza.AssertNotNil(t, rows(v)["before"])
	must(t, a.api.StartEtcd())
	a.eventually("a write", func() bool { _, err := a.create("with-etcd"); return err == nil })
	a.shown(v, "with-etcd")

	for i := range 500 {
		_, err := a.kube.CoreV1().ConfigMaps("default").Patch(a.ctx, "before", types.MergePatchType, fmt.Appendf(nil, `{"data":{"i":"%d"}}`, i), metav1.PatchOptions{})
		must(t, err)
	}
	a.api.Stop()
	a.eventually("the word of the outage", func() bool { s, _ := a.state(); return s == cluster.StatusError })
	must(t, a.api.Forget())
	must(t, a.api.Start(context.Background()))
	a.make("restored")
	a.shown(v, "restored")
	a.eventually("what was before to go", func() bool { return rows(v)["before"] == nil })
}

// The API server goes and comes back in the ways it can, under a list that is
// open, and the list goes on.
func TestOutages(t *testing.T) {
	a, v := open(t)
	api := a.api
	shown := func(name string) { t.Helper(); a.shown(v, name) }
	a.make("before")
	shown("before")

	for i, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		api.StopAPI(sig)
		start := time.Now()
		a.eventually("the word of the outage", func() bool { s, _ := a.state(); return s == cluster.StatusError })
		_, p := a.state()
		t.Logf("%s noticed after %s: %+v", sig, time.Since(start).Round(time.Millisecond), p)
		_, err := a.read("before")
		if _, down := cluster.Unavailable(err); !down {
			t.Errorf("a read during the outage: %v", err)
		}
		testza.AssertNotNil(t, rows(v)["before"])
		must(t, api.StartAPI(context.Background()))
		start = time.Now()
		a.eventually("the return", func() bool { s, _ := a.state(); return s == cluster.StatusConnected })
		t.Logf("back after %s", time.Since(start).Round(time.Millisecond))
		a.make(fmt.Sprint("after-", i))
		shown(fmt.Sprint("after-", i))
	}

	must(t, api.RotateCA())
	api.StopAPI(syscall.SIGKILL)
	must(t, api.StartAPI(context.Background()))
	a.eventually("the word of the certificate", func() bool {
		s, p := a.state()
		return s == cluster.StatusError && p != nil && strings.Contains(p.Message, "certificate")
	})
	_, p := a.state()
	t.Logf("another authority: %+v", p)
	must(t, api.WriteKubeconfig())
	start := time.Now()
	a.eventually("the return", func() bool { s, _ := a.state(); return s == cluster.StatusConnected })
	t.Logf("back after %s", time.Since(start).Round(time.Millisecond))
	_, err := a.create("rotated")
	must(t, err)
	shown("rotated")
}
