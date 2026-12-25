package services

import (
	"sync"

	"github.com/sasha-s/go-deadlock"

	"github.com/Vilsol/klados/internal/cluster"
)

// links is what users said about connections and what came of it, by context id,
// where the Manager has only the connections there are. It ends with klados:
// what the start connects is AppService.connectClusters'.
type links struct {
	// order has a lock for each context: of a Connect, a Visit and a Disconnect at
	// the same time, one begins when the other is through, so that nothing connects
	// what was disconnected meanwhile. No context waits for another.
	order sync.Map
	// byHand has those that the user disconnected, until they connect them.
	byHand sync.Map
	// failed has why the last Connect of a context came to nothing, until the next
	// or until the kubeconfigs are loaded anew.
	failed sync.Map
}

func (l *links) lock(id string) (unlock func()) {
	mu, _ := l.order.LoadOrStore(id, &deadlock.Mutex{})
	mu.(*deadlock.Mutex).Lock()
	return mu.(*deadlock.Mutex).Unlock
}

func (l *links) isByHand(id string) bool {
	_, ok := l.byHand.Load(id)
	return ok
}

func (l *links) failure(id string) *cluster.Problem {
	why, ok := l.failed.Load(id)
	if !ok {
		return nil
	}
	return &cluster.Problem{Kind: cluster.ProblemKubeconfig, Message: why.(string)}
}

// tell adds to a context without a connection why it has none.
func (l *links) tell(kc *cluster.KubeContext) {
	if kc.Status != cluster.StatusDisconnected {
		return
	}
	id := string(kc.ID)
	kc.ByHand = l.isByHand(id)
	if p := l.failure(id); p != nil {
		kc.Status, kc.Problem = cluster.StatusError, p
	}
}
