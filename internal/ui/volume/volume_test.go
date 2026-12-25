package volume

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/fakecluster/kubelet"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/backend/inproc"
	"github.com/Vilsol/klados/internal/ui/boot"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const claims = "core.v1.persistentvolumeclaims"

type rig struct {
	*testing.T
	*uitest.Loop
	c     *uitest.Cluster
	svc   *boot.Services
	b     *inproc.Backend
	claim realtime.ObjectRef
	ready []string
	lost  []string
}

func prepare(t *testing.T) *rig {
	cfg := uitest.Pods(3)
	cfg.BareKinds = 1
	m := uitest.New(t, map[string]synthetic.Config{"prod": cfg})
	m.AllowWrites = true
	r := &rig{T: t, Loop: uitest.NewLoop(), c: m.Clusters["prod"], svc: m.Boot(t)}
	r.svc.App.ClusterManager().QuickMonitorForTest()
	r.b = inproc.New(r.svc, r.Post)
	t.Cleanup(func() { r.b.Close(); r.svc.Close() })
	r.claim = realtime.ObjectRef{Context: string(r.c.ID), GVR: claims, Namespace: r.c.API.Namespace(claims, 0), Name: r.c.API.Name(claims, 0)}
	testza.AssertNoError(t, r.svc.Cluster.Connect(string(r.c.ID)))
	return r
}

func (r *rig) open() *Browser {
	return Open(r.Context(), r.b, r.claim, Options{
		Changed: func() {},
		Ready:   func(pod realtime.ObjectRef, container string) { r.ready = append(r.ready, pod.Name+"/"+container) },
		Lost:    func(pod string, err error) { r.lost = append(r.lost, pod+": "+err.Error()) },
	})
}

func (r *rig) status(v *Browser, status corev1.PodStatus) {
	r.Helper()
	testza.AssertNoError(r, kubelet.SetStatus(r.c.API.Handler(), r.claim.Namespace, v.Pod(), status))
}

func (r *rig) says(v *Browser, want string) {
	r.Helper()
	got := ""
	r.Until(r, want, func() bool { got, _ = v.Says(); return strings.Contains(got, want) })
}

func running() corev1.PodStatus {
	return kubelet.Running(&corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "browser"}}}})
}

func waiting(reason, message string) corev1.PodStatus {
	return corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{{
		Name: "browser", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: message}},
	}}}
}

func (r *rig) deletes() int {
	return len(slices.DeleteFunc(r.c.Writes(), func(w string) bool { return !strings.HasPrefix(w, "DELETE ") }))
}

// From the wish to the pod that runs, with what holds it up, and to its end.
func TestAVolumeIsBrowsed(t *testing.T) {
	r := prepare(t)
	v := r.open()
	r.says(v, "Making a helper pod")
	r.says(v, "Waiting for the helper pod to start")
	r.status(v, corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: "Unschedulable", Message: "0/3 nodes are available"}}})
	r.says(v, "has no node yet: 0/3 nodes are available")
	r.status(v, waiting("ImagePullBackOff", "no such image"))
	r.says(v, "does not run yet: ImagePullBackOff. no such image")
	testza.AssertFalse(t, v.Ready())
	r.status(v, running())
	r.Until(t, "the pod", v.Ready)
	testza.AssertEqual(t, []string{v.Pod() + "/browser"}, r.ready)
	text, _ := v.Says()
	testza.AssertEqual(t, "", text)

	r.status(v, corev1.PodStatus{Phase: corev1.PodFailed, Reason: "DeadlineExceeded", Message: "Pod was active on the node longer than the specified deadline"})
	r.says(v, "The helper pod has ended: Pod was active on the node longer")
	first := v.Pod()
	v.Again()
	r.Until(t, "another pod", func() bool { return v.Pod() != "" && v.Pod() != first })
	testza.AssertEqual(t, 1, r.deletes())
	r.status(v, running())
	r.Until(t, "the pod", v.Ready)
	v.Close()
	r.Until(t, "the end of the pod", func() bool { return r.deletes() == 2 })
	testza.AssertLen(t, r.svc.App.VolumeBrowserManager().ListManaged(""), 0)
	testza.AssertLen(t, r.lost, 0)
}

// Whoever closes it while the pod is being made leaves none behind.
func TestCancelWhileThePodIsMade(t *testing.T) {
	r := prepare(t)
	held, release := r.c.Hold(func(q *http.Request) bool { return q.Method == http.MethodPost })
	defer release()
	v := r.open()
	<-held
	v.Close()
	testza.AssertEqual(t, 0, r.deletes())
	release()
	r.Until(t, "the end of the pod", func() bool { return r.deletes() == 1 && len(r.svc.App.VolumeBrowserManager().ListManaged("")) == 0 })
	testza.AssertLen(t, r.ready, 0)
}

func TestWhatIsNotMade(t *testing.T) {
	r := prepare(t)
	r.claim.Name = "nothing"
	v := r.open()
	r.says(v, "The helper pod could not be made:")
	testza.AssertEqual(t, "", v.Pod())
	v.Close()
	testza.AssertEqual(t, 0, r.deletes())
}

// The pod goes with the connection that the user ends, and with klados.
func TestThePodGoesWithItsConnection(t *testing.T) {
	r := prepare(t)
	v := r.open()
	r.Until(t, "the pod", func() bool { return v.Pod() != "" })
	testza.AssertNoError(t, r.svc.Cluster.Disconnect(string(r.c.ID)))
	testza.AssertEqual(t, 1, r.deletes())

	testza.AssertNoError(t, r.svc.Cluster.Connect(string(r.c.ID)))
	v = r.open()
	r.Until(t, "the pod", func() bool { return v.Pod() != "" })
	r.b.Close()
	r.svc.Shutdown()
	testza.AssertEqual(t, 2, r.deletes())
}
