package realtimetest

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/realtime"
)

// Obj builds a namespaced object with uid, name, resourceVersion and spec.n.
func Obj(uid, namespace, name, rv string, n int64) *unstructured.Unstructured {
	o := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"spec":       map[string]any{"n": n},
	}}
	o.SetUID(types.UID(uid))
	o.SetNamespace(namespace)
	o.SetName(name)
	o.SetResourceVersion(rv)
	return o
}

// ClusterInfo is a scriptable realtime.ClusterInfo. GVRs are namespaced and
// listable cluster-wide unless set otherwise; GVRs starting with "unknown."
// are not in discovery. Discovery has finished for every context unless
// SetDiscovering says otherwise.
type ClusterInfo struct {
	mu          sync.Mutex
	cluster     map[string]bool
	access      map[string]realtime.ListAccess
	changes     fanout[string]
	namespaced  map[string]bool
	learned     map[string]bool
	discovering map[string]bool
}

func NewClusterInfo() *ClusterInfo {
	return &ClusterInfo{cluster: map[string]bool{}, access: map[string]realtime.ListAccess{}, namespaced: map[string]bool{},
		learned: map[string]bool{}, discovering: map[string]bool{}}
}

// SetDiscovering marks discovery of context as still running (or finished)
// and announces the change.
func (c *ClusterInfo) SetDiscovering(context string, running bool) {
	c.mu.Lock()
	c.discovering[context] = running
	c.mu.Unlock()
	c.changes.Publish(context)
}

func (c *ClusterInfo) Discovered(context, _ string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.discovering[context]
}

var _ realtime.ClusterInfo = (*ClusterInfo)(nil)

// SetClusterScoped marks gvr as cluster-scoped.
func (c *ClusterInfo) SetClusterScoped(gvr string) {
	c.mu.Lock()
	c.cluster[gvr] = true
	c.mu.Unlock()
}

// Learn makes discovery know an "unknown." GVR (a CRD was installed) and
// announces the change.
func (c *ClusterInfo) Learn(context, gvr string) {
	c.mu.Lock()
	c.learned[gvr] = true
	c.mu.Unlock()
	c.changes.Publish(context)
}

// SetAccess sets list access for (context, gvr) and announces the change.
func (c *ClusterInfo) SetAccess(context, gvr string, a realtime.ListAccess) {
	c.mu.Lock()
	c.access[context+"/"+gvr] = a
	c.mu.Unlock()
	c.changes.Publish(context)
}

func (c *ClusterInfo) Namespaced(_, gvr string) (bool, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(gvr) > 8 && gvr[:8] == "unknown." && !c.learned[gvr] {
		return false, false
	}
	return !c.cluster[gvr], true
}

func (c *ClusterInfo) ListAccess(context, gvr string) realtime.ListAccess {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a, ok := c.access[context+"/"+gvr]; ok {
		a.Namespaces = slices.Clone(a.Namespaces)
		return a
	}
	return realtime.ListAccess{Known: true, ClusterWide: true}
}

func (c *ClusterInfo) OnChange(fn func(context string)) func() { return c.changes.Subscribe(fn) }

// Sources records every Source a Stores implementation starts and lets the
// test drive each one's Sink from its own Run goroutine.
type Sources struct {
	mu      sync.Mutex
	started map[realtime.SourceKey][]*Source
	cond    *sync.Cond
}

func NewSources() *Sources {
	s := &Sources{started: map[realtime.SourceKey][]*Source{}}
	s.cond = sync.NewCond(&s.mu)
	return s
}

// Factory is the realtime.SourceFactory to hand to the Stores under test.
func (s *Sources) Factory(key realtime.SourceKey) (realtime.Source, error) {
	src := &Source{Key: key, do: make(chan func(realtime.Sink)), stopped: make(chan struct{}), running: make(chan struct{})}
	s.mu.Lock()
	s.started[key] = append(s.started[key], src)
	s.cond.Broadcast()
	s.mu.Unlock()
	return src, nil
}

// Started is how many Sources were started for key.
func (s *Sources) Started(key realtime.SourceKey) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.started[key])
}

// Keys lists every key a Source was started for.
func (s *Sources) Keys() []realtime.SourceKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []realtime.SourceKey
	for k := range s.started {
		keys = append(keys, k)
	}
	return keys
}

// Running is how many Sources are running now, over every key.
func (s *Sources) Running() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, list := range s.started {
		for _, src := range list {
			if !src.Stopped() {
				n++
			}
		}
	}
	return n
}

// Latest waits up to 5 s for a Source for key to be running and returns the
// most recent one.
func (s *Sources) Latest(key realtime.SourceKey) (*Source, error) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		list := s.started[key]
		s.mu.Unlock()
		if len(list) > 0 {
			src := list[len(list)-1]
			select {
			case <-src.running:
				return src, nil
			case <-time.After(time.Until(deadline)):
				return nil, fmt.Errorf("source for %v never ran", key)
			}
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("no source started for %v", key)
		}
		time.Sleep(time.Millisecond)
	}
}

// Source runs the closures handed to Do on its Run goroutine.
type Source struct {
	Key     realtime.SourceKey
	do      chan func(realtime.Sink)
	running chan struct{}
	stopped chan struct{}
	once    sync.Once
}

func (s *Source) Run(ctx context.Context, sink realtime.Sink) {
	s.once.Do(func() { close(s.running) })
	defer close(s.stopped)
	for {
		select {
		case <-ctx.Done():
			return
		case fn := <-s.do:
			fn(sink)
		}
	}
}

// Do runs fn with the Sink on the Source's goroutine and waits for it.
func (s *Source) Do(fn func(realtime.Sink)) error {
	done := make(chan struct{})
	select {
	case s.do <- func(sink realtime.Sink) { fn(sink); close(done) }:
	case <-s.stopped:
		return fmt.Errorf("source %v stopped", s.Key)
	case <-time.After(5 * time.Second):
		return fmt.Errorf("source %v not running", s.Key)
	}
	<-done
	return nil
}

// Stopped reports whether Run has returned.
func (s *Source) Stopped() bool {
	select {
	case <-s.stopped:
		return true
	default:
		return false
	}
}
