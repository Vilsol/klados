package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/realtime/transport"
)

// The read-only refusal holds over the real HTTP server for every wire
// protocol it speaks, not only in process: Connect (proto, JSON, gzip) on
// HTTP/1.1, gRPC over h2c, gRPC-Web (binary, JSON), the realtime WebSocket
// endpoint (it serves the whole connect.Server), a raw JSON POST and a
// Connect GET on a write. Nothing on the read-only cluster changes.
func TestReadOnly_RefusedOverEveryProtocol(t *testing.T) {
	p := newTwoProds(t)
	ctx := context.Background()
	for _, id := range []string{p.first, p.second} {
		_, err := p.c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
	}
	_, err := p.c.config.UpdateClusterSettings(ctx, &kladosv1.ConfigUpdateClusterSettingsRequest{Context: p.second, PatchJson: []byte(`{"readOnly":true}`)})
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, p.srv.Start(p.srv.ctx))
	t.Cleanup(func() { _ = p.srv.Stop() })

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", p.srv.Port())
	header := http.Header{"Cookie": {tokenCookie(p.srv)}, "Origin": {baseURL}}
	h2c := new(http.Protocols)
	h2c.SetUnencryptedHTTP2(true)
	h1 := &http.Client{Transport: headerTransport{&http.Transport{}, header}}
	h2 := &http.Client{Transport: headerTransport{&http.Transport{Protocols: h2c}, header}}
	wsURL := fmt.Sprintf("ws://127.0.0.1:%d%s", p.srv.Port(), transport.Path)

	ns, name := p.apiB.Namespace(synthetic.GVRPods, 0), p.apiB.Name(synthetic.GVRPods, 0)
	podThere := func(t *testing.T) {
		t.Helper()
		_, err := p.c.resource.GetResource(ctx, &kladosv1.GetResourceRequest{Context: p.second, Gvr: synthetic.GVRPods, Namespace: ns, Name: name})
		testza.AssertNoError(t, err, "the pod is still there")
	}
	protocols := []struct {
		name string
		tr   func() connect.Transport
	}{
		{"connect-proto-h1", func() connect.Transport { return connecthttp.NewTransport(h1, baseURL) }},
		{"connect-json-h1", func() connect.Transport { return connecthttp.NewTransport(h1, baseURL, connecthttp.WithProtoJSON()) }},
		{"connect-gzip-h1", func() connect.Transport {
			return connecthttp.NewTransport(h1, baseURL, connecthttp.WithSendGzip(), connecthttp.WithCompressMinBytes(1))
		}},
		{"grpc-h2c", func() connect.Transport { return connecthttp.NewTransport(h2, baseURL, connecthttp.WithGRPC()) }},
		{"grpcweb-h1", func() connect.Transport { return connecthttp.NewTransport(h1, baseURL, connecthttp.WithGRPCWeb()) }},
		{"grpcweb-json-h2c", func() connect.Transport {
			return connecthttp.NewTransport(h2, baseURL, connecthttp.WithGRPCWeb(), connecthttp.WithProtoJSON())
		}},
		{"websocket", func() connect.Transport { return transport.NewClientTransport(wsURL, nil, header.Clone()) }},
	}
	refusedOverEvery := func(t *testing.T) {
		for _, tc := range protocols {
			t.Run(tc.name, func(t *testing.T) {
				c := newRPCClients(connect.NewClient(tc.tr()))
				_, err := c.resource.DeleteResource(ctx, &kladosv1.ResourceRefRequest{Context: p.second, Gvr: synthetic.GVRPods, Namespace: ns, Name: name})
				assertReadOnlyRefusal(t, err, "deleting a resource", "prod · b.yaml")
				podThere(t)

				c = newRPCClients(connect.NewClient(tc.tr()))
				_, err = c.resource.CreateResource(ctx, &kladosv1.MutateResourceRequest{Context: p.second, Gvr: "core.v1.configmaps", Namespace: "default", ObjectJson: []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"x","namespace":"default"}}`)})
				testza.AssertTrue(t, isPermissionDenied(err), "create refused: %v", err)
			})
		}
	}
	t.Run("own setting", refusedOverEvery)
	// The same refusal when the cluster's own setting is writable and a
	// held name's parked settings are read-only: every context of the
	// name is read-only while it is held.
	t.Run("held name", func(t *testing.T) {
		testza.AssertNoError(t, p.srv.deps.App.Config().Update(func(c *config.Config) {
			c.Clusters[p.second].ReadOnly = new(false)
			c.HeldContextNames = []string{"prod"}
			c.LegacyContexts = map[string]*config.LegacyContext{"prod": {Cluster: []byte(`{"readOnly":true}`)}}
		}))
		refusedOverEvery(t)
	})
	_, err = p.c.resource.GetResource(ctx, &kladosv1.GetResourceRequest{Context: p.second, Gvr: "core.v1.configmaps", Namespace: "default", Name: "x"})
	testza.AssertNotNil(t, err, "no ConfigMap was created")

	post := func(body string) int {
		req, err := http.NewRequest(http.MethodPost, baseURL+"/klados.v1.ResourceService/DeleteResource", strings.NewReader(body))
		testza.AssertNoError(t, err)
		req.Header = header.Clone()
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		testza.AssertNoError(t, err)
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	target := `"gvr":"` + synthetic.GVRPods + `","namespace":"` + ns + `","name":"` + name + `"`
	testza.AssertEqual(t, http.StatusForbidden, post(`{"context":"`+p.second+`",`+target+`}`), "a raw JSON POST")
	testza.AssertNotEqual(t, http.StatusOK, post(`{"context":"`+p.first+`","context":"`+p.second+`",`+target+`}`), "context given twice")
	testza.AssertNotEqual(t, http.StatusOK, post(`{"context":"`+p.second+`",`+target+`,"unknownField":1}`), "an unknown field beside context")
	podThere(t)

	msg := url.QueryEscape(`{"context":"` + p.second + `",` + target + `}`)
	req, err := http.NewRequest(http.MethodGet, baseURL+"/klados.v1.ResourceService/DeleteResource?encoding=json&message="+msg, nil)
	testza.AssertNoError(t, err)
	req.Header = header.Clone()
	resp, err := http.DefaultClient.Do(req)
	testza.AssertNoError(t, err)
	_ = resp.Body.Close()
	testza.AssertNotEqual(t, http.StatusOK, resp.StatusCode, "a Connect GET on a write")
	podThere(t)
}
