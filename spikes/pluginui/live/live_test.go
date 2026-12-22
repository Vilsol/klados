package live

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/logging"
	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

var eng *Engine

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	dir, err := os.MkdirTemp("", "pluginui-live-test-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	guest := filepath.Join(dir, "guest.wasm")
	if err := BuildGuest(guest); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_ = os.Setenv("KLADOS_LOG_LEVEL", "warn")
	ctx, cancel := context.WithCancel(logging.Setup())
	defer cancel()
	cert, err := Certificate("shop", "shop-tls", time.Now())
	if err != nil {
		panic(err)
	}
	eng, err = Start(ctx, Options{Spec: "pods=200,nodes=3,churn=0", Guest: guest, Certificates: []map[string]any{cert}})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer eng.Close()
	return m.Run()
}

func openTab(t testing.TB, mode Mode) (*Tab, chan struct{}) {
	t.Helper()
	c, err := CertificateTemplate()
	testza.AssertNoError(t, err)
	changed := make(chan struct{}, 1)
	tab, err := eng.OpenTab(c, "shop", "shop-tls", mode, func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	testza.AssertNoError(t, err)
	t.Cleanup(tab.Close)
	return tab, changed
}

// loadTime is how long the guest may take to load: compiling it takes 8 s on
// an idle machine with -race, and more than a minute on a busy one.
const loadTime = 5 * time.Minute

// waitFor waits until cond holds for the tab's view, at most d.
func waitFor(t testing.TB, tab *Tab, changed chan struct{}, d time.Duration, what string, cond func(tmpl.View) bool) tmpl.View {
	t.Helper()
	deadline := time.After(d)
	for {
		v, _ := tab.View()
		if cond(v) {
			return v
		}
		select {
		case <-changed:
		case <-time.After(20 * time.Millisecond):
		case <-deadline:
			t.Fatalf("timed out waiting for %s; view: %+v", what, v)
		}
	}
}

func field(v tmpl.View, label string) tmpl.VValue {
	var walk func([]tmpl.VBlock) (tmpl.VValue, bool)
	walk = func(bs []tmpl.VBlock) (tmpl.VValue, bool) {
		for _, b := range bs {
			for _, f := range b.Fields {
				if f.Label == label {
					return f.Value, true
				}
			}
			if r, ok := walk(b.Blocks); ok {
				return r, true
			}
		}
		return tmpl.VValue{}, false
	}
	r, _ := walk(v.Blocks)
	return r
}

func renewAction(v tmpl.View) (tmpl.VAction, bool) {
	for _, b := range v.Blocks {
		for _, a := range b.Actions {
			if a.ID == "renew" {
				return a, true
			}
		}
	}
	return tmpl.VAction{}, false
}

func state(v tmpl.View) string { return field(v, "State").Text }

func setReady(t testing.TB, ready bool, revision int) {
	t.Helper()
	testza.AssertNoError(t, eng.CRD.Mutate(Certificates.Resource, "shop", "shop-tls", func(o map[string]any) {
		st := o["status"].(map[string]any)
		st["revision"] = revision
		cond := map[string]any{"type": "Ready", "status": "True", "reason": "Ready", "message": "Certificate is up to date and has not expired",
			"lastTransitionTime": time.Now().UTC().Format(time.RFC3339)}
		if !ready {
			cond["status"], cond["reason"], cond["message"] = "False", "IssuerNotReady", "Issuer letsencrypt-prod is not ready"
		}
		var kept []any
		for _, c := range st["conditions"].([]any) {
			if c.(map[string]any)["type"] != "Ready" {
				kept = append(kept, c)
			}
		}
		st["conditions"] = append(kept, cond)
	}))
}

// (a) A detail tab driven by the realtime object watch follows the object,
// including the plugin's enricher output, as it changes at the source.
func TestTabFollowsTheObject(t *testing.T) {
	for _, mode := range []Mode{ModeEvaluate, ModeCells} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			tab, changed := openTab(t, mode)
			waitFor(t, tab, changed, loadTime, "the plugin's state Ready", func(v tmpl.View) bool { return state(v) == "Ready" })

			var toAny, toPlugin []time.Duration
			for i := range 10 {
				ready := i%2 == 1
				want := map[bool]string{true: "Ready", false: "Failed"}[ready]
				rev := fmt.Sprint(100 + i)
				start := time.Now()
				setReady(t, ready, 100+i)
				waitFor(t, tab, changed, 10*time.Second, "revision "+rev, func(v tmpl.View) bool { return field(v, "Revision").Text == rev })
				toAny = append(toAny, time.Since(start))
				waitFor(t, tab, changed, 10*time.Second, "state "+want, func(v tmpl.View) bool { return state(v) == want })
				toPlugin = append(toPlugin, time.Since(start))
			}
			s := tab.Stats()
			t.Logf("mode %d: source change to revision shown p50 %v max %v; to plugin state shown p50 %v max %v; %d updates, evaluation %v per update, max %v",
				mode, p50(toAny), slices.Max(toAny), p50(toPlugin), slices.Max(toPlugin), s.Updates, s.Eval/time.Duration(s.Updates), s.Max)
			v, diags := tab.View()
			testza.AssertLen(t, diags, 0)
			testza.AssertEqual(t, "Certificate is up to date and has not expired", field(v, "State").Tooltip)
		})
	}
}

func p50(ds []time.Duration) time.Duration {
	s := slices.Clone(ds)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[len(s)/2]
}

// (b) The mutating renew action through the real plugin command path:
// disabled with its reason in read-only mode and refused by the server when
// forced; with read-only off it runs in the Wasm guest, which updates the
// Certificate, and the tab shows the renewal.
func TestRenewHonoursReadOnly(t *testing.T) {
	setReady(t, true, 7)
	tab, changed := openTab(t, ModeEvaluate)
	waitFor(t, tab, changed, loadTime, "state Ready", func(v tmpl.View) bool { return state(v) == "Ready" && field(v, "Revision").Text == "7" })

	testza.AssertNoError(t, eng.SetReadOnly(true))
	tab.Refresh()
	v := waitFor(t, tab, changed, 5*time.Second, "renew disabled", func(v tmpl.View) bool { a, _ := renewAction(v); return a.Disabled })
	a, _ := renewAction(v)
	testza.AssertEqual(t, tmpl.ReadOnlyReason, a.DisabledReason)
	testza.AssertTrue(t, errors.Is(tab.Run(a), ErrDisabled))
	// A forced command runs, and the host refuses its write: commands have
	// no result channel, so the plugin records the refusal in its storage.
	testza.AssertNoError(t, tab.Force(a))
	var result string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if result, _ = eng.Deps.Plugin.GetPluginStorageKey(tab.T.Plugin, "renew:result"); strings.Contains(result, "read-only") {
			break
		}
	}
	testza.AssertContains(t, result, "read-only", "the server refuses a forced command's write")
	time.Sleep(time.Second)
	obj, _ := eng.CRD.Get(Certificates.Resource, "shop", "shop-tls")
	testza.AssertFalse(t, hasIssuing(obj))

	testza.AssertNoError(t, eng.SetReadOnly(false))
	tab.Refresh()
	v = waitFor(t, tab, changed, 5*time.Second, "renew enabled", func(v tmpl.View) bool { a, _ := renewAction(v); return !a.Disabled })
	a, _ = renewAction(v)
	start := time.Now()
	testza.AssertNoError(t, tab.Run(a))
	v = waitFor(t, tab, changed, 20*time.Second, "the renewal shown", func(v tmpl.View) bool {
		a, _ := renewAction(v)
		return state(v) == "Issuing" && a.Disabled
	})
	t.Logf("renew: click to Issuing shown in the tab %v", time.Since(start))
	a, _ = renewAction(v)
	testza.AssertEqual(t, "A renewal is already in progress", a.DisabledReason)
	obj, _ = eng.CRD.Get(Certificates.Resource, "shop", "shop-tls")
	testza.AssertTrue(t, hasIssuing(obj))
}

func hasIssuing(obj map[string]any) bool {
	for _, c := range obj["status"].(map[string]any)["conditions"].([]any) {
		if c.(map[string]any)["type"] == "Issuing" {
			return true
		}
	}
	return false
}

// BenchmarkLiveUpdate is the whole live path per change: a PUT at the
// source, the watch, the Store, the Projector (the Wasm enricher), the
// object watch, and the tab's evaluation, until the tab shows the new
// plugin state.
func BenchmarkLiveUpdate(b *testing.B) {
	for _, mode := range []Mode{ModeEvaluate, ModeCells} {
		b.Run(fmt.Sprint(map[Mode]string{ModeEvaluate: "evaluate", ModeCells: "cells"}[mode]), func(b *testing.B) {
			tab, changed := openTab(b, mode)
			setReady(b, true, 1)
			waitFor(b, tab, changed, loadTime, "Ready", func(v tmpl.View) bool { return state(v) == "Ready" })
			before := tab.Stats()
			i := 0
			for b.Loop() {
				i++
				ready := i%2 == 0
				want := map[bool]string{true: "Ready", false: "Failed"}[ready]
				setReady(b, ready, 1000+i)
				waitFor(b, tab, changed, 10*time.Second, want, func(v tmpl.View) bool {
					return state(v) == want && field(v, "Revision").Text == fmt.Sprint(1000+i)
				})
			}
			s := tab.Stats()
			n := s.Updates - before.Updates
			if n > 0 {
				b.ReportMetric(float64((s.Eval-before.Eval).Nanoseconds())/float64(n), "eval-ns/update")
				b.ReportMetric(float64(n)/float64(b.N), "updates/change")
			}
		})
	}
}
