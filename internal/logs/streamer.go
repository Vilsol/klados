package logs

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/sasha-s/go-deadlock"
	"io"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Vilsol/slox"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/cluster"
)

const (
	// logBufSize is how many pieces of at most readSize a stream holds for a
	// slow reader, and lineBufSize how many when they are whole lines, which
	// may be of maxLineBytes: some megabytes either way. Beyond that the
	// container's log waits where it is.
	logBufSize  = 1024
	lineBufSize = 64
	readSize    = 4096
)

// maxLineBytes bounds the memory one log line can take where logs are read
// line by line (multi-container streams, history). A longer line is cut into
// pieces of at most this size, each passed on as its own line.
const maxLineBytes = 1 << 20

func newLineScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64<<10), maxLineBytes)
	scanner.Split(scanBoundedLines)
	return scanner
}

// scanBoundedLines is bufio.ScanLines that, once a line fills maxLineBytes,
// emits that much of it instead of failing, leaving a rune the cut would
// split for the next piece.
func scanBoundedLines(data []byte, atEOF bool) (int, []byte, error) {
	advance, token, err := bufio.ScanLines(data, atEOF)
	if advance > 0 || token != nil || err != nil || len(data) < maxLineBytes {
		return advance, token, err
	}
	cut := maxLineBytes
	for i := cut - 1; i >= cut-utf8.UTFMax; i-- {
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:cut]) {
				cut = i
			}
			break
		}
	}
	return cut, data[:cut], nil
}

// Conn is the subset of a websocket connection the log plane needs. Both
// gofiber/websocket and gorilla/websocket conns satisfy it, keeping this
// package independent of the HTTP stack that upgraded the connection.
type Conn interface {
	ReadMessage() (messageType int, p []byte, err error)
	WriteMessage(messageType int, data []byte) error
}

// RFC 6455 opcodes, matching the constants of both websocket libraries.
const (
	textMessage   = 1
	binaryMessage = 2
)

type LogOptions struct {
	Follow     bool   `json:"follow"`
	TailLines  *int64 `json:"tailLines"`
	Timestamps bool   `json:"timestamps"`
	Previous   bool   `json:"previous"`
	Container  string `json:"container"`
	// After begins behind the lines up to a Mark, and not at TailLines. It
	// takes Timestamps and a Container.
	After *Mark `json:"-"`
	// Hold is how many bytes wait for a slow reader, about; 0 for some megabytes.
	Hold int `json:"-"`
}

// Pod names the pod whose logs are read. Context is a context id.
type Pod struct{ Context, Namespace, Name string }

// Piece is a part of the log of one container.
type Piece struct {
	Container string
	// Data is what was there to read, which may end inside a line, even
	// inside a rune; of all containers at once it is one whole line.
	Data []byte
	// Gap: lines may be missing before Data, which may be none
	// (LogOptions.After).
	Gap bool
	// Err ends the log of the container: it could not be opened, or, if
	// Broke, broke off. A log that has come to its end just ends.
	Err   error
	Broke bool
}

// Stream is a log as it arrives. It ends with the ctx it was opened with.
type Stream struct {
	pod    Pod
	opts   LogOptions
	ctx    context.Context
	cancel context.CancelFunc
	buf    chan Piece

	// attached: somebody reads one of StartStream, or did. Streamer.mu held.
	attached bool

	// Of Lines.
	parent  context.Context
	partial []byte
	err     error
}

// Next waits for the next Piece; false is the end. What nobody takes waits in
// the container's log, but for a few megabytes.
func (st *Stream) Next() (Piece, bool) {
	p, ok := <-st.buf
	return p, ok
}

// attachTime is how long a stream that nobody reads is kept: it holds a request
// to the cluster, and a plugin can open any number.
const attachTime = time.Minute

type ConnectionProvider interface {
	GetConnection(contextName string) (*cluster.Connection, error)
}

type Streamer struct {
	mu      deadlock.Mutex
	streams map[string]*Stream
	connMgr ConnectionProvider
	ctx     context.Context
}

func NewStreamer(connMgr ConnectionProvider, ctx context.Context) *Streamer {
	return &Streamer{
		streams: make(map[string]*Stream),
		connMgr: connMgr,
		ctx:     ctx,
	}
}

// StartStream opens a stream that HandleConn gives to a websocket. It lasts until
// StopStream, or the end of that.
func (s *Streamer) StartStream(ctxName, ns, podName string, opts LogOptions) (string, error) {
	id, err := newID()
	if err != nil {
		return "", err
	}
	stream, err := s.Open(cluster.FailFast(context.Background()), Pod{ctxName, ns, podName}, opts)
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	s.streams[id] = stream
	s.mu.Unlock()
	time.AfterFunc(attachTime, func() {
		s.mu.Lock()
		attached := stream.attached
		s.mu.Unlock()
		if !attached {
			s.StopStream(id)
		}
	})

	slox.Debug(s.ctx, "log stream started", "id", id, "pod", podName, "container", opts.Container, "ns", ns)
	return id, nil
}

// Open streams the log of a container, or of all if none is named, until it
// ends or ctx does. What becomes of it while the cluster is down is up to the
// ctx (see cluster.Manager.Serve).
func (s *Streamer) Open(ctx context.Context, pod Pod, opts LogOptions) (*Stream, error) {
	if _, err := s.connMgr.GetConnection(pod.Context); err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}
	size := logBufSize
	if opts.Container == "" {
		size = lineBufSize
	} else if opts.Hold > 0 {
		size = max(opts.Hold/readSize, 1)
	}
	st := &Stream{pod: pod, opts: opts, parent: ctx, buf: make(chan Piece, size)}
	st.ctx, st.cancel = context.WithCancel(ctx)
	go func() {
		defer st.cancel()
		defer close(st.buf)
		if opts.Container == "" {
			s.readAllContainers(st)
		} else {
			s.readContainer(st, opts.Container)
		}
	}()
	return st, nil
}

// give waits until there is room for a piece; false if the stream ended.
func (st *Stream) give(p Piece) bool {
	select {
	case st.buf <- p:
		return true
	case <-st.ctx.Done():
		return false
	}
}

func (s *Streamer) readAllContainers(st *Stream) {
	conn, err := s.connMgr.GetConnection(st.pod.Context)
	if err != nil {
		slox.Warn(s.ctx, "log stream lost connection", "pod", st.pod.Name, "error", err)
		st.give(Piece{Err: err})
		return
	}

	pod, err := conn.Clientset.CoreV1().Pods(st.pod.Namespace).Get(st.ctx, st.pod.Name, metav1.GetOptions{})
	if err != nil {
		slox.Warn(s.ctx, "log stream failed to get pod", "pod", st.pod.Name, "error", err)
		st.give(Piece{Err: err})
		return
	}

	var wg sync.WaitGroup
	for _, c := range pod.Spec.Containers {
		wg.Go(func() { s.readContainer(st, c.Name) })
	}
	wg.Wait()
}

func (s *Streamer) readContainer(st *Stream, container string) {
	conn, err := s.connMgr.GetConnection(st.pod.Context)
	if err != nil {
		slox.Warn(s.ctx, "log stream lost connection", "container", container, "error", err)
		st.give(Piece{Err: err})
		return
	}

	opts := &corev1.PodLogOptions{
		Container:  container,
		Follow:     st.opts.Follow,
		Timestamps: st.opts.Timestamps,
		Previous:   st.opts.Previous,
		TailLines:  st.opts.TailLines,
	}
	if st.opts.After != nil {
		opts.TailLines, opts.SinceTime = nil, &metav1.Time{Time: st.opts.After.Time}
	}

	rc, err := conn.Clientset.CoreV1().Pods(st.pod.Namespace).GetLogs(st.pod.Name, opts).Stream(st.ctx)
	if err != nil {
		slox.Warn(s.ctx, "log stream open failed", "container", container, "error", err)
		st.give(Piece{Container: container, Err: err})
		return
	}
	defer rc.Close()

	if st.opts.Container != "" {
		err = st.readRaw(rc)
	} else {
		scanner := newLineScanner(rc)
		for scanner.Scan() {
			if !st.give(Piece{Container: container, Data: []byte(scanner.Text() + "\n")}) {
				return
			}
		}
		err = scanner.Err()
	}
	if err != nil && st.ctx.Err() == nil {
		slox.Warn(s.ctx, "log stream read error", "container", container, "error", err)
		st.give(Piece{Container: container, Err: err, Broke: true})
	}
}

// readRaw passes on the log of the stream's one container; nil at its end.
func (st *Stream) readRaw(rc io.Reader) error {
	if st.opts.After != nil {
		br := bufio.NewReaderSize(rc, maxStamp+readSize)
		first, gap, err := st.opts.After.pass(br)
		if (len(first) > 0 || gap) && !st.give(Piece{Container: st.opts.Container, Data: first, Gap: gap}) {
			return nil
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		rc = br
	}
	buf := make([]byte, readSize)
	for {
		n, err := rc.Read(buf)
		if n > 0 && !st.give(Piece{Container: st.opts.Container, Data: bytes.Clone(buf[:n])}) {
			return nil
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// OpenLogs returns a pod's logs as one non-following stream, for downloads.
// With no container set, every spec container follows the previous one, each
// line prefixed with [name] as in the live view; containers whose logs cannot
// be opened are skipped as long as one can.
func (s *Streamer) OpenLogs(ctx context.Context, ctxName, ns, podName string, opts LogOptions) (io.ReadCloser, error) {
	conn, err := s.connMgr.GetConnection(ctxName)
	if err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}
	ctx = cluster.FailFast(ctx)
	pods := conn.Clientset.CoreV1().Pods(ns)
	open := func(container string) (io.ReadCloser, error) {
		return pods.GetLogs(podName, &corev1.PodLogOptions{
			Container:  container,
			Timestamps: opts.Timestamps,
			Previous:   opts.Previous,
			TailLines:  opts.TailLines,
		}).Stream(ctx)
	}

	if opts.Container != "" {
		return open(opts.Container)
	}

	pod, err := pods.Get(ctx, podName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("getting pod: %w", err)
	}
	var names []string
	var streams []io.ReadCloser
	var firstErr error
	for _, c := range pod.Spec.Containers {
		rc, err := open(c.Name)
		if err != nil {
			slox.Warn(s.ctx, "log download skipping container", "pod", podName, "container", c.Name, "error", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		names = append(names, c.Name)
		streams = append(streams, rc)
	}
	if len(streams) == 0 {
		return nil, fmt.Errorf("opening container logs: %w", firstErr)
	}

	pr, pw := io.Pipe()
	go func() {
		var err error
		for i, rc := range streams {
			if err == nil {
				err = copyPrefixed(pw, rc, "["+names[i]+"] ")
			}
			_ = rc.Close()
		}
		_ = pw.CloseWithError(err)
	}()
	return pr, nil
}

func copyPrefixed(w io.Writer, r io.Reader, prefix string) error {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if line[len(line)-1] != '\n' {
				line = append(line, '\n')
			}
			if _, werr := w.Write(append([]byte(prefix), line...)); werr != nil {
				return werr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// lockedConn serializes writes: gorilla allows only one concurrent writer and panics otherwise.
type lockedConn struct {
	Conn
	mu sync.Mutex
}

func (c *lockedConn) WriteMessage(messageType int, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Conn.WriteMessage(messageType, data)
}

// frame is a Piece as a websocket message, nil for none. Log bytes ride binary
// frames because a read can end inside a multi-byte rune and browsers fail the
// connection on a text frame that is not valid UTF-8; text frames carry only
// JSON control messages. The client hears of a container whose log could not be
// opened; for one that broke off, the end of the stream has to do.
func (st *Stream) frame(p Piece) (messageType int, data []byte) {
	switch {
	case p.Err != nil && !p.Broke && p.Container != "":
		data, _ = json.Marshal(map[string]any{"type": "error", "message": p.Err.Error()})
		return textMessage, data
	case p.Err != nil:
		return 0, nil
	case st.opts.Container == "":
		return binaryMessage, append([]byte("["+p.Container+"] "), p.Data...)
	}
	return binaryMessage, p.Data
}

func (s *Streamer) HandleConn(streamID string, rawConn Conn) {
	conn := &lockedConn{Conn: rawConn}

	s.mu.Lock()
	stream, ok := s.streams[streamID]
	if ok {
		stream.attached = true
	}
	s.mu.Unlock()

	if !ok {
		_ = conn.WriteMessage(textMessage, []byte(`{"type":"error","message":"stream not found"}`))
		return
	}
	// Whatever ends the connection ends the stream; its readers would
	// otherwise wait on a full buffer forever, holding their log requests.
	defer s.StopStream(streamID)

	go func() {
		// A client gone while the log is quiet ends the stream too.
		defer stream.cancel()
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var req struct {
				Type        string `json:"type"`
				Count       int    `json:"count"`
				AlreadyHave int    `json:"alreadyHave"`
			}
			if err := json.Unmarshal(msg, &req); err != nil {
				continue
			}
			if req.Type == "load_history" && req.Count > 0 {
				lines, hasMore, err := s.fetchHistory(stream, req.Count, req.AlreadyHave)
				if err != nil {
					slox.Debug(s.ctx, "log history fetch failed", "id", streamID, "error", err)
					// Answered all the same: the viewer waits for it, and asks again.
					lines, hasMore = []string{}, true
				}
				resp, _ := json.Marshal(map[string]any{
					"type":     "history",
					"lines":    lines,
					"has_more": hasMore,
				})
				_ = conn.WriteMessage(textMessage, resp)
			}
		}
	}()

	for p, ok := stream.Next(); ok; p, ok = stream.Next() {
		messageType, data := stream.frame(p)
		if data == nil {
			continue
		}
		if err := conn.WriteMessage(messageType, data); err != nil {
			slox.Warn(s.ctx, "log ws write error", "id", streamID, "error", err)
			return
		}
	}
	_ = conn.WriteMessage(textMessage, []byte(`{"type":"eof"}`))

	slox.Debug(s.ctx, "log stream closed", "id", streamID)
}

func (s *Streamer) fetchHistory(stream *Stream, count, alreadyHave int) ([]string, bool, error) {
	conn, err := s.connMgr.GetConnection(stream.pod.Context)
	if err != nil {
		return nil, false, err
	}

	tailLines := int64(alreadyHave + count)
	logOpts := &corev1.PodLogOptions{
		Container:  stream.opts.Container,
		TailLines:  &tailLines,
		Timestamps: true,
	}

	rc, err := conn.Clientset.CoreV1().Pods(stream.pod.Namespace).GetLogs(stream.pod.Name, logOpts).Stream(cluster.FailFast(context.Background()))
	if err != nil {
		return nil, false, err
	}
	defer rc.Close()

	var lines []string
	totalScanned := 0
	scanner := newLineScanner(rc)
	for scanner.Scan() {
		if totalScanned < count {
			lines = append(lines, scanner.Text())
		}
		totalScanned++
	}

	if int64(totalScanned) >= tailLines {
		// Normal case: pod has more history beyond what we fetched
		return lines, true, nil
	}

	// Pod has fewer lines than tailLines — some lines we kept may already be
	// in the client's buffer. Only return the genuinely new (oldest) lines.
	genuinelyNew := totalScanned - alreadyHave
	if genuinelyNew <= 0 {
		return []string{}, false, nil
	}
	if genuinelyNew < len(lines) {
		return lines[:genuinelyNew], false, nil
	}
	return lines, false, nil
}

func (s *Streamer) StopStream(streamID string) {
	s.mu.Lock()
	stream, ok := s.streams[streamID]
	if ok {
		delete(s.streams, streamID)
	}
	s.mu.Unlock()

	if ok {
		stream.cancel()
	}
}

func (s *Streamer) StopAll() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for id, stream := range s.streams {
		stream.cancel()
		delete(s.streams, id)
	}
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generating id: %w", err)
	}
	return hex.EncodeToString(b), nil
}
