package clustertest

import (
	"net"
	"net/http"
	"runtime"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// The port of an outage is free while it refuses connections, and test servers
// of other processes take free ports of 127.0.0.1.
func TestOutage_NobodyElseAnswers(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("one loopback address")
	}
	o := Serve(t, http.NotFoundHandler())
	_, port, err := net.SplitHostPort(o.addr)
	testza.AssertNoError(t, err)
	o.Refuse()
	other, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", port))
	testza.AssertNoError(t, err)
	defer other.Close()
	_, err = net.Dial("tcp", o.addr)
	testza.AssertNotNil(t, err)
	o.Restore()
	c, err := net.Dial("tcp", o.addr)
	testza.AssertNoError(t, err)
	_ = c.Close()
}
