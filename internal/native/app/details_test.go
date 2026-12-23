package app

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const (
	detailsLater  = `{"realtime":{"loading":{"metadataFirst":true,"fullSweep":"always"}}}`
	detailsWanted = `{"realtime":{"loading":{"metadataFirst":true,"fullSweep":"onDemand"}}}`
)

// inFull is a request for whole pods.
func inFull(r *http.Request) bool {
	return strings.HasSuffix(r.URL.Path, "/pods") && !strings.Contains(r.Header.Get("Accept"), "PartialObjectMetadata")
}

// The names are there at once, and the rest comes when it comes: what the list
// says meanwhile, and what a sort and a filter by a column without values do.
func TestDetails_OnTheirWay(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(30)})
	configured(t, m, detailsLater)
	_, release := m.Clusters["prod"].Hold(inFull)
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Loading details 0 of 30")
	u.reads("item", pod(29), pod(29)+", Namespace ns-002, Controlled By ReplicaSet, details on their way")
	u.misses("button", "Load the values that are missing in this list")
	u.client.shot("details-loading", 1)

	u.click("button", "Status")
	u.reads("button", "Status", "sorted upwards")
	u.sees("text", "in load order")
	u.types("/column:status=Running ")
	u.reads("grid", "Pods", "Filter waits for details 0 of 30")
	u.client.shot("details-filter", 1)
	release()
	u.reads("grid", "Pods", "30 items, Live")
	u.misses("text", "in load order")
	u.reads("item", pod(0), "Status Running")
}

// Nothing asks for the details but the user: with the button, the palette, or a
// sort by what is missing.
func TestDetails_OnDemand(t *testing.T) {
	const button = "Load the values that are missing in this list"
	for name, ask := range map[string]func(u *user){
		"the button": func(u *user) { u.click("button", button) },
		"the palette": func(u *user) {
			u.press("Ctrl+K")
			u.types("load details")
			u.press("Enter")
		},
		"a sort":   func(u *user) { u.click("button", "Status") },
		"a filter": func(u *user) { u.types("/column:status=Running ") },
	} {
		t.Run(name, func(t *testing.T) {
			m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(30)})
			configured(t, m, detailsWanted)
			u := start(t, m)
			u.click("item", "prod")
			u.reads("grid", "Pods", "30 items, Details not loaded")
			u.reads("item", pod(15), "details not loaded")
			u.sees("button", button)
			ask(u)
			u.reads("grid", "Pods", "30 items, Live")
			u.reads("item", pod(15), "Status Running")
			u.misses("button", button)
			if name == "the button" || name == "the palette" {
				u.isAt("grid", "Pods")
			}
		})
	}
}

// The cluster gives the names, and fails to give the rest.
func TestDetails_Failing(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(30)})
	configured(t, m, detailsLater)
	var works atomic.Bool
	m.Clusters["prod"].Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if works.Load() || !inFull(r) {
				api.ServeHTTP(w, r)
				return
			}
			http.Error(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","message":"etcd is slow today","code":500}`, http.StatusInternalServerError)
		})
	})
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Details failing")
	u.sees("text", "failed to list core.v1.pods…")
	u.sees("button", "Choose columns")
	u.client.shot("details-failing", 1)
	u.client.resize(700, 500)
	u.sees("button", "Choose columns")
	u.client.shot("details-failing-narrow", 1)
	u.client.resize(1280, 800)
	u.reads("item", pod(29), "Namespace ns-002")
	works.Store(true)
	u.reads("grid", "Pods", "30 items, Live")
}
