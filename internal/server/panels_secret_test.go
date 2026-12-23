package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/slox"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

// everything is all that was logged and shown.
type everything struct {
	mu sync.Mutex
	bytes.Buffer
}

func (e *everything) Write(p []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.Buffer.Write(p)
}

func (e *everything) has(text string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return strings.Contains(e.String(), text)
}

// The values of a Secret are in no state of its panel, nor in the log, whatever
// happens to it; the one that the user reveals is in the answer alone. So is it
// with the payload of a Helm release, whose list has only metadata.
func TestSecretPanelEndToEnd(t *testing.T) {
	const planted, later = "pl4nted-v4lue", "l4ter-v4lue"
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	api := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRSecrets: 2}, HelmSecrets: 1, Namespaces: 1, History: 1024})
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": clustertest.Serve(t, api.Handler()).URL()}))
	all := &everything{}
	ctx, cancel := context.WithTimeout(slox.Into(t.Context(), slog.New(slog.NewJSONHandler(all, &slog.HandlerOptions{Level: slog.LevelDebug}))), 5*time.Minute)
	defer cancel()
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	deps, err := Bootstrap(ctx, NewHub(ctx), cfg, sessiontest.Load(t), Capabilities{Mode: "server", NoPlugins: true})
	testza.AssertNoError(t, err)
	t.Cleanup(deps.Shutdown)
	mgr := deps.App.ClusterManager()
	mgr.QuickMonitorForTest()
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(ctx, id))
	h := &PluginHandler{svc: deps.Plugin}

	for i := range 2 {
		ns, name := api.Namespace(synthetic.GVRSecrets, i), api.Name(synthetic.GVRSecrets, i)
		path := fmt.Sprintf("/api/v1/namespaces/%s/secrets/%s", ns, name)
		patch(t, api.Handler(), path, fmt.Sprintf(`{"data":{"password":%q}}`, b64(planted)))
		view := localPanel(ctx, t, deps.Panels, realtime.PanelRequest{
			Plugin: ui.App, Slot: "detailTab", TemplateID: "secret", Context: id,
			Target: &realtime.PanelTarget{GVR: synthetic.GVRSecrets, Namespace: ns, Name: name}, Caps: realtime.RendererCaps{Model: "model/1.0"},
		})
		next := view.next
		view.next = func() realtime.PanelState {
			st := next()
			_ = json.NewEncoder(all).Encode(st)
			_, _ = all.Write(st.Model)
			return st
		}
		st := view.until(realtime.PanelLive, `"key":"password"`)
		reveal := func(key string) (*kladosv1.PluginRevealSecretResponse, error) {
			return h.RevealSecret(ctx, &kladosv1.PluginRevealSecretRequest{
				Panel:     &kladosv1.PluginPanelState{PluginName: ui.App, Slot: "detailTab", TemplateId: "secret", Context: id, Revision: st.Revision, TargetUid: st.TargetUID},
				Namespace: ns, Name: name, Key: key,
			})
		}
		res, err := reveal("password")
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, b64(planted), res.GetBase64())
		_, err = reveal("other")
		testza.AssertEqual(t, connect.CodeNotFound, connect.CodeOf(err))

		patch(t, api.Handler(), path, fmt.Sprintf(`{"data":{"password":%q,"another":""}}`, b64(later)))
		st = view.until(realtime.PanelLive, `"key":"another"`)
		res, err = reveal("password")
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, b64(later), res.GetBase64())
		testza.AssertNoError(t, api.Delete(synthetic.GVRSecrets, i))
		view.until(realtime.PanelError, `"key":"another"`)
		_, err = reveal("password")
		testza.AssertNotNil(t, err)
		testza.AssertTrue(t, all.has(`"name":"`+name+`"`), "the log names it")
	}
	testza.AssertTrue(t, all.has(`"msg":"secret value read"`))
	for _, value := range []string{planted, later} {
		testza.AssertFalse(t, all.has(value), value)
		testza.AssertFalse(t, all.has(b64(value)), value)
	}
}
