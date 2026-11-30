package engine_test

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

const (
	metadataFidelity = kladosv1.ObjectFidelity_OBJECT_FIDELITY_METADATA
	fullFidelity     = kladosv1.ObjectFidelity_OBJECT_FIDELITY_FULL
)

// FetchObjects and a plugin object stream on a metadata-first kind: the
// metadata objects say so, and the full ones replace them once details
// load (section 22.8).
func TestConsumersOfMetadataRecords(t *testing.T) {
	_, c := onDemandStack(t)
	c.watchObjects(9, synthetic.GVRPods, "")
	c.waitStream(9, "the snapshot as metadata", func(st *objectStream) bool {
		if !st.snapshotEnd || len(st.objects) != 60 {
			return false
		}
		for _, ev := range st.objects {
			if ev.GetFidelity() != metadataFidelity {
				return false
			}
		}
		return true
	})

	fetch := func(requestID uint32) *kladosv1.FetchedObject {
		c.mu.Lock()
		rowID := c.views[1].ids[0]
		c.fetched = nil
		c.mu.Unlock()
		c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_FetchObjects{FetchObjects: &kladosv1.FetchObjects{RequestId: requestID, ViewId: 1, RowIds: []uint32{rowID}}}})
		var got *kladosv1.FetchedObject
		realtimetest.Eventually(t, "fetched", func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			if len(c.fetched) == 1 {
				got = c.fetched[0]
			}
			return got != nil
		})
		return got
	}
	testza.AssertEqual(t, metadataFidelity, fetch(1).GetFidelity())

	loadDetails(c, 1)
	c.wait(1, "details", func(v *view) bool { return v.total == 60 && detailsDone(v) })
	testza.AssertEqual(t, fullFidelity, fetch(2).GetFidelity())
	c.waitStream(9, "every object upgraded in place", func(st *objectStream) bool {
		for _, ev := range st.objects {
			if ev.GetFidelity() != fullFidelity || ev.GetType() != kladosv1.ObjectEvent_TYPE_MODIFIED {
				return false
			}
		}
		return len(st.objects) == 60
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, ev := range c.streams[9].events {
		testza.AssertNotEqual(t, kladosv1.ObjectEvent_TYPE_DELETED, ev.GetType(), "a delete for a live object while details loaded")
	}
}
