package inproc

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func fetch(t *testing.T, port int) string {
	t.Helper()
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/hello", port))
	testza.AssertNoError(t, err)
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	testza.AssertNoError(t, err)
	return string(text)
}

func TestForwards_AreThisClientsOwn(t *testing.T) {
	m := uitest.New(t, two())
	m.AllowWrites = true
	a, _ := ids(t, m)
	path, before := configured(t, func(cfg *config.Config) {
		cfg.PortForwards = map[string][]config.SavedPortForward{string(a): {{ID: "theirs", Namespace: "ns-000", TargetKind: "pod", TargetName: "pod-0000001", LocalPort: 18080, RemotePort: 80, Enabled: true}}}
	})
	c := start(t, m)
	var now []backend.Forward
	c.WatchForwards(t.Context(), a, func(f []backend.Forward) { now = f })
	c.connected("a")
	c.Until(t, "that of config.json", func() bool { return len(now) == 1 && !now[0].Own && now[0].Status == portforward.StatusStopped })

	var got portforward.ForwardSpec
	var failed error
	done := false
	spec := portforward.ForwardSpec{ContextName: string(a), Namespace: "ns-001", TargetKind: portforward.TargetKindPod, TargetName: "pod-0000001", RemotePort: 8080}
	c.StartForward(t.Context(), spec, func(f portforward.ForwardSpec, err error) { got, failed, done = f, err, true })
	c.Until(t, "the start", func() bool { return done })
	testza.AssertNoError(t, failed)
	state := func(want portforward.ForwardStatus) {
		t.Helper()
		c.Until(t, "the forward to be "+string(want), func() bool { return len(now) == 2 && now[0].Status == want })
	}
	state(portforward.StatusActive)
	port := now[0].LocalPort
	testza.AssertEqual(t, "Hello from pod-0000001, port 8080: /hello\n", fetch(t, port))

	// The next run has it, and does not start it, whatever is connected.
	c.stop()
	c = start(t, m)
	now = nil
	c.WatchForwards(t.Context(), a, func(f []backend.Forward) { now = f })
	c.connected("a")
	state(portforward.StatusStopped)
	testza.AssertEqual(t, port, now[0].LocalPort)
	change := func(to backend.ForwardChange) {
		t.Helper()
		done = false
		c.ChangeForward(t.Context(), a, got.ID, to, func(err error) { failed, done = err, true })
		c.Until(t, "the change", func() bool { return done })
		testza.AssertNoError(t, failed)
	}
	change(backend.RunForward)
	state(portforward.StatusActive)
	change(backend.StopForward)
	state(portforward.StatusStopped)
	change(backend.RunForward)
	state(portforward.StatusActive)
	c.Disconnect(a)
	state(portforward.StatusStopped)
	change(backend.RemoveForward)
	c.Until(t, "it to go", func() bool { return len(now) == 1 })
	c.stop()
	after, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, string(before), string(after))
}

func TestStartForward_NotInAClientThatOnlyReads(t *testing.T) {
	m := uitest.New(t, two())
	c := start(t, m)
	c.connected("a")
	var failed error
	c.StartForward(t.Context(), portforward.ForwardSpec{ContextName: string(c.id("a")), Namespace: "ns-001", TargetKind: portforward.TargetKindPod, TargetName: "pod-0000001", RemotePort: 80}, func(_ portforward.ForwardSpec, err error) { failed = err })
	c.Until(t, "the refusal", func() bool { return failed != nil })
	testza.AssertEqual(t, errNoForwards, failed)
}

func TestPortsOf(t *testing.T) {
	object := func(of map[string]any) map[string]any { return map[string]any{"spec": of} }
	containers := map[string]any{"containers": []any{map[string]any{"name": "app", "ports": []any{map[string]any{"containerPort": int64(8080), "name": "http"}, map[string]any{"containerPort": int64(53), "protocol": "UDP"}}}}}
	want := []backend.ForwardPort{{Port: 8080, Name: "http", Container: "app"}}
	for gvr, obj := range map[string]map[string]any{
		"core.v1.pods": object(containers), "apps.v1.deployments": object(map[string]any{"template": map[string]any{"spec": containers}}),
	} {
		got, err := portsOf(gvr, obj)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, want, got)
	}
	got, err := portsOf("core.v1.services", object(map[string]any{"ports": []any{map[string]any{"port": int64(80), "name": "web"}}}))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []backend.ForwardPort{{Port: 80, Name: "web"}}, got)
}

func TestForwardPorts_OfAPod(t *testing.T) {
	m := uitest.New(t, two())
	c := start(t, m)
	c.connected("a")
	done := false
	c.ForwardPorts(t.Context(), realtime.ObjectRef{Context: string(c.id("a")), GVR: "core.v1.pods", Namespace: "ns-001", Name: "pod-0000001"}, func(_ []backend.ForwardPort, err error) {
		testza.AssertNoError(t, err)
		done = true
	})
	c.Until(t, "the ports", func() bool { return done })
}

// What is added here is known here alone, and a copy goes with its file.
func TestKubeconfigs_AddedHere(t *testing.T) {
	m := uitest.New(t, two())
	path, before := configured(t, func(cfg *config.Config) { cfg.KubeconfigPaths = []string{m.Kubeconfig} })
	text, err := os.ReadFile(m.Kubeconfig)
	testza.AssertNoError(t, err)
	other := strings.ReplaceAll(string(text), "name: a\n", "name: imported\n")
	testza.AssertNotEqual(t, string(text), other)
	c := start(t, m)
	add := func(from backend.NewKubeconfig) (n int, err error) {
		t.Helper()
		done := false
		c.AddKubeconfig(t.Context(), from, func(got int, failed error) { n, err, done = got, failed, true })
		c.Until(t, "the file", func() bool { return done })
		return n, err
	}
	_, err = add(backend.NewKubeconfig{Text: "secret: ["})
	testza.AssertEqual(t, "not a valid kubeconfig", err.Error())
	n, err := add(backend.NewKubeconfig{Text: other})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 2, n)
	var copied string
	for _, kc := range c.clusters.ListContexts() {
		if kc.SourcePath != m.Kubeconfig {
			copied = kc.SourcePath
		}
	}
	testza.AssertEqual(t, filepath.Join(xdg.ConfigHome, "klados", "kubeconfigs-native"), filepath.Dir(copied))
	testza.AssertTrue(t, c.OwnKubeconfig(copied))
	testza.AssertFalse(t, c.OwnKubeconfig(m.Kubeconfig))
	c.stop()

	c = start(t, m)
	testza.AssertLen(t, c.clusters.ListContexts(), 4)
	var issues services.KubeconfigIssues
	c.WatchIssues(t.Context(), func(i services.KubeconfigIssues) { issues = i })
	done, says := false, ""
	c.PreviewKubeconfigRemoval(t.Context(), copied, func(text string) { says = text })
	c.Until(t, "what it does", func() bool { return says != "" })
	testza.AssertContains(t, says, "Klados' own copy of the file, with its credentials, is deleted.")
	c.RemoveKubeconfig(t.Context(), copied, func(err error) {
		testza.AssertNoError(t, err)
		done = true
	})
	c.Until(t, "it to go", func() bool { return done })
	testza.AssertLen(t, c.clusters.ListContexts(), 2)
	testza.AssertLen(t, issues.Errors, 0)
	_, err = os.Stat(copied)
	testza.AssertTrue(t, os.IsNotExist(err))
	c.stop()
	after, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, string(before), string(after))
}
