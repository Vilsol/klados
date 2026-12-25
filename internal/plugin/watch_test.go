package plugin_test

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/realtime"
)

// watchPods starts the guest's k8s.watch over st; got waits until the plugin
// was given exactly want, each as "<type> <uid>".
func watchPods(t *testing.T, st *handStore, limits plugin.Limits, before func(*plugin.WasmRuntime)) (rt *plugin.WasmRuntime, got func(want ...string)) {
	t.Helper()
	storage, err := plugin.NewPluginStorage("guest-echo")
	testza.AssertNoError(t, err)
	storage.Delete("watch") // kept on disk from an earlier test
	ps := perms(map[string][]string{"core.v1.pods": {"watch"}}, func(p *types.Permissions) { p.Storage = boolPtr(true) })
	rt = newGuest(t, "echo", ps, plugin.HostAPIDeps{Stores: &handStores{stores: []*handStore{st}}}, limits, storage)
	events := func() (out []string) {
		v, _ := storage.Get("watch")
		var evs []struct{ Type, UID string }
		_ = json.Unmarshal([]byte(v), &evs)
		for _, ev := range evs {
			out = append(out, ev.Type+" "+ev.UID)
		}
		return out
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Log("the plugin was given", events())
		}
	})
	if before != nil {
		before(rt)
	}
	testza.AssertNoError(t, rt.Command("kind-a", "watch"))
	return rt, func(want ...string) {
		t.Helper()
		waitFor(t, 30*time.Second, "what the plugin is to be given", func() bool { return slices.Equal(events(), want) })
	}
}

func handPods(n int) []*realtime.Record {
	recs := make([]*realtime.Record, n)
	for i := range recs {
		recs[i] = handPod(i, "1")
	}
	return recs
}

// changesOf deletes the first of recs, changes the second, and has another
// object, pod 9, under the name of the third, as a Store tells it.
func changesOf(recs []*realtime.Record) []realtime.Change {
	again := handPod(9, "1")
	again.Name = recs[2].Name
	return []realtime.Change{{Old: recs[0]}, {Old: recs[1], New: handPod(1, "2")}, {Old: recs[2]}, {New: again}}
}

const (
	begin = "SNAPSHOT_BEGIN "
	end   = "SNAPSHOT_END "
)

// What changes after the snapshot of a k8s.watch was taken and before all of it
// is queued comes after it: put before or in the place of the older snapshot, a
// deleted object would stay with the plugin, and a new one be dropped with what
// is from before SNAPSHOT_BEGIN.
func TestWatchKeepsWhatChangesWhileItSubscribes(t *testing.T) {
	st := &handStore{key: podsKey, recs: handPods(4)}
	st.opening = func() { st.l.OnChanges(changesOf(st.recs)) }
	_, got := watchPods(t, st, plugin.Limits{}, nil)
	got(begin, "ADDED "+uid(0), "ADDED "+uid(1), "ADDED "+uid(2), "ADDED "+uid(3), end,
		"DELETED "+uid(0), "MODIFIED "+uid(1), "DELETED "+uid(2), "ADDED "+uid(9))
}

// The same for what changes while the snapshot waits for the plugin.
func TestWatchTellsChangesAfterTheSnapshotThatWaits(t *testing.T) {
	st := &handStore{key: podsKey, recs: handPods(3)}
	waits, resume := make(chan struct{}), make(chan struct{})
	_, got := watchPods(t, st, plugin.Limits{}, func(rt *plugin.WasmRuntime) {
		st.opening = func() { rt.Enqueue("busy", func() { close(waits); <-resume }) }
	})
	<-waits // the command has returned, and with it the watch
	st.l.OnChanges(changesOf(st.recs))
	close(resume)
	got(begin, "ADDED "+uid(0), "ADDED "+uid(1), "ADDED "+uid(2), end,
		"DELETED "+uid(0), "MODIFIED "+uid(1), "DELETED "+uid(2), "ADDED "+uid(9))
}

// A watch whose changes did not fit in the queue subscribes again: that is a
// snapshot like the first.
func TestWatchKeepsWhatChangesWhileItSubscribesAgain(t *testing.T) {
	st := &handStore{key: podsKey, recs: handPods(1)}
	rt, got := watchPods(t, st, plugin.Limits{MaxQueue: 16}, nil)
	first := []string{begin, "ADDED " + uid(0), end}
	got(first...)

	resume := hold(t, rt)
	st.recs = handPods(3)
	st.opening = func() { st.l.OnChanges(changesOf(st.recs)) }
	var many []realtime.Change
	for i := range 20 {
		many = append(many, realtime.Change{New: handPod(100+i, "1")})
	}
	st.l.OnChanges(many)
	resume()
	got(append(first, begin, "ADDED "+uid(0), "ADDED "+uid(1), "ADDED "+uid(2), end,
		"DELETED "+uid(0), "MODIFIED "+uid(1), "DELETED "+uid(2), "ADDED "+uid(9))...)
}
