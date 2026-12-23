//go:build linux

// Package portaltest is a desktop portal for tests, on a bus of their own.
package portaltest

import (
	"bufio"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/godbus/dbus/v5"
)

const (
	bus      = "org.freedesktop.portal.Desktop"
	path     = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	chooser  = "org.freedesktop.portal.FileChooser"
	response = "org.freedesktop.portal.Request.Response"
)

// isolatedBusConfig has no service directories: the stock session config
// would activate the real xdg-desktop-portal, which shows its dialogs on the
// user's actual screen. The socket is in no directory: that of a test may have
// too long a name.
const isolatedBusConfig = `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:abstract=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`

// Bus starts a throwaway bus that can start no services and has no
// display, so nothing reaches the real session or screen.
func Bus(t testing.TB) string {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon not installed")
	}
	config := filepath.Join(t.TempDir(), "bus.conf")
	testza.AssertNoError(t, os.WriteFile(config, fmt.Appendf(nil, isolatedBusConfig, "klados-test-"+rand.Text()), 0o600))
	cmd := exec.Command(daemon, "--config-file="+config, "--nofork", "--print-address")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
	out, err := cmd.StdoutPipe()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	addr, err := bufio.NewReader(out).ReadString('\n')
	testza.AssertNoError(t, err)
	return strings.TrimSpace(addr)
}

// Connect is a connection to a bus, until the test ends.
func Connect(t testing.TB, addr string) *dbus.Conn {
	t.Helper()
	conn, err := dbus.Connect(addr)
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// Portal answers FileChooser calls the way xdg-desktop-portal does: it
// returns the request handle, then emits Response on it.
type Portal struct {
	// Code and URIs are the answer; Answer changes them.
	Code uint32
	URIs []string

	conn     *dbus.Conn
	mu       sync.Mutex
	calls    []string
	lastOpts map[string]dbus.Variant
}

// Seen is what a Portal was asked.
type Seen struct {
	Calls    []string
	LastOpts map[string]dbus.Variant
}

func (p *Portal) Seen() Seen {
	p.mu.Lock()
	defer p.mu.Unlock()
	return Seen{Calls: append([]string(nil), p.calls...), LastOpts: p.lastOpts}
}

// Answer has the next dialogs answered so.
func (p *Portal) Answer(code uint32, uris ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Code, p.URIs = code, uris
}

func (p *Portal) respond(method string, sender dbus.Sender, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	p.mu.Lock()
	p.calls = append(p.calls, method)
	p.lastOpts = opts
	code, uris := p.Code, p.URIs
	p.mu.Unlock()
	var token string
	_ = opts["handle_token"].Store(&token)
	request := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" +
		strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_") + "/" + token)
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = p.conn.Emit(request, response, code, map[string]dbus.Variant{"uris": dbus.MakeVariant(uris)})
	}()
	return request, nil
}

func (p *Portal) SaveFile(sender dbus.Sender, _, _ string, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	return p.respond("SaveFile", sender, opts)
}

func (p *Portal) OpenFile(sender dbus.Sender, _, _ string, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	return p.respond("OpenFile", sender, opts)
}

type fakeProps struct{ hasChooser bool }

func (f fakeProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	if f.hasChooser && iface == chooser && prop == "version" {
		return dbus.MakeVariant(uint32(4)), nil
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", nil)
}

// Serve puts p on a bus, with a file chooser or without.
func Serve(t testing.TB, addr string, hasChooser bool, p *Portal) {
	t.Helper()
	conn := Connect(t, addr)
	p.conn = conn
	testza.AssertNoError(t, conn.Export(fakeProps{hasChooser}, path, "org.freedesktop.DBus.Properties"))
	testza.AssertNoError(t, conn.Export(p, path, chooser))
	reply, err := conn.RequestName(bus, dbus.NameFlagDoNotQueue)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, dbus.RequestNameReplyPrimaryOwner, reply)
}
