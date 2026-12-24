package logs

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/logs/logstest"
)

type historyFrame struct {
	Type    string   `json:"type"`
	Lines   []string `json:"lines"`
	HasMore bool     `json:"has_more"`
	Error   string   `json:"error"`
}

// scrollingConn is a client that asks for older lines once the log has ended, so
// many at a time, until there are none.
type scrollingConn struct {
	*recordingConn
	count int
	asks  chan []byte
	pages []historyFrame
}

func (c *scrollingConn) ReadMessage() (int, []byte, error) {
	if msg, ok := <-c.asks; ok {
		return textMessage, msg, nil
	}
	return 0, nil, fmt.Errorf("closed")
}

func (c *scrollingConn) WriteMessage(messageType int, data []byte) error {
	var frame historyFrame
	if messageType == textMessage {
		_ = json.Unmarshal(data, &frame)
	}
	switch frame.Type {
	case "eof":
	case "history":
		c.pages = append(c.pages, frame)
		if !frame.HasMore || frame.Error != "" {
			close(c.asks)
			return nil
		}
	default:
		return c.recordingConn.WriteMessage(messageType, data)
	}
	c.asks <- []byte(fmt.Sprintf(`{"type":"load_history","count":%d}`, c.count))
	return nil
}

// stamped is a log of lines a second apart, from a second on.
func stamped(name string, from, n int) []byte {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "2026-01-01T00:00:%02d.%09dZ %s %d\n", from+i, 5, name, i)
	}
	return []byte(b.String())
}

func scroll(t *testing.T, containers map[string]logstest.Container, opts LogOptions, count int) (string, []historyFrame) {
	t.Helper()
	s := newTestStreamer(logstest.Provider{Conn: logstest.Connection(t, containers)})
	id, err := s.StartStream("ctx", logstest.Namespace, logstest.Pod, opts)
	testza.AssertNoError(t, err)
	ws := &scrollingConn{recordingConn: newRecordingConn(t), count: count, asks: make(chan []byte, 1)}
	s.HandleConn(id, ws)
	return string(binaryPayload(ws.frames)), ws.pages
}

// All of an ended log can be read backwards, each line once.
func TestHistory_OfAnEndedLog(t *testing.T) {
	log := stamped("app", 0, 10)
	tail := int64(3)
	for _, previous := range []bool{false, true} {
		c := logstest.Container{Chunks: [][]byte{log}, Previous: [][]byte{[]byte("2026-01-01T00:00:00Z not this one\n")}}
		if previous {
			c.Chunks, c.Previous = c.Previous, c.Chunks
		}
		text, pages := scroll(t, map[string]logstest.Container{"app": c}, LogOptions{Container: "app", Previous: previous, Timestamps: true, TailLines: &tail}, 4)
		for _, p := range pages {
			testza.AssertEqual(t, "", p.Error)
			if len(p.Lines) > 0 {
				text = strings.Join(p.Lines, "\n") + "\n" + text
			}
		}
		testza.AssertEqual(t, string(log), text)
	}
}

func TestHistory_OfAllContainers(t *testing.T) {
	tail := int64(1)
	text, pages := scroll(t, map[string]logstest.Container{
		"a": {Chunks: [][]byte{stamped("a", 0, 3)}},
		"b": {Chunks: [][]byte{stamped("b", 1, 3)}},
		"i": {Chunks: [][]byte{stamped("i", 0, 1)}, Init: true},
	}, LogOptions{Timestamps: true, TailLines: &tail}, 10)
	testza.AssertEqual(t, 3, strings.Count(text, "\n"))
	testza.AssertContains(t, text, "[i] 2026-01-01T00:00:00.000000005Z i 0\n")
	testza.AssertEqual(t, []string{
		"[a] 2026-01-01T00:00:00.000000005Z a 0",
		"[a] 2026-01-01T00:00:01.000000005Z a 1",
		"[b] 2026-01-01T00:00:01.000000005Z b 0",
		"[b] 2026-01-01T00:00:02.000000005Z b 1",
	}, sortedByContainer(pages[0].Lines))
	testza.AssertFalse(t, pages[len(pages)-1].HasMore)
}

func sortedByContainer(lines []string) []string {
	var a, b []string
	for _, l := range lines {
		if strings.HasPrefix(l, "[a]") {
			a = append(a, l)
		} else {
			b = append(b, l)
		}
	}
	return append(a, b...)
}

// lostProvider loses its connection after the stream has begun.
type lostProvider struct {
	logstest.Provider
	asked atomic.Int32
}

func (p *lostProvider) GetConnection(id string) (*cluster.Connection, error) {
	if p.asked.Add(1) > 2 {
		return nil, errors.New("not connected")
	}
	return p.Provider.GetConnection(id)
}

// A request that fails is answered too: the viewer would wait for it forever.
func TestHistory_AnswersAlsoWhenItFails(t *testing.T) {
	conn := logstest.Connection(t, map[string]logstest.Container{"app": {Chunks: [][]byte{stamped("app", 0, 1)}}})
	s := newTestStreamer(&lostProvider{Provider: logstest.Provider{Conn: conn}})
	id, err := s.StartStream("ctx", logstest.Namespace, logstest.Pod, LogOptions{Container: "app"})
	testza.AssertNoError(t, err)
	ws := &scrollingConn{recordingConn: newRecordingConn(t), count: 1, asks: make(chan []byte, 1)}
	s.HandleConn(id, ws)
	testza.AssertLen(t, ws.pages, 1)
	testza.AssertEqual(t, "not connected", ws.pages[0].Error)
	testza.AssertTrue(t, ws.pages[0].HasMore)
}
