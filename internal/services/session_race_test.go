package services

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

func TestSession_ReadersRaceWriters(t *testing.T) {
	t.Setenv("KUBECONFIG", writeTestKubeconfig(t))
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	xdg.Reload()
	t.Cleanup(xdg.Reload)

	sess := sessiontest.Load(t)
	mgr := cluster.NewManager(func(string, any) {}, nil, context.Background())
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	appSvc := &AppService{clusterMgr: mgr, session: sess, ctx: context.Background()}
	svc := &ClusterService{appService: appSvc, session: sess, ctx: context.Background()}

	id := idOf(t, mgr, "test-context")
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for j := range 20 {
				_ = svc.SwitchNamespace(fmt.Sprintf("ctx-%d-%d", i, j), "kube-system")
				appSvc.SaveUIState([]session.TabState{{GVR: "core.v1.pods"}}, j, j%2 == 0, 12, 200)
				appSvc.SetLastActiveContext(fmt.Sprintf("ctx-%d", j))
			}
		})
	}
	wg.Go(func() {
		for range 10 {
			testza.AssertNoError(t, svc.Connect(id))
			testza.AssertNoError(t, svc.Disconnect(id))
		}
	})
	for range 4 {
		wg.Go(func() {
			for range 20 {
				snap, err := appSvc.GetSession()
				testza.AssertNoError(t, err)
				_, err = json.Marshal(snap)
				testza.AssertNoError(t, err)
				_ = svc.GetActiveNamespace("ctx-0-0")
				testza.AssertNoError(t, sess.Save())
			}
		})
	}
	wg.Wait()
	testza.AssertNoError(t, sess.Save())
}

func TestSession_GetSessionReturnsCopy(t *testing.T) {
	sess := sessiontest.New(t)
	sess.Update(func(s *session.Session) { s.ActiveNamespaces["a"] = "default" })
	appSvc := &AppService{session: sess}

	snap, err := appSvc.GetSession()
	testza.AssertNoError(t, err)
	snap.ActiveNamespaces["a"] = "changed"

	snap, err = appSvc.GetSession()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "default", snap.ActiveNamespaces["a"])
}
