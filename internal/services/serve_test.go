package services

import (
	"context"
	"errors"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

// The entry point of every frontend: a context that is not loaded, a write on
// a read-only cluster and a cluster that is down are refused before anything
// runs, each in its own way.
func TestServe_RefusesBeforeItStarts(t *testing.T) {
	outage := clustertest.Serve(t, &drainAPI{evictions: map[string]int{}})
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	cfg := config.DefaultConfig()
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
	mgr.QuickMonitorForTest()
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(context.Background(), id))
	defer func() { _ = mgr.DisconnectAll() }()
	app := &AppService{clusterMgr: mgr, config: cfg}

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
	drainEventually(t, "the outage to be known", func() bool {
		s, _ := mgr.ConnectionState(id)
		return s == cluster.StatusError
	})
	err = app.Serve(context.Background(), cluster.Request{Context: id, Write: "scaling"}, func(context.Context, string) error {
		ran++
		return nil
	})
	_, down := cluster.Unavailable(err)
	testza.AssertTrue(t, down, "%v", err)
	testza.AssertEqual(t, 3, ran)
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

		_, refused := errors.AsType[*cluster.WriteRefusedError](app.ClusterManager().DeleteNamespace(ctx, id, "x"))
		testza.AssertEqual(t, forced, refused)
		testza.AssertNoError(t, app.Shutdown())
		cancel()
	}
}
