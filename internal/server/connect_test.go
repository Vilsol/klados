package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/connect/v2/connectinprocess"
	"github.com/MarvinJWendt/testza"
	"google.golang.org/protobuf/proto"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

const devOrigin = "http://localhost:5173"

type rpcClients struct {
	app           kladosv1connect.AppServiceClient
	window        kladosv1connect.WindowServiceClient
	cluster       kladosv1connect.ClusterServiceClient
	config        kladosv1connect.ConfigServiceClient
	drain         kladosv1connect.DrainServiceClient
	events        kladosv1connect.EventServiceClient
	exec          kladosv1connect.ExecServiceClient
	helm          kladosv1connect.HelmServiceClient
	log           kladosv1connect.LogServiceClient
	metrics       kladosv1connect.MetricsServiceClient
	plugin        kladosv1connect.PluginServiceClient
	portForward   kladosv1connect.PortForwardServiceClient
	resource      kladosv1connect.ResourceServiceClient
	schema        kladosv1connect.SchemaServiceClient
	volumeBrowser kladosv1connect.VolumeBrowserServiceClient
}

func newRPCClients(c *connect.Client) rpcClients {
	return rpcClients{
		app:           kladosv1connect.NewAppServiceClient(c),
		window:        kladosv1connect.NewWindowServiceClient(c),
		cluster:       kladosv1connect.NewClusterServiceClient(c),
		config:        kladosv1connect.NewConfigServiceClient(c),
		drain:         kladosv1connect.NewDrainServiceClient(c),
		events:        kladosv1connect.NewEventServiceClient(c),
		exec:          kladosv1connect.NewExecServiceClient(c),
		helm:          kladosv1connect.NewHelmServiceClient(c),
		log:           kladosv1connect.NewLogServiceClient(c),
		metrics:       kladosv1connect.NewMetricsServiceClient(c),
		plugin:        kladosv1connect.NewPluginServiceClient(c),
		portForward:   kladosv1connect.NewPortForwardServiceClient(c),
		resource:      kladosv1connect.NewResourceServiceClient(c),
		schema:        kladosv1connect.NewSchemaServiceClient(c),
		volumeBrowser: kladosv1connect.NewVolumeBrowserServiceClient(c),
	}
}

// bootstrapServer wires the real service graph the way `klados serve` does,
// with no kubeconfig, so every cluster-bound call fails without a network.
func bootstrapServer(t *testing.T) *Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	sess := sessiontest.Load(t)
	caps := Capabilities{Mode: "server"}
	hub := NewHub(ctx)
	deps, err := Bootstrap(ctx, hub, cfg, sess, caps)
	testza.AssertNoError(t, err)
	t.Cleanup(func() {
		cancel()
		deps.Shutdown()
	})
	return New(ctx, hub, deps, Options{
		Addr:           "127.0.0.1:0",
		Capabilities:   caps,
		Assets:         testAssets,
		AllowedOrigins: []string{devOrigin},
		LoopbackOnly:   true,
		AuthToken:      testToken,
	})
}

type headerTransport struct {
	base   http.RoundTripper
	header http.Header
}

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h.header {
		r.Header[k] = v
	}
	return h.base.RoundTrip(r)
}

// forEachTransport runs fn against srv in process and over the full HTTP
// middleware chain (loopback check, token cookie, CORS, h2c) as HTTP/1.1, which
// is what browsers speak to it, and as cleartext HTTP/2.
func forEachTransport(t *testing.T, srv *Server, fn func(t *testing.T, c rpcClients)) {
	t.Helper()
	testza.AssertNoError(t, srv.Start(srv.ctx))
	t.Cleanup(func() { _ = srv.Stop() })

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", srv.Port())
	header := http.Header{"Cookie": {tokenCookie(srv)}, "Origin": {devOrigin}}
	h2c := new(http.Protocols)
	h2c.SetUnencryptedHTTP2(true)

	transports := []struct {
		name      string
		transport connect.Transport
	}{
		{"in-process", connectinprocess.New(srv.connectServer())},
		{"http1", connecthttp.NewTransport(&http.Client{Transport: headerTransport{&http.Transport{}, header}}, baseURL)},
		{"h2c", connecthttp.NewTransport(&http.Client{Transport: headerTransport{&http.Transport{Protocols: h2c}, header}}, baseURL)},
	}
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			fn(t, newRPCClients(connect.NewClient(tr.transport)))
		})
	}
}

func TestConnectUnaryPerHandler(t *testing.T) {
	ctx := context.Background()
	// A loaded context that is not connected: every cluster-bound call
	// answers without a network.
	writeKubeconfigs(t, []string{"c1"}, "https://c1.invalid:6443")
	srv := bootstrapServer(t)
	c1 := firstID(t, srv.deps.App.ClusterManager(), "c1")
	jsonResult := func(want string) func(t *testing.T, res proto.Message) {
		return func(t *testing.T, res proto.Message) {
			testza.AssertEqual(t, want, string(res.(*kladosv1.JsonResponse).GetResultJson()))
		}
	}
	cases := []struct {
		handler string
		call    func(c rpcClients) (proto.Message, error)
		check   func(t *testing.T, res proto.Message)
	}{
		{"app", func(c rpcClients) (proto.Message, error) {
			return c.app.GetCapabilities(ctx, &kladosv1.EmptyRequest{})
		}, func(t *testing.T, res proto.Message) {
			testza.AssertEqual(t, "server", res.(*kladosv1.GetCapabilitiesResponse).GetMode())
		}},
		{"cluster", func(c rpcClients) (proto.Message, error) {
			return c.cluster.ListContexts(ctx, &kladosv1.EmptyRequest{})
		}, func(t *testing.T, res proto.Message) {
			testza.AssertContains(t, string(res.(*kladosv1.JsonResponse).GetResultJson()), `"name":"c1"`)
		}},
		{"config", func(c rpcClients) (proto.Message, error) {
			return c.config.GetTheme(ctx, &kladosv1.EmptyRequest{})
		}, func(t *testing.T, res proto.Message) {
			testza.AssertEqual(t, "system", res.(*kladosv1.ConfigStringResponse).GetValue())
		}},
		{"drain", func(c rpcClients) (proto.Message, error) {
			return c.drain.IsActive(ctx, &kladosv1.DrainNodeRequest{Context: c1, NodeName: "n"})
		}, func(t *testing.T, res proto.Message) {
			testza.AssertFalse(t, res.(*kladosv1.DrainIsActiveResponse).GetActive())
		}},
		{"events", func(c rpcClients) (proto.Message, error) {
			return c.events.Publish(ctx, &kladosv1.PublishRequest{Event: &kladosv1.Event{Name: "panel:unary"}})
		}, func(*testing.T, proto.Message) {}},
		{"helm", func(c rpcClients) (proto.Message, error) {
			return c.helm.GetReleasePermissions(ctx, &kladosv1.HelmReleaseRequest{Context: c1})
		}, jsonResult(`{"canRollback":false,"canUninstall":false,"canTest":false,"canForceDelete":false}`)},
		{"metrics", func(c rpcClients) (proto.Message, error) {
			return c.metrics.GetCapabilities(ctx, &kladosv1.ContextRequest{Context: c1})
		}, jsonResult(`{"hasMetricsServer":false,"hasPrometheus":false,"hasKsm":false}`)},
		{"plugin", func(c rpcClients) (proto.Message, error) {
			return c.plugin.ListPlugins(ctx, &kladosv1.EmptyRequest{})
		}, jsonResult("[]")},
		{"portforward", func(c rpcClients) (proto.Message, error) {
			return c.portForward.ListForwards(ctx, &kladosv1.ContextRequest{Context: c1})
		}, jsonResult("[]")},
		{"resource", func(c rpcClients) (proto.Message, error) {
			return c.resource.GetAllTemplateGVRs(ctx, &kladosv1.ContextRequest{Context: c1})
		}, func(t *testing.T, res proto.Message) {
			testza.AssertTrue(t, slices.Contains(res.(*kladosv1.StringListResponse).GetValues(), "apps.v1.deployments"))
		}},
		{"streams", func(c rpcClients) (proto.Message, error) {
			return c.log.StopLogStream(ctx, &kladosv1.StopLogStreamRequest{StreamId: "missing"})
		}, func(*testing.T, proto.Message) {}},
		{"volumebrowser", func(c rpcClients) (proto.Message, error) {
			return c.volumeBrowser.ListManaged(ctx, &kladosv1.ContextRequest{Context: c1})
		}, jsonResult("[]")},
	}

	forEachTransport(t, srv, func(t *testing.T, c rpcClients) {
		for _, tc := range cases {
			t.Run(tc.handler, func(t *testing.T) {
				res, err := tc.call(c)
				testza.AssertNoError(t, err)
				tc.check(t, res)
			})
		}
	})
}

// connect-go v1 sent every handler error's text to the client; v2 sends only
// a *connect.Error's message. The frontend toasts and matches on that text, so
// each error path must still arrive with v1's code and message.
func TestConnectErrorsKeepCodeAndMessage(t *testing.T) {
	ctx := context.Background()
	var badJSON any
	jsonErr := json.Unmarshal([]byte("not json"), &badJSON).Error()

	writeKubeconfigs(t, []string{"c1"}, "https://c1.invalid:6443")
	srv := bootstrapServer(t)
	c1 := firstID(t, srv.deps.App.ClusterManager(), "c1")
	cases := []struct {
		name    string
		call    func(c rpcClients) error
		code    connect.Code
		message string
	}{
		{"unknown context", func(c rpcClients) error {
			_, err := c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: "nope"})
			return err
		}, connect.CodeNotFound, `context "nope" is not loaded`},
		{"service error", func(c rpcClients) error {
			_, err := c.cluster.Activate(ctx, &kladosv1.ContextRequest{Context: c1})
			return err
		}, connect.CodeUnknown, `not connected to "c1"`},
		{"service error via emptyResponse", func(c rpcClients) error {
			_, err := c.config.SetTheme(ctx, &kladosv1.ConfigSetThemeRequest{Theme: "plaid"})
			return err
		}, connect.CodeUnknown, `invalid theme: "plaid"`},
		{"wrapped service error", func(c rpcClients) error {
			_, err := c.helm.GetHistory(ctx, &kladosv1.HelmReleaseRequest{Context: c1})
			return err
		}, connect.CodeUnknown, `helm history: not connected to "c1"`},
		{"schema", func(c rpcClients) error {
			_, err := c.schema.GetSchema(ctx, &kladosv1.SchemaGetSchemaRequest{Context: c1})
			return err
		}, connect.CodeUnknown, `not connected to "c1"`},
		{"invalid json payload", func(c rpcClients) error {
			_, err := c.config.SetSavedFilters(ctx, &kladosv1.ConfigSetSavedFiltersRequest{Gvr: "core.v1.pods", FiltersJson: []byte("not json")})
			return err
		}, connect.CodeInvalidArgument, jsonErr},
		{"desktop only", func(c rpcClients) error {
			_, err := c.window.OpenPanelWindow(ctx, &kladosv1.WindowOpenPanelRequest{PanelId: "p"})
			return err
		}, connect.CodeUnimplemented, errDesktopOnly.Error()},
		{"desktop only dialog", func(c rpcClients) error {
			_, err := c.app.BrowseKubeconfigFile(ctx, &kladosv1.EmptyRequest{})
			return err
		}, connect.CodeUnimplemented, errDesktopOnly.Error()},
		{"port forwarding disabled", func(c rpcClients) error {
			_, err := c.portForward.StartForward(ctx, &kladosv1.PortForwardStartRequest{})
			return err
		}, connect.CodeUnimplemented, "port forwarding is not available in server mode"},
		{"publish without name", func(c rpcClients) error {
			_, err := c.events.Publish(ctx, &kladosv1.PublishRequest{})
			return err
		}, connect.CodeInvalidArgument, "event name required"},
		{"subscribe without topics", func(c rpcClients) error {
			stream, err := c.events.Subscribe(ctx, &kladosv1.SubscribeRequest{})
			if err != nil {
				return err
			}
			defer stream.Close()
			_, err = stream.Receive()
			return err
		}, connect.CodeInvalidArgument, "at least one topic required"},
	}

	forEachTransport(t, srv, func(t *testing.T, c rpcClients) {
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				cerr, ok := errors.AsType[*connect.Error](tc.call(c))
				testza.AssertTrue(t, ok)
				testza.AssertEqual(t, tc.code, cerr.Code())
				testza.AssertEqual(t, tc.message, cerr.Message())
			})
		}
	})
}

func TestConnectSubscribeDeliversEvents(t *testing.T) {
	srv := bootstrapServer(t)
	forEachTransport(t, srv, func(t *testing.T, c rpcClients) {
		topic := "panel:" + t.Name()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		stream, err := c.events.Subscribe(ctx, &kladosv1.SubscribeRequest{Topics: []string{topic}})
		testza.AssertNoError(t, err)
		defer stream.Close()

		ack, err := stream.Receive()
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, 0, len(ack.GetEvents()))

		srv.hub.Emit(topic, map[string]int{"n": 1})
		batch := receiveNonEmpty(t, stream)
		testza.AssertEqual(t, topic, batch.Events[0].GetName())
		testza.AssertEqual(t, `{"n":1}`, string(batch.Events[0].GetPayloadJson()))

		_, err = c.events.Publish(ctx, &kladosv1.PublishRequest{
			Event: &kladosv1.Event{Name: topic, PayloadJson: []byte(`"published"`)},
		})
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, `"published"`, string(receiveNonEmpty(t, stream).Events[0].GetPayloadJson()))
	})
}
