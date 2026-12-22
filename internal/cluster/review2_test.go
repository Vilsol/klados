package cluster

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

)

// Ask: fn succeeded at the moment the cluster went away.
func TestReview2_AskDoesNotTurnASuccessIntoAnError(t *testing.T) {
	f := connectThrough(t, syntheticAPI(), "{}", nil)
	f.await(t, StatusConnected)
	conn, _ := f.m.GetConnection(f.id)
	wrong := 0
	for range 200 {
		conn.link.set(linkState{phase: phaseReady, status: StatusConnected})
		done := make(chan struct{})
		got, err := Ask(context.Background(), f.m, Request{Context: f.id, Write: "scaling"}, func(ctx context.Context) (int, error) {
			_, err := conn.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
			go func() { conn.link.set(linkState{phase: phaseRefusing, status: StatusError}); close(done) }()
			return 7, err
		})
		<-done
		if err != nil || got != 7 {
			wrong++
		}
	}
	t.Logf("%d of 200", wrong)
	testza.AssertEqual(t, 0, wrong)
}
