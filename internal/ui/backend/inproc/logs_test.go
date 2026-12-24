package inproc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// A log is followed in batches that wait for the UI goroutine, and its end is
// told after its last line. When the cluster goes down it ends at once, and goes
// on later behind the last line that was taken.
func TestFollowLog(t *testing.T) {
	c := start(t, uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(5)}))
	prod := c.m.Clusters["prod"]
	c.connected("prod")
	namespace, name := prod.Pod(0)
	pod := logs.Pod{Context: string(prod.ID), Namespace: namespace, Name: name}
	app := prod.Logs.Container(namespace, name, "app")
	app.Write("a", "b")

	var got []string
	var mark logs.Mark
	var ends []error
	follow := func(ctx context.Context, after *logs.Mark) {
		c.FollowLog(ctx, pod, logs.LogOptions{Container: "app", After: after}, func(b logs.Batch) {
			testza.AssertFalse(t, b.Gap)
			for _, l := range b.Lines {
				got = append(got, string(l.Text))
				mark.Pass(l)
			}
		}, func(err error) { ends = append(ends, err) })
	}
	follow(t.Context(), nil)
	c.Until(t, "the lines", func() bool { return len(got) == 2 })

	prod.Net.Silence()
	c.Until(t, "the end", func() bool { return len(ends) == 1 })
	var down *cluster.UnavailableError
	testza.AssertTrue(t, errors.As(ends[0], &down), "%v", ends[0])
	app.Write("c")
	follow(t.Context(), &mark)
	c.Until(t, "the refusal", func() bool { return len(ends) == 2 })

	prod.Net.Restore()
	// What the backend tells may be from before the outage still.
	c.Until(t, "the cluster to be back", func() bool {
		s, _ := c.app.ClusterManager().ConnectionState(string(prod.ID))
		return s == cluster.StatusConnected
	})
	follow(t.Context(), &mark)
	c.Until(t, "the line meanwhile", func() bool { return len(got) == 3 })
	app.Write("d")
	app.Exit()
	c.Until(t, "the end of the log", func() bool { return len(ends) == 3 })
	testza.AssertNoError(t, ends[2])
	testza.AssertEqual(t, []string{"a", "b", "c", "d"}, got)

	// One that is not wanted any more says nothing.
	app.Restart()
	app.Write("e")
	ctx, cancel := context.WithCancel(t.Context())
	follow(ctx, nil)
	c.Until(t, "a line", func() bool { return len(got) == 5 })
	cancel()
	app.Write("f")

	var page logs.Page
	c.ReadLog(t.Context(), pod, logs.PageOptions{Container: "app", Previous: true, Lines: 2, Bytes: 1 << 20}, func(p logs.Page, err error) {
		testza.AssertNoError(t, err)
		page = p
	})
	c.Until(t, "the page", func() bool { return page.Lines != nil })
	testza.AssertEqual(t, "d", string(page.Lines[1].Text))
	testza.AssertTrue(t, page.More)
	testza.AssertLen(t, ends, 3)
	testza.AssertLen(t, got, 5)
}

func TestSaveLog(t *testing.T) {
	c := start(t, uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(5)}))
	prod := c.m.Clusters["prod"]
	c.connected("prod")
	namespace, name := prod.Pod(0)
	app := prod.Logs.Container(namespace, name, "app")
	for i := range 5000 {
		app.Write(fmt.Sprint("line ", i))
	}
	of := []logs.Whole{{Pod: logs.Pod{Context: string(prod.ID), Namespace: namespace, Name: name}, Container: "app"}}
	path := filepath.Join(t.TempDir(), "x.log")
	ended, file, asked := 0, "", ""
	var written logs.Written
	var ends error
	save := func(ctx context.Context, choice string, told func(logs.Written)) {
		c.SaveLog(ctx, prod.ID, of, false, "web.log", func(_ context.Context, name string) (string, error) {
			asked = name
			return choice, nil
		}, told, func(path string, w logs.Written, err error) { ended, file, written, ends = ended+1, path, w, err })
		c.Until(t, "the end", func() bool { return ended > 0 || ctx.Err() != nil })
	}
	save(t.Context(), path, func(logs.Written) {})
	testza.AssertNoError(t, ends)
	testza.AssertEqual(t, "web.log", asked)
	testza.AssertEqual(t, path, file)
	testza.AssertEqual(t, int64(5000), written.Lines)
	text, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, strings.HasPrefix(string(text), "line 0\nline 1\n") && int64(len(text)) == written.Bytes)
	info, err := os.Stat(path)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, os.FileMode(0o600), info.Mode().Perm())

	ended = 0
	save(t.Context(), "", nil)
	testza.AssertEqual(t, "", file, "the user chose nothing")

	// One that is cancelled leaves nothing. It is not over by then.
	prod.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			api.ServeHTTP(w, r)
			if strings.HasSuffix(r.URL.Path, "/log") {
				_ = http.NewResponseController(w).Flush()
				<-r.Context().Done()
			}
		})
	})
	ended = 0
	ctx, cancel := context.WithCancel(t.Context())
	save(ctx, path, func(logs.Written) { cancel() })
	testza.AssertEqual(t, 0, ended)
	c.Until(t, "that the file is gone", func() bool {
		time.AfterFunc(5*time.Millisecond, func() { c.Post(func() {}) })
		_, err := os.Stat(path)
		return os.IsNotExist(err)
	})
}
