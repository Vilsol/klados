package logs

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
)

// maxStamp is more than a line's time takes.
const maxStamp = 64

// Line is a line of one container's log.
type Line struct {
	// Time is when it was written, by the clock of the node; zero if the log
	// does not say.
	Time time.Time
	Text []byte
}

// readLine takes the time off a line as the API server sends it with
// Timestamps.
func readLine(b []byte) Line {
	if i := bytes.IndexByte(b[:min(len(b), maxStamp)], ' '); i > 0 {
		if t, err := time.Parse(time.RFC3339Nano, string(b[:i])); err == nil {
			return Line{Time: t, Text: b[i+1:]}
		}
	}
	// An empty line is sent as its time alone, by some.
	if t, err := time.Parse(time.RFC3339Nano, string(b[:min(len(b), maxStamp)])); err == nil {
		return Line{Time: t}
	}
	return Line{Text: b}
}

// Mark is a place in a container's log: next to so many lines of that time. The
// API knows no better one.
type Mark struct {
	Time  time.Time
	Lines int
}

// Pass moves the mark behind a line. One without a time leaves it.
func (m *Mark) Pass(l Line) {
	switch {
	case l.Time.IsZero():
	case l.Time.Equal(m.Time):
		m.Lines++
	default:
		*m = Mark{Time: l.Time, Lines: 1}
	}
}

// pass reads a log that begins in the second of the mark up to what comes behind
// it, and returns the beginning of that. gap: the line at the mark is not there,
// so there may have been others.
func (m Mark) pass(br *bufio.Reader) (first []byte, gap bool, err error) {
	for left := m.Lines; left > 0; {
		b, err := br.ReadSlice('\n')
		t := readLine(bytes.TrimSuffix(b, []byte("\n"))).Time
		if len(b) > 0 && (t.IsZero() || t.After(m.Time)) {
			if errors.Is(err, bufio.ErrBufferFull) {
				err = nil // the rest of it is read next
			}
			return bytes.Clone(b), left == m.Lines, err
		}
		for errors.Is(err, bufio.ErrBufferFull) {
			_, err = br.ReadSlice('\n')
		}
		if t.Equal(m.Time) {
			left--
		}
		if err != nil {
			return nil, err == io.EOF && left == m.Lines, err
		}
	}
	return nil, false, nil
}

// Batch is what a container wrote since the last one.
type Batch struct {
	Lines []Line
	// Gap: lines may be missing before these. The end of the log may have
	// come without any.
	Gap bool
}

// Lines waits for lines of the container of a stream with Timestamps, and gives
// all that are there by then, up to about that many bytes. False is the end, and
// Err says of what.
func (st *Stream) Lines(limit int) (Batch, bool) {
	var out Batch
	size := 0
	for size < limit {
		var p Piece
		ok := false
		if len(out.Lines) == 0 {
			p, ok = st.Next()
		} else {
			select {
			case p, ok = <-st.buf:
			default:
				return out, true
			}
		}
		if !ok {
			if len(st.partial) > 0 {
				out.Lines = append(out.Lines, readLine(st.partial))
				st.partial = nil
			}
			return out, len(out.Lines) > 0 || out.Gap
		}
		if p.Err != nil {
			st.err = p.Err
			continue
		}
		out.Gap = out.Gap || p.Gap
		size += len(p.Data)
		out.Lines = st.split(out.Lines, p.Data)
	}
	return out, true
}

// split adds the lines that end in b, and keeps the rest for the next time.
func (st *Stream) split(lines []Line, b []byte) []Line {
	for {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			if st.partial = append(st.partial, b...); len(st.partial) >= maxLineBytes {
				lines = append(lines, readLine(st.partial))
				st.partial = nil
			}
			return lines
		}
		line := b[:i]
		if len(st.partial) > 0 {
			line = append(st.partial, line...)
			st.partial = nil
		}
		lines = append(lines, readLine(line))
		b = b[i+1:]
	}
}

// followBatch is how many bytes Follow gives at once, about a millisecond's work
// for a window, unless LogOptions.Hold says so.
const followBatch = 512 << 10

// Follow gives fn what a container writes, with times, until its log ends (nil)
// or ctx does. fn runs in post, and gets the next lines only once it has returned.
func (s *Streamer) Follow(ctx context.Context, pod Pod, opts LogOptions, post func(fn func()), fn func(Batch)) error {
	opts.Follow, opts.Timestamps = true, true
	stream, err := s.Open(ctx, pod, opts)
	if err != nil {
		return err
	}
	limit := cmp.Or(opts.Hold, followBatch)
	for lines, ok := stream.Lines(limit); ok; lines, ok = stream.Lines(limit) {
		taken := make(chan struct{})
		post(func() {
			fn(lines)
			close(taken)
		})
		select {
		case <-taken:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return stream.Err()
}

// Err is why a stream has ended: nil at the end of the log.
func (st *Stream) Err() error {
	if st.err != nil {
		return st.err
	}
	return st.parent.Err()
}

// PageOptions say which part of a container's log to read.
type PageOptions struct {
	Container string
	Previous  bool
	// Before is the first of the Held lines that the reader has, which are the
	// last ones of the log. Without any it is the end.
	Before Mark
	Held   int
	// Lines is how many to read at most, 0 for all, and Bytes how many bytes
	// of all that is read to keep, the newest.
	Lines, Bytes int
}

// Page is a part of a log.
type Page struct {
	Lines []Line
	// More: there are, or may be, older ones.
	More bool
}

// ReadPage reads the lines of a container before a place in its log, which does
// not stream backwards: it is asked for so many lines from its end, and the rest
// is not read.
func (s *Streamer) ReadPage(ctx context.Context, pod Pod, opts PageOptions) (Page, error) {
	conn, err := s.connMgr.GetConnection(pod.Context)
	if err != nil {
		return Page{}, err
	}
	ask := &corev1.PodLogOptions{Container: opts.Container, Previous: opts.Previous, Timestamps: true}
	if opts.Lines > 0 {
		tail := int64(opts.Held + opts.Lines)
		ask.TailLines = &tail
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	rc, err := conn.Clientset.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, ask).Stream(ctx)
	if err != nil {
		return Page{}, err
	}
	defer rc.Close()

	var page Page
	size, read, same, dropped := 0, 0, 0, false
	scanner := newLineScanner(rc)
	toEnd := true
	for scanner.Scan() {
		l := readLine(slices.Clone(scanner.Bytes()))
		if !opts.Before.Time.IsZero() && l.Time.After(opts.Before.Time) {
			toEnd = false
			break
		}
		if l.Time.Equal(opts.Before.Time) {
			same++
		}
		read++
		page.Lines = append(page.Lines, l)
		for size += len(l.Text); size > opts.Bytes; dropped = true {
			size -= len(page.Lines[0].Text)
			page.Lines = page.Lines[1:]
		}
	}
	if err := scanner.Err(); err != nil && err != io.EOF {
		return Page{}, err
	}
	held := min(same, opts.Before.Lines)
	if opts.Before.Time.IsZero() {
		held = opts.Held // lines without a time can only be counted
	}
	page.Lines = page.Lines[:max(len(page.Lines)-held, 0)]
	switch {
	case dropped:
		page.More = true
	case opts.Lines == 0:
	case toEnd && opts.Held == 0:
		page.More = read == opts.Lines
	default:
		page.More = len(page.Lines) > 0
	}
	return page, nil
}
