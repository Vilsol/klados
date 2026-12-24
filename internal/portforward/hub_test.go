package portforward_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/server"
)

type staticProvider struct{ conn *cluster.Connection }

func (p staticProvider) GetConnection(string) (*cluster.Connection, error) { return p.conn, nil }
func (p staticProvider) DisplayName(id string) string                      { return id }

// A fresh start must reach a Hub subscriber of portforward:{ctx}:updated as a
// JSON array holding the forward, the shape the frontend store applies.
func TestFreshStartPublishesSnapshotThroughHub(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := server.NewHub(ctx)
	sub := hub.Subscribe([]string{"portforward:venus:updated"})

	var mu sync.Mutex
	var payloads []json.RawMessage
	go func() {
		_ = sub.Run(ctx, func(batch []server.Event) error {
			mu.Lock()
			defer mu.Unlock()
			for _, ev := range batch {
				payloads = append(payloads, ev.PayloadJSON)
			}
			return nil
		})
	}()

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "sonarr-0", Namespace: "plex"},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}
	conn := &cluster.Connection{Clientset: fake.NewSimpleClientset(pod)}
	m := portforward.NewManager(staticProvider{conn}, config.DefaultConfig(), hub.Emit, ctx)
	portforward.UseLiveTestTunnel(m)
	t.Cleanup(m.StopAll)

	_, err := m.Start(portforward.ForwardSpec{ContextName: "venus", Namespace: "plex", TargetKind: portforward.TargetKindPod, TargetName: "sonarr-0", RemotePort: 8989})
	testza.AssertNoError(t, err)

	var last []portforward.ForwardSpec
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		if n := len(payloads); n > 0 {
			last = nil
			testza.AssertNoError(t, json.Unmarshal(payloads[n-1], &last))
		}
		mu.Unlock()
		if len(last) == 1 && last[0].Status == portforward.StatusActive {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	t.Logf("%d payloads, last: %s", len(payloads), payloads[len(payloads)-1])
	mu.Unlock()
	testza.AssertLen(t, last, 1)
	testza.AssertEqual(t, portforward.StatusActive, last[0].Status)
	testza.AssertEqual(t, "sonarr-0", last[0].PodName)
}
