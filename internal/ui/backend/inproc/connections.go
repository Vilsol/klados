package inproc

import (
	"fmt"
	"maps"
	"sync"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// connections keeps the contexts with their connection state, and makes the
// connections what was asked of them last.
//
// An event only says that there is something to read: the state is always the
// one the cluster Manager has now, so no order of events can leave a wrong one.
type connections struct {
	b       *Backend
	svc     *services.ClusterService
	changed poker

	// Of run's goroutine: how to stop hearing of a context.
	heard map[cluster.ContextID][]func()

	mu       sync.Mutex
	contexts []cluster.KubeContext
	known    bool
	watchers map[poker]struct{}
	active   cluster.ContextID
	// told: activate was called. Until then klados may be reconnecting the
	// context that is about to be on screen again.
	told  bool
	asked map[cluster.ContextID]*ask
	// failed has why the last Connect of a context came to nothing.
	failed map[cluster.ContextID]string
}

// ask is what is being done to a context's connection.
type ask struct {
	connect bool
	// again: connect was asked for after the work on the last one began.
	again bool
}

func newConnections(b *Backend, svc *services.ClusterService) *connections {
	return &connections{
		b: b, svc: svc, changed: newPoker(),
		heard: map[cluster.ContextID][]func(){}, watchers: map[poker]struct{}{},
		asked: map[cluster.ContextID]*ask{}, failed: map[cluster.ContextID]string{},
	}
}

func (c *connections) run() {
	defer c.b.hub.On("kubeconfigs:updated", func([]byte) {
		c.mu.Lock()
		clear(c.failed)
		c.mu.Unlock()
		c.changed.poke()
	})()
	defer func() { c.hear(nil) }()
	c.changed.poke()
	for {
		select {
		case <-c.b.ctx.Done():
			return
		case <-c.changed:
		}
		list := c.svc.ListContexts()
		if c.hear(list) {
			// What happened to the new ones before that is in no event.
			list = c.svc.ListContexts()
		}
		c.publish(list)
		c.settleActive(list)
	}
}

// hear subscribes to the events of the contexts in list and of no others, and
// says whether there were new ones.
func (c *connections) hear(list []cluster.KubeContext) (added bool) {
	gone := maps.Clone(c.heard)
	for _, kc := range list {
		delete(gone, kc.ID)
		if c.heard[kc.ID] != nil {
			continue
		}
		added = true
		for _, topic := range []string{"status:%s:connection", "status:%s:problem", "metadata:%s:cluster"} {
			c.heard[kc.ID] = append(c.heard[kc.ID], c.b.hub.On(fmt.Sprintf(topic, kc.ID), func([]byte) { c.changed.poke() }))
		}
	}
	for id, cancels := range gone {
		for _, cancel := range cancels {
			cancel()
		}
		delete(c.heard, id)
	}
	return added
}

func (c *connections) publish(list []cluster.KubeContext) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range list {
		if why, ok := c.failed[list[i].ID]; ok && list[i].Status == cluster.StatusDisconnected {
			list[i].Status = cluster.StatusError
			list[i].Problem = &cluster.Problem{Kind: backend.ProblemKubeconfig, Message: why}
		}
	}
	c.contexts, c.known = list, true
	for w := range c.watchers {
		w.poke()
	}
}

func (c *connections) current() []cluster.KubeContext {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.contexts
}

// subscribe pokes p whenever current changes, and at once if it is known.
func (c *connections) subscribe(p poker) (cancel func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.watchers[p] = struct{}{}
	if c.known {
		p.poke()
	}
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.watchers, p)
	}
}

func (c *connections) activate(id cluster.ContextID) {
	c.mu.Lock()
	c.active, c.told = id, true
	c.mu.Unlock()
	c.changed.poke()
}

// settleActive has the active context activated, if it has a connection, and
// no other: also not one that klados itself activated, reconnecting it at the
// start or after a change of its kubeconfig.
func (c *connections) settleActive(list []cluster.KubeContext) {
	c.mu.Lock()
	active, told := c.active, c.told
	c.mu.Unlock()
	if !told {
		return
	}
	mgr := c.b.app.ClusterManager()
	for _, kc := range list {
		id := string(kc.ID)
		switch on := mgr.IsActivated(id); {
		case on && kc.ID != active:
			_ = c.svc.Deactivate(id)
		case !on && kc.ID == active:
			if _, err := mgr.GetConnection(id); err != nil {
				continue
			}
			// It fails only if the connection is gone again.
			if err := c.svc.Activate(id); err != nil {
				slox.Debug(c.b.ctx, "native: activating", "context", id, "error", err)
			}
		}
	}
}

// ask has the context connected, or disconnected. One goroutine per context
// does what was asked for last, so that nothing overtakes, and a context whose
// connection takes long holds up no other.
func (c *connections) ask(id cluster.ContextID, connect bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.failed, id)
	if a := c.asked[id]; a != nil {
		a.connect, a.again = connect, true
		return
	}
	a := &ask{connect: connect}
	if c.b.spawn(func() { c.carryOut(id, a) }) {
		c.asked[id] = a
	}
}

func (c *connections) carryOut(id cluster.ContextID, a *ask) {
	for {
		c.mu.Lock()
		connect := a.connect
		a.again = false
		c.mu.Unlock()

		err := c.set(string(id), connect)

		c.mu.Lock()
		if err != nil && !a.again {
			c.failed[id] = err.Error()
		}
		done := !a.again || c.b.ctx.Err() != nil
		if done {
			delete(c.asked, id)
		}
		c.mu.Unlock()
		// A connection starts out connecting, which no event says.
		c.changed.poke()
		if done {
			return
		}
	}
}

func (c *connections) set(ref string, connect bool) error {
	id, err := c.b.app.Admit(ref, "")
	switch {
	case err != nil:
		return err
	case connect:
		return c.svc.Connect(id)
	}
	return c.svc.Disconnect(id)
}
