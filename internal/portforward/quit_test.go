package portforward

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	k8stesting "k8s.io/client-go/testing"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

// pageNotFound is a 404 of something in front of the API server.
func pageNotFound(name string) error {
	return apierrors.NewGenericServerResponse(http.StatusNotFound, "get", schema.GroupResource{Resource: "pods"}, name, "<html>404</html>", 0, true)
}

// getPod answers reads of the pod in the cluster's place, if answer has an error.
// It must be called before anything reads from the cluster.
func (h *harness) getPod(name string, answer func() error) {
	h.conn.Clientset.(interface {
		PrependReactor(verb, resource string, fn k8stesting.ReactionFunc)
	}).PrependReactor("get", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.(k8stesting.GetAction).GetName() != name {
			return false, nil, nil
		}
		err := answer()
		return err != nil, nil, err
	})
}

func (h *harness) savedIDs() []string {
	ids := []string{}
	for _, f := range h.m.ListSavedForwards("ctx1") {
		ids = append(ids, f.ID)
	}
	return ids
}

func TestDropGone(t *testing.T) {
	is := func(change func(*corev1.Pod)) func(*harness) {
		return func(h *harness) {
			pod := makePod("api-7f9c-x2", "Running", true, time.Now())
			change(pod)
			h.createPod(pod)
		}
	}
	for name, tc := range map[string]struct {
		atQuit func(*harness)
		answer func() error
		stays  bool
	}{
		"still gone":                    {nil, nil, false},
		"it ended":                      {is(func(p *corev1.Pod) { p.Status.Phase = corev1.PodFailed }), nil, false},
		"another one of the same name":  {is(func(*corev1.Pod) {}), nil, true},
		"one that is being replaced":    {is(func(p *corev1.Pod) { p.DeletionTimestamp = &metav1.Time{Time: time.Now()} }), nil, true},
		"one that a StatefulSet starts": {is(func(p *corev1.Pod) { ownedBy(p, "StatefulSet", "api", "u").Status.Phase = corev1.PodFailed }), nil, true},
		"the cluster does not answer":   {nil, func() error { return errors.New("connection refused") }, true},
		"a proxy answers":               {nil, func() error { return pageNotFound("api-7f9c-x2") }, true},
		"the answer takes too long":     {nil, func() error { time.Sleep(dropTimeout + time.Second/2); return nil }, true},
		"the cluster was disconnected":  {func(h *harness) { h.prov.setConnected(false) }, nil, true},
		"the user stopped it":           {func(h *harness) { testza.AssertNoError(h.t, h.m.Disable("ctx1", "gone")) }, nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, makePod("web-a", "Running", true, time.Now()), webService(intstr.FromInt32(80)))
			var quitting atomic.Bool
			h.getPod("api-7f9c-x2", func() error {
				if tc.answer != nil && quitting.Load() {
					return tc.answer()
				}
				return nil
			})
			h.save(config.SavedPortForward{ID: "service", TargetKind: "selector", TargetGVR: "core.v1.services", TargetName: "web"})
			h.save(config.SavedPortForward{ID: "gone", TargetKind: "pod", TargetName: "api-7f9c-x2"})
			h.save(config.SavedPortForward{ID: "lost service", TargetKind: "selector", TargetGVR: "core.v1.services", TargetName: "no-such"})
			h.save(config.SavedPortForward{ID: "stateful", TargetKind: "statefulpod", TargetName: "db-0"})
			h.save(config.SavedPortForward{ID: "pod", TargetKind: "pod", TargetName: "web-a"})
			h.m.ConnectContext("ctx1")
			h.waitStatus("gone", StatusTargetGone)
			h.waitStatus("pod", StatusActive)
			h.waitStatus("lost service", StatusReconnecting)
			h.waitStatus("stateful", StatusReconnecting)
			testza.AssertContains(t, h.state("gone").Error, "removed when klados quits")

			quitting.Store(true)
			if tc.atQuit != nil {
				tc.atQuit(h)
			}
			h.m.DropGone()

			want := []string{"service", "gone", "lost service", "stateful", "pod"}
			if !tc.stays {
				want = slices.Delete(want, 1, 2)
			}
			testza.AssertEqual(t, want, h.savedIDs())
		})
	}
}

// The native client keeps its forwards elsewhere, and starts none by itself.
func TestDropGone_NotThoseThatRunWhenAsked(t *testing.T) {
	h := newHarness(t)
	h.m.OnlyWhenAsked()
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p"})
	_, err := h.m.Enable("ctx1", "f")
	testza.AssertNoError(t, err)
	h.waitStatus("f", StatusTargetGone)
	testza.AssertEqual(t, "pod p no longer exists", h.state("f").Error)
	h.m.DropGone()
	testza.AssertEqual(t, []string{"f"}, h.savedIDs())
}

// A 404 that is not the API server's ends no forward.
func TestPageNotFoundIsNoAnswerAboutThePod(t *testing.T) {
	h := newHarness(t, makePod("p", "Running", true, time.Now()))
	answers := make(chan error, 1)
	answers <- pageNotFound("p")
	h.getPod("p", func() error {
		select {
		case err := <-answers:
			return err
		default:
			return nil
		}
	})
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p"})
	h.m.ConnectContext("ctx1")
	h.waitStatus("f", StatusActive)
}

// Of two forwards that want one local port the first to be started gets it,
// however late its cluster answers, unless that lets it down.
func TestSamePort_TheFirstStartedGetsIt(t *testing.T) {
	for name, tc := range map[string]struct {
		answer error
		want   map[string]ForwardStatus
		says   map[string]string
	}{
		"it can":    {nil, map[string]ForwardStatus{"first": StatusActive, "second": StatusFailed}, map[string]string{"second": "the port-forward of a on ctx1 has it"}},
		"it cannot": {errors.New("no route to host"), map[string]ForwardStatus{"first": StatusFailed, "second": StatusActive}, map[string]string{"first": "the port-forward of b on ctx1 has it"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, makePod("a", "Running", true, time.Now()), makePod("b", "Running", true, time.Now()))
			answered := make(chan struct{})
			h.m.tunnel = func(ctx context.Context, conn *cluster.Connection, namespace, pod string, local endpoint, port int, onReady func(uint16)) error {
				if pod == "a" {
					if <-answered; tc.answer != nil {
						return tc.answer
					}
				}
				return h.tun.run(ctx, conn, namespace, pod, local, port, onReady)
			}
			h.save(config.SavedPortForward{ID: "first", TargetKind: "pod", TargetName: "a", LocalPort: 18080})
			h.save(config.SavedPortForward{ID: "second", TargetKind: "pod", TargetName: "b", LocalPort: 18080})
			h.save(config.SavedPortForward{ID: "other address", TargetKind: "pod", TargetName: "b", LocalPort: 18080, Address: "127.0.0.2"})
			h.m.ConnectContext("ctx1")
			h.waitStatus("other address", StatusActive)
			h.waitStatus("second", StatusFailed)
			testza.AssertEqual(t, StatusConnecting, h.state("first").Status)

			close(answered)
			for _, id := range slices.Sorted(maps.Keys(tc.want)) {
				h.waitStatus(id, tc.want[id])
			}
			for id, says := range tc.says {
				testza.AssertTrue(t, eventually(hang, func() bool {
					return h.state(id).Error == "local port 18080 is not available: "+says+"; waiting for it to be free"
				}), h.state(id).Error)
			}
			_, err := h.m.Start(ForwardSpec{ContextName: "ctx1", Namespace: "default", TargetKind: TargetKindPod, TargetName: "b", LocalPort: 18080, RemotePort: 80})
			testza.AssertNotNil(t, err)
		})
	}
}
