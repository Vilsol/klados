package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

// module answers data functions as a plugin's Wasm module would.
type module struct {
	mu      sync.Mutex
	calls   []string
	n       int
	answer  func(ctx context.Context, n int, c plugin.DataCall) (string, error)
	degrade func(string)
}

func (m *module) Data(ctx context.Context, c plugin.DataCall, _ string) (json.RawMessage, error) {
	m.mu.Lock()
	rv := ""
	if c.Target != nil {
		rv = "@" + c.Target.UID
	}
	m.calls = append(m.calls, c.Fn.Name+string(c.Args)+rv)
	m.n++
	n, answer := m.n, m.answer
	m.mu.Unlock()
	if answer == nil {
		return json.RawMessage(fmt.Sprintf(`{"n":%d,"args":%s}`, n, c.Args)), nil
	}
	out, err := answer(ctx, n, c)
	return json.RawMessage(out), err
}

func (m *module) OnDegrade(fn func(string)) { m.degrade = fn }

func (m *module) script(fn func(ctx context.Context, n int, c plugin.DataCall) (string, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.answer = fn
}

func (m *module) take() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.calls
	m.calls = nil
	return out
}

// withFunctions gives the world data functions that mod computes: stats, and
// about, which depends on the object.
func (w *world) withFunctions(mod *module) *plugin.DataFunctions {
	f := plugin.NewDataFunctions(context.Background())
	w.m.cfg.Functions = f
	w.locked(func() {
		p := w.plugins["test-plugin"]
		p.Functions = map[string]types.DataFunction{"stats": {Name: "stats"}, "about": {Name: "about", DependsOn: types.DataFunctionDependsOnObject}}
		w.plugins["test-plugin"] = p
	})
	f.SetPlugin("test-plugin", mod, func() string { return "" })
	return f
}

const statsTab = `label: S
data:
  s: {fn: stats, args: {phase: status.phase, one: "1"}}
blocks:
  - text: "${string(data.s.n)} ${data.s.args.phase}"
  - text: "${status.phase}"
`

func TestDataFunctionOnAPanel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, mod := newWorld(t), &module{}
		w.install("test-plugin", map[string]string{"s": statsTab})
		f := w.withFunctions(mod)
		defer f.Close()
		defer w.m.Close()
		w.put(pod("a"), "u1", phase("Running"))
		w.put(pod("b"), "u2", phase("Running"))
		a, b := w.open(tab("s", "a")), w.open(tab("s", "b"))
		time.Sleep(Interval)
		a.expect("live: 1 Running | Running")
		b.expect("live: 1 Running | Running")
		testza.AssertEqual(t, []string{`stats{"one":1,"phase":"Running"}`}, mod.take(), "equal questions are one")

		testza.AssertNoError(t, f.Invalidate("test-plugin", "stats", nil))
		time.Sleep(time.Second)
		a.expect("live: 2 Running | Running")
		b.expect("live: 2 Running | Running")

		// Other arguments are another question.
		w.put(pod("a"), "u1", phase("Failed"))
		time.Sleep(time.Second)
		a.expect("live: 3 Failed | Failed")
		b.expect("live: 2 Running | Running")
		mod.take()

		// An action runs the source again.
		a.Panel.(*handle).ev.Refresh([]string{"other"})
		time.Sleep(time.Second)
		testza.AssertEqual(t, 0, len(mod.take()))
		a.Panel.(*handle).ev.Refresh([]string{"s"})
		time.Sleep(time.Second)
		testza.AssertEqual(t, []string{`stats{"one":1,"phase":"Failed"}`}, mod.take())
		b.Panel.(*handle).ev.Refresh(nil)
		time.Sleep(time.Second)
		testza.AssertEqual(t, []string{`stats{"one":1,"phase":"Running"}`}, mod.take())

		// Nobody looks.
		a.Update(realtime.PanelHost{Locale: "en", Hidden: true})
		b.Update(realtime.PanelHost{Locale: "en", Hidden: true})
		synctest.Wait()
		testza.AssertNoError(t, f.Invalidate("test-plugin", "", nil))
		time.Sleep(time.Minute)
		testza.AssertEqual(t, 0, len(mod.take()))
		a.Update(realtime.PanelHost{Locale: "en"})
		time.Sleep(time.Second)
		testza.AssertEqual(t, []string{`stats{"one":1,"phase":"Failed"}`}, mod.take())

		a.Close()
		b.Close()
		testza.AssertEqual(t, "", w.held())
	})
}

// A slow, failing or trapping function shows on its panel, and holds up no other.
func TestDataFunctionInTrouble(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, mod := newWorld(t), &module{}
		w.install("test-plugin", map[string]string{"s": statsTab, "plain": "label: P\nblocks:\n  - text: \"${status.phase}\"\n"})
		f := w.withFunctions(mod)
		defer f.Close()
		defer w.m.Close()
		w.put(pod("a"), "u1", phase("Running"))
		release := make(chan struct{})
		mod.script(func(_ context.Context, n int, _ plugin.DataCall) (string, error) {
			<-release
			return `{"n":1,"args":{"phase":"x"}}`, nil
		})
		a, plain := w.open(tab("s", "a")), w.open(tab("plain", "a"))
		a.expect("live: (pending) | Running")
		plain.expect("live: Running")
		w.put(pod("a"), "u1", map[string]any{"status": map[string]any{"phase": "Running"}, "spec": map[string]any{"x": 1}})
		time.Sleep(time.Minute)
		a.expect("live: (pending) | Running")
		close(release)
		synctest.Wait()
		time.Sleep(time.Minute)
		a.expect("live: 1 x | Running")

		mod.script(func(context.Context, int, plugin.DataCall) (string, error) {
			return "", &plugin.DataError{Message: "no luck"}
		})
		testza.AssertNoError(t, f.Invalidate("test-plugin", "", nil))
		time.Sleep(time.Second)
		a.expect("live: 1 x | Running")
		time.Sleep(2 * time.Second)
		testza.AssertEqual(t, "stale: 1 x (stale) | Running [The data of stats is not up to date: no luck]", describe(t, a.Current()))
		mod.script(nil)
		time.Sleep(time.Minute)
		testza.AssertTrue(t, strings.HasPrefix(describe(t, a.Current()), "live: ") && strings.HasSuffix(describe(t, a.Current()), " Running | Running"), describe(t, a.Current()))

		// Without a value there is only the reason.
		mod.script(func(context.Context, int, plugin.DataCall) (string, error) { return "", errors.New("boom") })
		w.put(pod("b"), "u2", phase("Failed"))
		b := w.open(tab("s", "b"))
		time.Sleep(time.Second)
		testza.AssertContains(t, string(b.Current().Model), "data source s failed: plugin test-plugin: boom")
		b.expect("live: (error) | Failed")

		mod.degrade("plugin_data timed out after 2s")
		time.Sleep(time.Second)
		testza.AssertContains(t, string(b.Current().Model), "the plugin was stopped: plugin_data timed out after 2s")
		b.expect("live: (unavailable) | Failed")
		plain.expect("live: Running")
	})
}

// A function that depends on the object is asked again when that changes, and
// has nothing of another one of its name.
func TestDataFunctionAboutTheObject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, mod := newWorld(t), &module{}
		w.install("test-plugin", map[string]string{"s": "label: S\ndata:\n  s: {fn: about}\nblocks:\n  - text: \"${string(data.s.n)}\"\n"})
		f := w.withFunctions(mod)
		defer f.Close()
		defer w.m.Close()
		w.put(pod("a"), "u1", phase("Running"))
		a := w.open(tab("s", "a"))
		time.Sleep(Interval)
		a.expect("live: 1")
		w.put(pod("a"), "u1", phase("Failed"))
		rec := *w.object(pod("a")).rec
		rec.ResourceVersion = "2"
		w.set(pod("a"), &rec, realtime.StateLive, "")
		time.Sleep(time.Second)
		mod.script(func(_ context.Context, n int, c plugin.DataCall) (string, error) {
			return fmt.Sprintf(`{"n":"%s"}`, c.Target.UID), nil
		})
		w.put(pod("a"), "u2", phase("Running"))
		time.Sleep(time.Second)
		a.expect("live: u2")
		testza.AssertEqual(t, []string{"about{}@u1", "about{}@u1", "about{}@u2"}, mod.take())
	})
}

// What a function said in a panel of a Secret goes with the panel, also when the
// function was not told of the Secret but given something of it: the result, and
// the state that was drawn from it.
func TestDataFunctionOnAPanelOfASecret(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, mod := newWorld(t), &module{}
		w.install("test-plugin", map[string]string{"s": "slot: detailTab\nlabel: S\ngvr: core.v1.secrets\ndata:\n  s: {fn: stats, args: {name: metadata.name}}\nblocks:\n  - text: \"${string(data.s.n)}\"\n"})
		f := w.withFunctions(mod)
		defer f.Close()
		defer w.m.Close()
		w.put(secretRef("key"), "s1", nil)
		req := tab("s", "key")
		req.Target.GVR = "core.v1.secrets"
		open := func(want string) {
			sec := w.open(req)
			time.Sleep(Interval)
			sec.expect(want)
			st := sec.Current()
			testza.AssertTrue(t, w.knows(st))
			sec.Close()
			synctest.Wait()
			testza.AssertFalse(t, w.knows(st))
		}
		open("live: 1")
		time.Sleep(time.Second)
		open("live: 2")
	})
}

// The module is loaded anew under open panels: nothing of the old one stays.
func TestDataFunctionReloaded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, mod := newWorld(t), &module{}
		w.install("test-plugin", map[string]string{"s": statsTab})
		f := w.withFunctions(mod)
		defer f.Close()
		defer w.m.Close()
		w.put(pod("a"), "u1", phase("Running"))
		a := w.open(tab("s", "a"))
		time.Sleep(Interval)
		a.expect("live: 1 Running | Running")
		mod.script(func(ctx context.Context, _ int, _ plugin.DataCall) (string, error) {
			<-ctx.Done()
			return `{"n":"old","args":{"phase":"old"}}`, nil
		})
		a.Panel.(*handle).ev.Refresh(nil)
		synctest.Wait()
		f.RemovePlugin("test-plugin")
		time.Sleep(time.Second)
		a.expect("live: (pending) | Running")
		f.SetPlugin("test-plugin", &module{}, func() string { return "" })
		time.Sleep(time.Second)
		a.expect("live: 1 Running | Running")
	})
}

func TestArgumentsOfDataFunctions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, mod := newWorld(t), &module{}
		w.install("test-plugin", map[string]string{"s": `label: S
data:
  big: {fn: stats, args: {x: spec.text}}
  bad: {fn: stats, args: {x: "int(metadata.name)"}}
  off: {fn: stats, args: {x: "1"}, when: "false"}
blocks:
  - text: "${string(data.big.n)}"
  - text: "${string(data.bad.n)}"
  - text: "${string(data.off == null)}"
`})
		f := w.withFunctions(mod)
		defer f.Close()
		defer w.m.Close()
		w.put(pod("a"), "u1", map[string]any{"spec": map[string]any{"text": strings.Repeat("x", ui.MaxFnArgs)}})
		a := w.open(tab("s", "a"))
		a.expect("live: (error) | (error) | true")
		testza.AssertContains(t, string(a.Current().Model), "the arguments are larger than 64 KiB")
		testza.AssertEqual(t, 0, len(mod.take()))
	})
}
