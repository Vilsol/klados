package app

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// tap lets the pods of a cluster through as far as it is open, in bytes.
type tap struct {
	http.ResponseWriter
	r    *http.Request
	open *atomic.Int64
	sent int64
}

func (t *tap) Write(b []byte) (int, error) {
	for t.sent += int64(len(b)); t.sent > t.open.Load(); time.Sleep(time.Millisecond) {
		if t.r.Context().Err() != nil {
			return 0, t.r.Context().Err()
		}
	}
	return t.ResponseWriter.Write(b)
}

func (t *tap) Flush() { t.ResponseWriter.(http.Flusher).Flush() }

// slowly is a user at the pods of a cluster that come as slowly as the test has
// them come: more waits for so many of them. On every frame on the way the list
// never says that it is empty, or that there is no such kind.
func slowly(t *testing.T, n int) (u *user, more func(rows int), finish func()) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(n)})
	var open atomic.Int64
	m.Clusters["prod"].Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if inFull(r) {
				w = &tap{ResponseWriter: w, r: r, open: &open}
			}
			api.ServeHTTP(w, r)
		})
	})
	u = start(t, m)
	u.click("item", "prod")
	table := func() *list.Table { return u.client.list.T }
	watched := func(done func() bool) func() bool {
		return func() bool {
			if b := table().Body(); b == list.BodyEmpty || b == list.BodyStatus {
				t.Fatalf("the list has the body %v while it loads", b)
			}
			return done()
		}
	}
	u.sees("grid", "Pods")
	more = func(rows int) {
		u.until("more rows", watched(func() bool {
			if table().Total() >= rows {
				return true
			}
			open.Add(4 << 10)
			return false
		}))
		u.reads("grid", "Pods", "Syncing")
	}
	finish = func() {
		testza.AssertEqual(t, 0, table().Diag().LoadingDisturbed, "%+v", table().Diag())
		open.Store(1 << 40)
		u.until("the end of the load", watched(func() bool { return table().Status().Label == "Live" }))
		u.counts(n)
	}
	return u, more, finish
}

// wheelDown scrolls the list and waits until it is at rest.
func (u *user) wheelDown(notches float32) {
	u.Helper()
	u.wheel("grid", "Pods", notches)
	table := u.client.list.T
	still, at := 0, table.Top()
	u.until("the wheel to come to rest", func() bool {
		if still++; at != table.Top() {
			still, at = 0, table.Top()
		}
		return at > 0 && still > 20
	})
}

// placeOf is where a row of the list is.
func (u *user) placeOf(name string) float32 {
	u.Helper()
	return u.wait("item", name, "in view", func(h thing) bool { return !h.hidden }).Y
}

// Checks 20 to 24: the pods come in the order of their names, and are asked for by
// their age.
func TestChecks20To24(t *testing.T) {
	u, more, finish := slowly(t, 1500)
	u.check("20 and 21 the first rows are there early, and can be opened", func(u *user) {
		more(20)
		u.reads("button", "Age", "sorted downwards")
		u.sees("text", "in load order")
		row := u.items()[3]
		u.click("item", row)
		u.sees("group", "Overview of Pod "+row)
		u.reads("grid", "Pods", "Syncing")
		u.press("Escape")
		u.misses("group", "Pod "+row)
	})
	u.check("22 to 24 no row moves until the sort applies, once, and then not that under the pointer", func(u *user) {
		more(600)
		u.wheelDown(60)
		row := u.items()[5]
		u.point("item", row)
		more(900)
		at := u.placeOf(row)
		finishing := u.client.list.T.Diag()
		testza.AssertEqual(u, 0, finishing.Moved+finishing.InsertedAbove, "%+v", finishing)
		finish()
		u.misses("text", "in load order")
		testza.AssertEqual(u, 1, u.client.list.T.Diag().Resorts)
		testza.AssertInRange(u, u.placeOf(row)-at, -1, 1)
	})
}

// Check 25: nobody points at a row, so the first one in view stays.
func TestCheck25(t *testing.T) {
	u, more, finish := slowly(t, 1500)
	more(600)
	u.wheelDown(60)
	u.mouse(gui.EventMouseMove, gui.MouseInvalid, 1, 1)
	u.settle()
	row := u.items()[1] // the one above it may be cut
	at := u.placeOf(row)
	finish()
	testza.AssertEqual(t, 1, u.client.list.T.Diag().Resorts)
	testza.AssertInRange(t, u.placeOf(row)-at, -1, 1)
}

// Checks 37 to 40, and 41 with a sort by what is not there yet.
func TestChecks37To41(t *testing.T) {
	for name, sort := range map[string]string{"37 to 40 sorted by what is known": "Age", "41 sorted by a detail": "Status"} {
		t.Run(name, func(t *testing.T) {
			cfg := uitest.Pods(1500)
			cfg.HoldFull = "pods"
			m := uitest.New(t, map[string]synthetic.Config{"prod": cfg})
			configured(t, m, detailsLater)
			u := start(t, m)
			u.click("item", "prod")
			u.reads("grid", "Pods", "1,500 items, Loading details 0 of 1,500")
			if sort != "Age" {
				u.click("button", sort)
				u.reads("button", sort, "sorted upwards")
				u.sees("text", "in load order")
			}
			table := u.client.list.T
			testza.AssertEqual(t, 0, table.Diag().LoadingDisturbed)
			before := table.Diag().Resorts
			u.wheelDown(60)
			row := u.items()[4]
			u.reads("item", row, "details on their way")
			u.point("item", row)
			at := u.placeOf(row)
			m.Clusters["prod"].API.ReleaseFull()
			u.counts(1500)
			u.reads("item", row, "Status Running")
			testza.AssertInRange(t, u.placeOf(row)-at, -1, 1)
			d := table.Diag()
			testza.AssertEqual(t, 0, d.DetailsDisturbed, "%+v", d)
			if sort == "Age" {
				testza.AssertLessOrEqual(t, d.Resorts, 1)
			} else {
				testza.AssertEqual(t, before+1, d.Resorts, "%+v", d)
			}
		})
	}
}

// Check 46: metadata first, turned on for one cluster on its page of the settings,
// is how its next list loads, and the filters and columns stay as they are.
func TestCheck46(t *testing.T) {
	cfg := uitest.Pods(30)
	cfg.HoldFull = "pods"
	m := uitest.New(t, map[string]synthetic.Config{"prod": cfg, "staging": uitest.Pods(7)})
	configured(t, m, `{"savedFilters":{"core.v1.pods":[{"name":"First namespace","search":"ns:ns-000"}]},
		"columnPrefs":{"core.v1.pods":{"columns":{},"order":["Name","Restarts"],"sort":{"column":"Name","direction":"asc"}}}}`)
	u := start(t, m)
	u.press("Ctrl+,")
	u.click("button", "Settings of: All clusters")
	u.types("prod")
	u.press("Enter")
	u.click("item", "List loading")
	u.click("button", "Metadata first: On")
	u.press("Escape")
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Loading details 0 of 30")
	u.reads("button", "Name", "sorted upwards")
	u.press("Alt+F")
	u.sees("item", "First namespace…")
	u.press("Escape")
	m.Clusters["prod"].API.ReleaseFull()
	u.counts(30)
	_, release := m.Clusters["staging"].Hold(inFull)
	u.press("Alt+C")
	u.types("staging")
	u.press("Enter")
	u.reads("grid", "Pods", " 0 items, ") // it has no names before the rest
	release()
	u.counts(7)
}
