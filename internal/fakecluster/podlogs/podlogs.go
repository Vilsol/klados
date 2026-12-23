// Package podlogs is the log endpoint of a fake cluster's pods, as the API
// server has it: follow, previous, tailLines, sinceTime, timestamps. Every
// container writes by itself, by its name (Generated), until a test has taken it
// over with Logs.Container.
package podlogs

import (
	"bufio"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Logs has the logs of all containers.
type Logs struct {
	began time.Time

	mu         sync.Mutex
	containers map[string]*Container
	last       time.Time
	reading    atomic.Int32
}

func New() *Logs { return &Logs{began: time.Now(), containers: map[string]*Container{}} }

// Handler answers for the logs, and lets next answer for the rest.
func (l *Logs) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// api v1 namespaces <ns> pods <name> log
		p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if r.Method != http.MethodGet || len(p) != 7 || p[2] != "namespaces" || p[4] != "pods" || p[6] != "log" {
			next.ServeHTTP(w, r)
			return
		}
		l.serve(w, r, p[3], p[5])
	})
}

// Reading is how many logs are being read now.
func (l *Logs) Reading() int { return int(l.reading.Load()) }

// Container is one that a test writes for.
type Container struct {
	logs *Logs

	mu       sync.Mutex
	now, was *instance // was is the one before, nil for none
	refusal  *metav1.Status
	reads    int
}

// Container takes a container over: it has written nothing yet.
func (l *Logs) Container(namespace, pod, name string) *Container {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := namespace + "/" + pod + "/" + name
	c := l.containers[key]
	if c == nil {
		c = &Container{logs: l, now: newInstance()}
		l.containers[key] = c
	}
	return c
}

// Write has it write lines now, each at a time of its own.
func (c *Container) Write(lines ...string) {
	for _, line := range lines {
		c.logs.mu.Lock()
		now := time.Now()
		if !now.After(c.logs.last) {
			now = c.logs.last.Add(time.Microsecond)
		}
		c.logs.last = now
		c.logs.mu.Unlock()
		c.WriteAt(now, line)
	}
}

// WriteAt has it write lines, all at one time.
func (c *Container) WriteAt(at time.Time, lines ...string) {
	c.change(func(i *instance) {
		for _, line := range lines {
			i.lines = append(i.lines, entry{at.UTC(), line})
		}
	})
}

// Exit ends the container: its log is over. Restart starts it again, with an
// empty log; the one until now is the previous one.
func (c *Container) Exit() { c.change(func(i *instance) { i.over = true }) }

func (c *Container) Restart() {
	c.Exit()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.was, c.now = c.now, newInstance()
}

// Rotate has the log begin with what comes from now on.
func (c *Container) Rotate() { c.change(func(i *instance) { i.first = len(i.lines) }) }

// Break cuts off those who follow the log.
func (c *Container) Break() { c.change(func(i *instance) { i.breaks++ }) }

// Refuse has the API server answer with an error; code 0 ends that.
func (c *Container) Refuse(code int, reason metav1.StatusReason, message string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refusal = nil
	if code != 0 {
		c.refusal = refusal(code, reason, message)
	}
}

// Reads is how often the log was asked for.
func (c *Container) Reads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

func (c *Container) change(fn func(*instance)) {
	c.mu.Lock()
	i := c.now
	c.mu.Unlock()
	i.mu.Lock()
	defer i.mu.Unlock()
	fn(i)
	close(i.changed)
	i.changed = make(chan struct{})
}

type entry struct {
	at   time.Time
	text string
}

// source is a log. Its lines have numbers, of which it still has those in
// [first, end).
type source interface {
	at(n int) entry
	// state also says whether there will be no more, how often those who follow
	// were cut off, and has a channel for when any of it changes.
	state() (first, end int, over bool, breaks int, changed <-chan struct{})
}

// instance is what a test had a container write between two starts.
type instance struct {
	mu      sync.Mutex
	lines   []entry
	first   int
	over    bool
	breaks  int
	changed chan struct{}
}

func newInstance() *instance { return &instance{changed: make(chan struct{})} }

func (i *instance) at(n int) entry {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.lines[n]
}

func (i *instance) state() (int, int, bool, int, <-chan struct{}) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.first, len(i.lines), i.over, i.breaks, i.changed
}

// Generated is a log that writes itself: so many lines before now, and so many
// each second.
type Generated struct {
	History, Rate int
	began         time.Time
}

// Of is the log of a container by its pod's name: of one pod in ten it is
// written at 10,000 lines a second, of the others at a few.
func Of(pod, container string) Generated {
	h := fnv.New32a()
	_, _ = h.Write([]byte(pod))
	switch {
	case container == "sidecar":
		return Generated{History: 200, Rate: 1}
	case h.Sum32()%10 == 0:
		return Generated{History: 100_000, Rate: 10_000}
	}
	return Generated{History: 3000, Rate: 4}
}

func (g Generated) at(n int) entry {
	return entry{g.began.Add(time.Duration(n-g.History) * time.Second / time.Duration(g.Rate)).UTC(), textOf(n)}
}

// Line is the n-th line of a log that is 100 lines a second.
func Line(n int) (time.Time, string) {
	return time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC).Add(time.Duration(n) * 10 * time.Millisecond), textOf(n)
}

// textOf is of all kinds: logfmt, JSON, colours, long lines, Unicode.
func textOf(n int) string {
	h := uint32(n) * 2654435761
	level := [...]string{"info", "info", "info", "debug", "warn", "info", "error", "info"}[h%8]
	switch {
	case n%53 == 0:
		return strings.Repeat("a long line goes on ", 40) + "to its end"
	case h%5 == 0:
		return fmt.Sprintf(`{"level":%q,"msg":"request done","id":%d,"path":"/api/v1/items/%d","took_ms":%d}`, level, n, h%977, h%900)
	case h%5 == 1:
		color := map[string]string{"info": "32", "debug": "36", "warn": "33", "error": "1;31"}[level]
		return fmt.Sprintf("\x1b[%sm%-5s\x1b[0m \x1b[90mapp\x1b[0m handled request \x1b[1m#%d\x1b[0m in %dms", color, strings.ToUpper(level), n, h%900)
	case h%17 == 3:
		return fmt.Sprintf("level=%s msg=\"Größe überschritten — 文字 ✓\" id=%d", level, n)
	}
	return fmt.Sprintf("level=%s msg=\"request\" method=GET path=/api/v1/items/%d status=%d took=%dms", level, h%977, [...]int{200, 200, 201, 404, 500}[h%5], h%900)
}

func (g Generated) state() (int, int, bool, int, <-chan struct{}) {
	soon := make(chan struct{})
	time.AfterFunc(max(time.Second/time.Duration(g.Rate), 10*time.Millisecond), func() { close(soon) })
	return 0, g.History + int(time.Since(g.began)*time.Duration(g.Rate)/time.Second), false, 0, soon
}

func refusal(code int, reason metav1.StatusReason, message string) *metav1.Status {
	return &metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure, Message: message, Reason: reason, Code: int32(code),
	}
}

func (l *Logs) open(namespace, pod, container string, previous bool) (source, *metav1.Status) {
	l.mu.Lock()
	c := l.containers[namespace+"/"+pod+"/"+container]
	l.mu.Unlock()
	none := refusal(http.StatusBadRequest, metav1.StatusReasonBadRequest, fmt.Sprintf("previous terminated container %q in pod %q not found", container, pod))
	if c == nil {
		if previous {
			return nil, none
		}
		g := Of(pod, container)
		g.began = l.began
		return g, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads++
	switch {
	case c.refusal != nil:
		return nil, c.refusal
	case previous && c.was == nil:
		return nil, none
	case previous:
		return c.was, nil
	}
	return c.now, nil
}

func (l *Logs) serve(w http.ResponseWriter, r *http.Request, namespace, pod string) {
	l.reading.Add(1)
	defer l.reading.Add(-1)
	q := r.URL.Query()
	src, refused := l.open(namespace, pod, q.Get("container"), q.Get("previous") == "true")
	if refused != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(int(refused.Code))
		_ = json.NewEncoder(w).Encode(refused)
		return
	}
	first, end, _, broken, _ := src.state()
	n := first
	if since, err := time.Parse(time.RFC3339, q.Get("sinceTime")); err == nil {
		n += sort.Search(end-first, func(i int) bool { return !src.at(first + i).at.Before(since) })
	}
	if tail, err := strconv.Atoi(q.Get("tailLines")); err == nil {
		n = max(n, end-tail)
	}
	stamps, follow := q.Get("timestamps") == "true", q.Get("follow") == "true"
	w.Header().Set("Content-Type", "text/plain")
	out := bufio.NewWriterSize(w, 32<<10)
	for {
		_, end, over, breaks, changed := src.state()
		if breaks != broken {
			panic(http.ErrAbortHandler)
		}
		for ; n < end; n++ {
			e := src.at(n)
			if stamps {
				_, _ = out.WriteString(e.at.Format(time.RFC3339Nano) + " ")
			}
			_, _ = out.WriteString(e.text)
			if err := out.WriteByte('\n'); err != nil {
				return
			}
		}
		if out.Flush() != nil || http.NewResponseController(w).Flush() != nil || over || !follow {
			return
		}
		select {
		case <-changed:
		case <-r.Context().Done():
			return
		}
	}
}
