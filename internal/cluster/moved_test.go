package cluster

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
	"testing"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// The kubeconfig changes between two requests of one write: the second goes to the
// cluster that the first went to, or nowhere.
func TestServe_AWriteStaysWithItsServer(t *testing.T) {
	var written [2]atomic.Int32
	server := func(i int) http.Handler {
		api := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 1}, Namespaces: 1, History: 64}).Handler()
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPatch {
				written[i].Add(1)
			}
			api.ServeHTTP(w, r)
		})
	}
	f := connectThrough(t, server(0), "{}", nil)
	f.await(t, StatusConnected)
	other := clustertest.Serve(t, server(1))
	write := func(between func()) error {
		patch := func(ctx context.Context) error {
			conn, err := f.m.GetConnection(f.id)
			if err != nil {
				return err
			}
			_, err = conn.Clientset.CoreV1().Pods("ns-000").Patch(ctx, "pod-0000000", types.MergePatchType, []byte(`{"metadata":{"labels":{"a":"b"}}}`), metav1.PatchOptions{})
			return err
		}
		return f.m.Serve(context.Background(), Request{Context: f.id, Write: "applying a manifest"}, func(ctx context.Context) error {
			if err := patch(ctx); err != nil {
				return err
			}
			between()
			return patch(ctx)
		})
	}
	again := func() {
		testza.AssertNoError(t, f.m.Disconnect(f.id))
		testza.AssertNoError(t, f.m.LoadKubeconfigs(nil))
		testza.AssertNoError(t, f.m.Connect(context.Background(), f.id))
		f.await(t, StatusConnected)
	}
	testza.AssertNoError(t, write(again), "other credentials for the same server")
	testza.AssertEqual(t, int32(2), written[0].Load())

	err := write(func() {
		moved, err := os.ReadFile(clustertest.Kubeconfig(t, "{}", map[string]string{"prod": other.URL()}))
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, os.WriteFile(os.Getenv("KUBECONFIG"), moved, 0o600))
		again()
	})
	testza.AssertEqual(t, int32(0), written[1].Load(), "the other server gets nothing")
	testza.AssertContains(t, fmt.Sprint(err), "another address")
	testza.AssertNoError(t, write(func() {}), "what begins now is for the new one")
	testza.AssertEqual(t, int32(2), written[1].Load())
}
