package cmd

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestServe_OnLoopback(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:8080": true, "localhost:8080": true, "[::1]:8080": true, "127.0.0.2:0": true,
		":8080": false, "0.0.0.0:8080": false, "192.0.2.1:8080": false, "[::]:8080": false,
	} {
		testza.AssertEqual(t, want, onLoopback(addr), addr)
	}
}
