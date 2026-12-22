package store_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/resource"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func logLine(logs *lockedBuffer, msg string) string {
	for l := range strings.SplitSeq(logs.String(), "\n") {
		if strings.Contains(l, "msg="+msg+" ") {
			return l
		}
	}
	return ""
}

// A Secret load at debug level: the summary line, the stripped values as a
// count, one aggregated line for a column without a value, and never a value.
func TestDebugLogOfASecretLoad(t *testing.T) {
	logs := &lockedBuffer{}
	ctx := slox.Into(context.Background(), slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	proj := projection.New(ctx, projection.Options{Descriptor: func(string) *resource.Descriptor {
		return &resource.Descriptor{Columns: []resource.Column{{Name: "Name", Expr: "metadata.name"}, {Name: "Missing", Expr: "spec.nothing"}}}
	}})
	api := realtimetest.NewSecretAPI(t)
	// SecretAPI answers every watch with the initial events of a WatchList.
	opts := source.DefaultOptions()
	opts.WatchList = true
	stores := store.New(ctx, store.Config{
		Info:      realtimetest.NewClusterInfo(),
		Projector: proj,
		Sources:   source.NewFactory(api.Connector(), opts, nil),
		Budget:    -1,
	})
	t.Cleanup(stores.Close)
	st, release, err := stores.Acquire(ctx, realtime.SourceKey{Context: "c", GVR: "core.v1.secrets", Namespace: "prod"})
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	// The load is logged before the Store says that it is live.
	realtimetest.Eventually(t, "load line", func() bool {
		return logLine(logs, "rt.load") != "" && logLine(logs, "rt.proj.missing") != "" && st.Status().State == realtime.StateLive
	})

	load := logLine(logs, "rt.load")
	testza.AssertContains(t, load, "kind=core.v1.secrets")
	testza.AssertContains(t, load, "records=1")
	testza.AssertContains(t, logLine(logs, "rt.store.synced"), "secret_values=2")
	testza.AssertContains(t, logLine(logs, "rt.source.stream"), "items=1 first=prod/db")
	synced := logLine(logs, "rt.source.synced")
	testza.AssertContains(t, synced, "strategy=watchlist")
	testza.AssertNotContains(t, synced, "bytes=0 ")
	missing := logLine(logs, "rt.proj.missing")
	testza.AssertContains(t, missing, "cell=Missing count=1 example=prod/db")
	testza.AssertNotContains(t, logs.String(), "column has no value")
	testza.AssertNotContains(t, logs.String(), realtimetest.SecretValue)
}
