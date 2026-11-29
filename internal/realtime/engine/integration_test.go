package engine_test

import (
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

func small() synthetic.Config {
	return synthetic.Config{Count: map[string]int{
		synthetic.GVRPods: 120, synthetic.GVRConfigMaps: 20, synthetic.GVRNodes: 3, synthetic.GVRDeployments: 6,
	}, Namespaces: 4, History: 4096}
}

func TestListFollowsAddChangeAndDelete(t *testing.T) {
	s := newStack(t, small())
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 500)
	c.wait(1, "the list", func(v *view) bool {
		return live(v) && v.total == 120 && slices.Equal(v.names(), podNames(s.cluster, span(0, 120)...))
	})

	testza.AssertNoError(t, s.cluster.Create(synthetic.GVRPods, 120))
	c.wait(1, "an added pod", func(v *view) bool { return v.total == 121 && v.row("pod-0000120") != nil })

	before := func() uint64 {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.views[1].row("pod-0000005").GetVersion()
	}()
	testza.AssertNoError(t, s.cluster.Update(synthetic.GVRPods, 5))
	testza.AssertNoError(t, s.cluster.Update(synthetic.GVRPods, 5))
	c.wait(1, "a changed pod", func(v *view) bool {
		r := v.row("pod-0000005")
		return r.GetVersion() > before && cell(r, 2) == int64(2)
	})

	testza.AssertNoError(t, s.cluster.Delete(synthetic.GVRPods, 5))
	c.wait(1, "a deleted pod", func(v *view) bool { return v.total == 120 && v.row("pod-0000005") == nil })

	testza.AssertNoError(t, s.cluster.Delete(synthetic.GVRPods, 6))
	testza.AssertNoError(t, s.cluster.Create(synthetic.GVRPods, 6))
	c.wait(1, "a pod recreated under its name is a new row", func(v *view) bool {
		r := v.row("pod-0000006")
		return r != nil && r.GetUid() == s.cluster.UID(synthetic.GVRPods, 6)
	})
}

// THE BUG THE REDESIGN EXISTS TO KILL: a pod deleted while the watch is down
// lingered on screen forever, because nothing ever sends another event for
// an object that is gone (section 1.2). Here the API server goes away, a pod
// is deleted, the watch history is compacted past the deletion, and the
// server comes back: no watch ever reports the delete. The relist's
// Replace must remove it from the Store, the View and the window.
func TestPodDeletedWhileTheWatchIsDownDisappearsAfterTheRelist(t *testing.T) {
	s := newStack(t, small())
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 500)
	c.wait(1, "the list", func(v *view) bool { return live(v) && v.total == 120 && v.row("pod-0000003") != nil })

	s.cluster.SetDown(true)
	testza.AssertNoError(t, s.cluster.DeleteUnseen(synthetic.GVRPods, 3))
	testza.AssertNoError(t, s.cluster.Update(synthetic.GVRPods, 4))
	s.cluster.Compact()
	time.Sleep(50 * time.Millisecond)
	testza.AssertNotNil(t, s.podStore().Get(s.cluster.UID(synthetic.GVRPods, 4)), "store still serves the old state while down")
	s.cluster.SetDown(false)

	c.wait(1, "the deleted pod gone after the relist", func(v *view) bool {
		return live(v) && v.total == 119 && v.row("pod-0000003") == nil && cell(v.row("pod-0000004"), 2) == int64(1)
	})
	c.mu.Lock()
	states := slices.Clone(c.views[1].states)
	c.mu.Unlock()
	testza.AssertTrue(t, slices.ContainsFunc(states, func(st kladosv1.SourceState) bool {
		return st != kladosv1.SourceState_SOURCE_STATE_LIVE && st != kladosv1.SourceState_SOURCE_STATE_SYNCING
	}), "the outage was visible: %v", states)
}

func TestSortAndFilterChange(t *testing.T) {
	s := newStack(t, small())
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 5)
	c.wait(1, "ascending", func(v *view) bool {
		return v.total == 120 && slices.Equal(v.names(), podNames(s.cluster, 0, 1, 2, 3, 4))
	})

	q := podsQuery()
	q.Sort = &kladosv1.Sort{ColumnId: "Name", Descending: true}
	c.update(1, q, 5)
	c.wait(1, "descending", func(v *view) bool {
		return v.rev == 2 && slices.Equal(v.names(), podNames(s.cluster, 119, 118, 117, 116, 115))
	})

	q.Filter = &kladosv1.Filter{Terms: []*kladosv1.FilterTerm{{Field: kladosv1.FilterTerm_FIELD_NAME, Value: "pod-000001"}}}
	c.update(1, q, 5)
	c.wait(1, "filtered", func(v *view) bool {
		return v.rev == 3 && v.total == 10 && slices.Equal(v.names(), podNames(s.cluster, 19, 18, 17, 16, 15))
	})

	q.Filter = &kladosv1.Filter{Terms: []*kladosv1.FilterTerm{{Field: kladosv1.FilterTerm_FIELD_NAMESPACE, Value: s.cluster.Namespace(synthetic.GVRPods, 1)}}}
	q.Sort = &kladosv1.Sort{ColumnId: "Restarts", Descending: true}
	testza.AssertNoError(t, s.cluster.Update(synthetic.GVRPods, 9))
	c.update(1, q, 2)
	c.wait(1, "by a numeric column within a namespace", func(v *view) bool {
		return v.rev == 4 && v.total == 30 && len(v.ids) == 2 && v.names()[0] == "pod-0000009"
	})
}

func TestNamespaceViewReusesAWarmClusterWideStore(t *testing.T) {
	s := newStack(t, small())
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 500)
	c.wait(1, "all namespaces", func(v *view) bool { return live(v) && v.total == 120 })
	lists := s.cluster.Lists()

	ns := s.cluster.Namespace(synthetic.GVRPods, 2)
	c.open(2, podsQuery(ns), 500)
	c.wait(2, "one namespace", func(v *view) bool { return live(v) && v.total == 30 && v.row("pod-0000002") != nil })
	testza.AssertEqual(t, lists, s.cluster.Lists(), "no new list for the namespace")
	testza.AssertEqual(t, 1, s.eng.Cache.Stats().Stores, "served by the cluster-wide Store")

	testza.AssertNoError(t, s.cluster.Delete(synthetic.GVRPods, 2))
	c.wait(2, "changes reach the namespace view", func(v *view) bool { return v.total == 29 })
}

func TestForbiddenKindReportsItsStatus(t *testing.T) {
	s := newStack(t, small())
	s.cluster.Forbid(synthetic.GVRConfigMaps, true)
	c := s.dial(true, 0)
	c.open(1, &kladosv1.ViewQuery{Context: ctxName, Gvr: synthetic.GVRConfigMaps, ColumnIds: []string{"Name"}}, 50)
	c.wait(1, "forbidden", func(v *view) bool {
		return v.state == kladosv1.SourceState_SOURCE_STATE_FORBIDDEN && v.total == 0
	})
	c.open(2, podsQuery(), 10)
	c.wait(2, "other kinds unaffected", func(v *view) bool { return live(v) && v.total == 120 })
}

func TestTwoWindowsOnOneView(t *testing.T) {
	s := newStack(t, small())
	a, b := s.dial(true, 0), s.dial(true, 0)
	a.open(1, podsQuery(), 500)
	b.open(7, podsQuery(), 500)
	for _, c := range []*client{a, b} {
		id := uint32(1)
		if c == b {
			id = 7
		}
		c.wait(id, "the list", func(v *view) bool { return live(v) && v.total == 120 })
	}
	testza.AssertEqual(t, 1, s.eng.Cache.Stats().Stores)
	testza.AssertNoError(t, s.cluster.Delete(synthetic.GVRPods, 0))
	a.wait(1, "a sees the delete", func(v *view) bool { return v.total == 119 })
	b.wait(7, "b sees the delete", func(v *view) bool { return v.total == 119 })
	b.close()
	testza.AssertNoError(t, s.cluster.Delete(synthetic.GVRPods, 1))
	a.wait(1, "a lives on after b closed", func(v *view) bool { return v.total == 118 })
}

// A window that stops acknowledging (hidden, or its main thread stuck) gets
// one credit's worth of data and then only control messages; another
// window on the same view and the ingest path carry on.
func TestASessionThatStopsAckingStallsNothing(t *testing.T) {
	s := newStack(t, small())
	stuck := s.dial(false, 1)
	stuck.open(1, podsQuery(), 500)
	// Control messages still flow, but LIVE waits with the rows it vouches
	// for (proto ViewStatus), and the one window its credit allowed may
	// predate them.
	stuck.wait(1, "status", func(v *view) bool { return v.state != kladosv1.SourceState_SOURCE_STATE_UNSPECIFIED })

	healthy := s.dial(true, 0)
	healthy.open(1, podsQuery(), 500)
	healthy.wait(1, "the list", func(v *view) bool { return live(v) && v.total == 120 })

	for round := range 200 {
		testza.AssertNoError(t, s.cluster.Update(synthetic.GVRPods, round%120))
	}
	testza.AssertNoError(t, s.cluster.Delete(synthetic.GVRPods, 50))
	healthy.wait(1, "the healthy window follows", func(v *view) bool {
		r := v.row("pod-0000080")
		return v.total == 119 && r != nil && cell(r, 2) == int64(1) && cell(v.row("pod-0000000"), 2) == int64(2)
	})
	uid := s.cluster.UID(synthetic.GVRPods, 119)
	realtimetest.Eventually(t, "ingest kept up", func() bool {
		r := s.podStore().Get(uid)
		c, _ := r.Cell("Restarts")
		return c.Int() == 1
	})
	stuck.mu.Lock()
	data := stuck.data
	stuck.mu.Unlock()
	testza.AssertEqual(t, 1, data, "no data past the credit")

	stuck.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Ack{Ack: &kladosv1.Ack{AppliedSeq: stuck.lastSeqLocked()}}})
	stuck.wait(1, "one fresh state once it acks again", func(v *view) bool { return v.total == 119 && live(v) })
}

func (c *client) lastSeqLocked() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastSeq
}

// A reconnect is a fresh state, not a replay: whatever changed while the
// window was away is simply what the new Session shows.
func TestReconnectShowsTheCurrentState(t *testing.T) {
	s := newStack(t, small())
	first := s.dial(true, 0)
	first.open(1, podsQuery(), 500)
	first.wait(1, "the list", func(v *view) bool { return live(v) && v.total == 120 })
	first.close()

	testza.AssertNoError(t, s.cluster.Delete(synthetic.GVRPods, 10))
	testza.AssertNoError(t, s.cluster.Create(synthetic.GVRPods, 120))
	testza.AssertNoError(t, s.cluster.Update(synthetic.GVRPods, 11))

	again := s.dial(true, 0)
	again.open(1, podsQuery(), 500)
	again.wait(1, "the current state", func(v *view) bool {
		return live(v) && v.total == 120 && v.row("pod-0000010") == nil && v.row("pod-0000120") != nil && cell(v.row("pod-0000011"), 2) == int64(1)
	})
}

func TestObjectWatchThroughTheSession(t *testing.T) {
	s := newStack(t, small())
	c := s.dial(true, 0)
	ns := s.cluster.Namespace(synthetic.GVRPods, 8)
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{
		WatchId: 3, Context: ctxName, Gvr: synthetic.GVRPods, Namespace: ns, Name: "pod-0000008", IncludeObject: true, CellIds: []string{"Status", "overview:Node"},
	}}})
	c.waitObject(3, "the pod", func(o *kladosv1.ObjectState) bool {
		return o.GetExists() && o.GetUid() == s.cluster.UID(synthetic.GVRPods, 8) && len(o.GetObjectJson()) > 1000 && len(o.GetCells()) == 2
	})
	testza.AssertEqual(t, 1, s.eng.Cache.Stats().Stores, "a single-object Store")
	testza.AssertNoError(t, s.cluster.Delete(synthetic.GVRPods, 8))
	c.waitObject(3, "the deletion", func(o *kladosv1.ObjectState) bool { return !o.GetExists() })
	testza.AssertNoError(t, s.cluster.Create(synthetic.GVRPods, 8))
	c.waitObject(3, "the recreated pod under a new UID", func(o *kladosv1.ObjectState) bool {
		return o.GetExists() && o.GetUid() == s.cluster.UID(synthetic.GVRPods, 8)
	})
}

func TestPluginObjectStreamThroughTheSession(t *testing.T) {
	s := newStack(t, small())
	c := s.dial(true, 0)
	realtimetest.Eventually(t, "welcome", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.welcome != nil
	})
	c.mu.Lock()
	testza.AssertTrue(t, slices.Contains(c.welcome.GetFeatures(), "object_stream"))
	c.mu.Unlock()

	c.watchObjects(1, synthetic.GVRConfigMaps, "")
	c.waitStream(1, "the snapshot", func(st *objectStream) bool { return st.snapshotEnd && len(st.objects) == 20 })
	uid := s.cluster.UID(synthetic.GVRConfigMaps, 3)
	testza.AssertNoError(t, s.cluster.Update(synthetic.GVRConfigMaps, 3))
	c.waitStream(1, "a change", func(st *objectStream) bool {
		last := st.events[len(st.events)-1]
		return last.GetType() == kladosv1.ObjectEvent_TYPE_MODIFIED && last.GetUid() == uid && len(last.GetObjectJson()) > 0
	})
	testza.AssertNoError(t, s.cluster.Delete(synthetic.GVRConfigMaps, 3))
	c.waitStream(1, "a deletion", func(st *objectStream) bool { return len(st.objects) == 19 && st.objects[uid] == nil })

	c.watchObjects(2, synthetic.GVRPods, "")
	c.waitStream(2, "pods are over the cap", func(st *objectStream) bool {
		return st.err != nil && st.err.GetCode() == kladosv1.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED
	})
	c.watchObjects(3, synthetic.GVRPods, s.cluster.Namespace(synthetic.GVRPods, 0))
	c.waitStream(3, "one namespace fits", func(st *objectStream) bool { return st.snapshotEnd && len(st.objects) == 30 })
}
