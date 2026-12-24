package logs

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"time"
)

const (
	historyTimeout = 30 * time.Second
	historyBytes   = 8 << 20

	// stampFormat is how the kubelet writes the time of a line.
	stampFormat = "2006-01-02T15:04:05.000000000Z07:00"
)

// shown is what a websocket's client has of the log of each container.
type shown struct {
	mu sync.Mutex
	of map[string]*part
}

// part is the end of a container's log, from the first line on that the client
// has.
type part struct {
	first Mark
	lines int
	head  []byte // of a line whose rest has not come
	past  bool   // a line of another time has followed the first ones
}

func (s *shown) add(p Piece) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(p.Data) == 0 {
		return
	}
	if s.of == nil {
		s.of = map[string]*part{}
	}
	if s.of[p.Container] == nil {
		s.of[p.Container] = &part{}
	}
	s.of[p.Container].add(p.Data)
}

func (h *part) add(b []byte) {
	h.lines += bytes.Count(b, []byte("\n"))
	for !h.past {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			if len(h.head) < maxStamp {
				h.head = append(h.head, b...)
			}
			return
		}
		t := readLine(append(h.head, b[:i]...)).Time
		h.head, b = nil, b[i+1:]
		if h.first.Lines > 0 && !t.Equal(h.first.Time) {
			h.past = true
			return
		}
		h.first = Mark{Time: t, Lines: h.first.Lines + 1}
	}
}

// before is the part with older lines put before it.
func (h part) before(lines []Line) part {
	m := Mark{Time: lines[0].Time}
	for _, l := range lines {
		if !l.Time.Equal(m.Time) {
			break
		}
		m.Lines++
	}
	if m.Lines == len(lines) && m.Time.Equal(h.first.Time) {
		m.Lines += h.first.Lines
	}
	h.first = m
	h.lines += len(lines)
	return h
}

// history reads up to count lines of each container before those that the client
// has, in the form that the stream has them in.
func (s *Streamer) history(stream *Stream, shown *shown, count int) (lines []string, more bool, err error) {
	ctx, cancel := context.WithTimeout(stream.parent, historyTimeout)
	defer cancel()

	shown.mu.Lock()
	parts := make(map[string]part, len(shown.of))
	for name, h := range shown.of {
		parts[name] = *h
	}
	shown.mu.Unlock()

	type line struct {
		Line
		container string
	}
	var all []line
	pages := map[string][]Line{}
	for name, h := range parts {
		page, err := s.ReadPage(ctx, stream.pod, PageOptions{
			Container: name, Previous: stream.opts.Previous, Before: h.first, Held: h.lines, Lines: count, Bytes: historyBytes,
		})
		if err != nil {
			return nil, false, err
		}
		more = more || page.More
		pages[name] = page.Lines
		for _, l := range page.Lines {
			all = append(all, line{l, name})
		}
	}
	if len(pages) > 1 {
		slices.SortStableFunc(all, func(a, b line) int { return a.Time.Compare(b.Time) })
	}

	lines = make([]string, len(all))
	for i, l := range all {
		if stream.opts.Container == "" {
			lines[i] = "[" + l.container + "] "
		}
		if stream.opts.Timestamps && !l.Time.IsZero() {
			lines[i] += l.Time.Format(stampFormat) + " "
		}
		lines[i] += string(l.Text)
	}

	shown.mu.Lock()
	defer shown.mu.Unlock()
	for name, older := range pages {
		if len(older) > 0 {
			// What has come meanwhile is behind these.
			h := shown.of[name]
			*h = h.before(older)
		}
	}
	return lines, more, nil
}
