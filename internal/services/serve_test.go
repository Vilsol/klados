package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

// servedApp is an AppService connected to the cluster that api plays.
func servedApp(t *testing.T, api http.Handler) (*AppService, *clustertest.Outage, string) {
	t.Helper()
	outage := clustertest.Serve(t, api)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	cfg := config.DefaultConfig()
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
	mgr.QuickMonitorForTest()
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(context.Background(), id))
	t.Cleanup(func() { _ = mgr.DisconnectAll() })
	return &AppService{clusterMgr: mgr, config: cfg, ctx: context.Background()}, outage, id
}

func isDown(app *AppService, id string) func() bool {
	return func() bool {
		s, _ := app.clusterMgr.ConnectionState(id)
		return s == cluster.StatusError
	}
}

// The entry point of every frontend: a context that is not loaded, a write on
// a read-only cluster and a cluster that is down are refused before anything
// runs, each in its own way.
func TestServe_RefusesBeforeItStarts(t *testing.T) {
	app, outage, id := servedApp(t, &drainAPI{evictions: map[string]int{}})
	cfg := app.config

	ran := 0
	ask := func(ref, write string) (string, error) {
		return Ask(context.Background(), app, cluster.Request{Context: ref, Write: write}, func(_ context.Context, id string) (string, error) {
			ran++
			return id, nil
		})
	}
	for _, write := range []string{"", "scaling"} {
		got, err := ask(id, write)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, id, got)
	}
	testza.AssertEqual(t, 2, ran)

	_, err := ask("prod", "")
	_, unknown := errors.AsType[*UnknownContextError](err)
	testza.AssertTrue(t, unknown, "%v", err)

	cfg.Read(func(c *config.Config) { c.ReadOnly = true })
	_, err = ask(id, "scaling")
	testza.AssertErrorIs(t, err, ErrReadOnly)
	testza.AssertEqual(t, `scaling refused: cluster "prod" is read-only`, err.Error())
	testza.AssertEqual(t, 2, ran)
	_, err = ask(id, "")
	testza.AssertNoError(t, err)
	cfg.Read(func(c *config.Config) { c.ReadOnly = false })

	outage.Refuse()
	drainEventually(t, "the outage to be known", isDown(app, id))
	err = app.Serve(context.Background(), cluster.Request{Context: id, Write: "scaling"}, func(context.Context, string) error {
		ran++
		return nil
	})
	_, down := cluster.Unavailable(err)
	testza.AssertTrue(t, down, "%v", err)
	testza.AssertEqual(t, 3, ran)
}

// The user is told when an item of a bulk action may have been done without an
// answer, as for a single write.
func TestBulk_SaysWhichItemsMayStillTakeEffect(t *testing.T) {
	arrived, release := make(chan struct{}, 1), make(chan struct{})
	app, outage, id := servedApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			arrived <- struct{}{}
			<-release
		}
		_, _ = w.Write([]byte("{}"))
	}))
	defer close(release)
	go func() {
		<-arrived
		outage.Refuse()
	}()
	results, err := NewBulkForApp(app).Run(context.Background(), BulkDelete, BulkRequest{Context: id, GVR: "core.v1.pods", Targets: []BulkTarget{{UID: "u", Namespace: "ns", Name: "x"}}})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, BulkError, results[0].Status)
	testza.AssertContains(t, results[0].Error, "deleting was already sent and may still take effect")
}

// A plugin's write waits for its cluster. When the cluster is read-only by
// the time it answers, the write that was allowed before goes nowhere.
func TestPluginWrites_ReadOnlyTurnedOnWhileTheyWait(t *testing.T) {
	var writes atomic.Int32
	app, outage, id := servedApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writes.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"x","uid":"u1"}}`))
	}))
	api := pluginEngine{resource.NewResourceEngine(app.clusterMgr, resource.NewEnricherRegistry()), &PluginService{appService: app}, "pp"}
	ctx, obj := context.Background(), map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "x"}}
	calls := map[string]func() error{
		"create": func() error { _, err := api.Create(ctx, id, "core.v1.configmaps", "ns", obj); return err },
		"update": func() error { _, err := api.Update(ctx, id, "core.v1.configmaps", "ns", obj); return err },
		"delete": func() error { return api.Delete(ctx, id, "core.v1.configmaps", "ns", "x", "") },
		"patch": func() error {
			_, err := api.Patch(ctx, id, plugin.PatchRequest{GVR: "core.v1.configmaps", Namespace: "ns", Name: "x", Type: "merge", Body: map[string]any{"data": map[string]any{"a": "b"}}, Allows: func(string, string) bool { return true }})
			return err
		},
	}
	for name, call := range calls {
		testza.AssertNoError(t, call(), name)
	}
	allowed := writes.Load()
	testza.AssertEqual(t, int32(len(calls)), allowed)

	outage.Refuse()
	drainEventually(t, "the outage to be known", isDown(app, id))
	waited := make(chan error, len(calls))
	for name, call := range calls {
		go func() {
			err := call()
			testza.AssertEqual(t, "k8s."+name+` refused: cluster "prod" is read-only`, fmt.Sprint(err))
			waited <- err
		}()
	}
	app.config.Read(func(c *config.Config) { c.ReadOnly = true })
	outage.Restore()
	for range calls {
		<-waited
	}
	testza.AssertEqual(t, allowed, writes.Load())
}

// ForceReadOnly holds against every setting that says otherwise, is what the
// settings report, and reaches the gate, for code that never asks.
func TestForceReadOnly(t *testing.T) {
	for _, forced := range []bool{false, true} {
		outage := clustertest.Serve(t, &drainAPI{evictions: map[string]int{}})
		t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
		ctx, cancel := context.WithCancel(context.Background())
		app := NewAppService(config.DefaultConfig(), sessiontest.New(t), ctx, func(string, any) {}, nil)
		if forced {
			app.ForceReadOnly()
		}
		testza.AssertNoError(t, app.Startup(ctx))
		id := string(app.ClusterManager().ListContexts()[0].ID)
		testza.AssertNoError(t, app.config.UpdateClusterSettings(id, config.ClusterSettingsPatch{ReadOnly: config.Optional[bool]{Set: true, Value: new(false)}}))
		testza.AssertNoError(t, app.ClusterManager().Connect(ctx, id))

		cfgSvc := &ConfigService{config: app.config, appSvc: app}
		testza.AssertEqual(t, forced, app.ReadOnly(id))
		testza.AssertEqual(t, forced, cfgSvc.GetResolvedPrefs(id).ReadOnly)
		err := app.Serve(ctx, cluster.Request{Context: id, Write: "scaling"}, func(context.Context, string) error { return nil })
		testza.AssertEqual(t, forced, errors.Is(err, ErrReadOnly), "%v", err)

		_, refused := errors.AsType[*cluster.WriteRefusedError](app.ClusterManager().DeleteNamespace(cluster.Writing(ctx, nil), id, "x"))
		testza.AssertEqual(t, forced, refused)
		testza.AssertNoError(t, app.Shutdown())
		cancel()
	}
}
