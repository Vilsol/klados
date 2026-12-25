package plugin_test

import (
	"errors"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

func drain(t *testing.T, s *plugin.ObjectStream) (types []string, snapEnd bool) {
	t.Helper()
	for {
		evs, end, err := s.Next(2)
		testza.AssertNoError(t, err)
		snapEnd = snapEnd || end
		if len(evs) == 0 {
			return types, snapEnd
		}
		for _, ev := range evs {
			types = append(types, ev.Type)
		}
	}
}

func TestObjectStreamSnapshotThenChanges(t *testing.T) {
	r := newRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn()}})
	st := r.load(t, "core.v1.pods", 3)
	waitFor(t, 30*time.Second, "objects", func() bool { return count(st, 3, "Name", isName) == 3 })
	key := realtime.SourceKey{Context: "kind-a", GVR: "core.v1.pods"}
	s, err := plugin.OpenObjectStream(t.Context(), r.stores, key, 5, func() {})
	testza.AssertNoError(t, err)
	defer s.Close()

	types, end := drain(t, s)
	testza.AssertEqual(t, []string{"ADDED", "ADDED", "ADDED"}, types)
	testza.AssertTrue(t, end)

	// Listeners are called one after another, so once this one has the
	// delete, the stream has everything before it.
	deleted := make(chan struct{})
	_, cancel := st.Subscribe(listenerFunc(func(changes []realtime.Change) {
		for _, c := range changes {
			if c.New == nil {
				close(deleted)
			}
		}
	}))
	defer cancel()
	src, err := r.sources.Latest(key)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, src.Do(func(sink realtime.Sink) {
		sink.Upsert(realtimetest.Obj(uid(1), "default", name(1), "2", 1))
		sink.Upsert(realtimetest.Obj(uid(1), "default", name(1), "3", 2))
		sink.Delete(uid(0), "")
	}))
	<-deleted
	var got []string
	waitFor(t, 30*time.Second, "changes", func() bool {
		more, _ := drain(t, s)
		got = append(got, more...)
		return len(got) >= 2
	})
	testza.AssertEqual(t, 2, len(got), "latest wins per object")
	testza.AssertContains(t, got, "MODIFIED")
	testza.AssertContains(t, got, "DELETED")
}

func TestObjectStreamCap(t *testing.T) {
	r := newRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn()}})
	st := r.load(t, "core.v1.pods", 4)
	waitFor(t, 30*time.Second, "objects", func() bool { return count(st, 4, "Name", isName) == 4 })
	key := realtime.SourceKey{Context: "kind-a", GVR: "core.v1.pods"}

	s, err := plugin.OpenObjectStream(t.Context(), r.stores, key, 3, func() {})
	testza.AssertNoError(t, err)
	_, _, err = s.Next(10)
	testza.AssertTrue(t, errors.Is(err, plugin.ErrTooManyObjects), err)
	s.Close()

	s, err = plugin.OpenObjectStream(t.Context(), r.stores, key, 4, func() {})
	testza.AssertNoError(t, err)
	defer s.Close()
	drain(t, s)
	src, err := r.sources.Latest(key)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, src.Do(func(sink realtime.Sink) { sink.Upsert(realtimetest.Obj(uid(9), "default", name(9), "1", 9)) }))
	waitFor(t, 30*time.Second, "cap error", func() bool {
		_, _, err := s.Next(10)
		return errors.Is(err, plugin.ErrTooManyObjects)
	})
}

// Objects that come and go after the snapshot was taken and before the stream has
// it count towards the limit like those after.
func TestObjectStreamCountsWhatChangesWhileItOpens(t *testing.T) {
	const limit = 2
	open := func(changes ...realtime.Change) (*handStore, *plugin.ObjectStream) {
		st := &handStore{key: podsKey, recs: handPods(limit)}
		st.opening = func() { st.l.OnChanges(changes) }
		s, err := plugin.OpenObjectStream(t.Context(), &handStores{stores: []*handStore{st}}, podsKey, limit, func() {})
		testza.AssertNoError(t, err)
		t.Cleanup(s.Close)
		return st, s
	}

	st, s := open(realtime.Change{Old: handPod(0, "1")})
	st.l.OnChanges([]realtime.Change{{New: handPod(2, "1")}})
	types, _ := drain(t, s)
	testza.AssertEqual(t, []string{"ADDED", "ADDED", "DELETED", "ADDED"}, types)

	_, s = open(realtime.Change{New: handPod(2, "1")})
	_, _, err := s.Next(10)
	testza.AssertTrue(t, errors.Is(err, plugin.ErrTooManyObjects), "three objects in a stream of two at most")
}
