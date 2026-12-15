package kconn

import (
	"bytes"
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/spikes/nativeui/core"
	"github.com/Vilsol/klados/spikes/nativeui/core/podstreams"
	"github.com/Vilsol/klados/spikes/nativeui/terminal"
)

var (
	eng     *core.Engine
	deps    Deps
	ns, pod string
)

// TestMain boots klados against the fake cluster with exec and logs (a
// throwaway config tree; run it through sandbox.sh, which also gives the
// local shell a temporary HOME and no display or session bus).
func TestMain(m *testing.M) {
	var err error
	eng, err = core.StartWith(context.Background(), "pods=5,deployments=1,churn=0", core.Options{
		Wrap: podstreams.Wrap(podstreams.Options{LocalShell: true, LogLines: 500, LogRate: 200}),
	})
	if err != nil {
		panic(err)
	}
	d := eng.Deps()
	deps = Deps{App: d.App, Exec: d.Exec, Log: d.Log}
	ns, pod = eng.Cluster.Namespace(synthetic.GVRPods, 0), eng.Cluster.Name(synthetic.GVRPods, 0)
	code := m.Run()
	eng.Close()
	os.Exit(code)
}

type buf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *buf) write(p []byte) { b.mu.Lock(); b.b.Write(p); b.mu.Unlock() }
func (b *buf) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The exec path end to end: ExecService, internal/exec's Manager,
// client-go's SPDY executor, the fake cluster's exec, and back.
func TestExecEchoThroughKlados(t *testing.T) {
	var out buf
	ended := make(chan struct{})
	e, err := OpenExec(deps, eng.Context, ns, pod, "app", "klados-echo", out.write, func() { close(ended) })
	if err != nil {
		t.Fatal(err)
	}
	e.Resize(100, 30)
	e.Write([]byte("hello through exec\n"))
	waitFor(t, "echo", func() bool { return strings.Contains(out.String(), "hello through exec") })
	e.Close()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("session did not end")
	}
}

// A real shell in a PTY behind the fake pod: input, output, resize.
func TestExecLocalShell(t *testing.T) {
	term := terminal.New(terminal.Options{Cols: 80, Rows: 24})
	var e *Exec
	e, err := OpenExec(deps, eng.Context, ns, pod, "app", "sh", func(b []byte) { term.Write(b) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.Resize(80, 24)
	e.Write([]byte("echo answer=$((6*7)); stty size\n"))
	screen := func() string {
		term.Lock()
		defer term.Unlock()
		var b strings.Builder
		var rv terminal.RowView
		for r := term.FirstRow(); r < term.EndRow(); r++ {
			term.CopyRow(r, &rv)
			for x := range rv.Cells {
				b.WriteString(rv.Text(x))
			}
			b.WriteByte('\n')
		}
		return b.String()
	}
	waitFor(t, "answer", func() bool { return strings.Contains(screen(), "answer=42") })
	waitFor(t, "size 24 80", func() bool { return strings.Contains(screen(), "24 80") })
	e.Resize(120, 40)
	time.Sleep(200 * time.Millisecond)
	e.Write([]byte("stty size\n"))
	waitFor(t, "size 40 120", func() bool { return strings.Contains(screen(), "40 120") })
}

// The log path: LogService, internal/logs' Streamer, the fake cluster's
// log endpoint; history with timestamps for every container, then follow.
func TestLogsThroughKlados(t *testing.T) {
	var out buf
	l, err := OpenLogs(deps, eng.Context, ns, pod, logs.LogOptions{Follow: true, Timestamps: true}, out.write, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	// 500 lines per container, the app's with a few three-line traces.
	waitFor(t, "history", func() bool { return strings.Count(out.String(), "\n") >= 1000 })
	s := out.String()
	if !strings.Contains(s, "[app] 2026-12-15T") || !strings.Contains(s, "[sidecar] 2026-12-15T") {
		t.Fatalf("missing container prefixes or timestamps: %q", s[:200])
	}
	n := strings.Count(s, "\n")
	waitFor(t, "followed lines", func() bool { return strings.Count(out.String(), "\n") > n+20 })

	tail := int64(10)
	var short buf
	l2, err := OpenLogs(deps, eng.Context, ns, pod, logs.LogOptions{Container: "sidecar", TailLines: &tail}, short.write, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	waitFor(t, "eof", func() bool { return l2.EOF.Load() })
	if got := strings.Count(short.String(), "\n"); got != 10 {
		t.Fatalf("tailLines 10 gave %d lines", got)
	}
}

// klados' exec plane drops output it cannot hand on (internal/exec's
// wsWriter: a 256-chunk buffer, non-blocking). With a reader that parses
// as fast as the terminal does, measure how much of a fast stream arrives.
func TestExecFastStreamLoss(t *testing.T) {
	term := terminal.New(terminal.Options{Cols: 200, Rows: 50})
	var got int64
	var mu sync.Mutex
	ended := make(chan struct{})
	e, err := OpenExec(deps, eng.Context, ns, pod, "app", "klados-stream 16", func(b []byte) {
		term.Write(b)
		mu.Lock()
		got += int64(len(b))
		mu.Unlock()
	}, func() { close(ended) })
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	select {
	case <-ended:
	case <-time.After(60 * time.Second):
		t.Fatal("stream did not end")
	}
	var c countW
	_ = podstreams.StreamColored(&c, 16<<20)
	mu.Lock()
	defer mu.Unlock()
	t.Logf("klados-stream 16 MB: %d of %d bytes reached the terminal (%d lost)", got, c.n, c.n-got)
	if got == 0 || got > c.n {
		t.Fatalf("received %d of %d", got, c.n)
	}
}

type countW struct{ n int64 }

func (c *countW) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }
