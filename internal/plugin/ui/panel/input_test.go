package panel

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
)

// echoForm offers what the window typed as an option.
const echoForm = `  - form:
      id: f
      inputs:
        - {id: q, type: text, label: Q}
        - {id: echo, type: select, label: Echo, options: "[{'value': 'typed ' + input.?q.orValue('nothing'), 'label': 'Echo'}]"}
      submit: {label: Send, command: stats, mutates: false}
`

// input makes values those of the window's form.
func (win *window) input(rev uint32, values map[string]any) {
	win.Panel.(*handle).SetInput(rev, values)
}

func typed(q string) map[string]any { return map[string]any{"q": q} }

// echo is what the window's form says was typed, and which input it answers.
func (win *window) echo() string {
	win.t.Helper()
	synctest.Wait()
	st := win.Current()
	_, rest, _ := strings.Cut(string(st.Model), `"value":"typed `)
	q, _, _ := strings.Cut(rest, `"`)
	return fmt.Sprintf("%s %d: %s", statusNames[st.Status], st.InputRev, q)
}

// What a window types is its own; what the panel reads stays shared, followed
// and decoded once.
func TestInputIsTheWindowsOwn(t *testing.T) {
	scene(t, map[string]string{"t": strings.Replace(lookupTab, "blocks:\n", "views:\n  own: {gvr: apps.v1.deployments}\nblocks:\n  - text: \"${views.own.count} ${status.phase}\"\n", 1) + echoForm}, func(t *testing.T, w *world) {
		object := func(p string) map[string]any {
			return map[string]any{"status": map[string]any{"phase": p}, "spec": map[string]any{"secret": "a"}}
		}
		w.views.View("apps.v1.deployments")
		w.set(secretRef("a"), nil, realtime.StateLive, "")
		w.put(pod("web"), "u1", object("Pending"))
		a, b := w.open(tab("t", "web")), w.open(tab("t", "web"))
		testza.AssertEqual(t, "live 0: nothing", a.echo())
		time.Sleep(time.Second)
		before := b.Current()
		testza.AssertEqual(t, before, a.Current())
		watched, held, decoded := w.watched, w.held(), w.decodes()
		a.take()
		b.take()

		// An evaluation for each keystroke, of the template alone: after a quiet
		// time at once.
		testza.AssertEqual(t, 1, w.evaluations(func() { a.input(1, typed("x")) }))
		testza.AssertEqual(t, "live 1: x", a.echo())
		testza.AssertEqual(t, before, b.Current())
		time.Sleep(Interval)
		testza.AssertEqual(t, 1, w.evaluations(func() { a.input(2, typed("xy")) }))
		testza.AssertEqual(t, "live 2: xy", a.echo())

		// An input that changes nothing is answered too.
		time.Sleep(Interval)
		was := a.Current()
		a.input(3, typed("xy"))
		testza.AssertEqual(t, "live 3: xy", a.echo())
		testza.AssertEqual(t, string(was.Model), string(a.Current().Model))
		testza.AssertNotEqual(t, was.Revision, a.Current().Revision)

		// Of a burst the last is.
		testza.AssertEqual(t, 1, w.evaluations(func() {
			for rev := uint32(4); rev < 40; rev++ {
				a.input(rev, typed(fmt.Sprint(rev)))
				time.Sleep(time.Millisecond)
			}
			time.Sleep(Interval)
		}))
		testza.AssertEqual(t, "live 39: 39", a.echo())
		for _, st := range a.take() {
			testza.AssertEqual(t, realtime.PanelLive, st.Status, "nothing is loaded again")
		}
		testza.AssertEqual(t, 0, len(b.take()))
		testza.AssertEqual(t, watched, w.watched, "nothing is opened again")
		testza.AssertEqual(t, decoded, w.decodes())
		testza.AssertEqual(t, strings.Replace(held, "1 evaluations", "2 evaluations", 1), w.held())

		// A change of the object is for both.
		testza.AssertEqual(t, 2, w.evaluations(func() {
			w.put(pod("web"), "u1", object("Running"))
			time.Sleep(Interval)
		}))
		testza.AssertContains(t, texts(t, a.Current().Model), "Running")
		testza.AssertContains(t, texts(t, b.Current().Model), "Running")
		testza.AssertEqual(t, "live 39: 39", a.echo())

		// An action has the values its window drew.
		shown, ok := w.m.Shown(a.Current().Revision)
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, typed("39"), shown.Then.Input)
		a.input(40, typed("newest"))
		now, ok := shown.Live.Now()
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, typed("newest"), now.Input)
		other, _ := w.m.Shown(b.Current().Revision)
		now, ok = other.Live.Now()
		testza.AssertTrue(t, ok)
		testza.AssertNil(t, now.Input)

		// Another window of the same request sees nothing of it, and what the
		// window contributes elsewhere takes its input along.
		w.open(tab("t", "web")).expect(describe(t, b.Current()))
		a.Update(realtime.PanelHost{Locale: "de"})
		testza.AssertEqual(t, "live 40: newest", a.echo())
		a.Close()
		synctest.Wait()
		_, ok = shown.Live.Now()
		testza.AssertFalse(t, ok)
		testza.AssertEqual(t, held, w.held())
	})
}

// The window that types closes, or the others do.
func TestInputWindowsCloseInAnyOrder(t *testing.T) {
	scene(t, map[string]string{"t": "blocks:\n" + echoForm}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("Running"))
		a, b := w.open(tab("t", "web")), w.open(tab("t", "web"))
		a.input(1, typed("a"))
		testza.AssertEqual(t, "live 1: a", a.echo())
		last := a.Current()
		a.Close()
		testza.AssertEqual(t, "live 0: nothing", b.echo())
		testza.AssertEqual(t, uint64(1), w.m.Stats().Panels)
		testza.AssertTrue(t, w.knows(last), "for a while an action may name it")

		// Typed before anything was evaluated, and hidden.
		c := w.open(tab("t", "web"))
		c.input(1, typed("c"))
		c.input(2, typed("cc"))
		b.Close()
		time.Sleep(Interval)
		testza.AssertEqual(t, "live 2: cc", c.echo())
		c.Update(realtime.PanelHost{Locale: "en", Hidden: true})
		testza.AssertEqual(t, 0, w.evaluations(func() { c.input(3, typed("ccc")); time.Sleep(time.Second) }))
		c.Update(realtime.PanelHost{Locale: "en"})
		testza.AssertEqual(t, "live 3: ccc", c.echo())
		c.Close()
		c.input(4, nil)
		testza.AssertEqual(t, "", w.held())
		time.Sleep(remembered)
		synctest.Wait()
		testza.AssertEqual(t, 0, len(w.m.shown.states))
	})
}

// Every input is answered, also while there is nothing to evaluate over.
func TestInputIsAnsweredWithoutAModel(t *testing.T) {
	scene(t, map[string]string{"t": "blocks:\n" + refTab + echoForm}, func(t *testing.T, w *world) {
		win := w.open(tab("t", "web"))
		win.input(1, typed("a"))
		testza.AssertEqual(t, "loading 1: ", win.echo())
		w.set(pod("web"), nil, realtime.StateLive, "")
		win.input(2, typed("b"))
		time.Sleep(Interval)
		testza.AssertEqual(t, "error 2: ", win.echo())
		w.put(pod("web"), "u1", phase("Running"))
		time.Sleep(Interval)
		testza.AssertEqual(t, "live 2: b", win.echo())

		// One that comes too late is not claimed to be answered until it is.
		var late atomic.Bool
		w.locked(func() { w.kinds = lateKinds{&late} })
		w.factsSubs.tell()
		time.Sleep(time.Second)
		late.Store(true)
		win.input(3, typed("c"))
		time.Sleep(3 * Deadline)
		testza.AssertEqual(t, "stale 2: b", win.echo())
		late.Store(false)
		time.Sleep(lateRetry)
		testza.AssertEqual(t, "live 3: c", win.echo())

		w.m.switchOff(tab("t", "web"), "ui/t.yaml")
		win.input(4, typed("d"))
		time.Sleep(Interval)
		testza.AssertEqual(t, "error 4: ", win.echo())
	})
}

// What a window types hurries a template that was late no more than any other
// change, and its last model stays meanwhile.
func TestInputWaitsForALateTemplate(t *testing.T) {
	scene(t, map[string]string{"t": "tick: 5s\nblocks:\n" + refTab + echoForm}, func(t *testing.T, w *world) {
		var late atomic.Bool
		w.locked(func() { w.kinds = lateKinds{&late} })
		w.put(pod("web"), "u1", phase("Running"))
		win := w.open(tab("t", "web"))
		w.open(tab("t", "web"))
		testza.AssertEqual(t, "live 0: nothing", win.echo())
		late.Store(true)
		time.Sleep(5*time.Second + 3*Deadline) // its tick
		testza.AssertEqual(t, "stale 0: nothing", win.echo())
		testza.AssertEqual(t, 0, w.evaluations(func() { win.input(1, typed("x")) }))
		testza.AssertEqual(t, "stale 0: nothing", win.echo())
		// Both windows' evaluations, after 1, 2, 4, 8 and 16 s; the time that
		// passes meanwhile is a change like others.
		testza.AssertEqual(t, 10, w.evaluations(func() { time.Sleep(33 * time.Second) }))
		late.Store(false)
		time.Sleep(33 * time.Second)
		testza.AssertEqual(t, "live 1: x", win.echo())
	})
}

// closing closes a window in the middle of what its evaluation reads.
type closing struct {
	fakeObjects
	do func()
}

func (c *closing) Watch(ctx context.Context, ref realtime.ObjectRef, need realtime.Fidelity, cells []string) (realtime.ObjectWatch, func(), error) {
	if do := c.do; do != nil && ref == secretRef("b") {
		c.do = nil
		do()
	}
	return c.fakeObjects.Watch(ctx, ref, need, cells)
}

const secretNameTab = `data:
  tls: {lookup: {gvr: core.v1.secrets, namespace: metadata.namespace, name: spec.secret}}
blocks:
  - text: "${metadata.uid} ${data.tls == null}"
`

// The window whose evaluation reads the inputs closes meanwhile: the others do
// not get what it had by then.
func TestWindowClosesWhileItReadsForOthers(t *testing.T) {
	for i := range 8 { // either evaluation may be the first
		scene(t, map[string]string{"t": secretNameTab}, func(t *testing.T, w *world) {
			objects := &closing{fakeObjects: fakeObjects{w}}
			w.m.cfg.Objects, w.m.sources.cfg.Objects = objects, objects
			w.put(secretRef("b"), "s1", nil)
			w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"secret": ""}})
			a, b := w.open(tab("t", "web")), w.open(tab("t", "web"))
			[]*window{a, b}[i%2].input(1, nil)
			time.Sleep(time.Second)
			b.expect("live: u1 true")
			objects.do = a.Close
			w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"secret": "b"}})
			b.expect("live: u1 false")
		})
	}
}

// costlyForm costs more than a panel may once somebody types x.
func costlyForm() string {
	var b strings.Builder
	b.WriteString("blocks:\n  - form:\n      id: f\n      submit: {label: Send, command: stats, mutates: false}\n      inputs:\n")
	for i := range 40 {
		fmt.Fprintf(&b, "        - {id: s%d, type: select, label: S, options: \"input.?q.orValue('') == 'x' ? lists.range(10000).filter(i, i < 0 || i < -1).map(i, {'value': string(i), 'label': 'x'}) : []\"}\n", i)
	}
	return b.String()
}

// Keystrokes do not wash strikes away: a form that is expensive for what was
// typed is switched off after three, those before the first input included.
func TestStrikesSurviveInput(t *testing.T) {
	scene(t, map[string]string{"t": costlyForm()}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("Running"))
		win, other := w.open(tab("t", "web")), w.open(tab("t", "web"))
		synctest.Wait()
		for rev := range uint32(maxStrikes) {
			testza.AssertEqual(t, 0, len(w.warnings))
			time.Sleep(Interval)
			win.input(rev+1, typed("x"))
			synctest.Wait()
			testza.AssertContains(t, win.Current().Message, "too expensive")
			testza.AssertEqual(t, rev+1, win.Current().InputRev)
		}
		time.Sleep(Interval)
		synctest.Wait()
		testza.AssertEqual(t, 1, len(w.warnings))
		testza.AssertContains(t, other.Current().Message, "switched off")
	})
	scene(t, map[string]string{"bad": expensive}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"hostile": true}})
		win := w.open(tab("bad", "web"))
		w.open(tab("bad", "web"))
		synctest.Wait()
		for rev := range uint32(maxStrikes - 1) {
			testza.AssertEqual(t, 0, len(w.warnings))
			time.Sleep(Interval)
			win.input(rev+1, typed("x"))
			synctest.Wait()
		}
		testza.AssertEqual(t, 1, len(w.warnings))
	})
}
