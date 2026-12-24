package cmd

import (
	"embed"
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

// It has no login: who wants others to reach it says so.
func TestServe_ListensOnThisComputerOnly(t *testing.T) {
	addr := newServeCmd(embed.FS{}).Flags().Lookup("addr").DefValue
	testza.AssertTrue(t, onLoopback(addr), addr)
}

func TestServe_AllowedHostIsAName(t *testing.T) {
	for _, host := range []string{"https://klados.example", "klados.example:8080", "*", ""} {
		serve := newServeCmd(embed.FS{})
		serve.SilenceUsage, serve.SilenceErrors = true, true
		serve.SetArgs([]string{"--allowed-host=localhost," + host, "--addr", "no address"})
		err := serve.Execute()
		testza.AssertNotNil(t, err, host)
		testza.AssertContains(t, err.Error(), "is no name of a host", host)
	}
}
