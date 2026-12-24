package yamlview

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/backend/inproc"
	"github.com/Vilsol/klados/internal/ui/uitest"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// applied has every read of one object say that it was last applied with
// another image than it has.
func applied(c *uitest.Cluster, on *atomic.Bool) {
	c.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || strings.Count(r.URL.Path, "/") != 6 || !on.Load() {
				api.ServeHTTP(w, r)
				return
			}
			got := httptest.NewRecorder()
			api.ServeHTTP(got, r)
			if got.Code == http.StatusOK {
				o := unstructured.Unstructured{}
				_ = json.Unmarshal(got.Body.Bytes(), &o.Object)
				o.SetAnnotations(map[string]string{yamledit.LastApplied: `{"kind":"Pod","apiVersion":"v1","metadata":{"name":"` + o.GetName() + `"},"spec":{"terminationGracePeriodSeconds":5}}`})
				got.Body.Reset()
				_ = json.NewEncoder(got.Body).Encode(o.Object)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(got.Code)
			_, _ = io.Copy(w, got.Body)
		})
	})
}

func TestDrift_FollowsItsObject(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"a": uitest.Pods(3)})
	svc, loop := m.Boot(t), uitest.NewLoop()
	be := inproc.New(svc, loop.Post)
	ctx, end := context.WithCancel(context.Background())
	defer func() { end(); be.Close(); svc.Close() }()
	c := m.Clusters["a"]
	var on atomic.Bool
	applied(c, &on)
	be.Connect(c.ID)
	ref := realtime.ObjectRef{
		Context: string(c.ID), GVR: synthetic.GVRPods,
		Namespace: c.API.Namespace(synthetic.GVRPods, 1), Name: c.API.Name(synthetic.GVRPods, 1),
	}
	d := OpenDrift(ctx, be, ref, func() {})
	testza.AssertEqual(t, Loading, d.Body())
	loop.Until(t, "the object", func() bool { return d.Body() == Text })
	testza.AssertFalse(t, d.Applied())

	// Somebody applies it, and then changes it.
	on.Store(true)
	testza.AssertNoError(t, c.API.Update(synthetic.GVRPods, 1))
	has := func(line string) func() bool {
		return func() bool {
			return slices.ContainsFunc(d.Lines, func(l yamledit.Line) bool { return string(l.Sign())+strings.TrimSpace(l.Text) == line })
		}
	}
	loop.Until(t, "the configuration", has("-terminationGracePeriodSeconds: 5"))
	testza.AssertTrue(t, has("+terminationGracePeriodSeconds: 30")())
	testza.AssertFalse(t, has("+containers:")(), "it does not set them")
	testza.AssertTrue(t, d.Unset() > 0)
	d.SetAll(true)
	testza.AssertTrue(t, has("+containers:")())
	folded := len(d.Lines)
	d.SetWhole(true)
	testza.AssertTrue(t, len(d.Lines) >= folded)

	// What only the cluster writes needs no read.
	loop.Until(t, "the watch", func() bool {
		return d.object.Record != nil && !d.reading && !later(d.object.Record.ResourceVersion, d.read.ResourceVersion)
	})
	reads := func() (n int) {
		for _, a := range c.Asked() {
			if a == "GET /api/v1/namespaces/"+ref.Namespace+"/pods/"+ref.Name {
				n++
			}
		}
		return n
	}
	before := reads()
	newer := *d.object.Record
	o := unstructured.Unstructured{}
	testza.AssertNoError(t, json.Unmarshal(newer.Object.JSON(), &o.Object))
	o.SetResourceVersion("999999999")
	testza.AssertNoError(t, unstructured.SetNestedField(o.Object, "Failed", "status", "phase"))
	raw, _ := json.Marshal(o.Object)
	newer.Object = realtime.Plain(raw)
	newer.ResourceVersion = "999999999"
	d.object.Record = &newer
	d.catchUp(false)
	testza.AssertFalse(t, d.reading)
	testza.AssertEqual(t, before, reads())
	testza.AssertNoError(t, unstructured.SetNestedField(o.Object, int64(9), "spec", "terminationGracePeriodSeconds"))
	raw, _ = json.Marshal(o.Object)
	newer.Object = realtime.Plain(raw)
	d.catchUp(false)
	testza.AssertTrue(t, d.reading)
	loop.Until(t, "the read", func() bool { return !d.reading })
}

func TestDrift_WhatIsNotThere(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"a": uitest.Pods(3)})
	svc, loop := m.Boot(t), uitest.NewLoop()
	be := inproc.New(svc, loop.Post)
	ctx, end := context.WithCancel(context.Background())
	defer func() { end(); be.Close(); svc.Close() }()
	c := m.Clusters["a"]
	be.Connect(c.ID)
	d := OpenDrift(ctx, be, realtime.ObjectRef{Context: string(c.ID), GVR: synthetic.GVRPods, Namespace: "default", Name: "none"}, func() {})
	loop.Until(t, "the answer", func() bool {
		if d.Body() == Failed && d.Problem().Title != "Not found" {
			d.Refresh() // before the connection
		}
		return d.Problem().Title == "Not found"
	})
}
