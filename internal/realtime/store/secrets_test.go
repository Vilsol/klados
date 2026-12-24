package store_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/store"
)

// secretSeen waits for st to hold the Secret and reports whether any of its
// Records carries the value. ok is false if the Secret never arrived.
func secretSeen(st realtime.Store) (leaked, ok bool) {
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if rec := st.GetByName("prod", "db"); rec != nil {
			return strings.Contains(string(rec.Object.JSON()), realtimetest.SecretValue), true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false, false
}

// Every spelling of core Secrets is either refused as malformed or stored
// without values, through every way in that skips discovery: object watches,
// plain Acquire (the Wasm plugin watch), scopes and plugin object streams.
// Two accepted spellings never reach the same API path, so one resource never
// gets two Stores.
func TestSecretValuesNeverEnterTheCacheUnderAnySpelling(t *testing.T) {
	pathOwner := map[string]string{}
	for _, gvr := range realtimetest.SecretSpellings {
		t.Run(gvr, func(t *testing.T) {
			api := realtimetest.NewSecretAPI(t)
			stores := store.New(context.Background(), store.Config{
				Info:      realtimetest.NewClusterInfo(),
				Projector: realtimetest.NewProjector(),
				Sources:   source.NewFactory(api.Connector(), source.DefaultOptions(), nil),
				Budget:    -1,
			})
			t.Cleanup(stores.Close)
			ctx := context.Background()
			key := realtime.SourceKey{Context: "c", GVR: gvr, Namespace: "prod"}

			check := func(path string, st realtime.Store, err error) {
				t.Helper()
				if err != nil {
					testza.AssertEqual(t, realtime.CodeInvalidArgument, realtime.CodeOf(err), path)
					return
				}
				leaked, ok := secretSeen(st)
				testza.AssertTrue(t, ok, "%s: %q accepted but the Secret never arrived", path, gvr)
				testza.AssertFalse(t, leaked, "%s: %q stored the Secret's values", path, gvr)
			}

			objs := store.NewObjects(stores, realtimetest.NewProjector())
			w, release, err := objs.Watch(ctx, realtime.ObjectRef{Context: "c", GVR: gvr, Namespace: "prod", Name: "db"}, realtime.FidelityFull, nil)
			if err == nil {
				t.Cleanup(release)
				deadline := time.Now().Add(30 * time.Second)
				var rec *realtime.Record
				for rec == nil && time.Now().Before(deadline) {
					rec, _ = w.Current()
					time.Sleep(10 * time.Millisecond)
				}
				testza.AssertNotNil(t, rec, "object watch: %q accepted but the Secret never arrived", gvr)
				if rec != nil {
					testza.AssertFalse(t, strings.Contains(string(rec.Object.JSON()), realtimetest.SecretValue), "object watch: %q", gvr)
				}
			} else {
				testza.AssertEqual(t, realtime.CodeInvalidArgument, realtime.CodeOf(err), "object watch")
			}

			st, release, err := stores.Acquire(ctx, key)
			if err == nil {
				t.Cleanup(release)
			}
			check("acquire", st, err)

			cov, release, err := stores.AcquireScope(ctx, realtime.Scope{Context: "c", GVR: gvr, Namespaces: []string{"prod"}})
			if err == nil {
				t.Cleanup(release)
				for _, st := range cov.Current().Stores {
					check("scope", st, nil)
				}
			} else {
				check("scope", nil, err)
			}

			stream, err := plugin.OpenObjectStream(ctx, stores, key, 0, func() {})
			if err == nil {
				t.Cleanup(stream.Close)
				var got []plugin.ObjectEvent
				deadline := time.Now().Add(30 * time.Second)
				for len(got) == 0 && time.Now().Before(deadline) {
					events, _, _ := stream.Next(100)
					for _, ev := range events {
						if ev.Object != nil {
							got = append(got, ev)
						}
					}
					time.Sleep(10 * time.Millisecond)
				}
				testza.AssertNotEqual(t, 0, len(got), "object stream: %q accepted but the Secret never arrived", gvr)
				for _, ev := range got {
					testza.AssertFalse(t, strings.Contains(string(ev.Object), realtimetest.SecretValue), "object stream: %q", gvr)
				}
			} else {
				testza.AssertEqual(t, realtime.CodeInvalidArgument, realtime.CodeOf(err), "object stream")
			}

			for _, p := range api.Paths() {
				if owner, ok := pathOwner[p]; ok && owner != gvr {
					t.Errorf("%q and %q both reach %s: two Stores of one resource", owner, gvr, p)
				}
				pathOwner[p] = gvr
			}
		})
	}
}

// The decision to blank values follows what the object is, so a Secret or
// ConfigMap is stripped in a Store whose GVR does not name it the canonical
// way (any version, a key discovery does not know).
func TestStripsSecretsByTheirKind(t *testing.T) {
	f, _ := fixture(t, store.Config{})
	for _, gvr := range []string{"core.v2.secrets", "core.v1.secret", "core.v1.configmap"} {
		key := realtime.SourceKey{Context: "c", GVR: gvr, Namespace: "ns"}
		st, _ := f.Acquire(key)
		kind, field := "Secret", "data"
		if strings.Contains(gvr, "configmap") {
			kind, field = "ConfigMap", "binaryData"
		}
		obj := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1", "kind": kind,
			"metadata": map[string]any{"name": "s", "namespace": "ns", "uid": "u-" + gvr, "resourceVersion": "1"},
			field:      map[string]any{"k": realtimetest.SecretValue},
		}}
		f.Push(key, func(s realtime.Sink) { s.Upsert(obj) })
		realtimetest.Eventually(t, gvr, func() bool { return st.Get("u-"+gvr) != nil })
		var stored map[string]any
		testza.AssertNoError(t, json.Unmarshal(st.Get("u-"+gvr).Object.JSON(), &stored))
		testza.AssertEqual(t, map[string]any{"k": ""}, stored[field], gvr)
	}
}
