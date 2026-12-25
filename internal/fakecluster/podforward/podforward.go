// Package podforward is the port-forward endpoint of a fake cluster's pods, over
// SPDY and over a WebSocket as an API server has it. A web server that says which pod
// it is listens on every port.
package podforward

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gorilla/websocket"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/httpstream/spdy"
	protocols "k8s.io/apimachinery/pkg/util/portforward"
	"k8s.io/client-go/tools/portforward"

	"github.com/Vilsol/klados/internal/fakecluster/podexec"
)

// Handler answers for the port-forwards, and lets next answer for the rest.
func Handler(next http.Handler) http.Handler { return HandlerOf(webServer, next) }

// Server is what listens in a pod: it has one connection, which ends as it returns.
type Server func(conn io.ReadWriter, pod, port string)

// HandlerOf is Handler with another server in every pod.
func HandlerOf(serve Server, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// api v1 namespaces <ns> pods <name> portforward
		p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(p) != 7 || p[2] != "namespaces" || p[4] != "pods" || p[6] != "portforward" {
			next.ServeHTTP(w, r)
			return
		}
		opened := func(stream httpstream.Stream, replied <-chan struct{}) error {
			// The client drops what a stream carries before the reply to it.
			go func() {
				<-replied
				if stream.Headers().Get("streamType") == "data" {
					serve(stream, p[5], stream.Headers().Get("port"))
				}
				_ = stream.Close()
			}()
			return nil
		}
		var conn httpstream.Connection
		switch {
		case websocket.IsWebSocketUpgrade(r):
			upgrader := websocket.Upgrader{Subprotocols: []string{protocols.WebsocketsSPDYTunnelingPortForwardV1}, ReadBufferSize: 32 << 10, WriteBufferSize: 32 << 10}
			if ws, err := upgrader.Upgrade(w, r, nil); err == nil {
				conn, _ = spdy.NewServerConnection(portforward.NewTunnelingConnection("pod", ws), opened)
			}
		case httpstream.IsUpgradeRequest(r):
			if _, err := httpstream.Handshake(r, w, []string{protocols.PortForwardV1Name}); err == nil {
				conn = spdy.NewResponseUpgrader().UpgradeResponse(w, r, opened)
			}
		default:
			podexec.NotUpgraded(w)
		}
		if conn != nil {
			<-conn.CloseChan()
			_ = conn.Close()
		}
	})
}

func webServer(conn io.ReadWriter, pod, port string) {
	if r, err := http.ReadRequest(bufio.NewReader(conn)); err == nil {
		said := fmt.Sprintf("Hello from %s, port %s: %s\n", pod, port, r.URL.Path)
		_, _ = fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(said), said)
	}
}
