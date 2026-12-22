package logs_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/fakecluster/podlogs"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/logs/logstest"
)

var pod = logs.Pod{Context: "ctx", Namespace: "ns", Name: "web"}

// writing serves the log of container app of pod.
func writing(t *testing.T) (*logs.Streamer, *podlogs.Container) {
	all := podlogs.New()
	srv := httptest.NewServer(all.Handler(http.NotFoundHandler()))
	t.Cleanup(srv.Close)
	t.Cleanup(srv.CloseClientConnections)
	clientset, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL})
	testza.AssertNoError(t, err)
	s := logs.NewStreamer(logstest.Provider{Conn: &cluster.Connection{Clientset: clientset}}, t.Context())
	return s, all.Container("ns", "web", "app")
}

// reader takes the lines of a stream, and notes the last one as a client does.
type reader struct {
	*testing.T
	st   *logs.Stream
	mark logs.Mark
	gaps int
	got  []string
}

func follow(t *testing.T, ctx context.Context, s *logs.Streamer, after *logs.Mark) *reader {
	st, err := s.Open(ctx, pod, logs.LogOptions{Container: "app", Follow: true, Timestamps: true, After: after})
	testza.AssertNoError(t, err)
	r := &reader{T: t, st: st}
	if after != nil {
		r.mark = *after
	}
	return r
}

func (r *reader) until(last string) {
	r.Helper()
	for len(r.got) == 0 || r.got[len(r.got)-1] != last {
		b, ok := r.st.Lines(1 << 20)
		if !ok {
			r.Fatalf("ended before %q: %v", last, r.st.Err())
		}
		r.take(b)
	}
}

func (r *reader) take(b logs.Batch) {
	if b.Gap {
		r.gaps++
	}
	for _, l := range b.Lines {
		r.mark.Pass(l)
		r.got = append(r.got, string(l.Text))
	}
}

func numbered(from, to int) (lines []string) {
	for i := from; i < to; i++ {
		lines = append(lines, fmt.Sprint("line ", i))
	}
	return lines
}

// A stream that is opened again behind the last line it had goes on there: with
// many lines of one time, and with a line longer than any buffer.
func TestStream_GoesOnBehindAMark(t *testing.T) {
	s, app := writing(t)
	app.Write(numbered(0, 50)...)
	at := time.Now().Add(-time.Minute)
	long := strings.Repeat("x", 200_000)
	for name, c := range map[string]struct{ before, after []string }{
		"one line at a time":    {numbered(0, 3), numbered(3, 5)},
		"the same line again":   {[]string{"a", "a", "a"}, []string{"a", "a", "b"}},
		"a long line":           {[]string{"a", long}, []string{long + "!", "b"}},
		"nothing new at first":  {[]string{"a"}, nil},
		"an empty line, a time": {[]string{"a", ""}, []string{"", "b"}},
	} {
		for _, together := range []bool{true, false} {
			t.Run(fmt.Sprint(name, ", all at one time ", together), func(t *testing.T) {
				app.Restart()
				write := func(lines []string) {
					if together {
						app.WriteAt(at, lines...)
					} else {
						app.Write(lines...)
					}
				}
				write(c.before)
				r := follow(t, t.Context(), s, nil)
				r.until(c.before[len(c.before)-1])
				for len(r.got) < len(c.before) {
					b, _ := r.st.Lines(1)
					r.take(b)
				}
				write(c.after)
				app.WriteAt(at.Add(time.Hour), "last")
				again := follow(t, t.Context(), s, &r.mark)
				again.until("last")
				testza.AssertEqual(t, append(c.after[:len(c.after):len(c.after)], "last"), again.got)
				testza.AssertEqual(t, 0, again.gaps)
			})
		}
	}
}

func TestStream_SaysThatLinesMayBeMissing(t *testing.T) {
	s, app := writing(t)
	app.Write("a", "b")
	r := follow(t, t.Context(), s, nil)
	r.until("b")
	app.Write("lost")
	app.Rotate()
	app.Write("c", "d")
	again := follow(t, t.Context(), s, &r.mark)
	again.until("d")
	testza.AssertEqual(t, []string{"c", "d"}, again.got)
	testza.AssertEqual(t, 1, again.gaps)

	// The line may be missing in a log that has come to its end, too.
	app.Restart()
	app.Exit()
	over := follow(t, t.Context(), s, &again.mark)
	b, ok := over.st.Lines(1 << 20)
	testza.AssertTrue(t, ok && b.Gap && len(b.Lines) == 0)
	_, ok = over.st.Lines(1 << 20)
	testza.AssertFalse(t, ok)
}

func TestStream_SaysWhyItEnded(t *testing.T) {
	s, app := writing(t)
	drain := func(r *reader) error {
		for b, ok := r.st.Lines(1 << 20); ok; b, ok = r.st.Lines(1 << 20) {
			r.take(b)
		}
		return r.st.Err()
	}
	app.Write("a", "b")
	broken := follow(t, t.Context(), s, nil)
	broken.until("b")
	app.Break()
	testza.AssertNotNil(t, drain(broken))

	ctx, cancel := context.WithCancel(t.Context())
	left := follow(t, ctx, s, nil)
	left.until("b")
	cancel()
	testza.AssertErrorIs(t, drain(left), context.Canceled)

	over := follow(t, t.Context(), s, nil)
	app.Exit()
	testza.AssertNoError(t, drain(over))
	testza.AssertEqual(t, []string{"a", "b"}, over.got)

	app.Refuse(http.StatusForbidden, metav1.StatusReasonForbidden, "you may not")
	testza.AssertTrue(t, apierrors.IsForbidden(drain(follow(t, t.Context(), s, nil))))
}

// Who reads slowly gets everything, in batches that have a size, while the log
// waits for them: no more than a few megabytes are on their way.
func TestStream_WaitsForASlowReader(t *testing.T) {
	s, app := writing(t)
	const lines = 200_000
	text := strings.Repeat("x", 100)
	for i := range lines {
		app.WriteAt(time.Unix(int64(i), 0), text)
	}
	app.Exit()
	r := follow(t, t.Context(), s, nil)
	n := 0
	for b, ok := r.st.Lines(64 << 10); ok; b, ok = r.st.Lines(64 << 10) {
		size := 0
		for _, l := range b.Lines {
			size += len(l.Text)
		}
		if size > 70<<10 {
			t.Fatalf("%d bytes at once", size)
		}
		n += len(b.Lines)
	}
	testza.AssertEqual(t, lines, n)
}

func TestReadPage(t *testing.T) {
	s, app := writing(t)
	app.Write(numbered(0, 1000)...)
	at := time.Now().Add(time.Second)
	app.WriteAt(at, "same", "same", "same")
	read := func(o logs.PageOptions) (texts []string, page logs.Page) {
		t.Helper()
		o.Container = "app"
		if o.Bytes == 0 {
			o.Bytes = 1 << 20
		}
		page, err := s.ReadPage(t.Context(), pod, o)
		testza.AssertNoError(t, err)
		for _, l := range page.Lines {
			texts = append(texts, string(l.Text))
		}
		return texts, page
	}
	got, page := read(logs.PageOptions{Lines: 2})
	testza.AssertEqual(t, []string{"same", "same"}, got)
	testza.AssertTrue(t, page.More)
	mark := logs.Mark{Time: at, Lines: 2}

	// New lines meanwhile do not matter.
	app.WriteAt(at.Add(time.Second), numbered(1000, 1010)...)
	got, page = read(logs.PageOptions{Before: mark, Held: 12, Lines: 101})
	testza.AssertEqual(t, append(numbered(900, 1000), "same"), got)
	testza.AssertTrue(t, page.More)
	mark = logs.Mark{Time: page.Lines[0].Time, Lines: 1}

	// All of it, the newest where there is a limit.
	got, page = read(logs.PageOptions{Before: mark, Held: 113})
	testza.AssertEqual(t, numbered(0, 900), got)
	testza.AssertFalse(t, page.More)
	got, page = read(logs.PageOptions{Before: mark, Held: 113, Bytes: 80})
	testza.AssertEqual(t, numbered(891, 900), got, "the held line takes room too")
	testza.AssertTrue(t, page.More)

	// Nothing is before the first.
	got, page = read(logs.PageOptions{Before: logs.Mark{Time: at.Add(-time.Hour), Lines: 1}, Held: 1013, Lines: 100})
	testza.AssertLen(t, got, 0)
	testza.AssertFalse(t, page.More)

	app.Restart()
	got, _ = read(logs.PageOptions{Lines: 100})
	testza.AssertLen(t, got, 0)
	got, page = read(logs.PageOptions{Previous: true, Lines: 2000})
	testza.AssertLen(t, got, 1013)
	testza.AssertFalse(t, page.More)
	_, err := s.ReadPage(t.Context(), logs.Pod{Context: "ctx", Namespace: "ns", Name: "web-2"}, logs.PageOptions{Container: "app", Previous: true, Bytes: 100})
	testza.AssertTrue(t, apierrors.IsBadRequest(err))
}

// Lines without a time can only be counted.
func TestReadPage_WithoutTimes(t *testing.T) {
	conn := logstest.Connection(t, map[string]logstest.Container{"app": {Chunks: [][]byte{[]byte("a\nb\nc\nd\n")}}})
	s := logs.NewStreamer(logstest.Provider{Conn: conn}, t.Context())
	page, err := s.ReadPage(t.Context(), logs.Pod{Context: "ctx", Namespace: logstest.Namespace, Name: logstest.Pod}, logs.PageOptions{Container: "app", Held: 1, Lines: 3, Bytes: 100})
	testza.AssertNoError(t, err)
	testza.AssertLen(t, page.Lines, 3)
	testza.AssertTrue(t, bytes.Equal(page.Lines[2].Text, []byte("c")))
}
