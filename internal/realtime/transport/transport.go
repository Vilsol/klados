// Package transport is the one place klados touches connect-bidi-web
// (github.com/sudorandom/connect-bidi-web): it carries the RealtimeService
// Session over a WebSocket. Replacing or forking the library means changing
// this package and frontend/src/lib/realtime/transport.ts only; the contract
// tests in this package and in the frontend check the wire on every gate run.
package transport

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/coder/websocket"
	"github.com/sudorandom/connect-bidi-web/connectwebsocket"

	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/realtime"
)

// Path is where the WebSocket handler is mounted. The TypeScript transport
// hard-codes "/websocket" under its base URL.
const Path = "/websocket"

// frameGuardSlack bounds how much of an oversized client message is read
// before the connection is dropped. connect-bidi-web disables the WebSocket
// read limit and checks ReadMaxBytes only after buffering a whole message,
// and buffers up to 64 messages per stream; the guard keeps each of them
// within the limit plus envelope overhead. The real client never sends an
// oversized message (it checks before sending).
const frameGuardSlack = 64 << 10

// Mount serves server's RPCs over WebSocket at Path on mux. It is mounted on
// the same mux as everything else, so the server's middleware (CORS,
// requireToken, loopbackOnly) applies to the upgrade request; the Origin is
// then checked once more by the WebSocket accept itself. allowedOrigins uses
// Options.AllowedOrigins' syntax ("*" allows all).
func Mount(mux *http.ServeMux, server *connect.Server, allowedOrigins []string) {
	accept := &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled}
	if slices.Contains(allowedOrigins, "*") {
		accept.InsecureSkipVerify = true
	} else {
		accept.OriginPatterns = slices.Clone(allowedOrigins)
	}
	handler := connectwebsocket.NewHandler(watched(server),
		connectwebsocket.WithReadMaxBytes(realtime.MaxClientMessageBytes),
		connectwebsocket.WithCompressors(boundedGzip{limit: realtime.MaxClientMessageBytes}),
		connectwebsocket.WithAcceptOptions(accept),
	)
	limit := int64(realtime.MaxClientMessageBytes + frameGuardSlack)
	mux.Handle("GET "+Path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		socket := &guardedWriter{ResponseWriter: w, limit: limit}
		handler.ServeHTTP(socket, r.WithContext(context.WithValue(r.Context(), socketKey{}, socket)))
	}))
}

type socketKey struct{}

// watched is server, whose RPCs say to the socket they are on when they begin
// and end. The library tells nobody: it does not even send the end of an RPC
// that the client reset or whose time was up.
func watched(server *connect.Server) *connect.Server {
	w := connect.NewServer()
	w.SetUnknownHandler(func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
		socket := ctx.Value(socketKey{}).(*guardedWriter)
		if !socket.begin() {
			return connect.Errorf(connect.CodeFailedPrecondition, "a websocket carries one RPC")
		}
		defer socket.idle()
		info, _ := connect.CallInfoForServerContext(ctx)
		return server.Call(ctx, spec.Procedure, info, stream)
	})
	return w
}

// WithoutRealtime wraps mux for connecthttp.Mount so the RealtimeService is
// not served over plain HTTP: there connect-go reads a message without the
// WebSocket path's bound, so the Session is only reachable through Mount.
func WithoutRealtime(mux connecthttp.ServeMux) connecthttp.ServeMux { return withoutRealtime{mux} }

type withoutRealtime struct{ connecthttp.ServeMux }

func (m withoutRealtime) Handle(pattern string, h http.Handler) {
	if strings.HasPrefix(pattern, "/"+kladosv1connect.RealtimeServiceName+"/") {
		return
	}
	m.ServeMux.Handle(pattern, h)
}

// NewClientTransport returns a Go client transport for url (ws:// or wss://
// ending in Path). client and header, either may be nil, are used for the
// upgrade request: tests pass the token cookie and Origin through them.
func NewClientTransport(url string, client *http.Client, header http.Header) connect.Transport {
	return connectwebsocket.NewTransport(url,
		connectwebsocket.WithDialOptions(&websocket.DialOptions{HTTPClient: client, HTTPHeader: header}),
		connectwebsocket.WithConnectionPerStream(),
	)
}

// boundedGzip replaces the library's gzip so a small compressed message
// cannot inflate past the read limit (the library does not bound
// decompression).
type boundedGzip struct{ limit int64 }

var errInflated = errors.New("decompressed message exceeds read limit")

func (boundedGzip) Name() string { return "gzip" }

func (boundedGzip) Compress(dst io.Writer) (io.WriteCloser, error) {
	return gzip.NewWriter(dst), nil
}

func (g boundedGzip) Decompress(src io.Reader) (io.ReadCloser, error) {
	zr, err := gzip.NewReader(src)
	if err != nil {
		return nil, err
	}
	return &limitedReadCloser{r: zr, left: g.limit + 1, closer: zr}, nil
}

type limitedReadCloser struct {
	r      io.Reader
	left   int64
	closer io.Closer
}

func (l *limitedReadCloser) Read(p []byte) (int, error) {
	if l.left <= 0 {
		return 0, errInflated
	}
	if int64(len(p)) > l.left {
		p = p[:l.left]
	}
	n, err := l.r.Read(p)
	l.left -= int64(n)
	if l.left <= 0 {
		return n, errInflated
	}
	return n, err
}

func (l *limitedReadCloser) Close() error { return l.closer.Close() }
