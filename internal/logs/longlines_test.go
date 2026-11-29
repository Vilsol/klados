package logs

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/logs/logstest"
)

// streamAllContainers runs every container's log through StartStream with no
// container selected, returning the lines each container's frames carried.
func streamAllContainers(t *testing.T, containers map[string]logstest.Container) map[string][]string {
	t.Helper()
	s := newTestStreamer(logstest.Provider{Conn: logstest.Connection(t, containers)})
	id, err := s.StartStream("ctx", logstest.Namespace, logstest.Pod, LogOptions{})
	testza.AssertNoError(t, err)

	ws := newRecordingConn(t)
	s.HandleConn(id, ws)

	lines := map[string][]string{}
	for _, f := range ws.frames {
		if f.messageType != binaryMessage {
			continue
		}
		data := string(f.data)
		testza.AssertTrue(t, strings.HasSuffix(data, "\n"), "frame is not one whole line")
		name, line, ok := strings.Cut(strings.TrimPrefix(strings.TrimSuffix(data, "\n"), "["), "] ")
		testza.AssertTrue(t, ok, "frame has no container prefix")
		lines[name] = append(lines[name], line)
	}
	return lines
}

// chunked serves s in reads of at most 32 KiB, as an API server would.
func chunked(s string) [][]byte {
	var out [][]byte
	for len(s) > 0 {
		n := min(len(s), 32<<10)
		out = append(out, []byte(s[:n]))
		s = s[n:]
	}
	return out
}

func TestAllContainers_LongLinePassesThrough(t *testing.T) {
	long := strings.Repeat("x", 200<<10)
	lines := streamAllContainers(t, map[string]logstest.Container{
		"a": {Chunks: chunked("before\n" + long + "\nafter\n")},
		"b": {Chunks: [][]byte{[]byte("other\n")}},
	})

	testza.AssertEqual(t, []string{"before", long, "after"}, lines["a"])
	testza.AssertEqual(t, []string{"other"}, lines["b"])
}

func TestAllContainers_LineOverTheBoundIsSplit(t *testing.T) {
	// A three-byte rune straddles the bound so the cut has to back off.
	head := strings.Repeat("x", maxLineBytes-1) + "€"
	tail := strings.Repeat("y", 10)
	lines := streamAllContainers(t, map[string]logstest.Container{
		"a": {Chunks: chunked(head + tail + "\nafter\n")},
	})

	testza.AssertLen(t, lines["a"], 3)
	for _, l := range lines["a"] {
		testza.AssertTrue(t, len(l) <= maxLineBytes)
		testza.AssertTrue(t, utf8.ValidString(l))
	}
	testza.AssertEqual(t, head+tail, lines["a"][0]+lines["a"][1])
	testza.AssertEqual(t, "after", lines["a"][2])
}

func TestFetchHistory_LongLinePassesThrough(t *testing.T) {
	long := strings.Repeat("z", 200<<10)
	s := newTestStreamer(logstest.Provider{Conn: logstest.Connection(t, map[string]logstest.Container{
		"app": {Chunks: chunked("first\n" + long + "\nlast\n")},
	})})
	stream := &logStream{ctxName: "ctx", ns: logstest.Namespace, podName: logstest.Pod, opts: LogOptions{Container: "app"}, cancel: func() {}}

	lines, _, err := s.fetchHistory(stream, 100, 0)

	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"first", long, "last"}, lines)
}
