package exec

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	protocols "k8s.io/apimachinery/pkg/util/remotecommand"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/client-go/transport/spdy"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/podstream"
)

// ErrBroken ends a shell whose connection was lost. client-go cannot tell that
// from a program that ended well: either way the error stream just ends. But since
// protocol v4 a server says how it ended also when it ended well.
var ErrBroken = errors.New("the connection was lost")

// podExecutor is client-go's for SPDY, with streams that come over a WebSocket where
// SPDY does not pass. Older versions of its protocol than v5 cannot close stdin.
func podExecutor(kconn *cluster.Connection, session *execSession, command []string) (remotecommand.Executor, error) {
	transport, upgrader, err := podstream.RoundTripperFor(kconn, podstream.WebSocket{Protocol: protocols.StreamProtocolV5Name, Streams: newChannels})
	if err != nil {
		return nil, err
	}
	e := &executor{upgrader: upgrader, transport: transport}
	e.Executor, err = remotecommand.NewSPDYExecutorForTransports(e, e, http.MethodPost, buildExecRequest(kconn, session, command).URL())
	return e, err
}

// executor is one for a single stream.
type executor struct {
	remotecommand.Executor
	transport http.RoundTripper
	upgrader  spdy.Upgrader
	// failed is why there was no answer: client-go keeps only the text of it.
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
	return inPlainWords(err)
}

// retold is how an API server that has a WebSocket to klados and SPDY to the kubelet
// begins what the kubelet refused. Over SPDY that comes as the kubelet said it, and
// that there is no kubelet as "error dialing backend".
var retold = regexp.MustCompile(`^Internal error occurred: (?:unable to upgrade connection: |(error sending request: Post "[^"]*": ))`)

func inPlainWords(err error) error {
	if err == nil {
		return nil
	}
	m := retold.FindStringSubmatch(err.Error())
	if m == nil {
		return err
	}
	said := err.Error()[len(m[0]):]
	if m[1] != "" {
		said = "error dialing backend: " + said
	}
	return errors.New(said)
}

func (e *executor) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := e.transport.RoundTrip(req)
	if err != nil {
		e.failed = &url.Error{Op: req.Method, URL: req.URL.String(), Err: err}
	}
	return resp, err
}

func (e *executor) NewConnection(resp *http.Response) (httpstream.Connection, error) {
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
