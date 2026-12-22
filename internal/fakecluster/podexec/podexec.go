// Package podexec is the exec endpoint of a fake cluster's pods, over SPDY as an
// API server has it. Every shell is a Demo until a test has set another Program
// with Shells.Run.
package podexec

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/httpstream/spdy"
	"k8s.io/client-go/tools/remotecommand"
)

// Shell is one that was opened. It has the terminal in raw mode: it echoes what it
// wants to.
type Shell struct {
	Namespace, Pod, Container string
	// Command is what klados wants to run.
	Command []string
	// In has what the user types, Sizes the sizes of their terminal.
	In    io.Reader
	Out   io.Writer
	Sizes <-chan remotecommand.TerminalSize
	// Ctx ends when the user goes away or Kill was called.
	Ctx context.Context
}

// Program runs in place of a shell, and returns its exit code.
type Program func(*Shell) int

// Shells are those of a cluster.
type Shells struct {
	mu      sync.Mutex
	run     Program
	running map[int]context.CancelCauseFunc
	last    int
}

func New() *Shells { return &Shells{run: Demo, running: map[int]context.CancelCauseFunc{}} }

// Run has the shells that are opened from now on run p.
func (s *Shells) Run(p Program) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.run = p
}

// Running is how many there are.
func (s *Shells) Running() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.running)
}

type killed struct{}

func (killed) Error() string { return "killed" }

// Kill ends all, as the end of their containers does.
func (s *Shells) Kill() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, end := range s.running {
		end(killed{})
	}
}

// Handler answers for the shells, and lets next answer for the rest.
func (s *Shells) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// api v1 namespaces <ns> pods <name> exec
		p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(p) != 7 || p[2] != "namespaces" || p[4] != "pods" || p[6] != "exec" {
			next.ServeHTTP(w, r)
			return
		}
		s.serve(w, r, p[3], p[5])
	})
}

func (s *Shells) forget(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.running, id)
}

func (s *Shells) serve(w http.ResponseWriter, r *http.Request, namespace, pod string) {
	if _, err := httpstream.Handshake(r, w, []string{"v4.channel.k8s.io"}); err != nil {
		return
	}
	streams := make(chan httpstream.Stream, 4)
	conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(stream httpstream.Stream, replied <-chan struct{}) error {
		// The client drops what a stream carries before the reply to it.
		go func() {
			<-replied
			streams <- stream
		}()
		return nil
	})
	if conn == nil {
		return
	}
	defer conn.Close()
	named := map[string]httpstream.Stream{}
	for len(named) < 4 {
		select {
		case stream := <-streams:
			named[stream.Headers().Get("streamType")] = stream
		case <-conn.CloseChan():
			return
		case <-time.After(30 * time.Second):
			return
		}
	}

	ctx, end := context.WithCancelCause(context.Background())
	defer end(nil)
	go func() {
		select {
		case <-conn.CloseChan():
			end(nil)
		case <-ctx.Done():
		}
	}()
	s.mu.Lock()
	run := s.run
	s.last++
	id := s.last
	s.running[id] = end
	s.mu.Unlock()
	defer s.forget(id)

	sizes := make(chan remotecommand.TerminalSize)
	go func() {
		sent := json.NewDecoder(named["resize"])
		for {
			var size remotecommand.TerminalSize
			if sent.Decode(&size) != nil {
				return
			}
			select {
			case sizes <- size:
			case <-ctx.Done():
				return
			}
		}
	}()
	over := make(chan int, 1)
	go func() {
		over <- run(&Shell{
			Namespace: namespace, Pod: pod, Container: r.URL.Query().Get("container"), Command: r.URL.Query()["command"],
			In: named["stdin"], Out: named["stdout"], Sizes: sizes, Ctx: ctx,
		})
	}()
	var code int
	select {
	case code = <-over:
		s.forget(id)
	case <-ctx.Done():
		if context.Cause(ctx) != (killed{}) {
			return
		}
		code = 137
	}
	status := metav1.Status{Status: metav1.StatusSuccess}
	if code != 0 {
		status = metav1.Status{
			Status: metav1.StatusFailure, Reason: "NonZeroExitCode", Message: "command terminated with non-zero exit code",
			Details: &metav1.StatusDetails{Causes: []metav1.StatusCause{{Type: "ExitCode", Message: strconv.Itoa(code)}}},
		}
	}
	_ = json.NewEncoder(named["error"]).Encode(status)
	for _, name := range []string{"error", "stdout"} {
		_ = named[name].Close()
	}
	// The client closes the connection once it has read all of it.
	select {
	case <-conn.CloseChan():
	case <-time.After(5 * time.Second):
	}
}
