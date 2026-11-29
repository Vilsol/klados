package source_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/store"
)

// lockedBuffer is a log sink for several goroutines.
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

func debugEnv(t *testing.T, opts source.Options) (*env, *lockedBuffer) {
	logs := &lockedBuffer{}
	ctx := slox.Into(context.Background(), slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	e := &env{t: t, conn: newFakeConn(), info: realtimetest.NewClusterInfo(), proj: realtimetest.NewProjector()}
	e.stores = store.New(ctx, store.Config{Info: e.info, Projector: e.proj, Sources: source.NewFactory(e.conn, opts, nil), Grace: time.Minute})
	t.Cleanup(e.stores.Close)
	return e, logs
}

func lines(logs *lockedBuffer, msg string) []string {
	var out []string
	for l := range strings.SplitSeq(logs.String(), "\n") {
		if strings.Contains(l, "msg="+msg+" ") {
			out = append(out, l)
		}
	}
	return out
}

func TestDebugLogFollowsAWatchListLoad(t *testing.T) {
	opts := testOptions()
	opts.WatchList = true
	e, logs := debugEnv(t, opts)
	fc := e.conn.cluster("")
	fc.watchList = true
	fc.put(pod("a", "ns", "a"), pod("b", "ns", "b"), pod("c", "ns", "c"))
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateLive)
	realtimetest.Eventually(t, "load line", func() bool { return len(lines(logs, "rt.load")) == 1 })

	load := lines(logs, "rt.load")[0]
	testza.AssertContains(t, load, "strategy=watchlist")
	testza.AssertContains(t, load, "items=3")
	testza.AssertContains(t, load, "records=3")
	testza.AssertLen(t, lines(logs, "rt.source.synced"), 1)
	testza.AssertLen(t, lines(logs, "rt.store.synced"), 1)
	testza.AssertNotEqual(t, 0, len(lines(logs, "rt.source.watch.start")))

	// An expired watch is logged, and the relist that follows is a new load.
	fc.watchError(410, metav1.StatusReasonExpired)
	realtimetest.Eventually(t, "relisted", func() bool { return len(lines(logs, "rt.load")) == 2 })
	testza.AssertNotEqual(t, 0, len(lines(logs, "rt.source.watch.error")))
	testza.AssertContains(t, strings.Join(lines(logs, "rt.source.cycle"), "\n"), "reason=expired")
}

func TestDebugLogCountsPagesAndOrder(t *testing.T) {
	e, logs := debugEnv(t, testOptions())
	fc := e.conn.cluster("")
	fc.pageLimit = 2
	// UIDs set the list order, so arrival is z/a then a/b then b/c.
	fc.put(pod("1", "z", "a"), pod("2", "a", "b"), pod("3", "b", "c"))
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateLive)
	realtimetest.Eventually(t, "load line", func() bool { return len(lines(logs, "rt.load")) == 1 })

	pages := lines(logs, "rt.source.page")
	testza.AssertLen(t, pages, 2)
	testza.AssertContains(t, pages[0], "continue=true")
	testza.AssertContains(t, pages[0], "first=z/a last=a/b inversions=1")
	testza.AssertContains(t, pages[1], "continue=false")
	synced := lines(logs, "rt.source.synced")[0]
	testza.AssertContains(t, synced, "strategy=paged")
	testza.AssertContains(t, synced, "items=3")
	testza.AssertContains(t, synced, "inversions=1")
}

func TestNoDebugLinesAtInfo(t *testing.T) {
	logs := &lockedBuffer{}
	ctx := slox.Into(context.Background(), slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	conn := newFakeConn()
	stores := store.New(ctx, store.Config{Info: realtimetest.NewClusterInfo(), Projector: realtimetest.NewProjector(),
		Sources: source.NewFactory(conn, testOptions(), nil)})
	defer stores.Close()
	conn.cluster("").put(pod("a", "ns", "a"))
	st, release, err := stores.Acquire(context.Background(), podKey(""))
	testza.AssertNoError(t, err)
	defer release()
	waitState(t, st, realtime.StateLive)
	testza.AssertNotContains(t, logs.String(), "rt.")
}
