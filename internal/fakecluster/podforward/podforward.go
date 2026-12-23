// Package podforward is the port-forward endpoint of a fake cluster's pods, over
// SPDY as an API server has it. A web server that says which pod it is listens on
// every port.
package podforward

import (
	"bufio"
	"fmt"
	"net/http"
	"strings"

	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/httpstream/spdy"
)

// Handler answers for the port-forwards, and lets next answer for the rest.
func Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// api v1 namespaces <ns> pods <name> portforward
		p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(p) != 7 || p[2] != "namespaces" || p[4] != "pods" || p[6] != "portforward" {
			next.ServeHTTP(w, r)
			return
		}
		if _, err := httpstream.Handshake(r, w, []string{"portforward.k8s.io"}); err != nil {
			return
		}
		conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(stream httpstream.Stream, replied <-chan struct{}) error {
			// The client drops what a stream carries before the reply to it.
			go func() {
				<-replied
				if stream.Headers().Get("streamType") == "data" {
					serve(stream, p[5])
				}
				_ = stream.Close()
			}()
			return nil
		})
		if conn != nil {
			<-conn.CloseChan()
			_ = conn.Close()
		}
	})
}

func serve(stream httpstream.Stream, pod string) {
	if r, err := http.ReadRequest(bufio.NewReader(stream)); err == nil {
		said := fmt.Sprintf("Hello from %s, port %s: %s\n", pod, stream.Headers().Get("port"), r.URL.Path)
		_, _ = fmt.Fprintf(stream, "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(said), said)
	}
}
