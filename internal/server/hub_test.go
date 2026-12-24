package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
)

func TestHubCoalescesBurstIntoOneBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		hub := NewHub(ctx)
		sub := hub.Subscribe([]string{"watch:test"})

		batches := make(chan []Event, 50)
		go func() {
			_ = sub.Run(ctx, func(batch []Event) error {
				batches <- batch
				return nil
			})
		}()

		// Time stands still while the burst is emitted, so all of it falls
		// into one coalescing window.
		start := time.Now()
		for i := range 50 {
			hub.Emit("watch:test", map[string]int{"i": i})
			synctest.Wait()
		}
		testza.AssertEqual(t, 0, len(batches), "sent before the window ended")

		testza.AssertEqual(t, 50, len(<-batches))
		testza.AssertEqual(t, flushWindow, time.Since(start))
	})
}

func TestHubAllTopics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := NewHub(t.Context())
		sub := hub.Subscribe([]string{AllTopics})
		batches := make(chan []Event, 1)
		go func() {
			_ = sub.Run(t.Context(), func(batch []Event) error {
				batches <- batch
				return nil
			})
		}()
		hub.Emit("a", 1)
		hub.Emit("b", 2)
		testza.AssertEqual(t, []Event{{"a", []byte("1")}, {"b", []byte("2")}}, <-batches)
	})
}

func TestHubSaysThatAStreamIsThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sub := NewHub(t.Context()).Subscribe([]string{AllTopics})
		batches := make(chan []Event, 1)
		go func() {
			_ = sub.Run(t.Context(), func(batch []Event) error {
				batches <- batch
				return nil
			})
		}()
		start := time.Now()
		testza.AssertLen(t, <-batches, 0)
		testza.AssertLen(t, <-batches, 0)
		testza.AssertEqual(t, 2*aliveInterval, time.Since(start))
	})
}

func TestHubLocalOnSubscription(t *testing.T) {
	ctx := context.Background()
	hub := NewHub(ctx)

	got := make(chan []byte, 1)
	unsub := hub.On("plugin:event", func(payload []byte) {
		got <- payload
	})

	hub.Emit("plugin:event", map[string]string{"a": "b"})
	select {
	case payload := <-got:
		var decoded map[string]string
		testza.AssertNoError(t, json.Unmarshal(payload, &decoded))
		testza.AssertEqual(t, "b", decoded["a"])
	case <-time.After(time.Second):
		t.Fatal("local handler not invoked")
	}

	unsub()
	hub.Emit("plugin:event", map[string]string{"a": "c"})
	select {
	case <-got:
		t.Fatal("handler invoked after unsubscribe")
	case <-time.After(150 * time.Millisecond):
	}
}

func TestEventServiceSubscribeOverConnect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	hub := NewHub(ctx)
	mux := http.NewServeMux()
	server := connect.NewServer()
	kladosv1connect.RegisterEventServiceHandler(server, &EventHandler{hub: hub, stopping: ctx})
	connecthttp.Mount(mux, server, connecthttp.WithReadMaxBytes(0))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := kladosv1connect.NewEventServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, srv.URL, connecthttp.WithReadMaxBytes(0))))

	streamCtx, stopStream := context.WithCancel(ctx)
	defer stopStream()
	stream, err := client.Subscribe(streamCtx, &kladosv1.SubscribeRequest{
		Topics: []string{"status:ctx:connection", "panel:init:1"},
	})
	testza.AssertNoError(t, err)

	// Give the server a moment to register the subscription before emitting.
	testza.AssertNoError(t, waitFor(30*time.Second, func() bool {
		hub.mu.RLock()
		defer hub.mu.RUnlock()
		return len(hub.subs["status:ctx:connection"]) == 1
	}))

	hub.Emit("status:ctx:connection", "connected")

	// Skip the initial empty ack batch, then expect the emitted event.
	batch := receiveNonEmpty(t, stream)
	testza.AssertEqual(t, 1, len(batch.Events))
	testza.AssertEqual(t, "status:ctx:connection", batch.Events[0].Name)
	testza.AssertEqual(t, `"connected"`, string(batch.Events[0].PayloadJson))

	// Publish injects into the hub (used for cross-window panel events).
	_, err = client.Publish(ctx, &kladosv1.PublishRequest{
		Event: &kladosv1.Event{Name: "panel:init:1", PayloadJson: []byte(`"x"`)},
	})
	testza.AssertNoError(t, err)
	published := receiveNonEmpty(t, stream)
	testza.AssertEqual(t, `"x"`, string(published.Events[0].PayloadJson))

	// What klados says is klados' to say.
	_, err = client.Publish(ctx, &kladosv1.PublishRequest{
		Event: &kladosv1.Event{Name: "status:ctx:connection", PayloadJson: []byte(`"disconnected"`)},
	})
	testza.AssertEqual(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestStopDoesNotWaitForEventStreams(t *testing.T) {
	srv := startServer(t)
	testza.AssertNoError(t, srv.Start(srv.ctx))
	web := &http.Client{Transport: headerTransport{&http.Transport{}, http.Header{"Cookie": {tokenCookie(srv)}}}}
	client := kladosv1connect.NewEventServiceClient(connect.NewClient(connecthttp.NewTransport(web, fmt.Sprintf("http://127.0.0.1:%d", srv.Port()))))
	stream, err := client.Subscribe(t.Context(), &kladosv1.SubscribeRequest{Topics: []string{"x"}})
	testza.AssertNoError(t, err)
	_, err = stream.Receive()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, srv.Stop(), "it waits 5 seconds for what does not end, and fails")
	_, err = stream.Receive()
	testza.AssertNotNil(t, err)
}

func receiveNonEmpty(t *testing.T, stream kladosv1connect.EventServiceSubscribeClientStream) *kladosv1.EventBatch {
	t.Helper()
	for {
		batch, err := stream.Receive()
		if err != nil {
			t.Fatalf("stream ended before a non-empty batch: %v", err)
		}
		if len(batch.Events) > 0 {
			return batch
		}
	}
}

func waitFor(timeout time.Duration, cond func() bool) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return context.DeadlineExceeded
}
