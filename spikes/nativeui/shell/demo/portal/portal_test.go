package portal

import (
	"bufio"
	"errors"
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

// Copied from cmd/portal_linux_test.go; the bus listens on an abstract
// socket (no file; a path in the worktree is longer than a socket path
// may be) instead of in /tmp.
//
// isolatedBusConfig has no service directories: the stock session config
// would activate the real xdg-desktop-portal, which shows its dialogs on the
// user's actual screen.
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

// privateBus starts a throwaway bus that can start no services and has no
// display, so nothing reaches the real session or screen.
func privateBus(t *testing.T) string {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	testza.AssertNoError(t, err, "dbus-daemon is needed on PATH")
	config := filepath.Join(t.TempDir(), "bus.conf")
	testza.AssertNoError(t, os.WriteFile(config, []byte(fmt.Sprintf(isolatedBusConfig, fmt.Sprintf("klados-shell-portal-%d-%d", os.Getpid(), time.Now().UnixNano()))), 0o600))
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

func connect(t *testing.T, addr string) *dbus.Conn {
	t.Helper()
	conn, err := dbus.Connect(addr)
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// fakePortal answers FileChooser calls the way xdg-desktop-portal does: it
// returns the request handle, then emits Response on it.
type fakePortal struct {
	conn     *dbus.Conn
	code     uint32
	uris     []string
	mu       sync.Mutex
	calls    []string
	lastOpts map[string]dbus.Variant
}

type portalSeen struct {
	calls    []string
	lastOpts map[string]dbus.Variant
}

func (p *fakePortal) seen() portalSeen {
	p.mu.Lock()
	defer p.mu.Unlock()
	return portalSeen{calls: append([]string(nil), p.calls...), lastOpts: p.lastOpts}
}

func (p *fakePortal) respond(method string, sender dbus.Sender, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	p.mu.Lock()
	p.calls = append(p.calls, method)
	p.lastOpts = opts
	p.mu.Unlock()
	var token string
	_ = opts["handle_token"].Store(&token)
	path := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" +
		strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_") + "/" + token)
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = p.conn.Emit(path, portalResponse, p.code, map[string]dbus.Variant{"uris": dbus.MakeVariant(p.uris)})
	}()
	return path, nil
}

func (p *fakePortal) SaveFile(sender dbus.Sender, _, _ string, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	return p.respond("SaveFile", sender, opts)
}

func (p *fakePortal) OpenFile(sender dbus.Sender, _, _ string, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	return p.respond("OpenFile", sender, opts)
}

type fakeProps struct{ hasChooser bool }

func (f fakeProps) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	if f.hasChooser && iface == portalChooser && prop == "version" {
		return dbus.MakeVariant(uint32(4)), nil
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", nil)
}

func servePortal(t *testing.T, addr string, hasChooser bool, p *fakePortal) {
	t.Helper()
	conn := connect(t, addr)
	p.conn = conn
	testza.AssertNoError(t, conn.Export(fakeProps{hasChooser}, portalPath, "org.freedesktop.DBus.Properties"))
	testza.AssertNoError(t, conn.Export(p, portalPath, portalChooser))
	reply, err := conn.RequestName(portalBus, dbus.NameFlagDoNotQueue)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, dbus.RequestNameReplyPrimaryOwner, reply)
}

func TestPortal_SaveReturnsChosenPath(t *testing.T) {
	addr := privateBus(t)
	p := &fakePortal{uris: []string{"file:///home/me/my%20logs/ns-pod-app.log"}}
	servePortal(t, addr, true, p)

	path, err := ChooseOn(connect(t, addr), "SaveFile", "Save", map[string]dbus.Variant{
		"current_name": dbus.MakeVariant("ns-pod-app.log"),
	})

	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "/home/me/my logs/ns-pod-app.log", path)
	testza.AssertEqual(t, []string{"SaveFile"}, p.seen().calls)
	var name string
	testza.AssertNoError(t, p.seen().lastOpts["current_name"].Store(&name))
	testza.AssertEqual(t, "ns-pod-app.log", name)
}

func TestPortal_CancelIsNotAnError(t *testing.T) {
	// 2 is what xdg-desktop-portal-gtk answers when the dialog is closed with Escape.
	for _, code := range []uint32{1, 2} {
		addr := privateBus(t)
		servePortal(t, addr, true, &fakePortal{code: code, uris: []string{"file:///ignored"}})

		path, err := ChooseOn(connect(t, addr), "SaveFile", "Save", map[string]dbus.Variant{})

		testza.AssertNoError(t, err, code)
		testza.AssertEqual(t, "", path, code)
	}
}

func TestPortal_OpenSendsFilters(t *testing.T) {
	addr := privateBus(t)
	p := &fakePortal{uris: []string{"file:///home/me/config.yaml"}}
	servePortal(t, addr, true, p)

	opts := openFileOptions(Filter{"YAML files", []string{"*.yaml", "*.yml"}})
	testza.AssertEqual(t, "a(sa(us))", opts["filters"].Signature().String())
	path, err := ChooseOn(connect(t, addr), "OpenFile", "Open", opts)

	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "/home/me/config.yaml", path)
	testza.AssertEqual(t, "[[YAML files [[0 *.yaml] [0 *.yml]]]]", fmt.Sprint(p.seen().lastOpts["filters"].Value()))
}

func TestPortal_UnavailableWithoutService(t *testing.T) {
	addr := privateBus(t)

	_, err := ChooseOn(connect(t, addr), "SaveFile", "Save", map[string]dbus.Variant{})

	testza.AssertTrue(t, errors.Is(err, ErrUnavailable), err)
}

func TestPortal_UnavailableWithoutFileChooserBackend(t *testing.T) {
	addr := privateBus(t)
	p := &fakePortal{}
	servePortal(t, addr, false, p)

	_, err := ChooseOn(connect(t, addr), "SaveFile", "Save", map[string]dbus.Variant{})

	testza.AssertTrue(t, errors.Is(err, ErrUnavailable), err)
	testza.AssertLen(t, p.seen().calls, 0)
}
