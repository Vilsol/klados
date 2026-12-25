package exec

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/client-go/transport/spdy"

	"github.com/Vilsol/klados/internal/cluster"
)

// ErrBroken ends a shell whose connection was lost. client-go cannot tell that
// from a program that ended well: either way the error stream just ends. But since
// protocol v4 a server says how it ended also when it ended well.
var ErrBroken = errors.New("the connection was lost")

func spdyExecutor(kconn *cluster.Connection, session *execSession) (remotecommand.Executor, error) {
	transport, upgrader, err := spdy.RoundTripperFor(kconn.Config)
	if err != nil {
		return nil, err
	}
	e := &executor{upgrader: upgrader, transport: transport}
	e.Executor, err = remotecommand.NewSPDYExecutorForTransports(e, e, http.MethodPost, buildExecRequest(kconn, session).URL())
	return e, err
}

// executor is one for a single stream.
type executor struct {
	remotecommand.Executor
	transport http.RoundTripper
	upgrader  spdy.Upgrader
	// failed is why no connection came about: client-go keeps only the text of it.
	failed error
	// owes: the server has not said yet how the program ended, and will.
	owes atomic.Bool
}

func (e *executor) StreamWithContext(ctx context.Context, opts remotecommand.StreamOptions) error {
	err := e.Executor.StreamWithContext(ctx, opts)
	if err == nil && e.owes.Load() {
		return ErrBroken
	}
	if err != nil && e.failed != nil {
		return e.failed
	}
	return err
}

func (e *executor) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := e.transport.RoundTrip(req)
	if err != nil {
		e.failed = &url.Error{Op: req.Method, URL: req.URL.String(), Err: err}
	}
	return resp, err
}

func (e *executor) NewConnection(resp *http.Response) (httpstream.Connection, error) {
	if resp.StatusCode != http.StatusSwitchingProtocols {
		e.failed = refusal(resp)
		return nil, e.failed
	}
	conn, err := e.upgrader.NewConnection(resp)
	if err != nil {
		return nil, err
	}
	switch strings.TrimSpace(resp.Header.Get(httpstream.HeaderProtocolVersion)) {
	case "v4.channel.k8s.io", "v5.channel.k8s.io":
		e.owes.Store(true)
	}
	return connection{conn, e}, nil
}

// refusal is what a server says that opens no shell: the API server with a Status,
// the kubelet in plain words.
func refusal(resp *http.Response) error {
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var status metav1.Status
	if json.Unmarshal(body, &status) == nil && status.Kind == "Status" && status.Message != "" {
		return &apierrors.StatusError{ErrStatus: status}
	}
	return errors.New(cmp.Or(strings.TrimSpace(string(body)), "the server answered "+resp.Status))
}

type connection struct {
	httpstream.Connection
	e *executor
}

func (c connection) CreateStream(headers http.Header) (httpstream.Stream, error) {
	stream, err := c.Connection.CreateStream(headers)
	if err == nil && headers.Get(corev1.StreamType) == corev1.StreamTypeError {
		return errorStream{stream, c.e}, nil
	}
	return stream, err
}

type errorStream struct {
	httpstream.Stream
	e *executor
}

func (s errorStream) Read(p []byte) (int, error) {
	n, err := s.Stream.Read(p)
	if n > 0 {
		s.e.owes.Store(false)
	}
	return n, err
}
