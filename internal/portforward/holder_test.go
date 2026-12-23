package portforward

import (
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestLocalPortFree_SaysWhoHasIt(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("it is known on Linux only")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	testza.AssertNoError(t, err)
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	testza.AssertEqual(t, "local port "+strconv.Itoa(port)+" is not available: another port-forward of this klados has it", localPortFree(endpoint{port: port}).Error())
	testza.AssertEqual(t, "", holder(1))

	// Another program, which got the socket.
	f, err := l.(*net.TCPListener).File()
	testza.AssertNoError(t, err)
	other := exec.Command("sleep", "60")
	other.ExtraFiles = []*os.File{f}
	testza.AssertNoError(t, other.Start())
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	testza.AssertNoError(t, f.Close())
	testza.AssertNoError(t, l.Close())
	said := localPortFree(endpoint{port: port}).Error()
	testza.AssertTrue(t, strings.Contains(said, "(process "+strconv.Itoa(other.Process.Pid)+") has it"), said)
}

func TestValidate_Address(t *testing.T) {
	spec := ForwardSpec{Namespace: "a", TargetName: "b", TargetKind: TargetKindPod, RemotePort: 80}
	for address, right := range map[string]bool{"": true, "0.0.0.0": true, "::": true, "192.168.1.2": true, "myhost": false, "1.2.3": false} {
		spec.Address = address
		testza.AssertEqual(t, right, validate(spec) == nil, address)
	}
}
