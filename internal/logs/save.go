package logs

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
)

// atOnce is how many logs WriteAll reads at once; those of more containers come
// after those of the first ones.
const atOnce = 100

// Whole is the log of a container, all that the cluster has of it. Prefix stands
// before its lines.
type Whole struct {
	Pod       Pod
	Container string
	Previous  bool
	Prefix    string
}

// Written is how much of some logs was written, and of how many containers there
// was none to read.
type Written struct {
	Lines, Bytes int64
	Without      int
}

// WriteAll writes logs in the order of the times of their lines, with those times if
// it is to. What of them is in memory is a line of each. told hears how much was
// written, a few times a second. A log that breaks off is an error; one that the
// cluster does not give is left out, if there is another.
func (s *Streamer) WriteAll(ctx context.Context, w io.Writer, of []Whole, times bool, told func(Written)) (Written, error) {
	out := &writing{w: bufio.NewWriterSize(w, 64<<10), times: times, told: told}
	var why error
	for some := range slices.Chunk(of, atOnce) {
		if err := s.writeSome(ctx, out, some, &why); err != nil {
			return out.Written, err
		}
	}
	if out.Without == len(of) && why != nil {
		return out.Written, why
	}
	return out.Written, out.w.Flush()
}

type writing struct {
	Written
	w     *bufio.Writer
	times bool
	told  func(Written)
	last  time.Time
}

// reader is a log with its next line.
type reader struct {
	Whole
	*bufio.Scanner
	next Line
	at   time.Time // that of the line, or of the one before
}

func (r *reader) read() (bool, error) {
	if !r.Scan() {
		if err := r.Err(); err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		return false, nil
	}
	if r.next = readLine(r.Bytes()); !r.next.Time.IsZero() {
		r.at = r.next.Time
	}
	return true, nil
}

func (s *Streamer) writeSome(ctx context.Context, out *writing, of []Whole, why *error) error {
	type opened struct {
		at  int
		rc  io.ReadCloser
		err error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	come := make(chan opened)
	for i, l := range of {
		go func() {
			conn, err := s.connMgr.GetConnection(l.Pod.Context)
			o := opened{at: i, err: err}
			if err == nil {
				o.rc, o.err = conn.Clientset.CoreV1().Pods(l.Pod.Namespace).GetLogs(l.Pod.Name, &corev1.PodLogOptions{Container: l.Container, Previous: l.Previous, Timestamps: true}).Stream(ctx)
			}
			come <- o
		}()
	}
	var logs []*reader
	for range of {
		o := <-come
		if o.err != nil {
			out.Without++
			*why = cmp.Or(*why, o.err)
			continue
		}
		defer o.rc.Close()
		logs = append(logs, &reader{Whole: of[o.at], Scanner: newLineScanner(o.rc)})
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	order := func(a, b *reader) int {
		return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.Pod.Name, b.Pod.Name), cmp.Compare(a.Container, b.Container))
	}
	next := logs[:0]
	for _, r := range logs {
		if ok, err := r.read(); err != nil {
			return err
		} else if ok {
			next = append(next, r)
		}
	}
	slices.SortFunc(next, order)
	for len(next) > 0 {
		r := next[0]
		if err := out.line(r); err != nil {
			return err
		}
		ok, err := r.read()
		if err != nil {
			return err
		}
		if !ok {
			next = next[1:]
			continue
		}
		at, _ := slices.BinarySearchFunc(next[1:], r, order)
		copy(next, next[1:at+1])
		next[at] = r
	}
	return ctx.Err()
}

func (out *writing) line(r *reader) error {
	if out.times && !r.next.Time.IsZero() {
		out.Bytes += int64(len(r.next.Time.Format(time.RFC3339Nano)) + 1)
		_, _ = out.w.WriteString(r.next.Time.Format(time.RFC3339Nano) + " ")
	}
	_, _ = out.w.WriteString(r.Prefix)
	_, _ = out.w.Write(r.next.Text)
	if err := out.w.WriteByte('\n'); err != nil {
		return err
	}
	out.Lines++
	out.Bytes += int64(len(r.Prefix) + len(r.next.Text) + 1)
	if now := time.Now(); out.told != nil && out.Lines%256 == 0 && now.Sub(out.last) > 200*time.Millisecond {
		out.last = now
		out.told(out.Written)
	}
	return nil
}
