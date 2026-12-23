package volumebrowser

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

// The other klados of these tests is this binary with that in its environment:
// it makes a pod's session file as Spawn does, and lives until it is killed.
const otherKlados = "KLADOS_TEST_OTHER_SESSIONS"

func init() {
	dir := os.Getenv(otherKlados)
	if dir == "" {
		return
	}
	s := sessions{dir: dir, own: "session-other"}
	fmt.Println("held:", s.hold())
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func startOther(t *testing.T, dir string) (kill func()) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), otherKlados+"="+dir)
	_, err := cmd.StdinPipe()
	testza.AssertNoError(t, err)
	out, err := cmd.StdoutPipe()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, cmd.Start())
	kill = func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	t.Cleanup(kill)
	for lines := bufio.NewScanner(out); lines.Scan(); {
		if said, ok := strings.CutPrefix(lines.Text(), "held: "); ok {
			testza.AssertEqual(t, "<nil>", said)
			return kill
		}
	}
	t.Fatal("the other klados did not start")
	return nil
}

func managerOn(conn *cluster.Connection, session, dir string) *Manager {
	return NewManagerWithIdentity(testCtx(), &fakeMultiProvider{conns: map[string]*cluster.Connection{"ctx1": conn}}, session, "host-me", "user-me", dir)
}

func scan(t *testing.T, m *Manager) (sure, unsure []string) {
	t.Helper()
	orphans, err := m.ScanOrphans(context.Background(), "ctx1")
	testza.AssertNoError(t, err)
	for _, o := range orphans {
		if o.Unsure {
			unsure = append(unsure, o.PodName)
		} else {
			sure = append(sure, o.PodName)
		}
	}
	slices.Sort(sure)
	slices.Sort(unsure)
	return sure, unsure
}

// Two klados on one machine: neither takes the pod of the other for a leftover,
// whatever the one that ended did not clean up is one, and what nothing is known
// of is asked about.
func TestSessions_TwoManagers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "locks")
	conn := connWithObjs(boundPVC("a", "default", "pv-1", []string{"ReadWriteOnce"}), boundPVC("b", "default", "pv-2", []string{"ReadWriteOnce"}),
		orphanPod("older", "default", "c", "session-before-locks"))
	desktop, native := managerOn(conn, "session-1", dir), managerOn(conn, "session-2", dir)
	first, err := desktop.Spawn(context.Background(), SpawnRequest{ContextName: "ctx1", Namespace: "default", PVCName: "a"}, config.VolumeBrowserConfig{})
	testza.AssertNoError(t, err)
	second, err := native.Spawn(context.Background(), SpawnRequest{ContextName: "ctx1", Namespace: "default", PVCName: "b"}, config.VolumeBrowserConfig{})
	testza.AssertNoError(t, err)

	for _, m := range []*Manager{desktop, native} {
		sure, unsure := scan(t, m)
		testza.AssertLen(t, sure, 0)
		testza.AssertEqual(t, []string{"older"}, unsure)
		testza.AssertNoError(t, m.CleanupOrphans(context.Background(), "ctx1", nil))
	}
	testza.AssertEqual(t, 3, pods(t, conn))

	// One that ends with a pod it could not delete leaves word of that.
	desktop.Close()
	sure, _ := scan(t, native)
	testza.AssertEqual(t, []string{first.PodName}, sure)
	testza.AssertNoError(t, native.CleanupOrphans(context.Background(), "ctx1", nil))
	testza.AssertEqual(t, 2, pods(t, conn))
	// What the user was asked about goes when they say so, and nothing else.
	testza.AssertNoError(t, native.CleanupOrphans(context.Background(), "ctx1", []string{"default/another"}))
	testza.AssertEqual(t, 2, pods(t, conn))
	testza.AssertNoError(t, native.CleanupOrphans(context.Background(), "ctx1", []string{"default/older"}))
	testza.AssertEqual(t, 1, pods(t, conn))

	// One that ends clean leaves nothing.
	testza.AssertNoError(t, native.Stop(context.Background(), second.ID))
	native.Close()
	testza.AssertEqual(t, 0, pods(t, conn))
	files, err := os.ReadDir(dir)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, files, 1) // of the one whose pod was left
	testza.AssertEqual(t, "session-1.lock", files[0].Name())
}

func pods(t *testing.T, conn *cluster.Connection) int {
	t.Helper()
	list, err := conn.Dynamic.Resource(podGVR).List(context.Background(), metav1.ListOptions{})
	testza.AssertNoError(t, err)
	return len(list.Items)
}

// A process that is killed lets go of its pods.
func TestSessions_AnotherProcess(t *testing.T) {
	dir := t.TempDir()
	kill := startOther(t, dir)
	conn := connWithObjs(orphanPod("its-pod", "default", "a", "session-other"))
	m := managerOn(conn, "session-me", dir)
	sure, unsure := scan(t, m)
	testza.AssertLen(t, sure, 0)
	testza.AssertLen(t, unsure, 0)
	kill()
	sure, unsure = scan(t, m)
	testza.AssertEqual(t, []string{"its-pod"}, sure)
	testza.AssertLen(t, unsure, 0)
}

// A label is what somebody wrote into the cluster: it names no file elsewhere.
func TestSessions_StrangeLabels(t *testing.T) {
	dir := t.TempDir()
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "x.lock"), nil, 0o600))
	s := sessions{dir: filepath.Join(dir, "locks")}
	for _, session := range []string{"", ".", "..", "../x", "/etc/passwd", "missing"} {
		testza.AssertEqual(t, unknown, s.of(session), session)
	}
	testza.AssertEqual(t, over, (&sessions{dir: dir}).of("x"))
}

// Without a place for its file it still makes pods, which others then ask about.
func TestSessions_NoPlaceForTheFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	testza.AssertNoError(t, os.WriteFile(file, nil, 0o600))
	conn := connWithObjs(boundPVC("a", "default", "pv-1", []string{"ReadWriteOnce"}))
	pod, err := managerOn(conn, "session-1", filepath.Join(file, "locks")).Spawn(context.Background(), SpawnRequest{ContextName: "ctx1", Namespace: "default", PVCName: "a"}, config.VolumeBrowserConfig{})
	testza.AssertNoError(t, err)
	_, unsure := scan(t, managerOn(conn, "session-2", filepath.Join(file, "locks")))
	testza.AssertEqual(t, []string{pod.PodName}, unsure)
}

// A klados from before there were these files looks for its purpose only, and
// takes any pod of another session for a leftover: it must not find the new ones.
func TestSessions_OlderVersionsDoNotSeeThePods(t *testing.T) {
	conn := connWithObjs(boundPVC("a", "default", "pv-1", []string{"ReadWriteOnce"}))
	_, err := managerOn(conn, "session-1", t.TempDir()).Spawn(context.Background(), SpawnRequest{ContextName: "ctx1", Namespace: "default", PVCName: "a"}, config.VolumeBrowserConfig{})
	testza.AssertNoError(t, err)
	opts := metav1.ListOptions{LabelSelector: "klados.io/purpose=pvc-browser,klados.io/host=host-me,klados.io/user=user-me"}
	list, err := conn.Dynamic.Resource(podGVR).List(context.Background(), opts)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, list.Items, 0)
}
