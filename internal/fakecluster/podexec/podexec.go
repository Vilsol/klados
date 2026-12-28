// Package podexec is the exec endpoint of a fake cluster's pods, over SPDY and over a
// WebSocket as an API server has it. Every shell is a Demo until a test has set another Program
// with Shells.Run.
package podexec

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/httpstream/spdy"
	"k8s.io/apimachinery/pkg/util/httpstream/wsstream"
	protocols "k8s.io/apimachinery/pkg/util/remotecommand"
	"k8s.io/client-go/tools/remotecommand"
)

// Shell is one that was opened. It has the terminal in raw mode: it echoes what it
// wants to.
type Shell struct {
	Namespace, Pod, Container string
	// Command is what klados wants to run, and Name the shell that it comes to.
	Command []string
	Name    string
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
	image   []string
	runtime Runtime
	tried   []string
	running map[int]context.CancelCauseFunc
	last    int
}

func New() *Shells {
	return &Shells{run: Demo, image: []string{"bash", "sh"}, runtime: Runtimes["containerd with runc"], running: map[int]context.CancelCauseFunc{}}
}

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

// NotUpgraded is the API server's answer to a request for a shell or a port-forward
// that asks for no upgrade.
func NotUpgraded(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure, Reason: metav1.StatusReasonBadRequest, Code: http.StatusBadRequest, Message: "Upgrade request required",
	})
}

// streams are those of a shell by their names, and what ends when the client goes away.
type streams struct {
	named map[string]io.ReadWriteCloser
	gone  <-chan bool
	close func() error
}

func overWebSocket(w http.ResponseWriter, r *http.Request) *streams {
	conn := wsstream.NewConn(map[string]wsstream.ChannelProtocolConfig{protocols.StreamProtocolV5Name: {Binary: true, Channels: []wsstream.ChannelType{
		protocols.StreamStdIn: wsstream.ReadChannel, protocols.StreamStdOut: wsstream.WriteChannel, protocols.StreamStdErr: wsstream.IgnoreChannel,
		protocols.StreamErr: wsstream.WriteChannel, protocols.StreamResize: wsstream.ReadChannel,
	}}})
	_, channels, err := conn.Open(w, r)
	if err != nil {
		return nil
	}
	_, _ = channels[protocols.StreamStdOut].Write(nil) // as an API server does, to say that it is there
	// As with a terminal's, input that the program does not read holds up nothing else.
	stdin, typed, err := os.Pipe()
	if err != nil {
		_ = conn.Close()
		return nil
	}
	go func() {
		_, _ = io.Copy(typed, channels[protocols.StreamStdIn])
		_ = typed.Close()
	}()
	gone := make(chan bool)
	resize := &untilEnd{ReadWriteCloser: channels[protocols.StreamResize], ended: sync.OnceFunc(func() { close(gone) })}
	return &streams{map[string]io.ReadWriteCloser{
		"stdin": stdin, "stdout": channels[protocols.StreamStdOut], "error": channels[protocols.StreamErr], "resize": resize,
	}, gone, func() error { return errors.Join(stdin.Close(), conn.Close()) }}
}

// untilEnd tells when a stream has ended. That for sizes does with its connection.
type untilEnd struct {
	io.ReadWriteCloser
	ended func()
}

func (u *untilEnd) Read(p []byte) (int, error) {
	n, err := u.ReadWriteCloser.Read(p)
	if err != nil {
		u.ended()
	}
	return n, err
}

func overSPDY(w http.ResponseWriter, r *http.Request) *streams {
	if _, err := httpstream.Handshake(r, w, []string{protocols.StreamProtocolV4Name}); err != nil {
		return nil
	}
	created := make(chan httpstream.Stream, 4)
	conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(stream httpstream.Stream, replied <-chan struct{}) error {
		// The client drops what a stream carries before the reply to it.
		go func() {
			<-replied
			created <- stream
		}()
		return nil
	})
	if conn == nil {
		return nil
	}
	s := &streams{map[string]io.ReadWriteCloser{}, conn.CloseChan(), conn.Close}
	for len(s.named) < 4 {
		select {
		case stream := <-created:
			s.named[stream.Headers().Get("streamType")] = stream
		case <-s.gone:
			_ = conn.Close()
			return nil
		case <-time.After(30 * time.Second):
			_ = conn.Close()
			return nil
		}
	}
	return s
}

func (s *Shells) serve(w http.ResponseWriter, r *http.Request, namespace, pod string) {
	var conn *streams
	switch {
	case wsstream.IsWebSocketRequest(r):
		conn = overWebSocket(w, r)
	case httpstream.IsUpgradeRequest(r):
		conn = overSPDY(w, r)
	default:
		NotUpgraded(w)
	}
	if conn == nil {
		return
	}
	defer func() { _ = conn.close() }()
	named := conn.named

	ctx, end := context.WithCancelCause(context.Background())
	defer end(nil)
	go func() {
		select {
		case <-conn.gone:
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
	command := r.URL.Query()["command"]
	program, writes, fails, code := s.find(command)
	if writes != "" {
		_, _ = io.WriteString(named["stdout"], writes)
	}
	over := make(chan int, 1)
	go func() {
		if program == "" {
			over <- code
			return
		}
		over <- run(&Shell{
			Namespace: namespace, Pod: pod, Container: r.URL.Query().Get("container"), Command: command, Name: program,
			In: named["stdin"], Out: named["stdout"], Sizes: sizes, Ctx: ctx,
		})
	}()
	select {
	case code = <-over:
		s.forget(id)
	case <-ctx.Done():
		if !errors.Is(context.Cause(ctx), killed{}) {
			return
		}
		code = 137
	}
	status := metav1.Status{Status: metav1.StatusSuccess}
	switch {
	case fails != "":
		status = apierrors.NewInternalError(errors.New(fails)).ErrStatus
	case code != 0:
		status = metav1.Status{
			Status: metav1.StatusFailure, Reason: "NonZeroExitCode", Message: "command terminated with non-zero exit code",
			Details: &metav1.StatusDetails{Causes: []metav1.StatusCause{{Type: "ExitCode", Message: strconv.Itoa(code)}}},
		}
	}
	_ = json.NewEncoder(named["error"]).Encode(status)
	if wsstream.IsWebSocketRequest(r) {
		return // which closes it, as no stream can be closed by itself
	}
	for _, name := range []string{"error", "stdout"} {
		_ = named[name].Close()
	}
	// The client closes the connection once it has read all of it.
	select {
	case <-conn.gone:
	case <-time.After(5 * time.Second):
	}
}
