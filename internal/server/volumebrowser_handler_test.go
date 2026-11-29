package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/connect/v2/connectinprocess"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/services"
)

type collidingVolumeBrowser struct {
	kladosv1connect.UnimplementedVolumeBrowserServiceHandler
}

func (collidingVolumeBrowser) Spawn(context.Context, *kladosv1.VolumeBrowserSpawnRequest) (*kladosv1.JsonResponse, error) {
	return nil, spawnError(fmt.Errorf("spawn: %w", &services.CollisionError{ExistingPodName: "pvc-browser-old", ExistingID: "id-1"}))
}

func TestSpawnCollisionArrivesAsErrorDetail(t *testing.T) {
	server := connect.NewServer()
	kladosv1connect.RegisterVolumeBrowserServiceHandler(server, collidingVolumeBrowser{})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)
	httpServer := httptest.NewServer(mux)
	t.Cleanup(httpServer.Close)

	transports := []struct {
		name      string
		transport connect.Transport
	}{
		{"in-process", connectinprocess.New(server)},
		{"http", connecthttp.NewTransport(httpServer.Client(), httpServer.URL)},
	}
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			client := kladosv1connect.NewVolumeBrowserServiceClient(connect.NewClient(tr.transport))
			_, err := client.Spawn(context.Background(), &kladosv1.VolumeBrowserSpawnRequest{})

			cerr, ok := errors.AsType[*connect.Error](err)
			testza.AssertTrue(t, ok)
			testza.AssertEqual(t, connect.CodeAlreadyExists, cerr.Code())
			testza.AssertEqual(t, `volume browser already attached: pod "pvc-browser-old" (id id-1)`, cerr.Message())
			testza.AssertLen(t, cerr.Details(), 1)
			if t.Failed() {
				return
			}
			msg, err := connectproto.UnmarshalErrorDetail(cerr.Details()[0])
			testza.AssertNoError(t, err)
			collision, ok := msg.(*kladosv1.VolumeBrowserCollision)
			testza.AssertTrue(t, ok)
			testza.AssertEqual(t, "pvc-browser-old", collision.GetExistingPodName())
			testza.AssertEqual(t, "id-1", collision.GetExistingId())
		})
	}
}
